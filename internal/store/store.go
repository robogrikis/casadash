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
	"maps"
	"strings"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("not found")

// Page is one dashboard page: its own groups and apps. The first page is
// the home page; there is always at least one.
type Page struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Position int    `json:"position"`
	Public   bool   `json:"public"`  // visible to visitors who are not logged in
	Sidebar  bool   `json:"sidebar"` // show the side column of widgets
	// Look: the page's own appearance settings, as JSON (checked by the
	// API); what it leaves out follows Settings → Appearance.
	Look json.RawMessage `json:"look,omitempty"`
	// Owner: the user whose own page it is; 0 for the shared dashboard.
	Owner int64 `json:"owner"`
	// Shared: who else sees it besides its owner (and admins): "u:<user id>",
	// "g:<group id>", or "all" for everyone logged in.
	Shared []string `json:"shared"`
	// PhoneOf: this page is the phone version of that page (phone.go); it
	// shows that page's groups and apps in its own Arrange.
	PhoneOf int64        `json:"phoneOf,omitempty"`
	Arrange *Arrangement `json:"arrange,omitempty"`
}

func sharedText(sh []string) string {
	if len(sh) == 0 {
		return ""
	}
	return strings.Join(sh, " ")
}

func scanShared(t string) []string {
	if t == "" {
		return []string{}
	}
	return strings.Fields(t)
}

func lookText(l json.RawMessage) string {
	if len(l) == 0 || string(l) == "null" || string(l) == "{}" {
		return ""
	}
	return string(l)
}

func scanLook(s string) json.RawMessage {
	if s == "" {
		return nil
	}
	return json.RawMessage(s)
}

type Group struct {
	ID       int64  `json:"id"`
	PageID   int64  `json:"pageId"`
	Name     string `json:"name"`
	Position int    `json:"position"`
	// Layout of its apps: "" = tiles, "list" = one per row with the
	// description, "compact" = small icons with names
	Layout string `json:"layout,omitempty"`
	Tiles  []Tile `json:"tiles"`
}

// GroupLayout reports whether l is a layout a group can have.
func GroupLayout(l string) bool { return l == "" || l == "list" || l == "compact" }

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
	// Private tiles are shown only to the logged-in admin.
	Private bool `json:"private,omitempty"`
	// HideDown hides the app from the normal view while its health check
	// says it's down (needs Ping).
	HideDown bool `json:"hideDown,omitempty"`
	// CSS: the tile's own custom CSS, checked by the API (internal/api/tilecss.go).
	CSS string `json:"css,omitempty"`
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
CREATE TABLE IF NOT EXISTS pages (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	position INTEGER NOT NULL DEFAULT 0,
	public INTEGER NOT NULL DEFAULT 0,
	sidebar INTEGER NOT NULL DEFAULT 1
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
	if _, err := db.Exec(schema + tokenSchema + historySchema + notifySchema + userSchema + releaseSchema); err != nil {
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

// migrate adds what newer versions need to databases made by older ones.
func migrate(db *sql.DB) error {
	for _, c := range []struct{ table, col, decl string }{
		{"tiles", "size", "TEXT NOT NULL DEFAULT ''"},
		{"tiles", "widget", "TEXT NOT NULL DEFAULT ''"},
		{"tiles", "private", "INTEGER NOT NULL DEFAULT 0"},
		{"tiles", "hide_down", "INTEGER NOT NULL DEFAULT 0"},
		{"tiles", "css", "TEXT NOT NULL DEFAULT ''"},
		{"pages", "look", "TEXT NOT NULL DEFAULT ''"},
		{"groups", "layout", "TEXT NOT NULL DEFAULT ''"},
		{"groups", "page_id", "INTEGER NOT NULL DEFAULT 0"},
		{"sessions", "user_id", "INTEGER NOT NULL DEFAULT 0"},
		{"pages", "owner", "INTEGER NOT NULL DEFAULT 0"},
		{"pages", "shared", "TEXT NOT NULL DEFAULT ''"},
		{"users", "display_name", "TEXT NOT NULL DEFAULT ''"},
		{"users", "avatar", "TEXT NOT NULL DEFAULT ''"},
		{"api_tokens", "user_id", "INTEGER NOT NULL DEFAULT 0"},
		{"history", "user_id", "INTEGER NOT NULL DEFAULT 0"},
		{"users", "sso", "TEXT NOT NULL DEFAULT ''"},
		{"pages", "phone_of", "INTEGER NOT NULL DEFAULT 0"},
		{"pages", "arrange", "TEXT NOT NULL DEFAULT ''"},
	} {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name=?`, c.table, c.col).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			if _, err := db.Exec(`ALTER TABLE ` + c.table + ` ADD COLUMN ` + c.col + ` ` + c.decl); err != nil {
				return fmt.Errorf("add column %s.%s: %w", c.table, c.col, err)
			}
			// 0.19.0 kept only the user's name on browser changes: tie them
			// to today's user of that name, once. Older entries ("you")
			// stay with no user: only admins see and undo them.
			if c.table == "history" {
				if _, err := db.Exec(`UPDATE history SET user_id=COALESCE((SELECT id FROM users WHERE users.name=history.actor), 0)
					WHERE source IN ('browser', 'undo') AND actor != 'you'`); err != nil {
					return fmt.Errorf("history users: %w", err)
				}
			}
		}
	}
	// Dashboards from before pages: everything goes on a public Home page,
	// so visitors see what they saw before.
	var pages int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pages`).Scan(&pages); err != nil {
		return err
	}
	if pages == 0 {
		if _, err := db.Exec(`INSERT INTO pages(name, position, public, sidebar) VALUES('Home', 0, 1, 1)`); err != nil {
			return err
		}
	}
	if _, err := db.Exec(`UPDATE groups SET page_id=(SELECT id FROM pages ORDER BY position, id LIMIT 1)
		WHERE page_id NOT IN (SELECT id FROM pages)`); err != nil {
		return err
	}
	return migrateNotifications(db)
}

// ---- pages ----

func (s *Store) Pages(ctx context.Context) ([]Page, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, position, public, sidebar, look, owner, shared, phone_of, arrange FROM pages ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Page{}
	for rows.Next() {
		var p Page
		var look, shared, arrange string
		if err := rows.Scan(&p.ID, &p.Name, &p.Position, &p.Public, &p.Sidebar, &look, &p.Owner, &shared, &p.PhoneOf, &arrange); err != nil {
			return nil, err
		}
		p.Look = scanLook(look)
		p.Shared = scanShared(shared)
		if p.PhoneOf != 0 {
			p.Arrange = scanArrange(arrange)
			if p.Arrange == nil {
				p.Arrange = &Arrangement{Groups: []ArrangedGroup{}}
			}
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// HomePage is the first page of the shared dashboard.
func (s *Store) HomePage(ctx context.Context) (Page, error) {
	var p Page
	err := s.db.QueryRowContext(ctx, `SELECT id, name, position, public, sidebar FROM pages WHERE phone_of=0 ORDER BY owner != 0, position, id LIMIT 1`).
		Scan(&p.ID, &p.Name, &p.Position, &p.Public, &p.Sidebar)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

func (s *Store) CreatePage(ctx context.Context, p Page) (Page, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO pages(name, public, sidebar, look, owner, shared, position) VALUES(?,?,?,?,?,?, COALESCE((SELECT MAX(position)+1 FROM pages), 0))`,
		p.Name, p.Public, p.Sidebar, lookText(p.Look), p.Owner, sharedText(p.Shared))
	if err != nil {
		return Page{}, err
	}
	p.ID, _ = res.LastInsertId()
	err = s.db.QueryRowContext(ctx, `SELECT position FROM pages WHERE id=?`, p.ID).Scan(&p.Position)
	return p, err
}

// UpdatePage saves a page's name, visibility, side column and look. A
// phone version keeps its full page's visibility, and a full page passes
// its visibility on to its phone version.
func (s *Store) UpdatePage(ctx context.Context, p Page) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := affected(tx.ExecContext(ctx, `UPDATE pages SET name=?, public=?, sidebar=?, look=?, owner=?, shared=? WHERE id=?`, p.Name, p.Public, p.Sidebar, lookText(p.Look), p.Owner, sharedText(p.Shared), p.ID)); err != nil {
		return err
	}
	if err := followFullPage(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// followFullPage gives every phone version its full page's visibility.
func followFullPage(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `UPDATE pages SET (public, owner, shared) = (SELECT f.public, f.owner, f.shared FROM pages AS f WHERE f.id=pages.phone_of)
		WHERE phone_of!=0 AND phone_of IN (SELECT id FROM pages)`)
	return err
}

// ErrLastPage is returned when deleting the only page.
var ErrLastPage = errors.New("the last page can't be deleted")

// DeletePage removes a page with its groups and apps.
func (s *Store) DeletePage(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	// the shared dashboard keeps at least one page; users' own pages can all go
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pages WHERE owner=0 AND phone_of=0 OR id=?`, id).Scan(&n); err != nil {
		return err
	}
	var owner int64
	_ = tx.QueryRowContext(ctx, `SELECT owner FROM pages WHERE id=?`, id).Scan(&owner)
	if n <= 1 && owner == 0 {
		return ErrLastPage
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM groups WHERE page_id=?`, id); err != nil {
		return err
	}
	// its phone version goes with it
	if _, err := tx.ExecContext(ctx, `DELETE FROM pages WHERE phone_of=? AND phone_of!=0`, id); err != nil {
		return err
	}
	if err := affected(tx.ExecContext(ctx, `DELETE FROM pages WHERE id=?`, id)); err != nil {
		return err
	}
	return tx.Commit()
}

// SetPageOrder puts the pages in the given order; the first is the home
// page. Phone versions always come right after their full page.
func (s *Store) SetPageOrder(ctx context.Context, ids []int64) error {
	phone := map[int64]int64{} // full page -> its phone version
	isPhone := map[int64]bool{}
	rows, err := s.db.QueryContext(ctx, `SELECT id, phone_of FROM pages WHERE phone_of!=0`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, of int64
		if err := rows.Scan(&id, &of); err != nil {
			rows.Close()
			return err
		}
		phone[of] = id
		isPhone[id] = true
	}
	rows.Close()
	var order []int64
	for _, id := range ids {
		if isPhone[id] {
			continue
		}
		order = append(order, id)
		if p, ok := phone[id]; ok {
			order = append(order, p)
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, id := range order {
		if _, err := tx.ExecContext(ctx, `UPDATE pages SET position=? WHERE id=?`, i, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DuplicatePage copies a page with its groups and apps (widgets placed on it
// show the same widget on both pages). The copy comes right after it.
func (s *Store) DuplicatePage(ctx context.Context, id int64, name string, owner int64) (Page, error) {
	groups, err := s.Layout(ctx)
	if err != nil {
		return Page{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Page{}, err
	}
	defer tx.Rollback()
	var src Page
	var look string
	if err := tx.QueryRowContext(ctx, `SELECT position, sidebar, look FROM pages WHERE id=?`, id).Scan(&src.Position, &src.Sidebar, &look); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Page{}, ErrNotFound
		}
		return Page{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE pages SET position=position+1 WHERE position>?`, src.Position); err != nil {
		return Page{}, err
	}
	// the copy looks the same
	// it starts private, belonging to whoever copied it (0: the shared dashboard)
	p := Page{Name: name, Position: src.Position + 1, Sidebar: src.Sidebar, Look: scanLook(look), Owner: owner, Shared: []string{}}
	res, err := tx.ExecContext(ctx, `INSERT INTO pages(name, position, public, sidebar, look, owner) VALUES(?,?,?,?,?,?)`, p.Name, p.Position, p.Public, p.Sidebar, look, owner)
	if err != nil {
		return Page{}, err
	}
	p.ID, _ = res.LastInsertId()
	var copyOf []Group
	for _, g := range groups {
		if g.PageID == id {
			copyOf = append(copyOf, g)
		}
	}
	if _, _, err := insertGroups(ctx, tx, p.ID, copyOf, 0); err != nil {
		return Page{}, err
	}
	return p, tx.Commit()
}

// ---- groups & tiles ----

func (s *Store) Layout(ctx context.Context) ([]Group, error) {
	groups := []Group{}
	rows, err := s.db.QueryContext(ctx, `SELECT id, page_id, name, position, layout FROM groups ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	idx := map[int64]int{}
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.ID, &g.PageID, &g.Name, &g.Position, &g.Layout); err != nil {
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
	rows, err := s.db.QueryContext(ctx, `SELECT id, group_id, name, url, icon, description, status_url, position, new_tab, ping, size, widget, private, hide_down, css
		FROM tiles ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Tile
	for rows.Next() {
		var t Tile
		if err := rows.Scan(&t.ID, &t.GroupID, &t.Name, &t.URL, &t.Icon, &t.Description, &t.StatusURL, &t.Position, &t.NewTab, &t.Ping, &t.Size, &t.Widget, &t.Private, &t.HideDown, &t.CSS); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) CreateGroup(ctx context.Context, pageID int64, name string) (Group, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO groups(page_id, name, position) VALUES(?, ?, COALESCE((SELECT MAX(position)+1 FROM groups), 0))`, pageID, name)
	if err != nil {
		return Group{}, err
	}
	id, _ := res.LastInsertId()
	g := Group{ID: id, PageID: pageID, Name: name, Tiles: []Tile{}}
	err = s.db.QueryRowContext(ctx, `SELECT position FROM groups WHERE id=?`, id).Scan(&g.Position)
	return g, err
}

func (s *Store) RenameGroup(ctx context.Context, id int64, name string) error {
	return affected(s.db.ExecContext(ctx, `UPDATE groups SET name=? WHERE id=?`, name, id))
}

func (s *Store) SetGroupLayout(ctx context.Context, id int64, layout string) error {
	if !GroupLayout(layout) {
		return fmt.Errorf("unknown layout %q", layout)
	}
	return affected(s.db.ExecContext(ctx, `UPDATE groups SET layout=? WHERE id=?`, layout, id))
}

// MoveGroup puts a group, with its apps, last on another page.
func (s *Store) MoveGroup(ctx context.Context, id, pageID int64) error {
	return affected(s.db.ExecContext(ctx, `UPDATE groups SET page_id=?, position=COALESCE((SELECT MAX(position)+1 FROM groups), 0) WHERE id=?`, pageID, id))
}

func (s *Store) DeleteGroup(ctx context.Context, id int64) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM groups WHERE id=?`, id))
}

func (s *Store) CreateTile(ctx context.Context, t Tile) (Tile, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO tiles(group_id, name, url, icon, description, status_url, new_tab, ping, size, widget, private, hide_down, css, position)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?, COALESCE((SELECT MAX(position)+1 FROM tiles WHERE group_id=?), 0))`,
		t.GroupID, t.Name, t.URL, t.Icon, t.Description, t.StatusURL, t.NewTab, t.Ping, t.Size, t.Widget, t.Private, t.HideDown, t.CSS, t.GroupID)
	if err != nil {
		return Tile{}, err
	}
	t.ID, _ = res.LastInsertId()
	err = s.db.QueryRowContext(ctx, `SELECT position FROM tiles WHERE id=?`, t.ID).Scan(&t.Position)
	return t, err
}

func (s *Store) UpdateTile(ctx context.Context, t Tile) error {
	return affected(s.db.ExecContext(ctx, `UPDATE tiles SET group_id=?, name=?, url=?, icon=?, description=?, status_url=?, new_tab=?, ping=?, size=?, widget=?, private=?, hide_down=?, css=? WHERE id=?`,
		t.GroupID, t.Name, t.URL, t.Icon, t.Description, t.StatusURL, t.NewTab, t.Ping, t.Size, t.Widget, t.Private, t.HideDown, t.CSS, t.ID))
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

// ReplaceLayout wipes pages, groups and tiles and inserts the given ones
// (used by JSON restore). Groups refer to pages by the ids in pages; with no
// pages (backups from before pages) everything goes on a public Home page.
func (s *Store) ReplaceLayout(ctx context.Context, pages []Page, groups []Group) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM tiles; DELETE FROM groups; DELETE FROM pages;`); err != nil {
		return err
	}
	if len(pages) == 0 {
		pages = []Page{{Name: "Home", Public: true, Sidebar: true}}
	}
	ids := map[int64]int64{}
	var first int64
	for i, p := range pages {
		res, err := tx.ExecContext(ctx, `INSERT INTO pages(name, position, public, sidebar, look, owner, shared) VALUES(?,?,?,?,?,?,?)`, p.Name, i, p.Public, p.Sidebar, lookText(p.Look), p.Owner, sharedText(p.Shared))
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		ids[p.ID] = id
		if i == 0 && p.PhoneOf == 0 {
			first = id
		}
	}
	if first == 0 {
		for _, p := range pages {
			if p.PhoneOf == 0 {
				first = ids[p.ID]
				break
			}
		}
	}
	byPage := map[int64][]Group{}
	var order []int64
	for _, g := range groups {
		pid, ok := ids[g.PageID]
		if !ok {
			pid = first
		}
		if _, seen := byPage[pid]; !seen {
			order = append(order, pid)
		}
		byPage[pid] = append(byPage[pid], g)
	}
	pos := 0
	gmap, tmap := map[int64]int64{}, map[int64]int64{}
	for _, pid := range order {
		gm, tm, err := insertGroups(ctx, tx, pid, byPage[pid], pos)
		if err != nil {
			return err
		}
		maps.Copy(gmap, gm)
		maps.Copy(tmap, tm)
		pos += len(byPage[pid])
	}
	// phone versions: their full page and arrangement with the new ids; a
	// phone version whose full page isn't in the backup becomes a page
	for _, p := range pages {
		if p.PhoneOf == 0 {
			continue
		}
		of, ok := ids[p.PhoneOf]
		if !ok || of == ids[p.ID] {
			continue
		}
		a := remapArrangement(p.Arrange, gmap, tmap)
		if a == nil {
			a = &Arrangement{Groups: []ArrangedGroup{}}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE pages SET phone_of=?, arrange=? WHERE id=?`, of, arrangeText(a), ids[p.ID]); err != nil {
			return err
		}
	}
	// one phone version per page, never of another phone version
	if _, err := tx.ExecContext(ctx, `UPDATE pages SET phone_of=0, arrange='' WHERE phone_of!=0 AND (
		phone_of IN (SELECT id FROM pages WHERE phone_of!=0) OR id NOT IN (SELECT MIN(id) FROM pages WHERE phone_of!=0 GROUP BY phone_of))`); err != nil {
		return err
	}
	if err := followFullPage(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// AppendGroups adds groups to a page after existing ones; a group on that
// page whose name already exists gets its tiles merged in.
func (s *Store) AppendGroups(ctx context.Context, pageID int64, groups []Group) (added int, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, g := range groups {
		var gid int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM groups WHERE page_id=? AND name=? COLLATE NOCASE`, pageID, g.Name).Scan(&gid)
		if errors.Is(err, sql.ErrNoRows) {
			res, err := tx.ExecContext(ctx, `INSERT INTO groups(page_id, name, position) VALUES(?, ?, COALESCE((SELECT MAX(position)+1 FROM groups), 0))`, pageID, g.Name)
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
			if _, err := tx.ExecContext(ctx, `INSERT INTO tiles(group_id, name, url, icon, description, status_url, new_tab, ping, size, private, hide_down, css, position)
				VALUES(?,?,?,?,?,?,?,?,?,?,?,?, COALESCE((SELECT MAX(position)+1 FROM tiles WHERE group_id=?), 0))`,
				gid, t.Name, t.URL, t.Icon, t.Description, t.StatusURL, t.NewTab, t.Ping, t.Size, t.Private, t.HideDown, t.CSS, gid); err != nil {
				return 0, err
			}
			added++
		}
	}
	return added, tx.Commit()
}

// insertGroups adds groups with their tiles to a page and returns their new
// ids by the ones they had.
func insertGroups(ctx context.Context, tx *sql.Tx, pageID int64, groups []Group, start int) (gmap, tmap map[int64]int64, err error) {
	gmap, tmap = map[int64]int64{}, map[int64]int64{}
	for gi, g := range groups {
		if !GroupLayout(g.Layout) {
			g.Layout = ""
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO groups(page_id, name, position, layout) VALUES(?,?,?,?)`, pageID, g.Name, start+gi, g.Layout)
		if err != nil {
			return nil, nil, err
		}
		gid, _ := res.LastInsertId()
		gmap[g.ID] = gid
		for ti, t := range g.Tiles {
			res, err := tx.ExecContext(ctx, `INSERT INTO tiles(group_id, name, url, icon, description, status_url, new_tab, ping, size, widget, private, hide_down, css, position)
				VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, gid, t.Name, t.URL, t.Icon, t.Description, t.StatusURL, t.NewTab, t.Ping, t.Size, t.Widget, t.Private, t.HideDown, t.CSS, ti)
			if err != nil {
				return nil, nil, err
			}
			tmap[t.ID], _ = res.LastInsertId()
		}
	}
	return gmap, tmap, nil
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

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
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
