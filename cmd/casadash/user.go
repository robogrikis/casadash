package main

// `casadash user`: owner recovery on the server itself. It works only with
// access to the data folder (on the machine, as root or the casadash user),
// never through the web or MCP, so it is the way back in when the owner's
// password is lost or ownership has to move.
//
//	casadash user list
//	casadash user reset-owner [-name <user>] [-password-stdin]
//
// reset-owner gives the owner a new password (printed once, or read from
// stdin; never from the command line, where `ps` would show it) and signs
// them out everywhere; with -name it first makes that user the owner (the
// old owner becomes an admin).

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/robogrikis/casadash/internal/store"
	"golang.org/x/crypto/bcrypt"
)

func runUser(args []string) {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: casadash user list | reset-owner [-name <user>] [-password-stdin] [-data <dir>]")
		os.Exit(2)
	}
	fs := flag.NewFlagSet("user "+args[0], flag.ExitOnError)
	dataDir := fs.String("data", env("CASADASH_DATA", "./data/casadash"), "data directory")
	name := fs.String("name", "", "make this user the owner first")
	fromStdin := fs.Bool("password-stdin", false, "read the new password from standard input")
	_ = fs.Parse(args[1:])
	if err := userCmd(args[0], *dataDir, *name, *fromStdin, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "casadash user:", err)
		os.Exit(1)
	}
}

func userCmd(cmd, dataDir, name string, fromStdin bool, in io.Reader, out io.Writer) error {
	db := filepath.Join(dataDir, "casadash.db")
	info, err := os.Stat(db)
	if err != nil {
		return fmt.Errorf("no CasaDash database in %s (use -data or CASADASH_DATA): %w", dataDir, err)
	}
	st, err := store.Open(db)
	if err != nil {
		return err
	}
	defer func() {
		st.Close()
		keepOwner(db, info) // run as root: leave the files to the service's user
	}()
	ctx := context.Background()
	// a database from before users: the old admin password becomes the owner
	var old struct {
		Hash string `json:"hash"`
	}
	if ok, _ := st.GetJSON(ctx, "auth", &old); ok {
		if err := st.MigrateOwner(ctx, old.Hash); err != nil {
			return err
		}
	}
	switch cmd {
	case "list":
		us, err := st.Users(ctx)
		if err != nil {
			return err
		}
		for _, u := range us {
			fmt.Fprintf(out, "%-30s %s\n", u.Name, u.Group)
		}
		return nil
	case "reset-owner":
	default:
		return fmt.Errorf("unknown command %q", cmd)
	}
	pw, shown := "", false
	if fromStdin {
		line, err := bufio.NewReader(in).ReadString('\n')
		if err != nil && line == "" {
			return errors.New("no password on standard input")
		}
		pw = strings.TrimRight(line, "\r\n")
		if len(pw) < 8 {
			return errors.New("the password must be at least 8 characters")
		}
	} else {
		b := make([]byte, 15)
		if _, err := rand.Read(b); err != nil {
			return err
		}
		pw, shown = base64.RawURLEncoding.EncodeToString(b), true
	}
	if name != "" {
		u, err := st.UserByName(ctx, name)
		if err != nil {
			return fmt.Errorf("no user %q (see casadash user list)", name)
		}
		if err := st.SetOwner(ctx, u.ID); err != nil {
			return err
		}
	}
	owner, err := st.Owner(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return errors.New("there is no owner yet: open the dashboard in a browser to set it up")
	} else if err != nil {
		return err
	}
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	owner.Hash = string(h)
	if err := st.UpdateUser(ctx, owner); err != nil {
		return err
	}
	// the pre-0.19 key too, as the dashboard does
	if err := st.SetJSON(ctx, "auth", old2(owner.Hash)); err != nil {
		return err
	}
	if err := st.DeleteUserSessions(ctx, owner.ID); err != nil {
		return err
	}
	fmt.Fprintf(out, "The owner is %q. They are signed out everywhere.\n", owner.Name)
	if shown {
		fmt.Fprintf(out, "New password (shown once; log in with it, then change it in Settings → Account):\n%s\n", pw)
	} else {
		fmt.Fprintln(out, "Their password is now the one you typed.")
	}
	return nil
}

func old2(hash string) map[string]string { return map[string]string{"hash": hash} }

// keepOwner: when run as root, hand the database files back to whoever
// owned the database (the casadash service user), so the service can still
// write them.
func keepOwner(db string, info os.FileInfo) {
	if os.Geteuid() != 0 {
		return
	}
	sys, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return
	}
	for _, f := range []string{db, db + "-journal", db + "-wal", db + "-shm"} {
		if _, err := os.Lstat(f); err == nil {
			_ = os.Lchown(f, int(sys.Uid), int(sys.Gid))
		}
	}
}
