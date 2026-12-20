package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
)

// A phone version of a page ("A – phone") is a page of its own with
// PhoneOf set to the full page. It has no groups or apps of its own: it
// shows the full page's groups and apps (the same items, so editing an app
// changes both) in its own Arrangement. Its visibility (owner, public,
// sharing) always follows the full page.

// Arrangement is how a phone version lays out its full page's items.
// Items it doesn't list (added to the full page later) follow at the end
// of their own group; ids that no longer exist on the full page are ignored.
type Arrangement struct {
	// Groups in order, each with its apps and widgets in order. An item
	// may be listed under another group than its own (moved on the phone).
	Groups []ArrangedGroup `json:"groups"`
	// Hidden: apps and widgets (tile ids) not shown on the phone.
	Hidden []int64 `json:"hidden,omitempty"`
	// HiddenGroups: whole groups not shown on the phone.
	HiddenGroups []int64 `json:"hiddenGroups,omitempty"`
	// Folded: groups that start folded on the phone.
	Folded []int64 `json:"folded,omitempty"`
	// Sizes: the phone's own size of an item ("2x1": an app two columns wide).
	Sizes map[string]string `json:"sizes,omitempty"`
}

// ArrangedGroup is one group of an Arrangement.
type ArrangedGroup struct {
	GroupID int64   `json:"groupId"`
	TileIDs []int64 `json:"tileIds"`
}

// Errors from CreatePhonePage.
var (
	ErrIsPhone  = errors.New("this is a phone version already")
	ErrHasPhone = errors.New("this page has a phone version already")
)

func arrangeText(a *Arrangement) string {
	if a == nil {
		return ""
	}
	b, _ := json.Marshal(a)
	return string(b)
}

func scanArrange(s string) *Arrangement {
	if s == "" {
		return nil
	}
	var a Arrangement
	if json.Unmarshal([]byte(s), &a) != nil {
		return &Arrangement{}
	}
	return &a
}

// ArrangementOf is the arrangement a full page has now (its groups and
// items in their own order): where a new phone version starts.
func ArrangementOf(groups []Group, pageID int64) Arrangement {
	a := Arrangement{Groups: []ArrangedGroup{}}
	for _, g := range groups {
		if g.PageID != pageID {
			continue
		}
		ag := ArrangedGroup{GroupID: g.ID, TileIDs: []int64{}}
		for _, t := range g.Tiles {
			ag.TileIDs = append(ag.TileIDs, t.ID)
		}
		a.Groups = append(a.Groups, ag)
	}
	return a
}

// Arranged is one group as a phone version shows it.
type Arranged struct {
	Group
	Hidden bool `json:"hidden,omitempty"`
	Folded bool `json:"folded,omitempty"`
	// New: the group isn't in the arrangement yet (added to the full page later)
	New bool `json:"new,omitempty"`
	// HiddenTiles and NewTiles: ids of its items hidden on the phone, and
	// of items not placed on the phone yet.
	HiddenTiles []int64 `json:"hiddenTiles,omitempty"`
	NewTiles    []int64 `json:"newTiles,omitempty"`
}

// Arrange applies a phone version's arrangement to the full page's groups
// (the groups of pageID among groups, with their tiles). Hidden items stay
// in the result, marked, so callers decide whether to show them. The web
// UI does the same in web/src/lib/phone.ts; keep them in step.
func Arrange(groups []Group, pageID int64, a *Arrangement) []Arranged {
	if a == nil {
		a = &Arrangement{}
	}
	var own []Group
	tiles := map[int64]Tile{}
	for _, g := range groups {
		if g.PageID == pageID {
			own = append(own, g)
			for _, t := range g.Tiles {
				tiles[t.ID] = t
			}
		}
	}
	size := func(t Tile) Tile {
		if s, ok := a.Sizes[strconv.FormatInt(t.ID, 10)]; ok {
			t.Size = s
		}
		return t
	}
	placed := map[int64]bool{}
	seen := map[int64]bool{}
	out := []Arranged{}
	idx := map[int64]int{}
	mark := func(g Group, isNew bool) {
		ar := Arranged{Group: g, New: isNew, Hidden: slices.Contains(a.HiddenGroups, g.ID), Folded: slices.Contains(a.Folded, g.ID)}
		ar.Tiles = []Tile{}
		idx[g.ID] = len(out)
		out = append(out, ar)
	}
	byID := map[int64]Group{}
	for _, g := range own {
		byID[g.ID] = g
	}
	for _, ag := range a.Groups {
		g, ok := byID[ag.GroupID]
		if !ok || seen[g.ID] {
			continue
		}
		seen[g.ID] = true
		mark(g, false)
		for _, id := range ag.TileIDs {
			t, ok := tiles[id]
			if !ok || placed[id] {
				continue
			}
			placed[id] = true
			out[idx[g.ID]].Tiles = append(out[idx[g.ID]].Tiles, size(t))
		}
	}
	for _, g := range own {
		if !seen[g.ID] {
			seen[g.ID] = true
			mark(g, true)
		}
	}
	// what the arrangement doesn't place yet: last in its own group
	for _, g := range own {
		for _, t := range g.Tiles {
			if placed[t.ID] {
				continue
			}
			i := idx[g.ID]
			out[i].Tiles = append(out[i].Tiles, size(t))
			out[i].NewTiles = append(out[i].NewTiles, t.ID)
		}
	}
	for i := range out {
		for _, t := range out[i].Tiles {
			if slices.Contains(a.Hidden, t.ID) {
				out[i].HiddenTiles = append(out[i].HiddenTiles, t.ID)
			}
		}
	}
	return out
}

// CleanArrangement keeps only what refers to the full page's groups and
// items, each once.
func CleanArrangement(groups []Group, pageID int64, a Arrangement) Arrangement {
	gs := map[int64]bool{}
	ts := map[int64]bool{}
	for _, g := range groups {
		if g.PageID == pageID {
			gs[g.ID] = true
			for _, t := range g.Tiles {
				ts[t.ID] = true
			}
		}
	}
	out := Arrangement{Groups: []ArrangedGroup{}}
	seenG, seenT := map[int64]bool{}, map[int64]bool{}
	for _, ag := range a.Groups {
		if !gs[ag.GroupID] || seenG[ag.GroupID] {
			continue
		}
		seenG[ag.GroupID] = true
		c := ArrangedGroup{GroupID: ag.GroupID, TileIDs: []int64{}}
		for _, id := range ag.TileIDs {
			if ts[id] && !seenT[id] {
				seenT[id] = true
				c.TileIDs = append(c.TileIDs, id)
			}
		}
		out.Groups = append(out.Groups, c)
	}
	keep := func(ids []int64, ok map[int64]bool) []int64 {
		var r []int64
		for _, id := range ids {
			if ok[id] && !slices.Contains(r, id) {
				r = append(r, id)
			}
		}
		return r
	}
	out.Hidden = keep(a.Hidden, ts)
	out.HiddenGroups = keep(a.HiddenGroups, gs)
	out.Folded = keep(a.Folded, gs)
	for k, v := range a.Sizes {
		id, err := strconv.ParseInt(k, 10, 64)
		if err == nil && ts[id] && v != "" {
			if out.Sizes == nil {
				out.Sizes = map[string]string{}
			}
			out.Sizes[k] = v
		}
	}
	return out
}

// PhoneOf returns the phone version of a page, if it has one.
func (s *Store) PhoneOf(ctx context.Context, pageID int64) (Page, bool) {
	pages, err := s.Pages(ctx)
	if err != nil {
		return Page{}, false
	}
	for _, p := range pages {
		if p.PhoneOf == pageID {
			return p, true
		}
	}
	return Page{}, false
}

// CreatePhonePage makes the phone version of a page: named name, with the
// full page's visibility and side column, arranged as the full page is now.
func (s *Store) CreatePhonePage(ctx context.Context, of int64, name string) (Page, error) {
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
	var shared string
	if err := tx.QueryRowContext(ctx, `SELECT id, position, public, sidebar, owner, shared, phone_of FROM pages WHERE id=?`, of).
		Scan(&src.ID, &src.Position, &src.Public, &src.Sidebar, &src.Owner, &shared, &src.PhoneOf); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Page{}, ErrNotFound
		}
		return Page{}, err
	}
	if src.PhoneOf != 0 {
		return Page{}, ErrIsPhone
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pages WHERE phone_of=?`, of).Scan(&n); err != nil {
		return Page{}, err
	}
	if n > 0 {
		return Page{}, ErrHasPhone
	}
	a := ArrangementOf(groups, of)
	// last, so no other page moves (page tabs leave phone versions out, and
	// SetPageOrder puts them after their full page)
	p := Page{Name: name, Public: src.Public, Sidebar: src.Sidebar, Owner: src.Owner, Shared: scanShared(shared), PhoneOf: of, Arrange: &a}
	res, err := tx.ExecContext(ctx, `INSERT INTO pages(name, position, public, sidebar, owner, shared, phone_of, arrange) VALUES(?, COALESCE((SELECT MAX(position)+1 FROM pages), 0),?,?,?,?,?,?)`,
		p.Name, p.Public, p.Sidebar, p.Owner, shared, of, arrangeText(&a))
	if err != nil {
		return Page{}, fmt.Errorf("adding the phone version: %w", err)
	}
	p.ID, _ = res.LastInsertId()
	if err := tx.QueryRowContext(ctx, `SELECT position FROM pages WHERE id=?`, p.ID).Scan(&p.Position); err != nil {
		return Page{}, err
	}
	return p, tx.Commit()
}

// SetArrangement saves a phone version's arrangement (callers clean it
// with CleanArrangement first).
func (s *Store) SetArrangement(ctx context.Context, id int64, a Arrangement) error {
	return affected(s.db.ExecContext(ctx, `UPDATE pages SET arrange=? WHERE id=? AND phone_of!=0`, arrangeText(&a), id))
}

// remapArrangement rewrites an arrangement's ids after they were given new
// ones (restoring a backup).
func remapArrangement(a *Arrangement, groups, tiles map[int64]int64) *Arrangement {
	if a == nil {
		return nil
	}
	ids := func(in []int64, m map[int64]int64) []int64 {
		var out []int64
		for _, id := range in {
			if n, ok := m[id]; ok {
				out = append(out, n)
			}
		}
		return out
	}
	out := &Arrangement{Groups: []ArrangedGroup{}}
	for _, ag := range a.Groups {
		if g, ok := groups[ag.GroupID]; ok {
			t := ids(ag.TileIDs, tiles)
			if t == nil {
				t = []int64{}
			}
			out.Groups = append(out.Groups, ArrangedGroup{GroupID: g, TileIDs: t})
		}
	}
	out.Hidden = ids(a.Hidden, tiles)
	out.HiddenGroups = ids(a.HiddenGroups, groups)
	out.Folded = ids(a.Folded, groups)
	for k, v := range a.Sizes {
		old, _ := strconv.ParseInt(k, 10, 64)
		if n, ok := tiles[old]; ok {
			if out.Sizes == nil {
				out.Sizes = map[string]string{}
			}
			out.Sizes[strconv.FormatInt(n, 10)] = v
		}
	}
	return out
}
