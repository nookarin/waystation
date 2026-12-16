package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newProvider(t *testing.T, s *Store, user string) *Provider {
	t.Helper()
	p, err := s.Create(context.Background(), user, "PC", "http://192.168.1.50", "")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestKeySecretIsRandomAndOnlyItsHashIsStored(t *testing.T) {
	s, u1, _ := newStore(t)
	ctx := context.Background()
	p := newProvider(t, s, u1)
	k1, sec1, err := s.CreateKey(ctx, u1, p.ID, "phone", 0)
	if err != nil {
		t.Fatal(err)
	}
	_, sec2, _ := s.CreateKey(ctx, u1, p.ID, "laptop", 0)
	if !strings.HasPrefix(sec1, KeyPrefix) || len(sec1) != keyLen || sec1 == sec2 {
		t.Fatalf("bad secrets: %q %q", sec1, sec2)
	}
	if k1.Prefix != sec1[:len(KeyPrefix)+4] || strings.Contains(k1.Prefix[len(KeyPrefix):], sec1[len(KeyPrefix)+4:]) {
		t.Fatalf("prefix %q", k1.Prefix)
	}
	// Nothing in the table equals or contains the secret.
	rows, err := s.db.Query(`SELECT id, name, key_hash, prefix FROM ai_keys`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, hash, prefix string
		rows.Scan(&id, &name, &hash, &prefix)
		for _, v := range []string{id, name, hash, prefix} {
			if v == sec1 || v == sec2 || strings.Contains(v, sec1[len(KeyPrefix)+4:]) {
				t.Fatalf("the secret is stored: %q", v)
			}
		}
	}
	// The listing has no secret or hash field.
	list, _ := s.ListKeys(ctx, u1)
	b, _ := json.Marshal(list)
	if strings.Contains(string(b), sec1) || strings.Contains(string(b), "hash") || len(list) != 2 {
		t.Fatalf("listing: %s", b)
	}
}

func TestKeyLookup(t *testing.T) {
	s, u1, _ := newStore(t)
	ctx := context.Background()
	p := newProvider(t, s, u1)
	k, sec, _ := s.CreateKey(ctx, u1, p.ID, "phone", 30)

	a, err := s.Lookup(ctx, sec)
	if err != nil || a.Provider.ID != p.ID || a.UserID != u1 || a.Key.Name != "phone" || a.Key.ExpiresAt == nil {
		t.Fatalf("lookup: %v %+v", err, a)
	}
	// last_used_at is recorded.
	if list, _ := s.ListKeys(ctx, u1); list[0].LastUsedAt == nil {
		t.Fatal("last use not recorded")
	}
	// A key one character off, too short, wrong prefix or empty never works.
	flip := sec[:len(sec)-1] + map[bool]string{true: "B", false: "A"}[sec[len(sec)-1] == 'A']
	for _, bad := range []string{"", "wsk_", sec[:len(sec)-1], sec + "x", flip, "xxx_" + sec[len(KeyPrefix):], strings.ToUpper(sec)} {
		if _, err := s.Lookup(ctx, bad); !errors.Is(err, ErrBadKey) {
			t.Errorf("Lookup(%q) = %v, want ErrBadKey", bad, err)
		}
	}
	// Expired.
	if _, err := s.db.Exec(`UPDATE ai_keys SET expires_at = 1 WHERE id = ?`, k.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lookup(ctx, sec); !errors.Is(err, ErrBadKey) {
		t.Fatalf("expired key: %v", err)
	}
	s.db.Exec(`UPDATE ai_keys SET expires_at = NULL WHERE id = ?`, k.ID)
	if _, err := s.Lookup(ctx, sec); err != nil {
		t.Fatalf("no-expiry key: %v", err)
	}
	// The owner stops being an active admin: the key stops working.
	for _, q := range []string{`UPDATE users SET disabled = 1`, `UPDATE users SET disabled = 0, role = 'user'`, `UPDATE users SET role = 'admin', guest = 1`} {
		s.db.Exec(q + ` WHERE id = '` + u1 + `'`)
		if _, err := s.Lookup(ctx, sec); !errors.Is(err, ErrBadKey) {
			t.Fatalf("after %s: %v", q, err)
		}
	}
	s.db.Exec(`UPDATE users SET guest = 0, role = 'admin', disabled = 0 WHERE id = ?`, u1)
	if _, err := s.Lookup(ctx, sec); err != nil {
		t.Fatalf("restored owner: %v", err)
	}
	// Revoked.
	if err := s.DeleteKey(ctx, u1, k.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lookup(ctx, sec); !errors.Is(err, ErrBadKey) {
		t.Fatalf("revoked key: %v", err)
	}
}

func TestKeyDiesWithItsProvider(t *testing.T) {
	s, u1, _ := newStore(t)
	ctx := context.Background()
	p := newProvider(t, s, u1)
	_, sec, _ := s.CreateKey(ctx, u1, p.ID, "phone", 0)
	if err := s.Delete(ctx, u1, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lookup(ctx, sec); !errors.Is(err, ErrBadKey) {
		t.Fatalf("key outlived its provider: %v", err)
	}
	if list, _ := s.ListKeys(ctx, u1); len(list) != 0 {
		t.Fatalf("%d keys left", len(list))
	}
}

func TestKeyCreationRules(t *testing.T) {
	s, u1, u2 := newStore(t)
	ctx := context.Background()
	p := newProvider(t, s, u1)
	if _, _, err := s.CreateKey(ctx, u2, p.ID, "x", 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("key for someone else's provider: %v", err)
	}
	if _, _, err := s.CreateKey(ctx, u1, "nope", "x", 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown provider: %v", err)
	}
	if _, _, err := s.CreateKey(ctx, u1, p.ID, "", 0); !errors.Is(err, ErrBadName) {
		t.Fatalf("empty name: %v", err)
	}
	for _, d := range []int{-1, 366} {
		if _, _, err := s.CreateKey(ctx, u1, p.ID, "x", d); !errors.Is(err, ErrBadExpiry) {
			t.Fatalf("expiry %d: %v", d, err)
		}
	}
	if _, _, err := s.CreateKey(ctx, u1, p.ID, "phone", 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CreateKey(ctx, u1, p.ID, "PHONE", 0); !errors.Is(err, ErrKeyNameUsed) {
		t.Fatalf("duplicate name: %v", err)
	}
	// Another user cannot list or revoke it.
	k, _ := s.ListKeys(ctx, u1)
	if list, _ := s.ListKeys(ctx, u2); len(list) != 0 {
		t.Fatal("u2 sees u1's keys")
	}
	if err := s.DeleteKey(ctx, u2, k[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("u2 revoke: %v", err)
	}
	for i := 1; i < MaxKeys; i++ {
		if _, _, err := s.CreateKey(ctx, u1, p.ID, "k"+time.Duration(i).String(), 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.CreateKey(ctx, u1, p.ID, "one-too-many", 0); !errors.Is(err, ErrTooManyKeys) {
		t.Fatalf("over the cap: %v", err)
	}
}

func TestParseOpenAIChat(t *testing.T) {
	body, stream, err := ParseOpenAIChat(strings.NewReader(`{
		"model":"llama3.2:3b","stream":true,"temperature":0.7,"top_p":0.9,"max_tokens":200,
		"messages":[{"role":"developer","content":"be brief"},{"role":"user","content":[{"type":"text","text":"hi "},{"type":"text","text":"there"}]}],
		"tools":[{"type":"function"}],"response_format":{"type":"json_object"},"n":5,"user":"x","stream_options":{"include_usage":true}}`))
	if err != nil || !stream {
		t.Fatalf("parse: %v stream=%v", err, stream)
	}
	var out map[string]any
	json.Unmarshal(body, &out)
	if len(out) != 6 { // model, messages, stream, temperature, top_p, max_tokens
		t.Fatalf("forwarded fields: %v", out)
	}
	msgs := out["messages"].([]any)
	if msgs[0].(map[string]any)["role"] != "system" || msgs[1].(map[string]any)["content"] != "hi there" {
		t.Fatalf("messages: %v", msgs)
	}
	if _, stream, _ := ParseOpenAIChat(strings.NewReader(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`)); stream {
		t.Fatal("stream should default to false")
	}
	bad := map[string]string{
		"image":       `{"model":"m","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"x"}}]}]}`,
		"tool role":   `{"model":"m","messages":[{"role":"tool","content":"x"}]}`,
		"null":        `{"model":"m","messages":[{"role":"user","content":null}]}`,
		"no model":    `{"messages":[{"role":"user","content":"x"}]}`,
		"bad model":   `{"model":"../etc","messages":[{"role":"user","content":"x"}]}`,
		"temperature": `{"model":"m","temperature":5,"messages":[{"role":"user","content":"x"}]}`,
		"top_p":       `{"model":"m","top_p":-1,"messages":[{"role":"user","content":"x"}]}`,
		"max_tokens":  `{"model":"m","max_tokens":99999999,"messages":[{"role":"user","content":"x"}]}`,
		"no messages": `{"model":"m","messages":[]}`,
		"junk":        `[1,2`,
	}
	for name, in := range bad {
		if _, _, err := ParseOpenAIChat(strings.NewReader(in)); !errors.Is(err, ErrBadRequest) {
			t.Errorf("%s: %v, want ErrBadRequest", name, err)
		}
	}
}

func TestChatCompletionsRelaysAndClassifiesErrors(t *testing.T) {
	var gotPath, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotPath, gotBody = r.URL.Path, string(b)
		switch {
		case strings.Contains(gotBody, `"missing"`):
			http.Error(w, `{"error":"model not found"}`, http.StatusNotFound)
		case strings.Contains(gotBody, `"stream":true`):
			io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Hi\"}}]}\n\ndata: [DONE]\n\n")
		default:
			io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"Hi"}}]}`)
		}
	}))
	defer srv.Close()
	c := NewClient(ClientOptions{AllowLoopback: true})
	p := &Provider{URL: srv.URL}

	body, stream, _ := ParseOpenAIChat(strings.NewReader(`{"model":"m","stream":true,"messages":[{"role":"user","content":"x"}]}`))
	rec := httptest.NewRecorder()
	if err := c.ChatCompletions(context.Background(), p, body, stream, rec); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/v1/chat/completions" || rec.Header().Get("Content-Type") != "text/event-stream" || !strings.Contains(rec.Body.String(), "[DONE]") {
		t.Fatalf("stream: path=%s ct=%s body=%q", gotPath, rec.Header().Get("Content-Type"), rec.Body)
	}
	body, stream, _ = ParseOpenAIChat(strings.NewReader(`{"model":"m","messages":[{"role":"user","content":"x"}]}`))
	rec = httptest.NewRecorder()
	if err := c.ChatCompletions(context.Background(), p, body, stream, rec); err != nil || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("json: %v %s", err, rec.Header().Get("Content-Type"))
	}
	// An error status from the AI server is a StatusError and writes nothing.
	body, stream, _ = ParseOpenAIChat(strings.NewReader(`{"model":"missing","messages":[{"role":"user","content":"x"}]}`))
	rec = httptest.NewRecorder()
	err := c.ChatCompletions(context.Background(), p, body, stream, rec)
	var se *StatusError
	if !errors.As(err, &se) || se.Code != 404 || errors.Is(err, ErrOffline) || rec.Body.Len() != 0 {
		t.Fatalf("404: %v body=%q", err, rec.Body)
	}
	// A server that is down is ErrOffline.
	srv.Close()
	err = c.ChatCompletions(context.Background(), p, body, stream, httptest.NewRecorder())
	if !errors.Is(err, ErrOffline) || !errors.Is(err, ErrUnreachable) {
		t.Fatalf("offline: %v", err)
	}
	// A caller that went away is not "offline" (it must not trigger a wake).
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.ChatCompletions(ctx, p, body, stream, httptest.NewRecorder()); errors.Is(err, ErrOffline) {
		t.Fatalf("cancelled request reported as offline: %v", err)
	}
}

func TestModelsJSON(t *testing.T) {
	var out struct {
		Object string `json:"object"`
		Data   []struct {
			ID, Object string
		} `json:"data"`
	}
	if err := json.Unmarshal(ModelsJSON([]string{"a:1", "b"}), &out); err != nil || out.Object != "list" || len(out.Data) != 2 || out.Data[0].ID != "a:1" || out.Data[0].Object != "model" {
		t.Fatalf("%v %+v", err, out)
	}
	if string(ModelsJSON(nil)) != `{"data":[],"object":"list"}` {
		t.Fatalf("empty list: %s", ModelsJSON(nil))
	}
}
