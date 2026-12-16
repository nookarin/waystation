package board

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nookarin/waystation/internal/accounts"
	"github.com/nookarin/waystation/internal/ai"
)

// fakeOllama answers the two calls the Board forwards.
func fakeOllama(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/tags", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"models":[{"name":"llama3.2:3b"}]}`)
	})
	mux.HandleFunc("/api/chat", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"message":{"content":"Hel"}}`+"\n"+`{"message":{"content":"lo"},"done":true}`+"\n")
	})
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		switch {
		case strings.Contains(string(b), `"missing"`):
			http.Error(w, `{"error":"model not found"}`, http.StatusNotFound)
		case strings.Contains(string(b), `"stream":true`):
			io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Hi\"}}]}\n\ndata: [DONE]\n\n")
		default:
			io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"Hi"}}]}`)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func newAIEnv(t *testing.T) *demoEnv {
	t.Helper()
	e := newDemoEnv(t, true, true)
	e.b.aiClient = ai.NewClient(ai.ClientOptions{AllowLoopback: true}) // the fake server is on loopback
	return e
}

type provider struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
	MAC  string `json:"mac"`
}

func addProvider(t *testing.T, e *demoEnv, url, mac string) provider {
	t.Helper()
	// Loopback is refused when a provider is added; insert directly for the fake server.
	if strings.HasPrefix(url, "http://127.") {
		var uid string
		e.st.DB.QueryRow(`SELECT id FROM users WHERE username = 'admin'`).Scan(&uid)
		p := provider{ID: "p-" + mac, Name: "Test PC", URL: url, MAC: mac}
		if _, err := e.st.DB.Exec(`INSERT INTO ai_providers(id, user_id, name, url, mac, created_at) VALUES (?,?,?,?,?,1)`,
			p.ID, uid, p.Name, p.URL, p.MAC); err != nil {
			t.Fatal(err)
		}
		return p
	}
	rec := e.admin.do("POST", "/api/ai/providers", `{"name":"PC `+strings.TrimPrefix(url, "http://")+`","url":"`+url+`","mac":"`+mac+`"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("add provider: %d %s", rec.Code, rec.Body)
	}
	var p provider
	json.Unmarshal(rec.Body.Bytes(), &p)
	return p
}

func TestAdminManagesProviders(t *testing.T) {
	e := newAIEnv(t)
	p := addProvider(t, e, "http://192.168.1.50", "aa:bb:cc:dd:ee:ff")
	if p.URL != "http://192.168.1.50:11434" {
		t.Fatalf("url not normalised: %+v", p)
	}
	rec := e.admin.do("GET", "/api/ai/providers", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "PC 192.168.1.50") {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	var st struct {
		AI bool `json:"ai"`
	}
	json.Unmarshal(e.admin.do("GET", "/api/state", "").Body.Bytes(), &st)
	if !st.AI {
		t.Fatal("state does not offer AI to the admin")
	}
	for name, body := range map[string]string{
		"public address": `{"name":"a","url":"http://8.8.8.8:11434"}`,
		"loopback":       `{"name":"a","url":"http://127.0.0.1:11434"}`,
		"metadata":       `{"name":"a","url":"http://169.254.169.254"}`,
		"with a path":    `{"name":"a","url":"http://192.168.1.5/api/chat"}`,
		"bad mac":        `{"name":"a","url":"http://192.168.1.5","mac":"zz"}`,
	} {
		if rec := e.admin.do("POST", "/api/ai/providers", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, rec.Code)
		}
	}
	if rec := e.admin.do("DELETE", "/api/ai/providers/"+p.ID, ""); rec.Code != 200 {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec := e.admin.do("DELETE", "/api/ai/providers/"+p.ID, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("second delete: %d", rec.Code)
	}
}

func TestOrdinaryUsersCannotUseAI(t *testing.T) {
	e := newAIEnv(t)
	ctx := context.Background()
	e.acc.SetRegistrationMode(ctx, accounts.RegOpen)
	if _, err := e.acc.Register(ctx, "bob", "another long password", ""); err != nil {
		t.Fatal(err)
	}
	bob := e.newClient("198.51.100.20:1")
	if rec := bob.do("POST", "/api/login", `{"username":"bob","password":"another long password"}`); rec.Code != 200 {
		t.Fatalf("bob login: %d", rec.Code)
	}
	p := addProvider(t, e, "http://192.168.1.50", "")
	for _, rt := range []struct{ m, path, body string }{
		{"GET", "/api/ai/providers", ""},
		{"POST", "/api/ai/providers", `{"name":"x","url":"http://192.168.1.5"}`},
		{"DELETE", "/api/ai/providers/" + p.ID, ""},
		{"GET", "/api/ai/providers/" + p.ID + "/status", ""},
		{"POST", "/api/ai/providers/" + p.ID + "/wake", ""},
		{"POST", "/api/ai/providers/" + p.ID + "/chat", `{"model":"m","messages":[{"role":"user","content":"hi"}]}`},
	} {
		if rec := bob.do(rt.m, rt.path, rt.body); rec.Code != http.StatusForbidden {
			t.Errorf("ordinary user %s %s: %d, want 403", rt.m, rt.path, rec.Code)
		}
	}
	// And signed-out requests are refused.
	if rec := e.newClient("198.51.100.21:1").do("GET", "/api/ai/providers", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("signed out: %d", rec.Code)
	}
	var st struct {
		AI bool `json:"ai"`
	}
	json.Unmarshal(bob.do("GET", "/api/state", "").Body.Bytes(), &st)
	if st.AI {
		t.Fatal("state offers AI to an ordinary user")
	}
}

func TestStatusAndChatThroughTheStation(t *testing.T) {
	e := newAIEnv(t)
	srv := fakeOllama(t)
	p := addProvider(t, e, srv.URL, "")

	rec := e.admin.do("GET", "/api/ai/providers/"+p.ID+"/status", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"online":true`) || !strings.Contains(rec.Body.String(), "llama3.2:3b") {
		t.Fatalf("status: %d %s", rec.Code, rec.Body)
	}
	rec = e.admin.do("POST", "/api/ai/providers/"+p.ID+"/chat", `{"model":"llama3.2:3b","messages":[{"role":"user","content":"hi"}]}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"Hel"`) || rec.Header().Get("Content-Type") != "application/x-ndjson" {
		t.Fatalf("chat: %d %q", rec.Code, rec.Body)
	}
	// Bad requests never reach the AI server.
	for _, body := range []string{`{}`, `{"model":"../x","messages":[{"role":"user","content":"hi"}]}`, `nope`} {
		if rec := e.admin.do("POST", "/api/ai/providers/"+p.ID+"/chat", body); rec.Code != http.StatusBadRequest {
			t.Errorf("chat %q: %d, want 400", body, rec.Code)
		}
	}
	if rec := e.admin.do("GET", "/api/ai/providers/nope/status", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown provider: %d", rec.Code)
	}
}

func TestOfflineProviderReportsOfflineAndChatFailsCleanly(t *testing.T) {
	e := newAIEnv(t)
	srv := fakeOllama(t)
	p := addProvider(t, e, srv.URL, "")
	srv.Close() // the PC went to sleep
	rec := e.admin.do("GET", "/api/ai/providers/"+p.ID+"/status", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"online":false`) {
		t.Fatalf("offline status: %d %s", rec.Code, rec.Body)
	}
	rec = e.admin.do("POST", "/api/ai/providers/"+p.ID+"/chat", `{"model":"m","messages":[{"role":"user","content":"hi"}]}`)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("chat to an offline server: %d, want 502", rec.Code)
	}
}

func TestWakeSendsThePacketAndIsLimited(t *testing.T) {
	e := newAIEnv(t)
	var woke []string
	e.b.aiWakeFn = func(mac string) (int, error) { woke = append(woke, mac); return 1, nil }
	p := addProvider(t, e, "http://192.168.1.50", "aa:bb:cc:dd:ee:ff")
	noMAC := addProvider(t, e, "http://192.168.1.51", "")
	_ = noMAC

	if rec := e.admin.do("POST", "/api/ai/providers/"+p.ID+"/wake", ""); rec.Code != 200 {
		t.Fatalf("wake: %d %s", rec.Code, rec.Body)
	}
	if len(woke) != 1 || woke[0] != "aa:bb:cc:dd:ee:ff" {
		t.Fatalf("woke %v", woke)
	}
	// A provider without a MAC cannot be woken.
	var list []provider
	json.Unmarshal(e.admin.do("GET", "/api/ai/providers", "").Body.Bytes(), &list)
	for _, q := range list {
		if q.MAC == "" {
			if rec := e.admin.do("POST", "/api/ai/providers/"+q.ID+"/wake", ""); rec.Code != http.StatusConflict {
				t.Fatalf("wake without MAC: %d, want 409", rec.Code)
			}
		}
	}
	// Wake packets are rate limited (6 per minute).
	limited := false
	for i := 0; i < 10; i++ {
		if e.admin.do("POST", "/api/ai/providers/"+p.ID+"/wake", "").Code == http.StatusTooManyRequests {
			limited = true
		}
	}
	if !limited {
		t.Fatal("wake was never rate limited")
	}
}
