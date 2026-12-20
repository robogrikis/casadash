package store

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

func tileNames(g Arranged) []string {
	var out []string
	for _, t := range g.Tiles {
		out = append(out, t.Name)
	}
	return out
}

// A phone version shows its full page's own items (not copies) in its own
// order; items added later come last in their group.
func TestPhonePage(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	home, _ := s.HomePage(ctx)
	media, _ := s.CreatePage(ctx, Page{Name: "Media", Sidebar: true, Shared: []string{"all"}})
	g1, _ := s.CreateGroup(ctx, media.ID, "Watch")
	g2, _ := s.CreateGroup(ctx, media.ID, "Admin")
	a, _ := s.CreateTile(ctx, Tile{GroupID: g1.ID, Name: "A", URL: "http://192.168.1.x/a", Size: "2x1"})
	b, _ := s.CreateTile(ctx, Tile{GroupID: g1.ID, Name: "B", URL: "http://192.168.1.x/b"})
	c, _ := s.CreateTile(ctx, Tile{GroupID: g2.ID, Name: "C", URL: "http://192.168.1.x/c"})

	ph, err := s.CreatePhonePage(ctx, media.ID, "Media – phone")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreatePhonePage(ctx, media.ID, "again"); err != ErrHasPhone {
		t.Errorf("second phone version: %v", err)
	}
	if _, err := s.CreatePhonePage(ctx, ph.ID, "phone of phone"); err != ErrIsPhone {
		t.Errorf("phone version of a phone version: %v", err)
	}
	pages, _ := s.Pages(ctx)
	if len(pages) != 3 || pages[2].ID != ph.ID || pages[2].PhoneOf != media.ID || pages[2].Arrange == nil || !slices.Equal(pages[2].Shared, []string{"all"}) {
		t.Fatalf("pages: %+v", pages)
	}
	if h, _ := s.HomePage(ctx); h.ID != home.ID {
		t.Errorf("home page: %+v", h)
	}
	if got := len(pages[2].Arrange.Groups); got != 2 {
		t.Errorf("starts as the full page's layout: %+v", pages[2].Arrange)
	}

	// its own order, a hidden item, a phone size, C moved to the first group
	arr := Arrangement{
		Groups:       []ArrangedGroup{{GroupID: g2.ID, TileIDs: []int64{}}, {GroupID: g1.ID, TileIDs: []int64{c.ID, b.ID, a.ID, 999}}},
		Hidden:       []int64{b.ID, 998},
		HiddenGroups: []int64{g2.ID},
		Sizes:        map[string]string{itoa(a.ID): "1x1", "997": "2x1"},
	}
	groups, _ := s.Layout(ctx)
	clean := CleanArrangement(groups, media.ID, arr)
	if len(clean.Hidden) != 1 || len(clean.Sizes) != 1 || slices.Contains(clean.Groups[1].TileIDs, 999) {
		t.Errorf("clean keeps only the page's items: %+v", clean)
	}
	if err := s.SetArrangement(ctx, ph.ID, clean); err != nil {
		t.Fatal(err)
	}
	if err := s.SetArrangement(ctx, media.ID, clean); err != ErrNotFound {
		t.Errorf("a full page has no arrangement: %v", err)
	}
	// editing an app on the full page shows on the phone (same item)
	b.Name = "B2"
	if err := s.UpdateTile(ctx, b); err != nil {
		t.Fatal(err)
	}
	// added to the full page later: last in its own group, marked new
	d, _ := s.CreateTile(ctx, Tile{GroupID: g1.ID, Name: "D", URL: "http://192.168.1.x/d"})
	g3, _ := s.CreateGroup(ctx, media.ID, "Later")

	ph, _ = s.PhoneOf(ctx, media.ID)
	groups, _ = s.Layout(ctx)
	got := Arrange(groups, media.ID, ph.Arrange)
	if len(got) != 3 || got[0].ID != g2.ID || got[1].ID != g1.ID || got[2].ID != g3.ID || !got[2].New || !got[0].Hidden {
		t.Fatalf("groups: %+v", got)
	}
	if n := tileNames(got[1]); !slices.Equal(n, []string{"C", "B2", "A", "D"}) {
		t.Errorf("phone order: %v", n)
	}
	if !slices.Equal(got[1].NewTiles, []int64{d.ID}) || !slices.Equal(got[1].HiddenTiles, []int64{b.ID}) {
		t.Errorf("new %v hidden %v", got[1].NewTiles, got[1].HiddenTiles)
	}
	if got[1].Tiles[2].Size != "1x1" {
		t.Errorf("phone size: %q", got[1].Tiles[2].Size)
	}
	// the full page keeps its own order and sizes
	for _, g := range groups {
		if g.ID == g1.ID && (g.Tiles[0].Name != "A" || g.Tiles[0].Size != "2x1") {
			t.Errorf("full page changed: %+v", g.Tiles)
		}
	}

	// visibility follows the full page
	media.Public, media.Shared = true, []string{}
	if err := s.UpdatePage(ctx, media); err != nil {
		t.Fatal(err)
	}
	ph, _ = s.PhoneOf(ctx, media.ID)
	if !ph.Public || len(ph.Shared) != 0 {
		t.Errorf("phone visibility: %+v", ph)
	}
	ph.Public, ph.Owner, ph.Name = false, 5, "Phone"
	if err := s.UpdatePage(ctx, ph); err != nil {
		t.Fatal(err)
	}
	ph, _ = s.PhoneOf(ctx, media.ID)
	if !ph.Public || ph.Owner != 0 || ph.Name != "Phone" {
		t.Errorf("a phone version can't have its own visibility: %+v", ph)
	}

	// page order: the phone version stays right after its page
	if err := s.SetPageOrder(ctx, []int64{media.ID, ph.ID, home.ID}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPageOrder(ctx, []int64{ph.ID, home.ID, media.ID}); err != nil {
		t.Fatal(err)
	}
	pages, _ = s.Pages(ctx)
	if pages[0].ID != home.ID || pages[1].ID != media.ID || pages[2].ID != ph.ID {
		t.Errorf("order: %+v", pages)
	}

	// backup and restore: new ids, the link and the arrangement follow
	groups, _ = s.Layout(ctx)
	if err := s.ReplaceLayout(ctx, pages, groups); err != nil {
		t.Fatal(err)
	}
	pages, _ = s.Pages(ctx)
	groups, _ = s.Layout(ctx)
	if len(pages) != 3 || pages[2].PhoneOf != pages[1].ID || pages[2].ID == ph.ID {
		t.Fatalf("restored pages: %+v", pages)
	}
	got = Arrange(groups, pages[1].ID, pages[2].Arrange)
	if n := tileNames(got[1]); !slices.Equal(n, []string{"C", "B2", "A", "D"}) || len(got[1].HiddenTiles) != 1 || !got[0].Hidden {
		t.Errorf("restored phone order: %v %+v", n, got)
	}
	if h, _ := s.HomePage(ctx); h.ID != pages[0].ID {
		t.Errorf("home after restore: %+v", h)
	}

	// deleting the full page deletes its phone version; deleting only the
	// phone version leaves the page and its apps
	media, ph = pages[1], pages[2]
	if err := s.DeletePage(ctx, ph.ID); err != nil {
		t.Fatal(err)
	}
	groups, _ = s.Layout(ctx)
	if n := len(Arrange(groups, media.ID, nil)); n != 3 {
		t.Errorf("full page lost groups: %d", n)
	}
	ph, _ = s.CreatePhonePage(ctx, media.ID, "Media – phone")
	if err := s.DeletePage(ctx, media.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.PhoneOf(ctx, media.ID); ok {
		t.Error("phone version outlived its page")
	}
	// the last shared page can't go, even with a phone version
	home = pages[0]
	if _, err := s.CreatePhonePage(ctx, home.ID, "Home – phone"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeletePage(ctx, home.ID); err != ErrLastPage {
		t.Errorf("deleted the last page: %v", err)
	}
}

// Undo puts pages back with their own ids; a phone version whose page is
// gone goes too.
func TestPhonePageApplyLayout(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	media, _ := s.CreatePage(ctx, Page{Name: "Media"})
	ph, _ := s.CreatePhonePage(ctx, media.ID, "Media – phone")
	before, _ := s.Pages(ctx)
	if err := s.ApplyLayout(ctx, LayoutChange{DelPages: []int64{media.ID}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.PhoneOf(ctx, media.ID); ok {
		t.Error("phone version kept without its page")
	}
	if err := s.ApplyLayout(ctx, LayoutChange{Pages: before}); err != nil {
		t.Fatal(err)
	}
	got, ok := s.PhoneOf(ctx, media.ID)
	if !ok || got.ID != ph.ID || got.Arrange == nil {
		t.Errorf("undo: %+v", got)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
