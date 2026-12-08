package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/robogrikis/casadash/internal/store"
)

// Visitors who aren't logged in see public pages only, without private
// apps, and only widgets that are public and shown on a public page.
func TestVisitorSeesOnlyPublic(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(feedXML)) }))
	defer feed.Close()
	if code, _ := call(t, s.handlePluginInstall, "POST", "/", map[string]string{"id": "rss"}); code != 200 {
		t.Fatal("install rss")
	}
	widget := func(title string, private bool) string {
		_, w := call(t, s.handleWidgetCreate, "POST", "/", map[string]any{"plugin": "rss", "title": title, "private": private, "settings": map[string]any{"url": feed.URL}})
		return w["id"].(string)
	}
	side, placedPrivatePage, hidden := widget("side", false), widget("media", false), widget("hidden", true)

	home, _ := s.store.HomePage(ctx)
	code, media := call(t, s.handleCreatePage, "POST", "/", map[string]any{"name": "Media"})
	if code != 201 || media["public"] != false {
		t.Fatalf("new page must start private: %d %v", code, media)
	}
	mediaID := int64(media["id"].(float64))
	hg, _ := s.store.CreateGroup(ctx, home.ID, "Home apps")
	mg, _ := s.store.CreateGroup(ctx, mediaID, "Media apps")
	open, _ := s.store.CreateTile(ctx, store.Tile{GroupID: hg.ID, Name: "Open", URL: "http://192.168.1.x"})
	priv, _ := s.store.CreateTile(ctx, store.Tile{GroupID: hg.ID, Name: "Router", URL: "http://192.168.1.x", Private: true})
	onMedia, _ := s.store.CreateTile(ctx, store.Tile{GroupID: mg.ID, Name: "Jellyfin", URL: "http://192.168.1.x"})
	s.store.CreateTile(ctx, store.Tile{GroupID: mg.ID, Widget: "plugin:" + placedPrivatePage, Size: "2x2"})

	_, st := call(t, s.handleState, "GET", "/", nil)
	if pages := st["pages"].([]any); len(pages) != 1 {
		t.Errorf("visitor pages: %v", pages)
	}
	groups := st["groups"].([]any)
	if len(groups) != 1 || len(groups[0].(map[string]any)["tiles"].([]any)) != 1 {
		t.Errorf("visitor groups: %v", groups)
	}
	ws := st["widgets"].([]any)
	if len(ws) != 1 || ws[0].(map[string]any)["id"] != side {
		t.Errorf("visitor widgets: %v", ws)
	}
	v := s.visitorView(httptest.NewRequest("GET", "/", nil))
	if !v.tile(open.ID) || v.tile(priv.ID) || v.tile(onMedia.ID) {
		t.Errorf("tiles: %+v", v.tiles)
	}
	for _, id := range []string{placedPrivatePage, hidden} {
		if code, _ := call(t, s.handleWidgetData, "GET", "/", nil, "id", id); code != 404 {
			t.Errorf("widget %s served to visitor: %d", id, code)
		}
	}
	if code, _ := call(t, s.handleWidgetData, "GET", "/", nil, "id", side); code != 200 {
		t.Errorf("public side widget: %d", code)
	}

	// making Media public shows its apps and the widget placed there
	if code, _ := call(t, s.handleUpdatePage, "PUT", "/", map[string]any{"public": true}, "id", itoa(mediaID)); code != 200 {
		t.Fatal("update page")
	}
	_, st = call(t, s.handleState, "GET", "/", nil)
	if len(st["pages"].([]any)) != 2 || len(st["widgets"].([]any)) != 2 {
		t.Errorf("after making Media public: %v %v", st["pages"], st["widgets"])
	}
	// no page shows the side column: side widgets are hidden
	for _, id := range []int64{home.ID, mediaID} {
		call(t, s.handleUpdatePage, "PUT", "/", map[string]any{"sidebar": false}, "id", itoa(id))
	}
	if code, _ := call(t, s.handleWidgetData, "GET", "/", nil, "id", side); code != 404 {
		t.Errorf("side widget without a side column: %d", code)
	}

	// pages: duplicate starts private, last page can't be deleted
	code, cp := call(t, s.handleDuplicatePage, "POST", "/", nil, "id", itoa(mediaID))
	if code != 201 || cp["public"] != false || cp["name"] != "Media copy" {
		t.Errorf("duplicate: %d %v", code, cp)
	}
	call(t, s.handleDeletePage, "DELETE", "/", nil, "id", itoa(int64(cp["id"].(float64))))
	call(t, s.handleDeletePage, "DELETE", "/", nil, "id", itoa(mediaID))
	if code, _ := call(t, s.handleDeletePage, "DELETE", "/", nil, "id", itoa(home.ID)); code != 400 {
		t.Errorf("deleted the last page: %d", code)
	}
}

// Before 0.7 one switch hid all widgets from visitors; where it was off,
// every widget becomes private, once.
func TestWidgetPrivacyMigration(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	st := s.loadSettings(ctx)
	st.Widgets.Public = false
	_ = s.store.SetJSON(ctx, "settings", st)
	ps := s.loadPlugins(ctx)
	ps.PrivacySet = false
	ps.Widgets = []pluginWidget{{ID: "wa", Plugin: "rss", Enabled: true}, {ID: "wb", Plugin: "rss", Enabled: true}}
	_ = s.savePlugins(ctx, ps)
	if err := s.migrate(ctx); err != nil {
		t.Fatal(err)
	}
	ps = s.loadPlugins(ctx)
	if !ps.PrivacySet || !ps.Widgets[0].Private || !ps.Widgets[1].Private {
		t.Fatalf("not made private: %+v", ps)
	}
	ps.Widgets[0].Private = false // the admin makes one public again
	_ = s.savePlugins(ctx, ps)
	_ = s.migrate(ctx)
	if ps = s.loadPlugins(ctx); ps.Widgets[0].Private {
		t.Error("migration ran twice")
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
