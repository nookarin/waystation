package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

// OpenAI-compatible access for other apps. Ollama already serves
// /v1/chat/completions, so the Station checks the request, rebuilds it with only
// the fields it understands, and relays the reply (JSON or server-sent events).

type oaMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type oaRequest struct {
	Model       string      `json:"model"`
	Messages    []oaMessage `json:"messages"`
	Stream      bool        `json:"stream"`
	Temperature *float64    `json:"temperature"`
	TopP        *float64    `json:"top_p"`
	MaxTokens   *int        `json:"max_tokens"`
}

// oaText returns the text of a message's content: a string, or a list of text
// parts. Anything else (images, audio, files) is refused.
func oaText(raw json.RawMessage) (string, bool) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, true
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) != nil || len(parts) == 0 {
		return "", false
	}
	var b strings.Builder
	for _, p := range parts {
		if p.Type != "text" {
			return "", false
		}
		b.WriteString(p.Text)
	}
	return b.String(), true
}

// ParseOpenAIChat checks an OpenAI-style chat request and returns the body to
// send to Ollama and whether the caller wants a stream. Fields it does not
// know (tools, response_format, n, ...) are dropped, not forwarded.
func ParseOpenAIChat(body io.Reader) ([]byte, bool, error) {
	var in oaRequest
	if err := json.NewDecoder(io.LimitReader(body, maxChatBody)).Decode(&in); err != nil {
		return nil, false, ErrBadRequest
	}
	if !modelRE.MatchString(in.Model) || len(in.Messages) == 0 || len(in.Messages) > maxMessages {
		return nil, false, ErrBadRequest
	}
	type msg struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	msgs := make([]msg, 0, len(in.Messages))
	total := 0
	for _, m := range in.Messages {
		role := m.Role
		if role == "developer" {
			role = "system"
		}
		if role != "user" && role != "assistant" && role != "system" {
			return nil, false, ErrBadRequest
		}
		text, ok := oaText(m.Content)
		if !ok {
			return nil, false, ErrBadRequest
		}
		total += len(text)
		msgs = append(msgs, msg{role, text})
	}
	if total == 0 || total > maxContentSize {
		return nil, false, ErrBadRequest
	}
	out := map[string]any{"model": in.Model, "messages": msgs, "stream": in.Stream}
	if t := in.Temperature; t != nil {
		if *t < 0 || *t > 2 {
			return nil, false, ErrBadRequest
		}
		out["temperature"] = *t
	}
	if p := in.TopP; p != nil {
		if *p < 0 || *p > 1 {
			return nil, false, ErrBadRequest
		}
		out["top_p"] = *p
	}
	if n := in.MaxTokens; n != nil {
		if *n < 1 || *n > 8192 {
			return nil, false, ErrBadRequest
		}
		out["max_tokens"] = *n
	}
	b, err := json.Marshal(out)
	return b, in.Stream, err
}

// ChatCompletions sends the (already checked) request to Ollama's OpenAI
// endpoint and relays the reply. As with Chat, nothing is written to w if the
// AI server cannot be reached, so the caller can still send an error status.
// A connection failure is ErrOffline; an error status is a *StatusError.
func (c *Client) ChatCompletions(ctx context.Context, p *Provider, body []byte, stream bool, w http.ResponseWriter) error {
	ctx, cancel := context.WithTimeout(ctx, maxChatTime)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.URL+"/v1/chat/completions", strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return connErr(ctx, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
		return &StatusError{Code: res.StatusCode}
	}
	if stream {
		return relay(w, res.Body, "text/event-stream")
	}
	// A whole JSON reply is checked before anything is sent, so one that is too
	// large becomes an error status instead of cut-off JSON.
	reply, err := io.ReadAll(io.LimitReader(res.Body, maxReply+1))
	if err != nil {
		return connErr(ctx, err)
	}
	if len(reply) > maxReply {
		return ErrReplyTooLarge
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(writeStall))
	_, err = w.Write(reply)
	return err
}

// ModelsJSON renders the model list in OpenAI's format.
func ModelsJSON(models []string) []byte {
	type model struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Created int64  `json:"created"`
		OwnedBy string `json:"owned_by"`
	}
	data := make([]model, 0, len(models))
	for _, m := range models {
		data = append(data, model{ID: m, Object: "model", OwnedBy: "waystation"})
	}
	b, _ := json.Marshal(map[string]any{"object": "list", "data": data})
	return b
}
