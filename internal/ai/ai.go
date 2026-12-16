// Package ai lets the Station talk to an AI server (Ollama) that runs on another
// machine of the owner's, for example a PC that is woken with Wake-on-LAN.
//
// The Station is the only thing that connects to the AI server. It forwards
// two fixed Ollama calls (the model list and chat) and nothing else, and it
// connects only to private LAN addresses, so a provider cannot be used to
// reach the internet, the Station itself (loopback) or cloud metadata services.
package ai

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/nookarin/waystation/internal/whistle"
)

const (
	// DefaultPort is Ollama's port, used when the address has none.
	DefaultPort = "11434"
	// MaxProviders per user keeps the list sane.
	MaxProviders = 10

	maxChatBody    = 512 << 10 // request body the Board accepts
	maxMessages    = 100
	maxContentSize = 256 << 10        // total characters across all messages
	maxReply       = 16 << 20         // bytes relayed for one chat
	maxChatTime    = 10 * time.Minute // longest one chat may take, cold model start included
	writeStall     = 30 * time.Second // how long one write to the caller may block
)

var (
	ErrBadName       = errors.New("name must be 1-40 characters")
	ErrBadURL        = errors.New("address must look like http://192.168.1.50:11434 (a private LAN address)")
	ErrNotAllowed    = errors.New("that address is not a private LAN address")
	ErrNotFound      = errors.New("not found")
	ErrTooMany       = errors.New("too many providers")
	ErrNameTaken     = errors.New("a provider with that name already exists")
	ErrBadRequest    = errors.New("invalid chat request")
	ErrReplyTooLarge = errors.New("the AI server's reply is too large")
	ErrUnreachable   = errors.New("the AI server did not answer")
	// ErrOffline means the connection itself failed (the PC is asleep or Ollama is
	// not running), as opposed to the AI server answering with an error.
	ErrOffline = errors.New("the AI server is not reachable")
)

// StatusError is an error status from the AI server.
type StatusError struct{ Code int }

func (e *StatusError) Error() string {
	return fmt.Sprintf("the AI server answered with status %d", e.Code)
}
func (e *StatusError) Is(target error) bool { return target == ErrUnreachable }

// connErr classifies a failed request. If the caller went away, that is not "offline".
func connErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, ErrNotAllowed) {
		return fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	// Only a failure to connect (refused, no route, no answer to the first packet,
	// name not found) means the machine is down or asleep. A slow answer or a TLS
	// problem does not, and must not send a wake packet or make the app retry.
	var oe *net.OpError
	var de *net.DNSError
	if (errors.As(err, &oe) && oe.Op == "dial") || errors.As(err, &de) {
		return fmt.Errorf("%w: %w: %v", ErrUnreachable, ErrOffline, err)
	}
	return fmt.Errorf("%w: %v", ErrUnreachable, err)
}

// Provider is one AI server (Ollama) the owner has added.
type Provider struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	URL       string    `json:"url"`
	MAC       string    `json:"mac,omitempty"` // for Wake-on-LAN; empty = cannot be woken
	CreatedAt time.Time `json:"created_at"`
}

// Store keeps providers in SQLite.
type Store struct{ db *sql.DB }

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

// ParseTarget checks a provider address and returns it in canonical form:
// http or https, a host, an optional port (default 11434), and nothing else.
func ParseTarget(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return nil, ErrBadURL
	}
	if u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return nil, ErrBadURL
	}
	port := u.Port()
	if port == "" {
		port = DefaultPort
	}
	if p, err := net.LookupPort("tcp", port); err != nil || p < 1 {
		return nil, ErrBadURL
	}
	host := u.Hostname()
	// An address literal must already be a private one; a name is checked when it
	// is resolved, at connect time.
	if ip, err := netip.ParseAddr(host); err == nil && !allowedIP(ip, false) {
		return nil, ErrNotAllowed
	}
	return &url.URL{Scheme: u.Scheme, Host: net.JoinHostPort(host, port)}, nil
}

// allowedIP reports whether the Station may connect to ip: private LAN space
// only. Loopback is refused (it would be the Station itself) unless a test asks.
func allowedIP(ip netip.Addr, allowLoopback bool) bool {
	ip = ip.Unmap()
	switch {
	case ip.IsLoopback():
		return allowLoopback
	case ip.IsUnspecified(), ip.IsMulticast(), ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast():
		return false
	}
	return ip.IsPrivate()
}

func cleanName(s string) (string, error) {
	s = strings.TrimSpace(s)
	if n := len([]rune(s)); n < 1 || n > 40 {
		return "", ErrBadName
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", ErrBadName
		}
	}
	return s, nil
}

func (s *Store) Create(ctx context.Context, userID, name, rawURL, mac string) (*Provider, error) {
	name, err := cleanName(name)
	if err != nil {
		return nil, err
	}
	u, err := ParseTarget(rawURL)
	if err != nil {
		return nil, err
	}
	mac, err = whistle.NormalizeMAC(mac)
	if err != nil {
		return nil, err
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_providers WHERE user_id = ?`, userID).Scan(&n); err != nil {
		return nil, err
	}
	if n >= MaxProviders {
		return nil, ErrTooMany
	}
	p := &Provider{ID: uuid.NewString(), Name: name, URL: u.String(), MAC: mac, CreatedAt: time.Now()}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO ai_providers(id, user_id, name, url, mac, created_at) VALUES (?,?,?,?,?,?)`,
		p.ID, userID, p.Name, p.URL, p.MAC, p.CreatedAt.Unix()); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, ErrNameTaken
		}
		return nil, err
	}
	return p, nil
}

func (s *Store) List(ctx context.Context, userID string) ([]*Provider, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, url, mac, created_at FROM ai_providers WHERE user_id = ? ORDER BY created_at, name`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Provider{}
	for rows.Next() {
		var p Provider
		var at int64
		if err := rows.Scan(&p.ID, &p.Name, &p.URL, &p.MAC, &at); err != nil {
			return nil, err
		}
		p.CreatedAt = time.Unix(at, 0)
		out = append(out, &p)
	}
	return out, rows.Err()
}

// Get returns one of the user's providers; another user's id is "not found".
func (s *Store) Get(ctx context.Context, userID, id string) (*Provider, error) {
	var p Provider
	var at int64
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, url, mac, created_at FROM ai_providers WHERE user_id = ? AND id = ?`, userID, id).
		Scan(&p.ID, &p.Name, &p.URL, &p.MAC, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p.CreatedAt = time.Unix(at, 0)
	return &p, nil
}

func (s *Store) Delete(ctx context.Context, userID, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM ai_providers WHERE user_id = ? AND id = ?`, userID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrNotFound
	}
	return nil
}

// Client talks to AI servers. Its connections are limited to private LAN
// addresses, checked after name resolution so a name cannot point elsewhere.
type Client struct {
	http *http.Client
}

// ClientOptions is for tests.
type ClientOptions struct{ AllowLoopback bool }

func NewClient(o ClientOptions) *Client {
	d := &net.Dialer{
		Timeout: 5 * time.Second,
		Control: func(network, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || !allowedIP(ap.Addr(), o.AllowLoopback) {
				return ErrNotAllowed
			}
			return nil
		},
	}
	return &Client{http: &http.Client{
		Transport: &http.Transport{
			Proxy:                 nil, // never through an environment proxy
			DialContext:           d.DialContext,
			ResponseHeaderTimeout: maxChatTime, // a cold model can take a while; a non-streamed reply sends headers last
			MaxIdleConnsPerHost:   2,
			IdleConnTimeout:       30 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Status is the result of probing a provider.
type Status struct {
	Online bool     `json:"online"`
	Models []string `json:"models"`
}

// Probe asks the AI server for its models (a cheap call). Any failure means offline.
func (c *Client) Probe(ctx context.Context, p *Provider) Status {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.URL+"/api/tags", nil)
	if err != nil {
		return Status{Models: []string{}}
	}
	res, err := c.http.Do(req)
	if err != nil {
		return Status{Models: []string{}}
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return Status{Models: []string{}}
	}
	var out struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out); err != nil {
		return Status{Online: true, Models: []string{}}
	}
	st := Status{Online: true, Models: []string{}}
	for _, m := range out.Models {
		if modelRE.MatchString(m.Name) {
			st.Models = append(st.Models, m.Name)
		}
	}
	return st
}

var modelRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+-]{0,199}$`)

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
}

// ParseChat validates a chat request from the browser and returns the body to
// send upstream. Only the model and messages are forwarded, always streamed.
func ParseChat(body io.Reader) ([]byte, error) {
	var in chatRequest
	dec := json.NewDecoder(io.LimitReader(body, maxChatBody))
	if err := dec.Decode(&in); err != nil {
		return nil, ErrBadRequest
	}
	if !modelRE.MatchString(in.Model) || len(in.Messages) == 0 || len(in.Messages) > maxMessages {
		return nil, ErrBadRequest
	}
	total := 0
	for _, m := range in.Messages {
		if m.Role != "user" && m.Role != "assistant" && m.Role != "system" {
			return nil, ErrBadRequest
		}
		total += len(m.Content)
	}
	if total == 0 || total > maxContentSize {
		return nil, ErrBadRequest
	}
	return json.Marshal(map[string]any{"model": in.Model, "messages": in.Messages, "stream": true})
}

// Chat sends the (already validated) request upstream and copies the streamed
// reply to w as it arrives. It returns before writing anything if the AI server
// cannot be reached, so the caller can still send an error status.
func (c *Client) Chat(ctx context.Context, p *Provider, body []byte, w http.ResponseWriter) error {
	ctx, cancel := context.WithTimeout(ctx, maxChatTime)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.URL+"/api/chat", strings.NewReader(string(body)))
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
	return relay(w, res.Body, "application/x-ndjson")
}

// relay copies an upstream reply to w as it arrives, flushing each piece, and
// stops after maxReply bytes.
func relay(w http.ResponseWriter, body io.Reader, contentType string) error {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	br := bufio.NewReaderSize(io.LimitReader(body, maxReply), 4096)
	buf := make([]byte, 4096)
	for {
		n, err := br.Read(buf)
		if n > 0 {
			// A caller that stops reading must not hold a chat slot forever.
			rc.SetWriteDeadline(time.Now().Add(writeStall))
			if _, werr := w.Write(buf[:n]); werr != nil {
				return werr
			}
			rc.Flush()
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}
