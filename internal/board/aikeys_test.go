package board

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nookarin/waystation/internal/accounts"
	"github.com/nookarin/waystation/internal/ai"
)

// callV1 makes an app's request: a Bearer key, no cookie.
func callV1(e *demoEnv, addr, method, path, key, body string) *httptest.ResponseRecorder {
	var rd *strings.Reader
	if body != "" {
		rd = strings.NewReader(body)
	} else {
		rd = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, rd)
	req.RemoteAddr = addr
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

const chatBody = `{"model":"llama3.2:3b","messages":[{"role":"user","content":"hi"}]}`

type createdKey struct {
	Key    struct{ ID, Name, Prefix string } `json:"key"`
	Secret string                            `json:"secret"`
}

func makeKey(t *testing.T, e *demoEnv, providerID, name string, days int) createdKey {
	t.Helper()
	rec := e.admin.do("POST", "/api/ai/keys", fmt.Sprintf(`{"name":%q,"provider_id":%q,"expires_days":%d}`, name, providerID, days))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create key: %d %s", rec.Code, rec.Body)
	}
	var k createdKey
	json.Unmarshal(rec.Body.Bytes(), &k)
	if !strings.HasPrefix(k.Secret, "wsk_") {
		t.Fatalf("secret %q", k.Secret)
	}
	return k
}

func TestAnAppCanUseAKey(t *testing.T) {
	e := newAIEnv(t)
	srv := fakeOllama(t)
	p := addProvider(t, e, srv.URL, "")
	k := makeKey(t, e, p.ID, "phone app", 30)

	rec := callV1(e, "198.51.100.30:1", "GET", "/v1/models", k.Secret, "")
	var models struct {
		Object string `json:"object"`
		Data   []struct{ ID string }
	}
	json.Unmarshal(rec.Body.Bytes(), &models)
	if rec.Code != 200 || models.Object != "list" || len(models.Data) != 1 || models.Data[0].ID != "llama3.2:3b" {
		t.Fatalf("models: %d %s", rec.Code, rec.Body)
	}
	rec = callV1(e, "198.51.100.30:1", "POST", "/v1/chat/completions", k.Secret, chatBody)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"Hi"`) || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("chat: %d %s", rec.Code, rec.Body)
	}
	rec = callV1(e, "198.51.100.30:1", "POST", "/v1/chat/completions", k.Secret,
		`{"model":"llama3.2:3b","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "text/event-stream" || !strings.Contains(rec.Body.String(), "[DONE]") {
		t.Fatalf("stream: %d %q", rec.Code, rec.Body)
	}
	// The admin's key list shows the key but never the secret, and records its use.
	list := e.admin.do("GET", "/api/ai/keys", "")
	if !strings.Contains(list.Body.String(), "phone app") || strings.Contains(list.Body.String(), k.Secret) || !strings.Contains(list.Body.String(), "last_used_at") {
		t.Fatalf("key list: %s", list.Body)
	}
}

func TestAKeyOpensOnlyTheTwoV1Calls(t *testing.T) {
	e := newAIEnv(t)
	srv := fakeOllama(t)
	p := addProvider(t, e, srv.URL, "")
	k := makeKey(t, e, p.ID, "app", 0)
	for _, rt := range []struct{ m, path, body string }{
		{"GET", "/api/ai/providers", ""},
		{"GET", "/api/ai/keys", ""},
		{"POST", "/api/ai/keys", `{"name":"x","provider_id":"` + p.ID + `"}`},
		{"POST", "/api/ai/providers/" + p.ID + "/wake", ""},
		{"POST", "/api/ai/providers/" + p.ID + "/chat", chatBody},
		{"GET", "/api/users", ""},
		{"GET", "/api/devices", ""},
		{"GET", "/api/lockers/files?path=/", ""},
	} {
		if rec := callV1(e, "198.51.100.31:1", rt.m, rt.path, k.Secret, rt.body); rec.Code != http.StatusUnauthorized {
			t.Errorf("a key reached %s %s: %d, want 401", rt.m, rt.path, rec.Code)
		}
	}
	// The other way round: a signed-in admin session does not open /v1.
	for _, rt := range []struct{ m, path, body string }{{"GET", "/v1/models", ""}, {"POST", "/v1/chat/completions", chatBody}} {
		if rec := e.admin.do(rt.m, rt.path, rt.body); rec.Code != http.StatusUnauthorized {
			t.Errorf("cookie session reached %s: %d, want 401", rt.path, rec.Code)
		}
	}
}

func TestBadMissingRevokedAndExpiredKeysAreRefused(t *testing.T) {
	e := newAIEnv(t)
	srv := fakeOllama(t)
	p := addProvider(t, e, srv.URL, "")
	k := makeKey(t, e, p.ID, "app", 0)
	ok := func() int { return callV1(e, "198.51.100.32:1", "GET", "/v1/models", k.Secret, "").Code }
	if ok() != 200 {
		t.Fatal("good key refused")
	}
	if rec := callV1(e, "198.51.100.32:1", "GET", "/v1/models", "", ""); rec.Code != 401 || !strings.Contains(rec.Body.String(), `"error"`) {
		t.Fatalf("no key: %d %s", rec.Code, rec.Body)
	}
	for _, bad := range []string{"wsk_nope", k.Secret + "x", strings.ToUpper(k.Secret), "Bearer"} {
		if rec := callV1(e, "198.51.100.32:1", "GET", "/v1/models", bad, ""); rec.Code != 401 {
			t.Errorf("key %q: %d", bad, rec.Code)
		}
	}
	// Expired.
	e.st.DB.Exec(`UPDATE ai_keys SET expires_at = 1`)
	if ok() != 401 {
		t.Fatal("expired key accepted")
	}
	e.st.DB.Exec(`UPDATE ai_keys SET expires_at = NULL`)
	if ok() != 200 {
		t.Fatal("key refused after expiry cleared")
	}
	// Revoked.
	if rec := e.admin.do("DELETE", "/api/ai/keys/"+k.Key.ID, ""); rec.Code != 200 {
		t.Fatalf("revoke: %d", rec.Code)
	}
	if ok() != 401 {
		t.Fatal("revoked key accepted")
	}
}

func TestGuessingKeysIsThrottledPerClient(t *testing.T) {
	e := newAIEnv(t)
	srv := fakeOllama(t)
	p := addProvider(t, e, srv.URL, "")
	k := makeKey(t, e, p.ID, "app", 0)
	for i := 0; i < 20; i++ {
		callV1(e, "198.51.100.33:1", "GET", "/v1/models", fmt.Sprintf("wsk_%043d", i), "")
	}
	// More guesses from that address are refused outright...
	if rec := callV1(e, "198.51.100.33:1", "GET", "/v1/models", "wsk_"+strings.Repeat("z", 43), ""); rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("after 20 failures: %d", rec.Code)
	}
	// ...but the right key still works from it (callers behind one proxy address
	// must not lock each other out), and so does another client.
	if rec := callV1(e, "198.51.100.33:1", "GET", "/v1/models", k.Secret, ""); rec.Code != 200 {
		t.Fatalf("right key from a throttled address: %d", rec.Code)
	}
	if rec := callV1(e, "198.51.100.34:1", "GET", "/v1/models", k.Secret, ""); rec.Code != 200 {
		t.Fatalf("another client: %d", rec.Code)
	}
}

func TestKeyRateLimitAndErrorMapping(t *testing.T) {
	e := newAIEnv(t)
	srv := fakeOllama(t)
	p := addProvider(t, e, srv.URL, "")
	k := makeKey(t, e, p.ID, "app", 0)
	if rec := callV1(e, "198.51.100.35:1", "POST", "/v1/chat/completions", k.Secret, `{"model":"missing","messages":[{"role":"user","content":"hi"}]}`); rec.Code != 404 || !strings.Contains(rec.Body.String(), "not installed") {
		t.Fatalf("missing model: %d %s", rec.Code, rec.Body)
	}
	for name, body := range map[string]string{
		"junk": `nope`, "image": `{"model":"m","messages":[{"role":"user","content":[{"type":"image_url"}]}]}`,
		"bad model": `{"model":"../x","messages":[{"role":"user","content":"hi"}]}`,
	} {
		rec := callV1(e, "198.51.100.35:1", "POST", "/v1/chat/completions", k.Secret, body)
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), "invalid_request_error") {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	limited := false
	for i := 0; i < 70; i++ {
		if callV1(e, "198.51.100.35:1", "POST", "/v1/chat/completions", k.Secret, `nope`).Code == http.StatusTooManyRequests {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("a key was never rate limited")
	}
}

func TestSleepingPCIsWokenAndTheAppToldToRetry(t *testing.T) {
	e := newAIEnv(t)
	var woke []string
	e.b.aiWakeFn = func(mac string) (int, error) { woke = append(woke, mac); return 1, nil }
	srv := fakeOllama(t)
	p := addProvider(t, e, srv.URL, "aa:bb:cc:dd:ee:ff")
	k := makeKey(t, e, p.ID, "app", 0)
	srv.Close() // the PC is asleep

	rec := callV1(e, "198.51.100.36:1", "POST", "/v1/chat/completions", k.Secret, chatBody)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "15" || !strings.Contains(rec.Body.String(), "waking") {
		t.Fatalf("first request: %d retry=%q %s", rec.Code, rec.Header().Get("Retry-After"), rec.Body)
	}
	if len(woke) != 1 || woke[0] != "aa:bb:cc:dd:ee:ff" {
		t.Fatalf("wake packets: %v", woke)
	}
	// Retries inside the window do not send another packet.
	callV1(e, "198.51.100.36:1", "POST", "/v1/chat/completions", k.Secret, chatBody)
	if rec := callV1(e, "198.51.100.36:1", "GET", "/v1/models", k.Secret, ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("models while asleep: %d", rec.Code)
	}
	if len(woke) != 1 {
		t.Fatalf("wake packets repeated: %v", woke)
	}
}

func TestSleepingPCWithoutAMacCannotBeWoken(t *testing.T) {
	e := newAIEnv(t)
	called := false
	e.b.aiWakeFn = func(string) (int, error) { called = true; return 1, nil }
	srv := fakeOllama(t)
	p := addProvider(t, e, srv.URL, "")
	k := makeKey(t, e, p.ID, "app", 0)
	srv.Close()
	rec := callV1(e, "198.51.100.37:1", "POST", "/v1/chat/completions", k.Secret, chatBody)
	if rec.Code != http.StatusBadGateway || called {
		t.Fatalf("no MAC: %d, wake called=%v", rec.Code, called)
	}
}

func TestKeyManagementIsAdminOnlyAndOwnerScoped(t *testing.T) {
	e := newAIEnv(t)
	ctx := context.Background()
	e.acc.SetRegistrationMode(ctx, accounts.RegOpen)
	if _, err := e.acc.Register(ctx, "bob", "another long password", ""); err != nil {
		t.Fatal(err)
	}
	bob := e.newClient("198.51.100.38:1")
	bob.do("POST", "/api/login", `{"username":"bob","password":"another long password"}`)
	p := addProvider(t, e, "http://192.168.1.50", "")
	k := makeKey(t, e, p.ID, "app", 0)
	for _, rt := range []struct{ m, path, body string }{
		{"GET", "/api/ai/keys", ""},
		{"POST", "/api/ai/keys", `{"name":"x","provider_id":"` + p.ID + `"}`},
		{"DELETE", "/api/ai/keys/" + k.Key.ID, ""},
	} {
		if rec := bob.do(rt.m, rt.path, rt.body); rec.Code != http.StatusForbidden {
			t.Errorf("ordinary user %s %s: %d, want 403", rt.m, rt.path, rec.Code)
		}
	}
	if rec := e.newClient("198.51.100.39:1").do("GET", "/api/ai/keys", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("signed out: %d", rec.Code)
	}
	// Bad input.
	for name, body := range map[string]string{
		"unknown provider": `{"name":"x","provider_id":"nope"}`, "no name": `{"name":"","provider_id":"` + p.ID + `"}`,
		"bad expiry": `{"name":"x","provider_id":"` + p.ID + `","expires_days":9999}`,
	} {
		if rec := e.admin.do("POST", "/api/ai/keys", body); rec.Code != 400 && rec.Code != 404 {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
	if rec := e.admin.do("POST", "/api/ai/keys", `{"name":"APP","provider_id":"`+p.ID+`"}`); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate name: %d", rec.Code)
	}
}

// A demo guest holding a cookie gets nothing from the key routes.
func TestGuestsCannotReachKeysOrV1(t *testing.T) {
	e := newAIEnv(t)
	g := e.newClient("198.51.100.40:1")
	g.startDemo()
	for _, rt := range []struct{ m, path, body string }{
		{"GET", "/api/ai/keys", ""}, {"POST", "/api/ai/keys", `{"name":"x","provider_id":"a"}`},
		{"GET", "/v1/models", ""}, {"POST", "/v1/chat/completions", chatBody},
	} {
		if rec := g.do(rt.m, rt.path, rt.body); rec.Code != 403 && rec.Code != 401 {
			t.Errorf("guest %s %s: %d", rt.m, rt.path, rec.Code)
		}
	}
}

// A caller that hangs up while the PC is down must never cause a wake packet.
func TestACallerWhoLeavesDoesNotWakeThePC(t *testing.T) {
	e := newAIEnv(t)
	woke := 0
	e.b.aiWakeFn = func(string) (int, error) { woke++; return 1, nil }
	srv := fakeOllama(t)
	p := addProvider(t, e, srv.URL, "aa:bb:cc:dd:ee:ff")
	srv.Close() // asleep
	ka := &ai.KeyAuth{Provider: ai.Provider{ID: p.ID, Name: p.Name, URL: p.URL, MAC: p.MAC}}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rec := httptest.NewRecorder()
	e.b.v1Models(rec, httptest.NewRequest("GET", "/v1/models", nil).WithContext(ctx), ka)
	rec2 := httptest.NewRecorder()
	e.b.v1Chat(rec2, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(chatBody)).WithContext(ctx), ka)
	if woke != 0 {
		t.Fatalf("a caller that left caused %d wake packets", woke)
	}
	// Control: the same calls with the caller still there do wake it.
	e.b.v1Models(httptest.NewRecorder(), httptest.NewRequest("GET", "/v1/models", nil), ka)
	if woke != 1 {
		t.Fatalf("control: expected one wake packet, got %d", woke)
	}
}
