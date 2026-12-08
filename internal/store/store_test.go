package store

import (
	"context"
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
