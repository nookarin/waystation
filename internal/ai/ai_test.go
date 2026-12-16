package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nookarin/waystation/internal/store"
)

func TestParseTarget(t *testing.T) {
	good := map[string]string{
		"http://192.168.1.50:11434":  "http://192.168.1.50:11434",
		"http://192.168.1.50":        "http://192.168.1.50:11434", // default port
		"http://10.77.0.5:8080/":     "http://10.77.0.5:8080",
		"https://172.16.4.2:443":     "https://172.16.4.2:443",
		"http://my-pc.lan:11434":     "http://my-pc.lan:11434", // names are checked when resolved
		"  http://192.168.0.9:9999 ": "http://192.168.0.9:9999",
	}
	for in, want := range good {
		u, err := ParseTarget(in)
		if err != nil || u.String() != want {
			t.Errorf("ParseTarget(%q) = %v, %v; want %s", in, u, err, want)
		}
	}
	notAllowed := []string{
		"http://127.0.0.1:11434", "http://localhost", // localhost is a name, caught at connect time (see below)
		"http://8.8.8.8:11434", "http://169.254.169.254/", "http://0.0.0.0:11434",
		"http://[::1]:11434", "http://224.0.0.1:11434", "http://[2001:db8::1]:11434",
	}
	for _, in := range notAllowed[:1] {
		if _, err := ParseTarget(in); !errors.Is(err, ErrNotAllowed) {
			t.Errorf("ParseTarget(%q): %v, want ErrNotAllowed", in, err)
		}
	}
	for _, in := range notAllowed[2:] {
		if _, err := ParseTarget(in); !errors.Is(err, ErrNotAllowed) {
			t.Errorf("ParseTarget(%q): %v, want ErrNotAllowed", in, err)
		}
	}
	bad := []string{
		"", "192.168.1.50:11434", "ftp://192.168.1.50", "http://", "http://user:pw@192.168.1.50",
		"http://192.168.1.50/api/chat", "http://192.168.1.50?x=1", "http://192.168.1.50#f", "http://192.168.1.50:99999",
		"http://192.168.1.50:0", "javascript:alert(1)",
	}
	for _, in := range bad {
		if _, err := ParseTarget(in); err == nil {
			t.Errorf("ParseTarget(%q) accepted", in)
		}
	}
}

func TestAllowedIP(t *testing.T) {
	for addr, want := range map[string]bool{
		"192.168.1.5": true, "10.0.0.1": true, "172.16.0.1": true, "172.31.255.255": true, "fd00::1": true, "::ffff:192.168.1.5": true,
		"127.0.0.1": false, "::1": false, "8.8.8.8": false, "172.32.0.1": false, "169.254.169.254": false,
		"0.0.0.0": false, "224.0.0.1": false, "100.64.0.1": false, "2001:db8::1": false,
	} {
		if got := allowedIP(netip.MustParseAddr(addr), false); got != want {
			t.Errorf("allowedIP(%s) = %v, want %v", addr, got, want)
		}
	}
}

func newStore(t *testing.T) (*Store, string, string) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, id := range []string{"u1", "u2"} {
		if _, err := st.DB.Exec(`INSERT INTO users(id, username, password_hash, role, created_at) VALUES (?,?,?,?,1)`, id, "user-"+id, "x", "admin"); err != nil {
			t.Fatal(err)
		}
	}
	return NewStore(st.DB), "u1", "u2"
}

func TestStoreCreateListDeleteAndIsolation(t *testing.T) {
	s, u1, u2 := newStore(t)
	ctx := context.Background()
	p, err := s.Create(ctx, u1, "Gaming PC", "http://192.168.1.50", "AA-BB-CC-DD-EE-FF")
	if err != nil {
		t.Fatal(err)
	}
	if p.URL != "http://192.168.1.50:11434" || p.MAC != "aa:bb:cc:dd:ee:ff" {
		t.Fatalf("not normalised: %+v", p)
	}
	if _, err := s.Create(ctx, u1, "gaming pc", "http://192.168.1.51", ""); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("duplicate name: %v", err)
	}
	for name, args := range map[string][3]string{
		"empty name": {"", "http://192.168.1.50", ""}, "public ip": {"x", "http://8.8.8.8", ""},
		"bad mac": {"x", "http://192.168.1.50", "nope"}, "multicast mac": {"x", "http://192.168.1.50", "01:00:5e:00:00:01"},
	} {
		if _, err := s.Create(ctx, u1, args[0], args[1], args[2]); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// Another user cannot see, fetch or delete it.
	if list, _ := s.List(ctx, u2); len(list) != 0 {
		t.Fatalf("u2 sees %d providers", len(list))
	}
	if _, err := s.Get(ctx, u2, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("u2 Get: %v", err)
	}
	if err := s.Delete(ctx, u2, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("u2 Delete: %v", err)
	}
	if got, err := s.Get(ctx, u1, p.ID); err != nil || got.Name != "Gaming PC" {
		t.Fatalf("u1 Get: %v %+v", err, got)
	}
	if err := s.Delete(ctx, u1, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, u1, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("still there after delete")
	}
}

func TestStoreCapsProviders(t *testing.T) {
	s, u1, _ := newStore(t)
	for i := 0; i < MaxProviders; i++ {
		if _, err := s.Create(context.Background(), u1, "p"+string(rune('a'+i)), "http://192.168.1.50", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Create(context.Background(), u1, "one-too-many", "http://192.168.1.50", ""); !errors.Is(err, ErrTooMany) {
		t.Fatalf("over the cap: %v", err)
	}
}

// fakeOllama records what the Station sends and streams a short reply.
func fakeOllama(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	var seen []string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/tags", func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.Path)
		io.WriteString(w, `{"models":[{"name":"llama3.2:3b"},{"name":"bad name; rm -rf"}]}`)
	})
	mux.HandleFunc("/api/chat", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		seen = append(seen, r.Method+" "+r.URL.Path+" "+string(b))
		w.Header().Set("Content-Type", "application/x-ndjson")
		io.WriteString(w, `{"message":{"content":"Hel"}}`+"\n"+`{"message":{"content":"lo"},"done":true}`+"\n")
	})
	mux.HandleFunc("/redirect", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "http://169.254.169.254/", 302) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &seen
}

func TestProbeAndChatAgainstOllama(t *testing.T) {
	srv, seen := fakeOllama(t)
	c := NewClient(ClientOptions{AllowLoopback: true})
	p := &Provider{URL: srv.URL}

	st := c.Probe(context.Background(), p)
	if !st.Online || len(st.Models) != 1 || st.Models[0] != "llama3.2:3b" {
		t.Fatalf("probe: %+v (a model name with odd characters must be dropped)", st)
	}

	body, err := ParseChat(strings.NewReader(`{"model":"llama3.2:3b","messages":[{"role":"user","content":"hi"}],"options":{"num_ctx":999999},"keep_alive":-1,"tools":[1]}`))
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	if err := c.Chat(context.Background(), p, body, rec); err != nil {
		t.Fatal(err)
	}
	if got := rec.Body.String(); !strings.Contains(got, `"Hel"`) || !strings.Contains(got, `"done":true`) {
		t.Fatalf("reply not relayed: %q", got)
	}
	// Only the model, the messages and stream:true go upstream.
	last := (*seen)[len(*seen)-1]
	var sent map[string]any
	json.Unmarshal([]byte(strings.TrimPrefix(last, "POST /api/chat ")), &sent)
	if len(sent) != 3 || sent["stream"] != true || sent["model"] != "llama3.2:3b" {
		t.Fatalf("forwarded body has extra fields: %v", sent)
	}
}

func TestDefaultClientRefusesLoopbackAndRedirects(t *testing.T) {
	srv, _ := fakeOllama(t) // listens on 127.0.0.1
	c := NewClient(ClientOptions{})
	p := &Provider{URL: srv.URL}
	if st := c.Probe(context.Background(), p); st.Online {
		t.Fatal("the default client connected to loopback")
	}
	body, _ := ParseChat(strings.NewReader(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`))
	if err := c.Chat(context.Background(), p, body, httptest.NewRecorder()); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("chat to loopback: %v", err)
	}
	// With loopback allowed (test only), a redirect is still not followed.
	c2 := NewClient(ClientOptions{AllowLoopback: true})
	req, _ := http.NewRequest("GET", srv.URL+"/redirect", nil)
	res, err := c2.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusFound {
		t.Fatalf("redirect followed: status %d", res.StatusCode)
	}
}

func TestParseChatValidation(t *testing.T) {
	ok := `{"model":"llama3.2:3b","messages":[{"role":"user","content":"hi"}]}`
	if _, err := ParseChat(strings.NewReader(ok)); err != nil {
		t.Fatal(err)
	}
	many := `{"model":"m","messages":[` + strings.Repeat(`{"role":"user","content":"x"},`, 100) + `{"role":"user","content":"x"}]}`
	for name, in := range map[string]string{
		"not json": `nope`, "no model": `{"messages":[{"role":"user","content":"hi"}]}`,
		"bad model":   `{"model":"a b; c","messages":[{"role":"user","content":"hi"}]}`,
		"path model":  `{"model":"../x","messages":[{"role":"user","content":"hi"}]}`,
		"no messages": `{"model":"m","messages":[]}`, "bad role": `{"model":"m","messages":[{"role":"tool","content":"hi"}]}`,
		"empty content": `{"model":"m","messages":[{"role":"user","content":""}]}`,
		"too many":      many,
		"too big":       `{"model":"m","messages":[{"role":"user","content":"` + strings.Repeat("a", maxContentSize+1) + `"}]}`,
	} {
		if _, err := ParseChat(strings.NewReader(in)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

// Only a failure to connect means "offline" (wake it, ask the app to retry). A
// slow or broken answer means the machine is awake, so it must not wake or retry.
func TestOnlyConnectionFailuresCountAsOffline(t *testing.T) {
	ctx := context.Background()
	dialErr := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	if err := connErr(ctx, dialErr); !errors.Is(err, ErrOffline) || !errors.Is(err, ErrUnreachable) {
		t.Errorf("refused connection: %v", err)
	}
	if err := connErr(ctx, &net.DNSError{Err: "no such host", Name: "pc.lan"}); !errors.Is(err, ErrOffline) {
		t.Errorf("unknown name: %v", err)
	}
	for name, e := range map[string]error{
		"header timeout": errors.New("net/http: timeout awaiting response headers"),
		"read":           &net.OpError{Op: "read", Net: "tcp", Err: errors.New("reset")},
		"tls":            errors.New("tls: handshake failure"),
		"not allowed":    &net.OpError{Op: "dial", Net: "tcp", Err: ErrNotAllowed},
	} {
		err := connErr(ctx, e)
		if errors.Is(err, ErrOffline) || !errors.Is(err, ErrUnreachable) {
			t.Errorf("%s was treated as offline: %v", name, err)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := connErr(cancelled, dialErr); errors.Is(err, ErrOffline) || !errors.Is(err, context.Canceled) {
		t.Errorf("caller left: %v", err)
	}
}

func TestATooLargeNonStreamedReplyIsAnErrorNotBrokenJSON(t *testing.T) {
	big := strings.Repeat("x", maxReply+10)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, big) }))
	defer up.Close()
	c := NewClient(ClientOptions{AllowLoopback: true})
	rec := httptest.NewRecorder()
	err := c.ChatCompletions(context.Background(), &Provider{URL: up.URL}, []byte(`{}`), false, rec)
	if !errors.Is(err, ErrReplyTooLarge) || rec.Body.Len() != 0 {
		t.Fatalf("err=%v, bytes written=%d", err, rec.Body.Len())
	}
}
