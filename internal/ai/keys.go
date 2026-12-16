package ai

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	// KeyPrefix starts every API key, so secret scanners and people can recognise one.
	KeyPrefix = "wsk_"
	// MaxKeys per user.
	MaxKeys = 20

	keyBytes      = 32
	keyLen        = len(KeyPrefix) + 43 // base64url of 32 bytes, no padding
	touchInterval = time.Minute
)

var (
	ErrBadKey      = errors.New("invalid API key")
	ErrKeyNameUsed = errors.New("a key with that name already exists")
	ErrTooManyKeys = errors.New("too many API keys")
	ErrBadExpiry   = errors.New("expiry must be between 1 and 365 days")
)

// Key is an API key's public record. The secret is never stored.
type Key struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	ProviderID string     `json:"provider_id"`
	Prefix     string     `json:"prefix"` // first characters, to tell keys apart
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
}

// KeyAuth is what a valid key resolves to.
type KeyAuth struct {
	Key      Key
	UserID   string
	Provider Provider
}

func hashKey(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// CreateKey makes a key for one of the user's providers and returns the secret,
// which cannot be shown again. expiresDays 0 means the key does not expire.
func (s *Store) CreateKey(ctx context.Context, userID, providerID, name string, expiresDays int) (*Key, string, error) {
	name, err := cleanName(name)
	if err != nil {
		return nil, "", err
	}
	if expiresDays < 0 || expiresDays > 365 {
		return nil, "", ErrBadExpiry
	}
	if _, err := s.Get(ctx, userID, providerID); err != nil {
		return nil, "", err
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_keys WHERE user_id = ?`, userID).Scan(&n); err != nil {
		return nil, "", err
	}
	if n >= MaxKeys {
		return nil, "", ErrTooManyKeys
	}
	raw := make([]byte, keyBytes)
	if _, err := rand.Read(raw); err != nil {
		return nil, "", err
	}
	secret := KeyPrefix + base64.RawURLEncoding.EncodeToString(raw)
	now := time.Now()
	k := &Key{ID: uuid.NewString(), Name: name, ProviderID: providerID, Prefix: secret[:len(KeyPrefix)+4], CreatedAt: now}
	var exp any
	if expiresDays > 0 {
		t := now.Add(time.Duration(expiresDays) * 24 * time.Hour)
		k.ExpiresAt = &t
		exp = t.Unix()
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO ai_keys(id, user_id, provider_id, name, key_hash, prefix, created_at, expires_at) VALUES (?,?,?,?,?,?,?,?)`,
		k.ID, userID, providerID, k.Name, hashKey(secret), k.Prefix, now.Unix(), exp); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, "", ErrKeyNameUsed
		}
		return nil, "", err
	}
	return k, secret, nil
}

func (s *Store) ListKeys(ctx context.Context, userID string) ([]*Key, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, provider_id, prefix, created_at, last_used_at, expires_at FROM ai_keys WHERE user_id = ? ORDER BY created_at, name`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Key{}
	for rows.Next() {
		var k Key
		var created, used int64
		var exp sql.NullInt64
		if err := rows.Scan(&k.ID, &k.Name, &k.ProviderID, &k.Prefix, &created, &used, &exp); err != nil {
			return nil, err
		}
		k.CreatedAt = time.Unix(created, 0)
		if used > 0 {
			t := time.Unix(used, 0)
			k.LastUsedAt = &t
		}
		if exp.Valid {
			t := time.Unix(exp.Int64, 0)
			k.ExpiresAt = &t
		}
		out = append(out, &k)
	}
	return out, rows.Err()
}

// DeleteKey revokes a key at once.
func (s *Store) DeleteKey(ctx context.Context, userID, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM ai_keys WHERE user_id = ? AND id = ?`, userID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrNotFound
	}
	return nil
}

// Lookup resolves an API key secret. It fails for a key that is malformed,
// unknown, revoked or expired, and for one whose owner is no longer an active
// admin. Only the hash is compared, in the database.
func (s *Store) Lookup(ctx context.Context, secret string) (*KeyAuth, error) {
	if len(secret) != keyLen || !strings.HasPrefix(secret, KeyPrefix) {
		return nil, ErrBadKey
	}
	var a KeyAuth
	var created, used int64
	var exp sql.NullInt64
	var pcreated int64
	err := s.db.QueryRowContext(ctx,
		`SELECT k.id, k.name, k.provider_id, k.prefix, k.created_at, k.last_used_at, k.expires_at, k.user_id,
		        p.id, p.name, p.url, p.mac, p.created_at
		 FROM ai_keys k
		 JOIN ai_providers p ON p.id = k.provider_id
		 JOIN users u ON u.id = k.user_id
		 WHERE k.key_hash = ? AND u.disabled = 0 AND u.guest = 0 AND u.role = 'admin'`, hashKey(secret)).
		Scan(&a.Key.ID, &a.Key.Name, &a.Key.ProviderID, &a.Key.Prefix, &created, &used, &exp, &a.UserID,
			&a.Provider.ID, &a.Provider.Name, &a.Provider.URL, &a.Provider.MAC, &pcreated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrBadKey
	}
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if exp.Valid {
		t := time.Unix(exp.Int64, 0)
		if !t.After(now) {
			return nil, ErrBadKey
		}
		a.Key.ExpiresAt = &t
	}
	a.Key.CreatedAt = time.Unix(created, 0)
	a.Provider.CreatedAt = time.Unix(pcreated, 0)
	if now.Sub(time.Unix(used, 0)) > touchInterval {
		// Best effort: a failed update must not fail the request.
		s.db.ExecContext(ctx, `UPDATE ai_keys SET last_used_at = ? WHERE id = ?`, now.Unix(), a.Key.ID)
	}
	return &a, nil
}
