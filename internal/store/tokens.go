package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

// API tokens let other programs (MCP clients such as Claude Code) read the
// dashboard. Only a SHA-256 of each token is stored: the token itself is
// shown to the admin once, when it is made. Tokens live in their own table,
// so JSON backups never contain them.

const tokenSchema = `
CREATE TABLE IF NOT EXISTS api_tokens (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	prefix TEXT NOT NULL,
	hash TEXT NOT NULL UNIQUE,
	scopes TEXT NOT NULL DEFAULT 'read',
	created INTEGER NOT NULL,
	expires INTEGER NOT NULL DEFAULT 0,
	last_used INTEGER NOT NULL DEFAULT 0
);
`

// TokenPrefix starts every API token, so they are easy to recognise (and
// for secret scanners to find).
const TokenPrefix = "cdt_"

// Scopes are a space-separated list. Every token can read the dashboard;
// "actions" lets it ask for changes, which the admin approves in CasaDash,
// unless "direct" is there too (then the AI client's own prompt is the
// only check).
const (
	ScopeRead    = "read"
	ScopeActions = "actions"
	ScopeDirect  = "direct"
)

// APIToken is a token as the admin sees it: never the token itself.
type APIToken struct {
	ID       int64      `json:"id"`
	Name     string     `json:"name"`
	Prefix   string     `json:"prefix"` // the first characters, to tell tokens apart
	Scopes   []string   `json:"scopes"`
	Created  time.Time  `json:"created"`
	Expires  *time.Time `json:"expires,omitempty"`
	LastUsed *time.Time `json:"lastUsed,omitempty"`
	// UserID: whose token it is; it never does more than that user may.
	UserID int64 `json:"userId"`
}

// Expired reports whether the token is past its expiry.
func (t APIToken) Expired(now time.Time) bool { return t.Expires != nil && !now.Before(*t.Expires) }

// Has reports whether the token carries a scope.
func (t APIToken) Has(scope string) bool {
	for _, s := range t.Scopes {
		if s == scope {
			return true
		}
	}
	return false
}

func hashToken(tok string) string {
	h := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(h[:])
}

// CreateToken makes a token and returns it with its record. The plain
// token is not stored anywhere: the caller shows it once.
func (s *Store) CreateToken(ctx context.Context, userID int64, name string, scopes []string, expires *time.Time) (string, APIToken, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", APIToken{}, err
	}
	plain := TokenPrefix + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b))
	now := time.Now().Truncate(time.Second)
	t := APIToken{Name: name, Prefix: plain[:len(TokenPrefix)+6], Scopes: scopes, Created: now, Expires: expires, UserID: userID}
	var exp int64
	if expires != nil {
		exp = expires.Unix()
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO api_tokens(name, prefix, hash, scopes, created, expires, user_id) VALUES(?,?,?,?,?,?,?)`,
		name, t.Prefix, hashToken(plain), strings.Join(scopes, " "), now.Unix(), exp, userID)
	if err != nil {
		return "", APIToken{}, fmt.Errorf("saving token: %w", err)
	}
	t.ID, _ = res.LastInsertId()
	return plain, t, nil
}

const tokenCols = `id, name, prefix, scopes, created, expires, last_used, user_id`

func scanToken(sc interface{ Scan(...any) error }) (APIToken, error) {
	var t APIToken
	var scopes string
	var created, exp, used int64
	if err := sc.Scan(&t.ID, &t.Name, &t.Prefix, &scopes, &created, &exp, &used, &t.UserID); err != nil {
		return t, err
	}
	t.Scopes = strings.Fields(scopes)
	t.Created = time.Unix(created, 0)
	if exp > 0 {
		e := time.Unix(exp, 0)
		t.Expires = &e
	}
	if used > 0 {
		u := time.Unix(used, 0)
		t.LastUsed = &u
	}
	return t, nil
}

// Tokens lists every token, newest first.
func (s *Store) Tokens(ctx context.Context) ([]APIToken, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+tokenCols+` FROM api_tokens ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIToken{}
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// UpdateToken changes a token's name, scopes and expiry (nil: never). The
// token itself stays the same, so clients using it keep working.
func (s *Store) UpdateToken(ctx context.Context, id int64, name string, scopes []string, expires *time.Time) error {
	var exp int64
	if expires != nil {
		exp = expires.Unix()
	}
	return affected(s.db.ExecContext(ctx, `UPDATE api_tokens SET name=?, scopes=?, expires=? WHERE id=?`,
		name, strings.Join(scopes, " "), exp, id))
}

// DeleteToken revokes a token for good.
func (s *Store) DeleteToken(ctx context.Context, id int64) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM api_tokens WHERE id=?`, id))
}

// ErrBadToken: unknown, revoked or expired.
var ErrBadToken = errors.New("invalid or expired token")

// CheckToken finds the token's record, refuses expired ones and notes the
// use (at most once a minute, to spare the disk). The lookup is by hash, so
// timing tells nothing about the token.
func (s *Store) CheckToken(ctx context.Context, plain string) (APIToken, error) {
	if !strings.HasPrefix(plain, TokenPrefix) || len(plain) > 200 {
		return APIToken{}, ErrBadToken
	}
	t, err := scanToken(s.db.QueryRowContext(ctx, `SELECT `+tokenCols+` FROM api_tokens WHERE hash=?`, hashToken(plain)))
	if errors.Is(err, sql.ErrNoRows) {
		return APIToken{}, ErrBadToken
	}
	if err != nil {
		return APIToken{}, err
	}
	now := time.Now()
	if t.Expired(now) {
		return APIToken{}, ErrBadToken
	}
	if t.LastUsed == nil || now.Sub(*t.LastUsed) >= time.Minute {
		_, _ = s.db.ExecContext(ctx, `UPDATE api_tokens SET last_used=? WHERE id=?`, now.Unix(), t.ID)
		u := now.Truncate(time.Second)
		t.LastUsed = &u
	}
	return t, nil
}
