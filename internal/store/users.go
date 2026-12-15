package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Users who can log in. The owner is the admin CasaDash always had (made at
// setup); the owner can add editors and viewers. Passwords are bcrypt
// hashes, made by the API; a user who signs in only through a proxy or SSO
// has none. Users live in their own table, so JSON backups never hold them.

const userSchema = `
CREATE TABLE IF NOT EXISTS users (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL UNIQUE,
	role TEXT NOT NULL,
	hash TEXT NOT NULL DEFAULT '',
	created INTEGER NOT NULL
);
`

// Roles, from most to least allowed.
const (
	RoleOwner  = "owner"
	RoleEditor = "editor"
	RoleViewer = "viewer"
)

// RoleRank: higher can do more; 0 for an unknown role.
func RoleRank(role string) int {
	switch role {
	case RoleOwner:
		return 3
	case RoleEditor:
		return 2
	case RoleViewer:
		return 1
	}
	return 0
}

type User struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Role    string `json:"role"`
	Hash    string `json:"-"`
	Created int64  `json:"created"`
}

// ErrNameTaken: another user has that name.
var ErrNameTaken = errors.New("there is already a user with that name")

const userCols = `id, name, role, hash, created`

func scanUser(row interface{ Scan(...any) error }) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Name, &u.Role, &u.Hash, &u.Created)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}

func (s *Store) Users(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+userCols+` FROM users ORDER BY role != 'owner', name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) UserByID(ctx context.Context, id int64) (User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id=?`, id))
}

// UserByName finds a user by name, ignoring case.
func (s *Store) UserByName(ctx context.Context, name string) (User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE name=?`, strings.ToLower(name)))
}

// Owner is the owner; ErrNotFound before setup.
func (s *Store) Owner(ctx context.Context) (User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE role='owner' ORDER BY id LIMIT 1`))
}

func (s *Store) CreateUser(ctx context.Context, u User) (User, error) {
	u.Name = strings.ToLower(u.Name)
	if _, err := s.UserByName(ctx, u.Name); err == nil {
		return u, ErrNameTaken
	}
	u.Created = time.Now().Unix()
	res, err := s.db.ExecContext(ctx, `INSERT INTO users(name, role, hash, created) VALUES(?,?,?,?)`, u.Name, u.Role, u.Hash, u.Created)
	if err != nil {
		return u, err
	}
	u.ID, _ = res.LastInsertId()
	return u, nil
}

// UpdateUser saves the name, role and password hash.
func (s *Store) UpdateUser(ctx context.Context, u User) error {
	u.Name = strings.ToLower(u.Name)
	if other, err := s.UserByName(ctx, u.Name); err == nil && other.ID != u.ID {
		return ErrNameTaken
	}
	return affected(s.db.ExecContext(ctx, `UPDATE users SET name=?, role=?, hash=? WHERE id=?`, u.Name, u.Role, u.Hash, u.ID))
}

// DeleteUser removes a user and signs them out everywhere.
func (s *Store) DeleteUser(ctx context.Context, id int64) error {
	if err := affected(s.db.ExecContext(ctx, `DELETE FROM users WHERE id=?`, id)); err != nil {
		return err
	}
	return s.DeleteUserSessions(ctx, id)
}

// ---- sessions ----

// NewSession starts a login session for a user.
func (s *Store) NewSession(ctx context.Context, userID int64, ttl time.Duration) (string, error) {
	tok, err := randomHex(32)
	if err != nil {
		return "", err
	}
	_, _ = s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires < ?`, time.Now().Unix())
	_, err = s.db.ExecContext(ctx, `INSERT INTO sessions(token, expires, user_id) VALUES(?,?,?)`, tok, time.Now().Add(ttl).Unix(), userID)
	return tok, err
}

// SessionUser: the user a valid session belongs to.
func (s *Store) SessionUser(ctx context.Context, tok string) (User, bool) {
	if tok == "" {
		return User{}, false
	}
	u, err := scanUser(s.db.QueryRowContext(ctx, `SELECT u.id, u.name, u.role, u.hash, u.created FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token=? AND s.expires > ?`, tok, time.Now().Unix()))
	return u, err == nil
}

func (s *Store) DeleteSession(ctx context.Context, tok string) {
	_, _ = s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token=?`, tok)
}

// DeleteUserSessions signs a user out everywhere.
func (s *Store) DeleteUserSessions(ctx context.Context, userID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=?`, userID)
	return err
}

// MigrateOwner makes the owner from the single admin password of CasaDash
// 0.18 and older (a bcrypt hash), named "admin", if there is no owner yet;
// sessions from before users existed then belong to the owner.
func (s *Store) MigrateOwner(ctx context.Context, hash string) error {
	if _, err := s.Owner(ctx); errors.Is(err, ErrNotFound) && hash != "" {
		if _, err := s.CreateUser(ctx, User{Name: "admin", Role: RoleOwner, Hash: hash}); err != nil {
			return err
		}
	}
	_, err := s.db.ExecContext(ctx, `UPDATE sessions SET user_id = (SELECT id FROM users WHERE role='owner' ORDER BY id LIMIT 1)
		WHERE user_id = 0 AND EXISTS (SELECT 1 FROM users WHERE role='owner')`)
	return err
}
