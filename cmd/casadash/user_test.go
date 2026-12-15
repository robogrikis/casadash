package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robogrikis/casadash/internal/store"
	"golang.org/x/crypto/bcrypt"
)

func TestUserResetOwner(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	if err := userCmd("reset-owner", dir, "", false, nil, &bytes.Buffer{}); err == nil {
		t.Fatal("reset without a database")
	}
	st, err := store.Open(filepath.Join(dir, "casadash.db"))
	if err != nil {
		t.Fatal(err)
	}
	h, _ := bcrypt.GenerateFromPassword([]byte("lost-password-test"), bcrypt.MinCost)
	owner, _ := st.CreateUser(ctx, store.User{Name: "admin", Group: store.GroupOwner, Hash: string(h)})
	other, _ := st.CreateUser(ctx, store.User{Name: "kid", Group: store.GroupUser})
	sess, err := st.NewSession(ctx, owner.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()

	var out bytes.Buffer
	if err := userCmd("reset-owner", dir, "", false, nil, &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	pw := lines[len(lines)-1]
	st, _ = store.Open(filepath.Join(dir, "casadash.db"))
	u, _ := st.UserByID(ctx, owner.ID)
	if len(pw) < 16 || bcrypt.CompareHashAndPassword([]byte(u.Hash), []byte(pw)) != nil {
		t.Fatalf("new password doesn't work: %q", out.String())
	}
	if _, ok := st.SessionUser(ctx, sess); ok {
		t.Error("old sessions kept")
	}
	st.Close()

	// a refused password changes nothing, not even who the owner is
	if err := userCmd("reset-owner", dir, "kid", true, strings.NewReader("short\n"), &out); err == nil {
		t.Error("short password accepted")
	}
	st, _ = store.Open(filepath.Join(dir, "casadash.db"))
	if u, _ := st.UserByID(ctx, other.ID); u.Group == store.GroupOwner {
		t.Error("ownership moved although the password was refused")
	}
	st.Close()
	// from stdin, handing ownership on: the new owner gets this password
	if err := userCmd("reset-owner", dir, "kid", true, strings.NewReader("a-long-new-password-test\n"), &out); err != nil {
		t.Fatal(err)
	}
	st, _ = store.Open(filepath.Join(dir, "casadash.db"))
	defer st.Close()
	k, _ := st.UserByID(ctx, other.ID)
	o, _ := st.UserByID(ctx, owner.ID)
	if k.Group != store.GroupOwner || o.Group != store.GroupAdmin || bcrypt.CompareHashAndPassword([]byte(k.Hash), []byte("a-long-new-password-test")) != nil {
		t.Errorf("hand-over: kid %s, admin %s", k.Group, o.Group)
	}
	if err := userCmd("reset-owner", dir, "nobody", true, strings.NewReader("a-long-new-password-test\n"), &out); err == nil {
		t.Error("unknown user")
	}
}
