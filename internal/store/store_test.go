package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestLayoutOrderAndMerge(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a, _ := s.CreateGroup(ctx, "A")
	b, _ := s.CreateGroup(ctx, "B")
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
	n, err := s.AppendGroups(ctx, []Group{{Name: "a", Tiles: []Tile{{Name: "one", URL: "http://1"}, {Name: "three", URL: "http://3"}}}, {Name: "C"}})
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

	tok, _ := s.NewSession(ctx, 3600e9)
	if !s.ValidSession(ctx, tok) || s.ValidSession(ctx, "nope") {
		t.Fatal("session check")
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
