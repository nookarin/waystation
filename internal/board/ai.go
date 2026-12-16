package board

import (
	"errors"
	"net/http"

	"github.com/nookarin/waystation/internal/accounts"
	"github.com/nookarin/waystation/internal/ai"
	"github.com/nookarin/waystation/internal/whistle"
)

// AI providers (an Ollama server on another machine, woken with Wake-on-LAN).
// Every route here is admin-only through b.auth(true, ...), which also refuses
// demo guests, and a provider belongs to the admin who added it.

const maxConcurrentChats = 4

func (b *Board) aiRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ai/providers", b.auth(true, b.aiList))
	mux.HandleFunc("POST /api/ai/providers", b.auth(true, b.aiCreate))
	mux.HandleFunc("DELETE /api/ai/providers/{id}", b.auth(true, b.aiDelete))
	mux.HandleFunc("GET /api/ai/providers/{id}/status", b.auth(true, b.aiStatus))
	mux.HandleFunc("POST /api/ai/providers/{id}/wake", b.auth(true, b.aiWake))
	mux.HandleFunc("POST /api/ai/providers/{id}/chat", b.auth(true, b.aiChat))
	b.aiKeyRoutes(mux)
}

func (b *Board) aiErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ai.ErrNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ai.ErrNameTaken), errors.Is(err, ai.ErrKeyNameUsed):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, ai.ErrBadName), errors.Is(err, ai.ErrBadURL), errors.Is(err, ai.ErrNotAllowed),
		errors.Is(err, ai.ErrTooMany), errors.Is(err, whistle.ErrBadMAC), errors.Is(err, ai.ErrBadRequest),
		errors.Is(err, ai.ErrTooManyKeys), errors.Is(err, ai.ErrBadExpiry):
		writeErr(w, http.StatusBadRequest, err.Error())
	default:
		b.log.Error("ai request failed", "err", err)
		writeErr(w, http.StatusInternalServerError, "internal error")
	}
}

func (b *Board) aiProvider(w http.ResponseWriter, r *http.Request, a *authCtx) *ai.Provider {
	p, err := b.ai.Get(r.Context(), a.User.ID, r.PathValue("id"))
	if err != nil {
		b.aiErr(w, err)
		return nil
	}
	return p
}

func (b *Board) aiList(w http.ResponseWriter, r *http.Request, a *authCtx) {
	list, err := b.ai.List(r.Context(), a.User.ID)
	if err != nil {
		b.aiErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (b *Board) aiCreate(w http.ResponseWriter, r *http.Request, a *authCtx) {
	var in struct {
		Name string `json:"name"`
		URL  string `json:"url"`
		MAC  string `json:"mac"`
	}
	if !decode(w, r, &in) {
		return
	}
	p, err := b.ai.Create(r.Context(), a.User.ID, in.Name, in.URL, in.MAC)
	if err != nil {
		b.aiErr(w, err)
		return
	}
	b.log.Info("ai provider added", "provider", p.ID, "name", p.Name, "by", a.User.Username)
	writeJSON(w, http.StatusCreated, p)
}

func (b *Board) aiDelete(w http.ResponseWriter, r *http.Request, a *authCtx) {
	if err := b.ai.Delete(r.Context(), a.User.ID, r.PathValue("id")); err != nil {
		b.aiErr(w, err)
		return
	}
	b.log.Info("ai provider removed", "provider", r.PathValue("id"), "by", a.User.Username)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (b *Board) aiStatus(w http.ResponseWriter, r *http.Request, a *authCtx) {
	p := b.aiProvider(w, r, a)
	if p == nil {
		return
	}
	if !b.aiStatusLimiter.Allow(a.User.ID) {
		writeErr(w, http.StatusTooManyRequests, accounts.ErrRateLimited.Error())
		return
	}
	writeJSON(w, http.StatusOK, b.aiClient.Probe(r.Context(), p))
}

func (b *Board) aiWake(w http.ResponseWriter, r *http.Request, a *authCtx) {
	p := b.aiProvider(w, r, a)
	if p == nil {
		return
	}
	if p.MAC == "" {
		writeErr(w, http.StatusConflict, "this provider has no MAC address, so it cannot be woken")
		return
	}
	if !b.aiWakeLimiter.Allow(a.User.ID) {
		writeErr(w, http.StatusTooManyRequests, accounts.ErrRateLimited.Error())
		return
	}
	n, err := b.aiWakeFn(p.MAC)
	if err != nil {
		b.log.Warn("ai wake", "provider", p.ID, "err", err)
		writeErr(w, http.StatusServiceUnavailable, "could not send the wake packet: "+err.Error())
		return
	}
	b.log.Info("ai wake", "provider", p.ID, "name", p.Name, "by", a.User.Username, "interfaces", n)
	writeJSON(w, http.StatusOK, map[string]any{"sent": n})
}

func (b *Board) aiChat(w http.ResponseWriter, r *http.Request, a *authCtx) {
	p := b.aiProvider(w, r, a)
	if p == nil {
		return
	}
	body, err := ai.ParseChat(http.MaxBytesReader(w, r.Body, 512<<10))
	if err != nil {
		b.aiErr(w, ai.ErrBadRequest)
		return
	}
	if !b.aiChatLimiter.Allow(a.User.ID) {
		writeErr(w, http.StatusTooManyRequests, accounts.ErrRateLimited.Error())
		return
	}
	select {
	case b.aiSlots <- struct{}{}:
		defer func() { <-b.aiSlots }()
	default:
		writeErr(w, http.StatusServiceUnavailable, "too many chats at once, try again in a moment")
		return
	}
	if err := b.aiClient.Chat(r.Context(), p, body, w); err != nil {
		if errors.Is(err, ai.ErrUnreachable) {
			writeErr(w, http.StatusBadGateway, "the AI server did not answer; is it awake and running Ollama?")
			return
		}
		b.log.Warn("ai chat ended early", "provider", p.ID, "err", err)
	}
}

// realWake sends the Wake-on-LAN packet, checking that the Station can.
func realWake(mac string) (int, error) {
	if ok, why := whistle.Available(); !ok {
		return 0, errors.New(why)
	}
	return whistle.Send(mac)
}
