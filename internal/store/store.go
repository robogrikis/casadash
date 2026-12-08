// Package store persists CasaDash configuration in SQLite.
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("not found")

type Group struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Position int    `json:"position"`
	Tiles    []Tile `json:"tiles"`
}

type Tile struct {
	ID          int64  `json:"id"`
	GroupID     int64  `json:"groupId"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Icon        string `json:"icon"`
	Description string `json:"description"`
	StatusURL   string `json:"statusUrl"`
	Position    int    `json:"position"`
	NewTab      bool   `json:"newTab"`
	Ping        bool   `json:"ping"`
	// Size is "WxH" in grid cells ("" means 1x1).
	Size string `json:"size,omitempty"`
	// Widget, when set, makes this grid item a widget instead of an app:
	// "host", "pulse" or "plugin:<widget id>".
	Widget string `json:"widget,omitempty"`
}

type Store struct {
	db *sql.DB
}

const schema = `
PRAGMA journal_mode=WAL;
PRAGMA foreign_keys=ON;
CREATE TABLE IF NOT EXISTS groups (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	position INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS tiles (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	group_id INTEGER NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	url TEXT NOT NULL DEFAULT '',
	icon TEXT NOT NULL DEFAULT '',
	description TEXT NOT NULL DEFAULT '',
	status_url TEXT NOT NULL DEFAULT '',
	position INTEGER NOT NULL DEFAULT 0,
	new_tab INTEGER NOT NULL DEFAULT 1,
	ping INTEGER NOT NULL DEFAULT 1
);
CREATE TABLE IF NOT EXISTS kv (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS sessions (
	token TEXT PRIMARY KEY,
	expires INTEGER NOT NULL
);
`

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite: serialize writers, plenty for a dashboard
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("schema: %w", err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// migrate adds columns that newer versions need to databases made by older ones.
func migrate(db *sql.DB) error {
	have := map[string]bool{}
	rows, err := db.Query(`SELECT name FROM pragma_table_info('tiles')`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return err
		}
		have[n] = true
	}
	rows.Close()
	for _, c := range []string{"size", "widget"} {
		if !have[c] {
			if _, err := db.Exec(`ALTER TABLE tiles ADD COLUMN ` + c + ` TEXT NOT NULL DEFAULT ''`); err != nil {
				return fmt.Errorf("add column %s: %w", c, err)
			}
		}
	}
	return nil
}

// ---- groups & tiles ----

func (s *Store) Layout(ctx context.Context) ([]Group, error) {
	groups := []Group{}
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, position FROM groups ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	idx := map[int64]int{}
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.ID, &g.Name, &g.Position); err != nil {
			rows.Close()
			return nil, err
		}
		g.Tiles = []Tile{}
		idx[g.ID] = len(groups)
		groups = append(groups, g)
	}
	rows.Close()
	tiles, err := s.Tiles(ctx)
	if err != nil {
		return nil, err
	}
	for _, t := range tiles {
		if i, ok := idx[t.GroupID]; ok {
			groups[i].Tiles = append(groups[i].Tiles, t)
		}
	}
	return groups, nil
}

func (s *Store) Tiles(ctx context.Context) ([]Tile, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, group_id, name, url, icon, description, status_url, position, new_tab, ping, size, widget
		FROM tiles ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Tile
	for rows.Next() {
		var t Tile
		if err := rows.Scan(&t.ID, &t.GroupID, &t.Name, &t.URL, &t.Icon, &t.Description, &t.StatusURL, &t.Position, &t.NewTab, &t.Ping, &t.Size, &t.Widget); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) CreateGroup(ctx context.Context, name string) (Group, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO groups(name, position) VALUES(?, COALESCE((SELECT MAX(position)+1 FROM groups), 0))`, name)
	if err != nil {
		return Group{}, err
	}
	id, _ := res.LastInsertId()
	g := Group{ID: id, Name: name, Tiles: []Tile{}}
	err = s.db.QueryRowContext(ctx, `SELECT position FROM groups WHERE id=?`, id).Scan(&g.Position)
	return g, err
}

func (s *Store) RenameGroup(ctx context.Context, id int64, name string) error {
	return affected(s.db.ExecContext(ctx, `UPDATE groups SET name=? WHERE id=?`, name, id))
}

func (s *Store) DeleteGroup(ctx context.Context, id int64) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM groups WHERE id=?`, id))
}

func (s *Store) CreateTile(ctx context.Context, t Tile) (Tile, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO tiles(group_id, name, url, icon, description, status_url, new_tab, ping, size, widget, position)
		VALUES(?,?,?,?,?,?,?,?,?,?, COALESCE((SELECT MAX(position)+1 FROM tiles WHERE group_id=?), 0))`,
		t.GroupID, t.Name, t.URL, t.Icon, t.Description, t.StatusURL, t.NewTab, t.Ping, t.Size, t.Widget, t.GroupID)
	if err != nil {
		return Tile{}, err
	}
	t.ID, _ = res.LastInsertId()
	err = s.db.QueryRowContext(ctx, `SELECT position FROM tiles WHERE id=?`, t.ID).Scan(&t.Position)
	return t, err
}

func (s *Store) UpdateTile(ctx context.Context, t Tile) error {
	return affected(s.db.ExecContext(ctx, `UPDATE tiles SET group_id=?, name=?, url=?, icon=?, description=?, status_url=?, new_tab=?, ping=?, size=?, widget=? WHERE id=?`,
		t.GroupID, t.Name, t.URL, t.Icon, t.Description, t.StatusURL, t.NewTab, t.Ping, t.Size, t.Widget, t.ID))
}

// SetTileSize changes only the size of a tile (used by drag-to-resize).
func (s *Store) SetTileSize(ctx context.Context, id int64, size string) error {
	return affected(s.db.ExecContext(ctx, `UPDATE tiles SET size=? WHERE id=?`, size, id))
}

// DeleteWidgetTiles removes the grid items that show the given widget, so it
// goes back to the sidebar (or disappears when the widget itself is deleted).
// RenameWidgetTiles points grid tiles showing one widget at another.
func (s *Store) RenameWidgetTiles(ctx context.Context, from, to string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tiles SET widget=? WHERE widget=?`, to, from)
	return err
}

func (s *Store) DeleteWidgetTiles(ctx context.Context, widget string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM tiles WHERE widget=?`, widget)
	return err
}

func (s *Store) DeleteTile(ctx context.Context, id int64) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM tiles WHERE id=?`, id))
}

// LayoutOrder is the full ordering after a drag: groups in order, each with its tile ids in order.
type LayoutOrder []struct {
	GroupID int64   `json:"groupId"`
	TileIDs []int64 `json:"tileIds"`
}

func (s *Store) SetOrder(ctx context.Context, order LayoutOrder) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for gi, g := range order {
		if _, err := tx.ExecContext(ctx, `UPDATE groups SET position=? WHERE id=?`, gi, g.GroupID); err != nil {
			return err
		}
		for ti, id := range g.TileIDs {
			if _, err := tx.ExecContext(ctx, `UPDATE tiles SET position=?, group_id=? WHERE id=?`, ti, g.GroupID, id); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// ReplaceLayout wipes groups/tiles and inserts the given ones (used by JSON restore).
func (s *Store) ReplaceLayout(ctx context.Context, groups []Group) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM tiles; DELETE FROM groups;`); err != nil {
		return err
	}
	if err := insertGroups(ctx, tx, groups, 0); err != nil {
		return err
	}
	return tx.Commit()
}

// AppendGroups adds groups after existing ones; a group whose name already exists gets its tiles merged in.
func (s *Store) AppendGroups(ctx context.Context, groups []Group) (added int, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, g := range groups {
		var gid int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM groups WHERE name=? COLLATE NOCASE`, g.Name).Scan(&gid)
		if errors.Is(err, sql.ErrNoRows) {
			res, err := tx.ExecContext(ctx, `INSERT INTO groups(name, position) VALUES(?, COALESCE((SELECT MAX(position)+1 FROM groups), 0))`, g.Name)
			if err != nil {
				return 0, err
			}
			gid, _ = res.LastInsertId()
		} else if err != nil {
			return 0, err
		}
		for _, t := range g.Tiles {
			var exists int
			_ = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM tiles WHERE group_id=? AND name=? AND url=?`, gid, t.Name, t.URL).Scan(&exists)
			if exists > 0 {
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO tiles(group_id, name, url, icon, description, status_url, new_tab, ping, size, position)
				VALUES(?,?,?,?,?,?,?,?,?, COALESCE((SELECT MAX(position)+1 FROM tiles WHERE group_id=?), 0))`,
				gid, t.Name, t.URL, t.Icon, t.Description, t.StatusURL, t.NewTab, t.Ping, t.Size, gid); err != nil {
				return 0, err
			}
			added++
		}
	}
	return added, tx.Commit()
}

func insertGroups(ctx context.Context, tx *sql.Tx, groups []Group, start int) error {
	for gi, g := range groups {
		res, err := tx.ExecContext(ctx, `INSERT INTO groups(name, position) VALUES(?,?)`, g.Name, start+gi)
		if err != nil {
			return err
		}
		gid, _ := res.LastInsertId()
		for ti, t := range g.Tiles {
			if _, err := tx.ExecContext(ctx, `INSERT INTO tiles(group_id, name, url, icon, description, status_url, new_tab, ping, size, widget, position)
				VALUES(?,?,?,?,?,?,?,?,?,?,?)`, gid, t.Name, t.URL, t.Icon, t.Description, t.StatusURL, t.NewTab, t.Ping, t.Size, t.Widget, ti); err != nil {
				return err
			}
		}
	}
	return nil
}

// ---- key/value JSON settings ----

func (s *Store) GetJSON(ctx context.Context, key string, v any) (bool, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM kv WHERE key=?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal([]byte(raw), v)
}

func (s *Store) SetJSON(ctx context.Context, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO kv(key, value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, string(b))
	return err
}

// ---- sessions ----

func (s *Store) NewSession(ctx context.Context, ttl time.Duration) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(b)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires < ?`, time.Now().Unix())
	_, err := s.db.ExecContext(ctx, `INSERT INTO sessions(token, expires) VALUES(?,?)`, tok, time.Now().Add(ttl).Unix())
	return tok, err
}

func (s *Store) ValidSession(ctx context.Context, tok string) bool {
	if tok == "" {
		return false
	}
	var exp int64
	if err := s.db.QueryRowContext(ctx, `SELECT expires FROM sessions WHERE token=?`, tok).Scan(&exp); err != nil {
		return false
	}
	return exp > time.Now().Unix()
}

func (s *Store) DeleteSession(ctx context.Context, tok string) {
	_, _ = s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token=?`, tok)
}

func (s *Store) DeleteAllSessions(ctx context.Context) {
	_, _ = s.db.ExecContext(ctx, `DELETE FROM sessions`)
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
