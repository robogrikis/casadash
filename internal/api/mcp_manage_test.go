package api

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robogrikis/casadash/internal/store"
)

const onePixelPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="

// TestMCPManage: pages, groups, order, appearance, uploads, plugins and
// widgets through MCP, with their refusals.
func TestMCPManage(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	s.catalogURL = fakeRepo(t).URL + "/dist/catalog.json"
	lanSuggester(t, s) // a built-in plugin with a secret setting
	url, cookie, newToken := setupMCP(t, s)
	c, _ := newToken(map[string]any{"name": "direct", "actions": true, "direct": true})

	do := func(tool string, args map[string]any) map[string]any {
		t.Helper()
		res, isErr := c.tool(tool, args)
		if isErr || res["status"] != "done" {
			t.Fatalf("%s %v: %v", tool, args, res)
		}
		r, _ := res["result"].(map[string]any)
		return r
	}
	refuse := func(tool string, args map[string]any, want string) {
		t.Helper()
		res, isErr := c.tool(tool, args)
		if !isErr || !strings.Contains(strings.ToLower(res["error"].(string)), strings.ToLower(want)) {
			t.Fatalf("%s %v: want refusal %q, got %v", tool, args, want, res)
		}
	}
	layout := func() ([]store.Page, []store.Group) {
		p, g, err := s.layout(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return p, g
	}

	// pages
	do("create_page", map[string]any{"name": "Tools"})
	refuse("create_page", map[string]any{"name": "tools"}, "already")
	do("update_page", map[string]any{"page": "Tools", "name": "Lab", "public": true, "sidebar": false})
	do("reorder_pages", map[string]any{"pages": []any{"Lab"}})
	pages, _ := layout()
	if len(pages) != 2 || pages[0].Name != "Lab" || !pages[0].Public || pages[0].Sidebar {
		t.Fatalf("pages: %+v", pages)
	}
	refuse("reorder_pages", map[string]any{"pages": []any{"Lab", "Lab"}}, "twice")
	refuse("update_page", map[string]any{"page": "Lab"}, "nothing to change")

	// groups and order
	home := pages[1].ID
	a, _ := s.store.CreateGroup(ctx, home, "A")
	b, _ := s.store.CreateGroup(ctx, home, "B")
	for _, n := range []string{"One", "Two", "Three"} {
		if _, err := s.store.CreateTile(ctx, store.Tile{GroupID: a.ID, Name: n, URL: "http://192.168.1.10/" + n}); err != nil {
			t.Fatal(err)
		}
	}
	do("reorder_groups", map[string]any{"page": pages[1].Name, "groups": []any{"B"}})
	do("reorder_apps", map[string]any{"group": "A", "apps": "Three, One"})
	_, groups := layout()
	if groups[0].ID != b.ID || groups[1].ID != a.ID {
		t.Fatalf("group order: %v", groups)
	}
	var order []string
	for _, tl := range groups[1].Tiles {
		order = append(order, tl.Name)
	}
	if strings.Join(order, ",") != "Three,One,Two" {
		t.Fatalf("app order: %v", order)
	}
	refuse("reorder_apps", map[string]any{"group": "A", "apps": []any{"Nope"}}, "no app")
	do("update_group", map[string]any{"group": "A", "name": "Media", "moveTo": "Lab"})
	refuse("update_group", map[string]any{"group": "B", "name": "media", "moveTo": "Lab"}, "already has")
	_, groups = layout()
	if g := groups[len(groups)-1]; g.Name != "Media" || g.PageID != pages[0].ID || len(g.Tiles) != 3 {
		t.Fatalf("moved group: %+v", g)
	}

	// appearance
	do("set_appearance", map[string]any{"theme": "light", "accent": "#FF7A45", "wallpaper": "linear-gradient(135deg,#1e3c72,#e96443 60%)",
		"blur": 4, "dim": 20, "tileSize": "large", "clock": false, "title": "Home lab"})
	st := s.loadSettings(ctx)
	if ap := st.Appearance; ap.Theme != "light" || ap.Accent != "#ff7a45" || ap.Blur != 4 || ap.TileSize != "l" || ap.Clock || st.Title != "Home lab" {
		t.Fatalf("appearance: %+v %q", ap, st.Title)
	}
	for _, bad := range []string{
		"linear-gradient(red,blue);background:red",
		"linear-gradient(red,blue), url(http://example.com/x.png)",
		"/uploads/missing.png",
		"/uploads/../casadash.db",
		"javascript:alert(1)",
	} {
		refuse("set_appearance", map[string]any{"wallpaper": bad}, "")
	}
	refuse("set_appearance", map[string]any{"blur": 99}, "0 to 40")
	refuse("set_appearance", map[string]any{"accent": "red;"}, "colour")
	refuse("set_appearance", map[string]any{}, "nothing to change")
	if got := s.loadSettings(ctx).Appearance.Wallpaper; !strings.HasPrefix(got, "linear-gradient(135deg") {
		t.Fatalf("a refused wallpaper was saved: %q", got)
	}

	// images
	res := do("upload_image", map[string]any{"data": "data:image/png;base64," + onePixelPNG, "app": "One"})
	u, _ := res["url"].(string)
	if !strings.HasPrefix(u, "/uploads/") {
		t.Fatalf("upload: %v", res)
	}
	if _, err := os.Stat(filepath.Join(s.uploadDir, strings.TrimPrefix(u, "/uploads/"))); err != nil {
		t.Fatal(err)
	}
	w, _ := s.where(ctx)
	if one, _, _ := w.app("One"); one.Icon != u {
		t.Fatalf("icon not set: %+v", one)
	}
	do("upload_image", map[string]any{"data": onePixelPNG, "useAs": "wallpaper"})
	if wp := s.loadSettings(ctx).Appearance.Wallpaper; !strings.HasPrefix(wp, "/uploads/") {
		t.Fatalf("wallpaper: %q", wp)
	}
	refuse("upload_image", map[string]any{"data": "PGh0bWw+PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0PjwvaHRtbD4="}, "only png")
	refuse("upload_image", map[string]any{"data": "not base64!!"}, "base64")
	if out, isErr := c.tool("list_media", nil); isErr || len(out["files"].([]any)) != 2 {
		t.Fatalf("list_media: %v", out)
	}

	// plugins: installing always waits for the admin, even for this token
	res2, isErr := c.tool("install_plugin", map[string]any{"plugin": "RSS feed"})
	if isErr || res2["status"] != "pending" {
		t.Fatalf("install without approval: %v", res2)
	}
	if _, ok := s.loadPlugins(ctx).find("rss"); ok {
		t.Fatal("installed before approval")
	}
	if code, out := admin(t, url, cookie, "POST", "/api/actions/"+res2["request"].(string)+"/approve", nil); code != 200 || out["status"] != "done" {
		t.Fatalf("approve install: %d %v", code, out)
	}
	if ip, ok := s.loadPlugins(ctx).find("rss"); !ok || !s.verified(ip.Source) {
		t.Fatalf("rss not installed from the official repository: %+v", ip)
	}
	refuse("install_plugin", map[string]any{"plugin": "format-disk"}, "not in the official")
	refuse("install_plugin", map[string]any{"plugin": "https://example.com/manifest.json"}, "not in the official")
	res2, _ = c.tool("install_plugin", map[string]any{"plugin": "sugtest"})
	if res2["status"] != "pending" || !strings.Contains(res2["summary"].(string), "local network") {
		t.Fatalf("built-in install: %v", res2)
	}
	admin(t, url, cookie, "POST", "/api/actions/"+res2["request"].(string)+"/approve", nil)
	if ip, ok := s.loadPlugins(ctx).find("sugtest"); !ok || len(ip.Grants) != 1 {
		t.Fatalf("sugtest: %+v", ip)
	}

	// widgets
	refuse("add_widget", map[string]any{"plugin": "rss"}, "required")
	refuse("add_widget", map[string]any{"plugin": "nope"}, "install_plugin")
	res = do("add_widget", map[string]any{"plugin": "rss", "title": "News", "settings": map[string]any{"url": "https://example.com/feed.xml"}, "group": "Media"})
	wid := res["widget"].(map[string]any)["id"].(string)
	_, groups = layout()
	placed := false
	for _, g := range groups {
		for _, tl := range g.Tiles {
			placed = placed || tl.Widget == "plugin:"+wid && g.Name == "Media"
		}
	}
	if !placed {
		t.Fatal("widget not placed in Media")
	}
	do("update_widget", map[string]any{"widget": "News", "shown": false, "sidebar": true, "settings": map[string]any{"count": 3}})
	ps := s.loadPlugins(ctx)
	if wd, _, _ := s.findWidget(ps, wid); wd.Enabled || wd.Settings["count"] != float64(3) && wd.Settings["count"] != 3 {
		t.Fatalf("widget after update: %+v", wd)
	}
	if tiles, _ := s.store.Tiles(ctx); strings.Contains(tilesWidgets(tiles), wid) {
		t.Fatal("widget still in the group")
	}

	// secrets: never set here, and a widget holding one is edited in CasaDash only
	refuse("add_widget", map[string]any{"plugin": "sugtest", "settings": map[string]any{"tok": "0123456789abcdef-test"}}, "secret")
	res = do("add_widget", map[string]any{"plugin": "sugtest", "title": "Finder", "settings": map[string]any{"ip": "192.168.1.5"}})
	sid := res["widget"].(map[string]any)["id"].(string)
	code, _ := admin(t, url, cookie, "PUT", "/api/plugins/widgets/"+sid, map[string]any{"title": "Finder", "settings": map[string]any{"ip": "192.168.1.5", "tok": "0123456789abcdef-test"}})
	if code != 200 {
		t.Fatalf("admin sets the secret: %d", code)
	}
	refuse("update_widget", map[string]any{"widget": "Finder", "settings": map[string]any{"ip": "203.0.113.9"}}, "holds a secret")
	do("update_widget", map[string]any{"widget": "Finder", "title": "Device finder"})
	if out, _ := c.tool("list_plugins", nil); strings.Contains(mustJSON(out), "0123456789abcdef-test") {
		t.Fatal("list_plugins leaks a secret")
	}
	if out, _ := c.tool("list_widgets", nil); strings.Contains(mustJSON(out), "0123456789abcdef-test") {
		t.Fatal("list_widgets leaks a secret")
	}

	do("reorder_widgets", map[string]any{"widgets": []any{"Device finder", "News"}})
	if ps := s.loadPlugins(ctx); ps.Widgets[0].ID != sid {
		t.Fatalf("widget order: %+v", ps.Widgets)
	}
	do("remove_widget", map[string]any{"widget": "News"})
	res2, _ = c.tool("uninstall_plugin", map[string]any{"plugin": "sugtest"})
	if res2["status"] != "pending" {
		t.Fatalf("uninstall without approval: %v", res2)
	}
	admin(t, url, cookie, "POST", "/api/actions/"+res2["request"].(string)+"/approve", nil)
	if ps := s.loadPlugins(ctx); len(ps.Widgets) != 0 || len(ps.Installed) != 1 {
		t.Fatalf("after uninstall: %+v", ps)
	}

	// deleting
	do("delete_group", map[string]any{"group": "Media"})
	if tiles, _ := s.store.Tiles(ctx); len(tiles) != 0 {
		t.Fatalf("apps left after delete_group: %+v", tiles)
	}
	do("delete_page", map[string]any{"page": "Lab"})
	refuse("delete_page", map[string]any{"page": pages[1].Name}, "last page")
}

func tilesWidgets(tiles []store.Tile) string {
	var out []string
	for _, t := range tiles {
		out = append(out, t.Widget)
	}
	return strings.Join(out, " ")
}
