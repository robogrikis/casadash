package store

// Change history: one entry per set of changes ("thing that happened"), with
// what each touched before and after, so it can be undone; and restore
// points, snapshots of the whole dashboard before risky changes. Neither is
// in backups. Secrets never get here: the API strips them first.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

const historySchema = `
CREATE TABLE IF NOT EXISTS history (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	at INTEGER NOT NULL,
	actor TEXT NOT NULL,
	source TEXT NOT NULL,
	batch TEXT NOT NULL DEFAULT '',
	summary TEXT NOT NULL,
	changes TEXT NOT NULL,
	undoable INTEGER NOT NULL DEFAULT 1,
	undone_by INTEGER NOT NULL DEFAULT 0,
	undoes INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS restore_points (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	at INTEGER NOT NULL,
	reason TEXT NOT NULL,
	snapshot TEXT NOT NULL
);
`

// HistoryEntry is one set of changes. Changes is JSON the API layer reads.
type HistoryEntry struct {
	ID       int64           `json:"id"`
	At       time.Time       `json:"at"`
	Actor    string          `json:"actor"`  // the user's name ("you" before 0.19: the owner), or an API token's name
	UserID   int64           `json:"-"`      // the signed-in user who made it (0: older entries, CasaDash itself or a token)
	Source   string          `json:"source"` // browser, mcp, undo, restore
	Batch    string          `json:"-"`
	Summary  string          `json:"summary"`
	Changes  json.RawMessage `json:"-"`
	Undoable bool            `json:"undoable"`
	UndoneBy int64           `json:"undoneBy,omitempty"`
	Undoes   int64           `json:"undoes,omitempty"`
}

// RestorePoint is a snapshot of the dashboard; Snapshot is JSON.
type RestorePoint struct {
	ID       int64           `json:"id"`
	At       time.Time       `json:"at"`
	Reason   string          `json:"reason"`
	Snapshot json.RawMessage `json:"-"`
}

const historyCols = `id, at, actor, user_id, source, batch, summary, changes, undoable, undone_by, undoes`

func scanEntry(sc interface{ Scan(...any) error }) (HistoryEntry, error) {
	var e HistoryEntry
	var at int64
	var ch string
	err := sc.Scan(&e.ID, &at, &e.Actor, &e.UserID, &e.Source, &e.Batch, &e.Summary, &ch, &e.Undoable, &e.UndoneBy, &e.Undoes)
	e.At, e.Changes = time.Unix(at, 0).UTC(), json.RawMessage(ch)
	return e, err
}

func (s *Store) AddHistory(ctx context.Context, e HistoryEntry) (HistoryEntry, error) {
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO history(at, actor, user_id, source, batch, summary, changes, undoable, undoes) VALUES(?,?,?,?,?,?,?,?,?)`,
		e.At.Unix(), e.Actor, e.UserID, e.Source, e.Batch, e.Summary, string(e.Changes), e.Undoable, e.Undoes)
	if err != nil {
		return e, err
	}
	e.ID, _ = res.LastInsertId()
	return e, nil
}

// UpdateHistory rewrites an entry's summary and changes (batches grow).
func (s *Store) UpdateHistory(ctx context.Context, e HistoryEntry) error {
	return affected(s.db.ExecContext(ctx, `UPDATE history SET at=?, summary=?, changes=?, undoable=? WHERE id=?`,
		e.At.Unix(), e.Summary, string(e.Changes), e.Undoable, e.ID))
}

func (s *Store) DeleteHistory(ctx context.Context, id int64) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM history WHERE id=?`, id))
}

// MarkUndone records that entry id was undone by entry by.
func (s *Store) MarkUndone(ctx context.Context, id, by int64) error {
	return affected(s.db.ExecContext(ctx, `UPDATE history SET undone_by=? WHERE id=?`, by, id))
}

func (s *Store) HistoryEntry(ctx context.Context, id int64) (HistoryEntry, error) {
	e, err := scanEntry(s.db.QueryRowContext(ctx, `SELECT `+historyCols+` FROM history WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return e, ErrNotFound
	}
	return e, err
}

// History lists entries newest first: up to limit, older than before (0: all).
func (s *Store) History(ctx context.Context, before int64, limit int) ([]HistoryEntry, error) {
	if before <= 0 {
		before = 1 << 62
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+historyCols+` FROM history WHERE id<? ORDER BY id DESC LIMIT ?`, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HistoryEntry{}
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// HistoryAfter lists entries newer than id, oldest first.
func (s *Store) HistoryAfter(ctx context.Context, id int64) ([]HistoryEntry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+historyCols+` FROM history WHERE id>? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HistoryEntry
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) AddRestorePoint(ctx context.Context, reason string, snapshot []byte) (RestorePoint, error) {
	p := RestorePoint{At: time.Now().UTC(), Reason: reason, Snapshot: snapshot}
	res, err := s.db.ExecContext(ctx, `INSERT INTO restore_points(at, reason, snapshot) VALUES(?,?,?)`, p.At.Unix(), reason, string(snapshot))
	if err != nil {
		return p, err
	}
	p.ID, _ = res.LastInsertId()
	return p, nil
}

// RestorePoints lists restore points newest first, without their snapshots.
func (s *Store) RestorePoints(ctx context.Context) ([]RestorePoint, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, at, reason FROM restore_points ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RestorePoint{}
	for rows.Next() {
		var p RestorePoint
		var at int64
		if err := rows.Scan(&p.ID, &at, &p.Reason); err != nil {
			return nil, err
		}
		p.At = time.Unix(at, 0).UTC()
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) RestorePoint(ctx context.Context, id int64) (RestorePoint, error) {
	var p RestorePoint
	var at int64
	var snap string
	err := s.db.QueryRowContext(ctx, `SELECT id, at, reason, snapshot FROM restore_points WHERE id=?`, id).Scan(&p.ID, &at, &p.Reason, &snap)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	p.At, p.Snapshot = time.Unix(at, 0).UTC(), json.RawMessage(snap)
	return p, err
}

// PruneHistory drops entries older than keep and beyond maxEntries, and
// restore points older than keepPoints and beyond maxPoints.
func (s *Store) PruneHistory(ctx context.Context, keep time.Duration, maxEntries int, keepPoints time.Duration, maxPoints int) error {
	now := time.Now()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM history WHERE at<?`, []any{now.Add(-keep).Unix()}},
		{`DELETE FROM history WHERE id NOT IN (SELECT id FROM history ORDER BY id DESC LIMIT ?)`, []any{maxEntries}},
		{`DELETE FROM restore_points WHERE at<?`, []any{now.Add(-keepPoints).Unix()}},
		{`DELETE FROM restore_points WHERE id NOT IN (SELECT id FROM restore_points ORDER BY id DESC LIMIT ?)`, []any{maxPoints}},
	} {
		if _, err := s.db.ExecContext(ctx, q.sql, q.args...); err != nil {
			return err
		}
	}
	return nil
}

// LayoutChange puts pages, groups and tiles back as they were, with their
// own ids, and deletes others, in one transaction.
type LayoutChange struct {
	Pages                         []Page
	Groups                        []Group
	Tiles                         []Tile
	DelPages, DelGroups, DelTiles []int64
}

func (s *Store) ApplyLayout(ctx context.Context, c LayoutChange) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	exec := func(q string, args ...any) error {
		_, err := tx.ExecContext(ctx, q, args...)
		return err
	}
	// upserts, never INSERT OR REPLACE: replacing a group would delete its
	// tiles (ON DELETE CASCADE)
	for _, p := range c.Pages {
		if err := exec(`INSERT INTO pages(id, name, position, public, sidebar, look, owner, shared, phone_of, arrange) VALUES(?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(id) DO UPDATE SET name=excluded.name, position=excluded.position, public=excluded.public, sidebar=excluded.sidebar, look=excluded.look,
			owner=excluded.owner, shared=excluded.shared, phone_of=excluded.phone_of, arrange=excluded.arrange`,
			p.ID, p.Name, p.Position, p.Public, p.Sidebar, lookText(p.Look), p.Owner, sharedText(p.Shared), p.PhoneOf, arrangeText(p.Arrange)); err != nil {
			return err
		}
	}
	for _, g := range c.Groups {
		if !GroupLayout(g.Layout) {
			g.Layout = ""
		}
		if err := exec(`INSERT INTO groups(id, page_id, name, position, layout) VALUES(?,?,?,?,?)
			ON CONFLICT(id) DO UPDATE SET page_id=excluded.page_id, name=excluded.name, position=excluded.position, layout=excluded.layout`,
			g.ID, g.PageID, g.Name, g.Position, g.Layout); err != nil {
			return err
		}
	}
	for _, t := range c.Tiles {
		if err := exec(`INSERT INTO tiles(id, group_id, name, url, icon, description, status_url, position, new_tab, ping, size, widget, private, hide_down, css)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(id) DO UPDATE SET group_id=excluded.group_id, name=excluded.name, url=excluded.url, icon=excluded.icon,
			description=excluded.description, status_url=excluded.status_url, position=excluded.position, new_tab=excluded.new_tab,
			ping=excluded.ping, size=excluded.size, widget=excluded.widget, private=excluded.private, hide_down=excluded.hide_down, css=excluded.css`,
			t.ID, t.GroupID, t.Name, t.URL, t.Icon, t.Description, t.StatusURL, t.Position, t.NewTab, t.Ping, t.Size, t.Widget, t.Private, t.HideDown, t.CSS); err != nil {
			return err
		}
	}
	for _, id := range c.DelTiles {
		if err := exec(`DELETE FROM tiles WHERE id=?`, id); err != nil {
			return err
		}
	}
	for _, id := range c.DelGroups {
		if err := exec(`DELETE FROM groups WHERE id=?`, id); err != nil {
			return err
		}
	}
	for _, id := range c.DelPages {
		if err := exec(`DELETE FROM pages WHERE id=?`, id); err != nil {
			return err
		}
	}
	// a phone version whose full page is gone goes too
	if err := exec(`DELETE FROM pages WHERE phone_of!=0 AND phone_of NOT IN (SELECT id FROM pages)`); err != nil {
		return err
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pages`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrLastPage
	}
	return tx.Commit()
}

// Groups lists groups without their tiles.
func (s *Store) Groups(ctx context.Context) ([]Group, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, page_id, name, position, layout FROM groups ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Group
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.ID, &g.PageID, &g.Name, &g.Position, &g.Layout); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}
