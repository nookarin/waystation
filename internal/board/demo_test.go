package board

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nookarin/waystation/internal/accounts"
	"github.com/nookarin/waystation/internal/lockers"
	"github.com/nookarin/waystation/internal/store"
)

type demoEnv struct {
	t     *testing.T
	b     *Board
	h     http.Handler
	acc   *accounts.Service
	lk    *lockers.Service
	st    *store.Store
	admin *client
}

// client is a browser: it keeps the session cookie and CSRF token.
type client struct {
	env    *demoEnv
	addr   string
	cookie *http.Cookie
	csrf   string
}

func newDemoEnv(t *testing.T, demo, withAdmin bool) *demoEnv {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	acc, err := accounts.NewService(st.DB, st)
	if err != nil {
		t.Fatal(err)
	}
	lk, err := lockers.NewService(dir, st.DB, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if withAdmin {
		if _, err := acc.Setup(context.Background(), "admin", "correct horse battery staple"); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	b, err := New(ctx, Config{
		Accounts: acc, Lockers: lk, Demo: demo, AllowPublicClients: true, DB: st.DB,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	e := &demoEnv{t: t, b: b, h: b.Handler(), acc: acc, lk: lk, st: st}
	if withAdmin {
		e.admin = e.newClient("203.0.113.1:1")
		rec := e.admin.do("POST", "/api/login", `{"username":"admin","password":"correct horse battery staple"}`)
		if rec.Code != 200 {
			t.Fatalf("admin login: %d %s", rec.Code, rec.Body)
		}
	}
	return e
}

func (e *demoEnv) newClient(addr string) *client { return &client{env: e, addr: addr} }

func (c *client) do(method, path, body string) *httptest.ResponseRecorder {
	return c.doBytes(method, path, []byte(body), "application/json")
}

func (c *client) doBytes(method, path string, body []byte, ctype string) *httptest.ResponseRecorder {
	var rd io.Reader
	if len(body) > 0 {
		rd = bytes.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	req.RemoteAddr = c.addr
	if len(body) > 0 {
		req.Header.Set("Content-Type", ctype)
	}
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	if c.csrf != "" {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	rec := httptest.NewRecorder()
	c.env.h.ServeHTTP(rec, req)
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == cookieName {
			c.cookie = ck
		}
	}
	if (rec.Code < 300 && strings.HasSuffix(path, "/api/login")) || (strings.HasSuffix(path, "/api/demo") && rec.Code == 201) {
		var out struct {
			CSRF string `json:"csrf"`
		}
		json.Unmarshal(rec.Body.Bytes(), &out)
		c.csrf = out.CSRF
	}
	return rec
}

type guestUser struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
	Guest    bool   `json:"guest"`
}

// startDemo clicks the button and returns the guest.
func (c *client) startDemo() (*httptest.ResponseRecorder, guestUser) {
	c.env.t.Helper()
	rec := c.do("POST", "/api/demo", "")
	var out struct {
		User guestUser `json:"user"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out.User
}

func TestDemoIsOffByDefault(t *testing.T) {
	e := newDemoEnv(t, false, true)
	c := e.newClient("198.51.100.7:1")
	rec := c.do("POST", "/api/demo", "")
	if rec.Code == http.StatusCreated {
		t.Fatalf("demo started although it is off: %d", rec.Code)
	}
	if c.cookie != nil {
		t.Fatal("a session cookie was issued although the demo is off")
	}
	var st struct {
		Demo bool `json:"demo"`
	}
	json.Unmarshal(c.do("GET", "/api/state", "").Body.Bytes(), &st)
	if st.Demo {
		t.Fatal("state advertises the demo although it is off")
	}
	if n := countGuests(t, e); n != 0 {
		t.Fatalf("%d guest rows exist although the demo is off", n)
	}
}

func TestDemoNeedsAnAdminFirst(t *testing.T) {
	e := newDemoEnv(t, true, false) // fresh install: setup not done
	c := e.newClient("198.51.100.7:1")
	rec := c.do("POST", "/api/demo", "")
	if rec.Code != http.StatusForbidden || c.cookie != nil {
		t.Fatalf("demo before setup: %d, cookie %v", rec.Code, c.cookie)
	}
	if n := countGuests(t, e); n != 0 {
		t.Fatalf("%d guests created before setup", n)
	}
	// And a guest must never have blocked setup: the setup form still works.
	if need, _ := e.acc.NeedsSetup(context.Background()); !need {
		t.Fatal("setup no longer pending")
	}
}

func TestDemoStartsALimitedGuest(t *testing.T) {
	e := newDemoEnv(t, true, true)
	c := e.newClient("198.51.100.7:1")
	var st struct {
		Demo bool `json:"demo"`
	}
	json.Unmarshal(c.do("GET", "/api/state", "").Body.Bytes(), &st)
	if !st.Demo {
		t.Fatal("state does not offer the demo")
	}
	rec, u := c.startDemo()
	if rec.Code != http.StatusCreated {
		t.Fatalf("start demo: %d %s", rec.Code, rec.Body)
	}
	if !u.Guest || u.Role == accounts.RoleAdmin || !strings.HasPrefix(u.Username, "guest-") {
		t.Fatalf("unexpected guest: %+v", u)
	}
	ck := c.cookie
	if ck == nil || !ck.HttpOnly {
		t.Fatal("expected an HttpOnly session cookie")
	}
	if d := time.Until(ck.Expires); d < demoSessionTTL-5*time.Minute || d > demoSessionTTL+time.Minute {
		t.Fatalf("guest session lasts %v, want about %v", d, demoSessionTTL)
	}
	var state struct {
		User       *guestUser `json:"user"`
		ControlURL string     `json:"control_url"`
		CA         string     `json:"ca_fingerprint"`
	}
	json.Unmarshal(c.do("GET", "/api/state", "").Body.Bytes(), &state)
	if state.User == nil || !state.User.Guest {
		t.Fatalf("state does not show a guest: %+v", state.User)
	}
	if state.ControlURL != "" || state.CA != "" {
		t.Fatalf("guest was told network details: %+v", state)
	}
}

// Every Board route that is not on the guest allow-list must refuse a guest.
func TestGuestCannotReachClosedRoutes(t *testing.T) {
	e := newDemoEnv(t, true, true)
	g := e.newClient("198.51.100.7:1")
	if rec, _ := g.startDemo(); rec.Code != 201 {
		t.Fatalf("start demo: %d", rec.Code)
	}
	closed := []struct{ method, path, body string }{
		{"POST", "/api/tickets", ""},
		{"GET", "/api/devices", ""},
		{"PATCH", "/api/devices/abc", `{"name":"x"}`},
		{"DELETE", "/api/devices/abc", ""},
		{"POST", "/api/devices/abc/wake", ""},
		{"POST", "/api/devices/abc/test", ""},
		{"POST", "/api/devices/abc/renew", ""},
		{"PUT", "/api/devices/abc/key-expiry", `{"enabled":false}`},
		{"GET", "/api/users", ""},
		{"POST", "/api/users/abc/password", `{"password":"a very long new password"}`},
		{"POST", "/api/invites", ""},
		{"PUT", "/api/settings/registration", `{"mode":"open"}`},
		{"POST", "/api/lockers/rescan", ""},
		{"POST", "/api/lockers/uploads", ""},
		{"HEAD", "/api/lockers/uploads/abc", ""},
		{"PATCH", "/api/lockers/uploads/abc", ""},
		{"GET", "/api/ai/providers", ""},
		{"POST", "/api/ai/providers", `{"name":"x","url":"http://192.168.1.5"}`},
		{"DELETE", "/api/ai/providers/abc", ""},
		{"GET", "/api/ai/providers/abc/status", ""},
		{"POST", "/api/ai/providers/abc/wake", ""},
		{"GET", "/api/ai/keys", ""},
		{"POST", "/api/ai/keys", `{"name":"x","provider_id":"abc"}`},
		{"DELETE", "/api/ai/keys/abc", ""},
		{"POST", "/api/ai/providers/abc/chat", `{"model":"m","messages":[{"role":"user","content":"hi"}]}`},
	}
	for _, rt := range closed {
		rec := g.do(rt.method, rt.path, rt.body)
		if rec.Code != http.StatusForbidden {
			t.Errorf("guest %s %s: status %d, want 403 (body %q)", rt.method, rt.path, rec.Code, rec.Body)
		}
	}
	// Control: the admin really can reach the admin routes, so the 403s above
	// come from the guest check and not from a broken request.
	rec := e.admin.do("GET", "/api/users", "")
	if rec.Code != 200 {
		t.Fatalf("admin GET /api/users: %d", rec.Code)
	}
	// A guest never shows up as a user an admin could manage.
	if strings.Contains(rec.Body.String(), "guest-") {
		t.Fatalf("guest listed in the admin's user list: %s", rec.Body)
	}
}

// Even a route wrongly marked both admin-only and guest-allowed refuses a guest.
func TestGuestAllowFlagNeverOpensAdminRoutes(t *testing.T) {
	e := newDemoEnv(t, true, true)
	g := e.newClient("198.51.100.7:1")
	g.startDemo()
	called := false
	h := e.b.authWith(true, true, true, func(w http.ResponseWriter, r *http.Request, a *authCtx) { called = true })
	req := httptest.NewRequest("GET", "/x", nil)
	req.AddCookie(g.cookie)
	rec := httptest.NewRecorder()
	h(rec, req)
	if called || rec.Code != http.StatusForbidden {
		t.Fatalf("admin route reached by a guest: called=%v code=%d", called, rec.Code)
	}
}

func TestGuestCannotSignInWithAPassword(t *testing.T) {
	e := newDemoEnv(t, true, true)
	g := e.newClient("198.51.100.7:1")
	_, u := g.startDemo()
	for _, pw := range []string{"", "!", "password", u.Username, "correct horse battery staple"} {
		c := e.newClient("198.51.100.9:1")
		body, _ := json.Marshal(map[string]string{"username": u.Username, "password": pw})
		if rec := c.do("POST", "/api/login", string(body)); rec.Code == 200 || c.cookie != nil {
			t.Fatalf("guest signed in with password %q: %d", pw, rec.Code)
		}
		// WebDAV uses the same password check.
		req := httptest.NewRequest("PROPFIND", "/dav/", nil)
		req.RemoteAddr = "198.51.100.9:1"
		req.SetBasicAuth(u.Username, pw)
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusTooManyRequests {
			t.Fatalf("guest reached WebDAV with password %q: %d", pw, rec.Code)
		}
	}
	// An admin cannot be talked into giving a guest a password either.
	if err := e.acc.ResetPassword(context.Background(), u.ID, "a very long new password"); err == nil {
		t.Fatal("a guest got a password")
	}
}

func TestGuestLockersAreSmallAndCapped(t *testing.T) {
	e := newDemoEnv(t, true, true)
	g := e.newClient("198.51.100.7:1")
	_, u := g.startDemo()
	put := func(name string, size int) int {
		return g.doBytes("PUT", "/api/lockers/files?path=/"+name, bytes.Repeat([]byte("x"), size), "application/octet-stream").Code
	}
	if code := put("note.txt", 100); code != http.StatusCreated {
		t.Fatalf("small upload: %d", code)
	}
	if code := put("big.bin", guestMaxFile+1); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("file over the per-file cap: %d, want 413", code)
	}
	if rec := g.do("GET", "/api/lockers/files?path=/", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), "note.txt") {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	// Fill the quota with full-size files; an upload that would pass it is refused.
	filled := 0
	for i := 0; i < 10 && put(fmt.Sprintf("f%d.bin", i), guestMaxFile) == http.StatusCreated; i++ {
		filled++
	}
	if filled >= 10 {
		t.Fatal("the quota never stopped the guest")
	}
	var total int64
	entries, _ := os.ReadDir(filepath.Join(e.lk.Dir(), u.ID))
	for _, en := range entries {
		if fi, err := en.Info(); err == nil {
			total += fi.Size()
		}
	}
	if total > guestMaxBytes {
		t.Fatalf("guest stored %d bytes, quota is %d", total, guestMaxBytes)
	}
	// Deleting frees room again.
	if rec := g.do("DELETE", "/api/lockers/files?path=/f0.bin", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rec.Code)
	}
	if code := put("again.bin", 100); code != http.StatusCreated {
		t.Fatalf("upload after delete: %d", code)
	}
}

func TestGuestFolderCountIsCapped(t *testing.T) {
	e := newDemoEnv(t, true, true)
	g := e.newClient("198.51.100.7:1")
	g.startDemo()
	made := 0
	for i := 0; i < guestMaxEntries+5; i++ {
		rec := g.do("POST", "/api/lockers/folders", fmt.Sprintf(`{"path":"/d%d"}`, i))
		if rec.Code == http.StatusCreated {
			made++
		} else if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("mkdir: %d %s", rec.Code, rec.Body)
		}
	}
	if made == 0 || made > guestMaxEntries {
		t.Fatalf("guest made %d folders, cap is %d", made, guestMaxEntries)
	}
}

func TestGuestsAreSeparatedAndCapped(t *testing.T) {
	e := newDemoEnv(t, true, true)
	a := e.newClient("198.51.100.1:1")
	b := e.newClient("198.51.100.2:1")
	a.startDemo()
	b.startDemo()
	a.doBytes("PUT", "/api/lockers/files?path=/secret.txt", []byte("mine"), "application/octet-stream")
	rec := b.do("GET", "/api/lockers/files?path=/", "")
	if strings.Contains(rec.Body.String(), "secret.txt") {
		t.Fatal("one guest can see another guest's files")
	}
	if rec := b.do("GET", "/api/lockers/download?path=/secret.txt", ""); rec.Code == 200 {
		t.Fatal("one guest downloaded another guest's file")
	}
	// Only demoMaxGuests live guests at once (two already exist).
	for i := 0; i < demoMaxGuests-2; i++ {
		c := e.newClient(fmt.Sprintf("198.51.100.%d:1", 10+i))
		if rec, _ := c.startDemo(); rec.Code != http.StatusCreated {
			t.Fatalf("guest %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	c := e.newClient("198.51.101.1:1")
	if rec, _ := c.startDemo(); rec.Code != http.StatusServiceUnavailable || c.cookie != nil {
		t.Fatalf("guest over the cap: %d", rec.Code)
	}
	if n := countGuests(t, e); n != demoMaxGuests {
		t.Fatalf("%d guests exist, cap is %d", n, demoMaxGuests)
	}
}

func TestDemoStartsAreRateLimitedPerClient(t *testing.T) {
	e := newDemoEnv(t, true, true)
	c := e.newClient("198.51.100.7:1")
	for i := 0; i < demoStartsPerHour; i++ {
		if rec, _ := c.startDemo(); rec.Code != http.StatusCreated {
			t.Fatalf("start %d: %d", i, rec.Code)
		}
	}
	if rec, _ := c.startDemo(); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("start past the limit: %d, want 429", rec.Code)
	}
	// Another client is not affected.
	if rec, _ := e.newClient("198.51.100.8:1").startDemo(); rec.Code != http.StatusCreated {
		t.Fatalf("other client: %d", rec.Code)
	}
}

func TestExpiredGuestsAndTheirFilesAreRemoved(t *testing.T) {
	e := newDemoEnv(t, true, true)
	g := e.newClient("198.51.100.7:1")
	_, u := g.startDemo()
	g.doBytes("PUT", "/api/lockers/files?path=/a.txt", []byte("hello"), "application/octet-stream")
	dir := filepath.Join(e.lk.Dir(), u.ID)
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("guest locker missing: %v", err)
	}
	// Still live: a purge keeps it.
	e.b.purgeGuests(context.Background())
	if countGuests(t, e) != 1 {
		t.Fatal("a live guest was purged")
	}
	// End the session (as expiry would).
	if _, err := e.st.DB.Exec(`UPDATE sessions SET expires_at = 1 WHERE user_id = ?`, u.ID); err != nil {
		t.Fatal(err)
	}
	if rec := g.do("GET", "/api/lockers/files?path=/", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expired guest session still works: %d", rec.Code)
	}
	e.b.purgeGuests(context.Background())
	if countGuests(t, e) != 0 {
		t.Fatal("the expired guest was not deleted")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the expired guest's files are still on disk: %v", err)
	}
	// The admin is untouched.
	if rec := e.admin.do("GET", "/api/users", ""); rec.Code != 200 {
		t.Fatalf("admin affected by the purge: %d", rec.Code)
	}
}

func TestGuestCanSignOut(t *testing.T) {
	e := newDemoEnv(t, true, true)
	g := e.newClient("198.51.100.7:1")
	g.startDemo()
	if rec := g.do("POST", "/api/logout", ""); rec.Code != 200 {
		t.Fatalf("guest logout: %d", rec.Code)
	}
	if rec := g.do("GET", "/api/lockers/files?path=/", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("session survived logout: %d", rec.Code)
	}
}

func countGuests(t *testing.T, e *demoEnv) int {
	t.Helper()
	var n int
	if err := e.st.DB.QueryRow(`SELECT COUNT(*) FROM users WHERE guest = 1`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
