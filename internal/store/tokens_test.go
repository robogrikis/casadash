package store

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTokens(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	plain, tok, err := s.CreateToken(ctx, 1, "Claude Code", []string{ScopeRead}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(plain, TokenPrefix) || len(plain) < 50 || !strings.HasPrefix(plain, tok.Prefix) {
		t.Fatalf("token %q, prefix %q", plain, tok.Prefix)
	}
	// only the hash is stored
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM api_tokens WHERE hash=? OR prefix=?`, plain, plain).Scan(&n); err != nil || n != 0 {
		t.Fatalf("plain token stored (n=%d, err=%v)", n, err)
	}

	got, err := s.CheckToken(ctx, plain)
	if err != nil || got.ID != tok.ID || !got.Has(ScopeRead) || got.Has("actions") || got.LastUsed == nil {
		t.Fatalf("check: %+v %v", got, err)
	}
	for _, bad := range []string{"", "cdt_nope", plain + "x", strings.TrimPrefix(plain, TokenPrefix)} {
		if _, err := s.CheckToken(ctx, bad); !errors.Is(err, ErrBadToken) {
			t.Errorf("%q accepted: %v", bad, err)
		}
	}

	past := time.Now().Add(-time.Hour)
	old, _, _ := s.CreateToken(ctx, 1, "old", []string{ScopeRead}, &past)
	if _, err := s.CheckToken(ctx, old); !errors.Is(err, ErrBadToken) {
		t.Errorf("expired token accepted: %v", err)
	}

	list, err := s.Tokens(ctx)
	if err != nil || len(list) != 2 || list[0].Name != "old" || list[1].LastUsed == nil || !list[0].Expired(time.Now()) {
		t.Fatalf("list: %+v %v", list, err)
	}

	if err := s.DeleteToken(ctx, tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CheckToken(ctx, plain); !errors.Is(err, ErrBadToken) {
		t.Errorf("revoked token accepted: %v", err)
	}
	if err := s.DeleteToken(ctx, tok.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
}
