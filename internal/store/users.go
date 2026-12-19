package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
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
CREATE TABLE IF NOT EXISTS user_groups (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	perms TEXT NOT NULL DEFAULT ''
);
`

// Groups a user can be in. The presets are built in (internal/api/perms.go
// has their permissions); the admin can add custom groups (user_groups).
const (
	GroupOwner   = "owner"
	GroupAdmin   = "admin"
	GroupManager = "manager"
	GroupUser    = "user"
)

type User struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Group       string `json:"group"` // stored in the role column
	Hash        string `json:"-"`
	Created     int64  `json:"created"`
	DisplayName string `json:"displayName"`
	Avatar      string `json:"avatar"` // /uploads/... or ""
}

// CustomGroup: a group the admin made, with its permission switches.
type CustomGroup struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Perms []string `json:"perms"`
}

// ErrNameTaken: another user has that name.
var ErrNameTaken = errors.New("there is already a user with that name")

const userCols = `id, name, role, hash, created, display_name, avatar`

func scanUser(row interface{ Scan(...any) error }) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Name, &u.Group, &u.Hash, &u.Created, &u.DisplayName, &u.Avatar)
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
	res, err := s.db.ExecContext(ctx, `INSERT INTO users(name, role, hash, created, display_name, avatar) VALUES(?,?,?,?,?,?)`, u.Name, u.Group, u.Hash, u.Created, u.DisplayName, u.Avatar)
	if err != nil {
		return u, err
	}
	u.ID, _ = res.LastInsertId()
	return u, nil
}

// UpdateUser saves the name, group, password hash and profile.
func (s *Store) UpdateUser(ctx context.Context, u User) error {
	u.Name = strings.ToLower(u.Name)
	if other, err := s.UserByName(ctx, u.Name); err == nil && other.ID != u.ID {
		return ErrNameTaken
	}
	return affected(s.db.ExecContext(ctx, `UPDATE users SET name=?, role=?, hash=?, display_name=?, avatar=? WHERE id=?`, u.Name, u.Group, u.Hash, u.DisplayName, u.Avatar, u.ID))
}

// UserSSO: the single sign-on account a user is tied to ("" for none): the
// provider's issuer and subject, so a provider account is matched by who it
// is, not by a name that could change hands.
func (s *Store) UserSSO(ctx context.Context, id int64) (string, error) {
	var sub string
	err := s.db.QueryRowContext(ctx, `SELECT sso FROM users WHERE id=?`, id).Scan(&sub)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return sub, err
}

// UserBySSO finds the user tied to a provider account.
func (s *Store) UserBySSO(ctx context.Context, sub string) (User, error) {
	if sub == "" {
		return User{}, ErrNotFound
	}
	return scanUser(s.db.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE sso=?`, sub))
}

// SetUserSSO ties a user to a provider account ("" unties).
func (s *Store) SetUserSSO(ctx context.Context, id int64, sub string) error {
	return affected(s.db.ExecContext(ctx, `UPDATE users SET sso=? WHERE id=?`, sub, id))
}

// ClearSSO unties everyone, for a new provider.
func (s *Store) ClearSSO(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET sso=''`)
	return err
}

// DeleteUser removes a user with their API tokens and own pages, and signs
// them out everywhere.
func (s *Store) DeleteUser(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := affected(tx.ExecContext(ctx, `DELETE FROM users WHERE id=?`, id)); err != nil {
		return err
	}
	for _, q := range []string{`DELETE FROM sessions WHERE user_id=?`, `DELETE FROM api_tokens WHERE user_id=?`, `DELETE FROM release_views WHERE user_id=?`,
		`DELETE FROM groups WHERE page_id IN (SELECT id FROM pages WHERE owner=?)`, `DELETE FROM pages WHERE owner=?`} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	if err := unshare(ctx, tx, fmt.Sprintf("u:%d", id)); err != nil {
		return err
	}
	return tx.Commit()
}

// SetOwner hands ownership to another user; the old owner becomes an admin.
func (s *Store) SetOwner(ctx context.Context, newOwner int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE users SET role=? WHERE role=? AND id != ?`, GroupAdmin, GroupOwner, newOwner); err != nil {
		return err
	}
	if err := affected(tx.ExecContext(ctx, `UPDATE users SET role=? WHERE id=?`, GroupOwner, newOwner)); err != nil {
		return err
	}
	return tx.Commit()
}

// ---- custom groups ----

func (s *Store) CustomGroups(ctx context.Context) ([]CustomGroup, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, perms FROM user_groups ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CustomGroup{}
	for rows.Next() {
		var g CustomGroup
		var perms string
		if err := rows.Scan(&g.ID, &g.Name, &perms); err != nil {
			return nil, err
		}
		g.Perms = strings.Fields(perms)
		out = append(out, g)
	}
	return out, rows.Err()
}

// SaveCustomGroup adds a group (empty ID) or changes one.
func (s *Store) SaveCustomGroup(ctx context.Context, g CustomGroup) (CustomGroup, error) {
	if g.ID == "" {
		id, err := randomHex(4)
		if err != nil {
			return g, err
		}
		g.ID = "g" + id
		_, err = s.db.ExecContext(ctx, `INSERT INTO user_groups(id, name, perms) VALUES(?,?,?)`, g.ID, g.Name, strings.Join(g.Perms, " "))
		return g, err
	}
	return g, affected(s.db.ExecContext(ctx, `UPDATE user_groups SET name=?, perms=? WHERE id=?`, g.Name, strings.Join(g.Perms, " "), g.ID))
}

// InsertCustomGroup adds a group with a given id (restoring a backup).
func (s *Store) InsertCustomGroup(ctx context.Context, g CustomGroup) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO user_groups(id, name, perms) VALUES(?,?,?)`, g.ID, g.Name, strings.Join(g.Perms, " "))
	return err
}

// ErrGroupInUse: users are still in the group.
var ErrGroupInUse = errors.New("move its users to another group first")

func (s *Store) DeleteCustomGroup(ctx context.Context, id string) error {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role=?`, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrGroupInUse
	}
	if err := affected(s.db.ExecContext(ctx, `DELETE FROM user_groups WHERE id=?`, id)); err != nil {
		return err
	}
	return unshare(ctx, s.db, "g:"+id)
}

// unshare takes an entry ("u:<id>", "g:<group>") out of every page's
// sharing list, for a user or group that is gone.
func unshare(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, entry string) error {
	_, err := db.ExecContext(ctx, `UPDATE pages SET shared=TRIM(REPLACE(' ' || shared || ' ', ' ' || ? || ' ', ' ')) WHERE ' ' || shared || ' ' LIKE '% ' || ? || ' %'`, entry, entry)
	return err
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
	u, err := scanUser(s.db.QueryRowContext(ctx, `SELECT u.id, u.name, u.role, u.hash, u.created, u.display_name, u.avatar FROM sessions s JOIN users u ON u.id = s.user_id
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
		if _, err := s.CreateUser(ctx, User{Name: "admin", Group: GroupOwner, Hash: hash}); err != nil {
			return err
		}
	}
	// API tokens from before users belong to the owner too
	if _, err := s.db.ExecContext(ctx, `UPDATE api_tokens SET user_id = (SELECT id FROM users WHERE role='owner' ORDER BY id LIMIT 1)
		WHERE user_id = 0 AND EXISTS (SELECT 1 FROM users WHERE role='owner')`); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE sessions SET user_id = (SELECT id FROM users WHERE role='owner' ORDER BY id LIMIT 1)
		WHERE user_id = 0 AND EXISTS (SELECT 1 FROM users WHERE role='owner')`)
	return err
}
