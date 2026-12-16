package board

import (
	"errors"
	"net/http"
	"strings"

	"github.com/nookarin/waystation/internal/ai"
)

// API keys for other apps. The admin creates a key for one AI provider in the
// Board (cookie session, admin only). An app then calls /v1/models and
// /v1/chat/completions with "Authorization: Bearer <key>". A key opens those two
// calls and nothing else, and a cookie session never works on /v1.

const wakeRetrySeconds = "15"

func (b *Board) aiKeyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ai/keys", b.auth(true, b.aiKeyList))
	mux.HandleFunc("POST /api/ai/keys", b.auth(true, b.aiKeyCreate))
	mux.HandleFunc("DELETE /api/ai/keys/{id}", b.auth(true, b.aiKeyDelete))

	mux.HandleFunc("GET /v1/models", b.keyAuth(b.v1Models))
	mux.HandleFunc("POST /v1/chat/completions", b.keyAuth(b.v1Chat))
}

func (b *Board) aiKeyList(w http.ResponseWriter, r *http.Request, a *authCtx) {
	list, err := b.ai.ListKeys(r.Context(), a.User.ID)
	if err != nil {
		b.aiErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (b *Board) aiKeyCreate(w http.ResponseWriter, r *http.Request, a *authCtx) {
	var in struct {
		Name        string `json:"name"`
		ProviderID  string `json:"provider_id"`
		ExpiresDays int    `json:"expires_days"`
	}
	if !decode(w, r, &in) {
		return
	}
	k, secret, err := b.ai.CreateKey(r.Context(), a.User.ID, in.ProviderID, in.Name, in.ExpiresDays)
	if err != nil {
		b.aiErr(w, err)
		return
	}
	b.log.Info("ai key created", "key", k.ID, "name", k.Name, "provider", k.ProviderID, "by", a.User.Username)
	// The secret is returned this once and is not stored.
	writeJSON(w, http.StatusCreated, map[string]any{"key": k, "secret": secret})
}

func (b *Board) aiKeyDelete(w http.ResponseWriter, r *http.Request, a *authCtx) {
	if err := b.ai.DeleteKey(r.Context(), a.User.ID, r.PathValue("id")); err != nil {
		b.aiErr(w, err)
		return
	}
	b.log.Info("ai key revoked", "key", r.PathValue("id"), "by", a.User.Username)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- the OpenAI-compatible side ----

// oaErr writes an error in OpenAI's format, which client libraries understand.
func oaErr(w http.ResponseWriter, status int, typ, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]any{"message": msg, "type": typ, "code": nil}})
}

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

// keyAuth authenticates a request by API key only. Cookies are ignored, so a
// signed-in browser session does not open these routes (and CSRF does not apply).
func (b *Board) keyAuth(h func(http.ResponseWriter, *http.Request, *ai.KeyAuth)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ip := b.clientAddr(r).String()
		secret := bearer(r)
		if secret == "" {
			w.Header().Set("WWW-Authenticate", "Bearer")
			oaErr(w, http.StatusUnauthorized, "invalid_request_error", "missing API key: send Authorization: Bearer <key>")
			return
		}
		ka, err := b.ai.Lookup(r.Context(), secret)
		if err != nil {
			if errors.Is(err, ai.ErrBadKey) {
				// Only wrong keys count against an address, and a right key is never
				// refused for it, so callers behind one proxy address cannot lock each other out.
				if b.aiKeyFailLimiter.Blocked(ip) {
					w.Header().Set("Retry-After", "60")
					oaErr(w, http.StatusTooManyRequests, "rate_limit_error", "too many failed attempts, try again later")
					return
				}
				b.aiKeyFailLimiter.Record(ip)
				w.Header().Set("WWW-Authenticate", "Bearer")
				oaErr(w, http.StatusUnauthorized, "invalid_request_error", "invalid API key")
				return
			}
			b.log.Error("ai key lookup", "err", err)
			oaErr(w, http.StatusInternalServerError, "server_error", "internal error")
			return
		}
		if !b.aiKeyLimiter.Allow(ka.Key.ID) {
			w.Header().Set("Retry-After", "30")
			oaErr(w, http.StatusTooManyRequests, "rate_limit_error", "rate limit reached for this key")
			return
		}
		h(w, r, ka)
	}
}

// offlineForKey handles an AI server that does not answer: send the wake packet
// (at most once per provider every 45 s) and tell the app to retry shortly.
func (b *Board) offlineForKey(w http.ResponseWriter, ka *ai.KeyAuth) {
	p := ka.Provider
	if p.MAC == "" {
		oaErr(w, http.StatusBadGateway, "server_error", "the AI server is offline and has no MAC address, so it cannot be woken")
		return
	}
	if b.aiProviderWakeLimiter.Allow(p.ID) {
		n, err := b.aiWakeFn(p.MAC)
		if err != nil {
			b.log.Warn("ai wake (key)", "provider", p.ID, "key", ka.Key.Name, "err", err)
			oaErr(w, http.StatusServiceUnavailable, "server_error", "the AI server is offline and the wake packet could not be sent")
			return
		}
		b.log.Info("ai wake (key)", "provider", p.ID, "name", p.Name, "key", ka.Key.Name, "interfaces", n)
	}
	w.Header().Set("Retry-After", wakeRetrySeconds)
	oaErr(w, http.StatusServiceUnavailable, "server_error", "the AI server is waking up; retry in about "+wakeRetrySeconds+" seconds")
}

func (b *Board) v1Models(w http.ResponseWriter, r *http.Request, ka *ai.KeyAuth) {
	st := b.aiClient.Probe(r.Context(), &ka.Provider)
	if !st.Online {
		if r.Context().Err() != nil {
			return // the caller left; a probe that was cut short is not "offline"
		}
		b.offlineForKey(w, ka)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(ai.ModelsJSON(st.Models))
}

func (b *Board) v1Chat(w http.ResponseWriter, r *http.Request, ka *ai.KeyAuth) {
	body, stream, err := ai.ParseOpenAIChat(http.MaxBytesReader(w, r.Body, 512<<10))
	if err != nil {
		oaErr(w, http.StatusBadRequest, "invalid_request_error", "invalid chat request: check the model name and messages (text only)")
		return
	}
	select {
	case b.aiSlots <- struct{}{}:
		defer func() { <-b.aiSlots }()
	default:
		w.Header().Set("Retry-After", "10")
		oaErr(w, http.StatusServiceUnavailable, "server_error", "too many chats at once, try again in a moment")
		return
	}
	err = b.aiClient.ChatCompletions(r.Context(), &ka.Provider, body, stream, w)
	if err == nil {
		return
	}
	var se *ai.StatusError
	switch {
	case errors.Is(err, ai.ErrOffline):
		b.offlineForKey(w, ka)
	case errors.As(err, &se) && se.Code == http.StatusNotFound:
		oaErr(w, http.StatusNotFound, "invalid_request_error", "that model is not installed on the AI server")
	case errors.As(err, &se) && se.Code == http.StatusBadRequest:
		oaErr(w, http.StatusBadRequest, "invalid_request_error", "the AI server rejected the request")
	case errors.As(err, &se):
		oaErr(w, http.StatusBadGateway, "server_error", "the AI server returned an error")
	case errors.Is(err, ai.ErrReplyTooLarge):
		oaErr(w, http.StatusBadGateway, "server_error", "the AI server's reply was too large")
	case errors.Is(err, ai.ErrUnreachable):
		// Connected but no usable answer (a timeout, say): the machine is awake, so no wake packet.
		oaErr(w, http.StatusGatewayTimeout, "server_error", "the AI server did not answer in time")
	default:
		// The reply had already started (or the caller left); nothing more can be sent.
		b.log.Warn("ai chat (key) ended early", "key", ka.Key.Name, "err", err)
	}
}
