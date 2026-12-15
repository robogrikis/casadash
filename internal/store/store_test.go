package store

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestLayoutOrderAndMerge(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a, _ := s.CreateGroup(ctx, 1, "A")
	b, _ := s.CreateGroup(ctx, 1, "B")
	t1, _ := s.CreateTile(ctx, Tile{GroupID: a.ID, Name: "one", URL: "http://1"})
	t2, _ := s.CreateTile(ctx, Tile{GroupID: a.ID, Name: "two", URL: "http://2"})

	// move "two" to group B, put B first
	if err := s.SetOrder(ctx, LayoutOrder{{GroupID: b.ID, TileIDs: []int64{t2.ID}}, {GroupID: a.ID, TileIDs: []int64{t1.ID}}}); err != nil {
		t.Fatal(err)
	}
	l, _ := s.Layout(ctx)
	if l[0].Name != "B" || len(l[0].Tiles) != 1 || l[0].Tiles[0].Name != "two" {
		t.Fatalf("order not applied: %+v", l)
	}

	// importing merges by group name and skips duplicates
	n, err := s.AppendGroups(ctx, 1, []Group{{Name: "a", Tiles: []Tile{{Name: "one", URL: "http://1"}, {Name: "three", URL: "http://3"}}}, {Name: "C"}})
	if err != nil || n != 1 {
		t.Fatalf("append: n=%d err=%v", n, err)
	}
	l, _ = s.Layout(ctx)
	if len(l) != 3 || len(l[1].Tiles) != 2 {
		t.Fatalf("merge wrong: %+v", l)
	}

	if err := s.DeleteGroup(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	tiles, _ := s.Tiles(ctx)
	if len(tiles) != 1 {
		t.Fatalf("cascade delete failed, %d tiles left", len(tiles))
	}

	// sessions belong to users; old ones (user 0) to the owner made from the old password
	if _, err := s.db.Exec(`INSERT INTO sessions(token, expires) VALUES('old', ?)`, 4102444800); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.SessionUser(ctx, "old"); ok {
		t.Fatal("a session without a user")
	}
	if err := s.MigrateOwner(ctx, "$2a$10$hash"); err != nil {
		t.Fatal(err)
	}
	if u, ok := s.SessionUser(ctx, "old"); !ok || u.Group != GroupOwner || u.Name != "admin" {
		t.Fatalf("old session: %+v %v", u, ok)
	}
	v, err := s.CreateUser(ctx, User{Name: "Kid", Group: GroupUser})
	if err != nil || v.Name != "kid" {
		t.Fatalf("%+v %v", v, err)
	}
	if _, err := s.CreateUser(ctx, User{Name: "KID", Group: GroupUser}); err != ErrNameTaken {
		t.Fatalf("duplicate name: %v", err)
	}
	tok, _ := s.NewSession(ctx, v.ID, 3600e9)
	if u, ok := s.SessionUser(ctx, tok); !ok || u.ID != v.ID {
		t.Fatal("session check")
	}
	if _, ok := s.SessionUser(ctx, "nope"); ok {
		t.Fatal("unknown session")
	}
	if err := s.DeleteUser(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.SessionUser(ctx, tok); ok {
		t.Fatal("deleted user still signed in")
	}
}

func TestSizesWidgetsAndMigration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "old.db")

	// a database made by v0.3 and older: no size/widget columns
	old, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`CREATE TABLE groups (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, position INTEGER NOT NULL DEFAULT 0);
		CREATE TABLE tiles (id INTEGER PRIMARY KEY AUTOINCREMENT, group_id INTEGER NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
			name TEXT NOT NULL, url TEXT NOT NULL DEFAULT '', icon TEXT NOT NULL DEFAULT '', description TEXT NOT NULL DEFAULT '',
			status_url TEXT NOT NULL DEFAULT '', position INTEGER NOT NULL DEFAULT 0, new_tab INTEGER NOT NULL DEFAULT 1, ping INTEGER NOT NULL DEFAULT 1);
		INSERT INTO groups(name) VALUES('Old');
		INSERT INTO tiles(group_id, name, url) VALUES(1, 'legacy', 'http://192.168.1.10');`); err != nil {
		t.Fatal(err)
	}
	old.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	l, _ := s.Layout(ctx)
	if len(l) != 1 || len(l[0].Tiles) != 1 || l[0].Tiles[0].Size != "" {
		t.Fatalf("migrated layout wrong: %+v", l)
	}
	pages, _ := s.Pages(ctx)
	if len(pages) != 1 || pages[0].Name != "Home" || !pages[0].Public || !pages[0].Sidebar || l[0].PageID != pages[0].ID || l[0].Tiles[0].Private {
		t.Fatalf("old dashboard not moved to a public Home page: %+v %+v", pages, l)
	}

	w, err := s.CreateTile(ctx, Tile{GroupID: 1, Widget: "plugin:wabc", Size: "2x2"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetTileSize(ctx, l[0].Tiles[0].ID, "2x1"); err != nil {
		t.Fatal(err)
	}
	tiles, _ := s.Tiles(ctx)
	if tiles[0].Size != "2x1" || tiles[1].Widget != "plugin:wabc" || tiles[1].Size != "2x2" {
		t.Fatalf("sizes/widgets not stored: %+v", tiles)
	}
	if err := s.DeleteWidgetTiles(ctx, "plugin:wabc"); err != nil {
		t.Fatal(err)
	}
	tiles, _ = s.Tiles(ctx)
	if len(tiles) != 1 || tiles[0].ID == w.ID {
		t.Fatalf("widget tile not removed: %+v", tiles)
	}
	// reopening must not try to add the columns again
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
}

func TestPages(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	home, _ := s.HomePage(ctx)
	if err := s.DeletePage(ctx, home.ID); err != ErrLastPage {
		t.Fatalf("deleted the last page: %v", err)
	}
	media, _ := s.CreatePage(ctx, Page{Name: "Media", Sidebar: true})
	g, _ := s.CreateGroup(ctx, media.ID, "Watch")
	s.CreateTile(ctx, Tile{GroupID: g.ID, Name: "Jellyfin", URL: "http://192.168.1.x:8096", Private: true})
	s.CreateTile(ctx, Tile{GroupID: g.ID, Widget: "plugin:w1", Size: "2x2"})
	s.CreateGroup(ctx, home.ID, "Infra")

	cp, err := s.DuplicatePage(ctx, media.ID, "Media copy", 0)
	if err != nil {
		t.Fatal(err)
	}
	pages, _ := s.Pages(ctx)
	if len(pages) != 3 || pages[0].ID != home.ID || pages[1].ID != media.ID || pages[2].ID != cp.ID || pages[2].Public {
		t.Fatalf("pages: %+v", pages)
	}
	l, _ := s.Layout(ctx)
	var copied []Group
	for _, g := range l {
		if g.PageID == cp.ID {
			copied = append(copied, g)
		}
	}
	if len(copied) != 1 || copied[0].Name != "Watch" || len(copied[0].Tiles) != 2 || !copied[0].Tiles[0].Private || copied[0].Tiles[1].Widget != "plugin:w1" {
		t.Fatalf("copy: %+v", copied)
	}

	// importing into a page merges only with that page's groups
	if _, err := s.AppendGroups(ctx, home.ID, []Group{{Name: "Watch", Tiles: []Tile{{Name: "x", URL: "http://x"}}}}); err != nil {
		t.Fatal(err)
	}
	l, _ = s.Layout(ctx)
	n := 0
	for _, g := range l {
		if g.Name == "Watch" {
			n++
		}
	}
	if n != 3 {
		t.Fatalf("import merged across pages: %d Watch groups", n)
	}

	if err := s.SetPageOrder(ctx, []int64{media.ID, home.ID, cp.ID}); err != nil {
		t.Fatal(err)
	}
	if h, _ := s.HomePage(ctx); h.ID != media.ID {
		t.Fatalf("home after reorder: %+v", h)
	}
	if err := s.DeletePage(ctx, cp.ID); err != nil {
		t.Fatal(err)
	}
	if tiles, _ := s.Tiles(ctx); len(tiles) != 3 {
		t.Fatalf("page delete left %d tiles", len(tiles))
	}

	// restore keeps pages; groups of unknown pages land on the first
	err = s.ReplaceLayout(ctx, []Page{{ID: 7, Name: "A", Public: true}, {ID: 9, Name: "B"}},
		[]Group{{PageID: 9, Name: "g9"}, {PageID: 7, Name: "g7"}, {PageID: 42, Name: "lost"}})
	if err != nil {
		t.Fatal(err)
	}
	pages, _ = s.Pages(ctx)
	l, _ = s.Layout(ctx)
	byName := map[string]int64{}
	for _, g := range l {
		byName[g.Name] = g.PageID
	}
	if len(pages) != 2 || pages[0].Name != "A" || byName["g7"] != pages[0].ID || byName["g9"] != pages[1].ID || byName["lost"] != pages[0].ID {
		t.Fatalf("restore: %+v %+v", pages, l)
	}
	// a backup from before pages
	if err := s.ReplaceLayout(ctx, nil, []Group{{Name: "old"}}); err != nil {
		t.Fatal(err)
	}
	if pages, _ = s.Pages(ctx); len(pages) != 1 || !pages[0].Public {
		t.Fatalf("old restore: %+v", pages)
	}
}

func TestUnshareOnDelete(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	u, err := s.CreateUser(ctx, User{Name: "kid", Group: GroupUser})
	if err != nil {
		t.Fatal(err)
	}
	g, err := s.SaveCustomGroup(ctx, CustomGroup{Name: "Family", Perms: []string{"own_pages"}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.CreatePage(ctx, Page{Name: "Shared"})
	if err != nil {
		t.Fatal(err)
	}
	p.Shared = []string{fmt.Sprintf("u:%d", u.ID), "g:" + g.ID, "u:99", "all"}
	if err := s.UpdatePage(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUser(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteCustomGroup(ctx, g.ID); err != nil {
		t.Fatal(err)
	}
	pages, _ := s.Pages(ctx)
	for _, pg := range pages {
		if pg.ID == p.ID && strings.Join(pg.Shared, " ") != "u:99 all" {
			t.Errorf("shared after deletes: %q", pg.Shared)
		}
	}
}
