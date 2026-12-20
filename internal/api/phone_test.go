package api

import (
	"context"
	"strings"
	"testing"

	"github.com/robogrikis/casadash/internal/store"
)

// TestPhonePages: a page's phone version through the HTTP API, visitors,
// history and MCP.
func TestPhonePages(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	url, cookie, newToken := setupMCP(t, s)
	do := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		return admin(t, url, cookie, method, path, body)
	}

	code, media := do("POST", "/api/pages", map[string]any{"name": "Media"})
	if code != 201 {
		t.Fatalf("page: %d %v", code, media)
	}
	mid := int64(media["id"].(float64))
	g1, _ := s.store.CreateGroup(ctx, mid, "Watch")
	a, _ := s.store.CreateTile(ctx, store.Tile{GroupID: g1.ID, Name: "Jellyfin", URL: "http://192.168.1.x:8096"})
	b, _ := s.store.CreateTile(ctx, store.Tile{GroupID: g1.ID, Name: "Router", URL: "http://192.168.1.x", Private: true})

	code, ph := do("POST", "/api/pages/"+itoa(mid)+"/phone", nil)
	if code != 201 || ph["name"] != "Media – phone" || int64(ph["phoneOf"].(float64)) != mid || ph["public"] != false {
		t.Fatalf("phone version: %d %v", code, ph)
	}
	pid := int64(ph["id"].(float64))
	if code, _ := do("POST", "/api/pages/"+itoa(mid)+"/phone", nil); code != 409 {
		t.Errorf("second phone version: %d", code)
	}
	if code, _ := do("POST", "/api/pages/"+itoa(pid)+"/phone", nil); code != 400 {
		t.Errorf("phone version of a phone version: %d", code)
	}
	if code, _ := do("POST", "/api/pages/999/phone", nil); code != 404 {
		t.Errorf("unknown page: %d", code)
	}
	if code, _ := admin(t, url, "", "POST", "/api/pages/"+itoa(mid)+"/phone", nil); code != 401 {
		t.Errorf("without login: %d", code)
	}

	// arrangement: only the full page's items, sizes checked
	arr := map[string]any{
		"groups": []any{map[string]any{"groupId": g1.ID, "tileIds": []any{b.ID, a.ID, 12345}}},
		"hidden": []any{b.ID},
		"sizes":  map[string]any{itoa(a.ID): "2x1"},
	}
	if code, out := do("PUT", "/api/pages/"+itoa(pid)+"/arrange", arr); code != 200 {
		t.Fatalf("arrange: %d %v", code, out)
	}
	if code, _ := do("PUT", "/api/pages/"+itoa(pid)+"/arrange", map[string]any{"sizes": map[string]any{itoa(a.ID): "9x9"}}); code != 400 {
		t.Errorf("bad size: %d", code)
	}
	if code, _ := do("PUT", "/api/pages/"+itoa(mid)+"/arrange", arr); code != 400 {
		t.Errorf("arranging a full page: %d", code)
	}
	p, _ := s.page(ctx, pid)
	if len(p.Arrange.Groups) != 1 || len(p.Arrange.Groups[0].TileIDs) != 2 || p.Arrange.Sizes[itoa(a.ID)] != "2x1" {
		t.Errorf("saved arrangement: %+v", p.Arrange)
	}

	// visibility belongs to the full page; no duplicating a phone version
	if code, _ := do("PUT", "/api/pages/"+itoa(pid), map[string]any{"public": true}); code != 400 {
		t.Errorf("phone version made public on its own: %d", code)
	}
	if code, _ := do("PUT", "/api/pages/"+itoa(pid), map[string]any{"name": "Phone", "sidebar": false}); code != 200 {
		t.Errorf("rename phone version: %d", code)
	}
	if code, _ := do("POST", "/api/pages/"+itoa(pid)+"/duplicate", nil); code != 400 {
		t.Errorf("duplicate phone version: %d", code)
	}
	// a group added on the phone version goes on the full page
	if code, g := do("POST", "/api/groups", map[string]any{"name": "More", "pageId": pid}); code != 201 || int64(g["pageId"].(float64)) != mid {
		t.Errorf("group on phone version: %d %v", code, g)
	}

	// visitors: nothing while Media is private, then the phone version too,
	// without the private app's id in its arrangement
	visitor := func() []any {
		_, st := admin(t, url, "", "GET", "/api/state", nil)
		return st["pages"].([]any)
	}
	if ps := visitor(); len(ps) != 1 {
		t.Errorf("visitor sees private pages: %v", ps)
	}
	if code, _ := do("PUT", "/api/pages/"+itoa(mid), map[string]any{"public": true}); code != 200 {
		t.Fatal("make Media public")
	}
	ps := visitor()
	if len(ps) != 3 {
		t.Fatalf("visitor pages: %v", ps)
	}
	vp := ps[2].(map[string]any)
	va := vp["arrange"].(map[string]any)
	if vp["public"] != true || mustJSON(va["groups"]) != `[{"groupId":`+itoa(g1.ID)+`,"tileIds":[`+itoa(a.ID)+`]}]` || va["hidden"] != nil {
		t.Errorf("visitor phone page: %v", vp)
	}

	// history names the phone version, and undo puts the order back
	_, h := do("GET", "/api/history", nil)
	text := mustJSON(h["entries"])
	for _, want := range []string{"added a phone version of page", "rearranged the phone version"} {
		if !strings.Contains(text, want) {
			t.Errorf("history lacks %q: %s", want, text)
		}
	}

	// MCP: the link is listed; layout tools refuse the phone version
	c, _ := newToken(map[string]any{"name": "ai", "actions": true, "direct": true})
	res, isErr := c.tool("list_apps", map[string]any{})
	out := mustJSON(res)
	if isErr || !strings.Contains(out, `"phoneVersion":"Phone"`) || !strings.Contains(out, `"phoneOf":"Media"`) || !strings.Contains(out, `"hiddenOnPhone":true`) {
		t.Errorf("list_apps: %s", out)
	}
	for tool, args := range map[string]map[string]any{
		"reorder_apps":   {"page": "Phone", "group": "Watch", "apps": []any{"Jellyfin"}},
		"reorder_groups": {"page": "Phone", "groups": []any{"Watch"}},
		"add_app":        {"page": "Phone", "group": "Watch", "name": "X", "url": "http://192.168.1.x"},
		"update_page":    {"page": "Phone", "public": false},
	} {
		if res, isErr := c.tool(tool, args); !isErr || !strings.Contains(mustJSON(res), "phone version") {
			t.Errorf("%s on the phone version: %v", tool, res)
		}
	}
	if res, isErr := c.tool("delete_page", map[string]any{"page": "Phone"}); isErr || res["status"] != "done" {
		t.Errorf("delete phone version: %v", res)
	}
	if _, ok := s.store.PhoneOf(ctx, mid); ok {
		t.Error("phone version still there")
	}
	if tiles, _ := s.store.Tiles(ctx); len(tiles) != 2 {
		t.Errorf("deleting the phone version took apps: %d", len(tiles))
	}
	// deleting the full page through the API takes its phone version
	do("POST", "/api/pages/"+itoa(mid)+"/phone", nil)
	if code, _ := do("DELETE", "/api/pages/"+itoa(mid), nil); code != 200 {
		t.Fatal("delete Media")
	}
	if pages, _ := s.store.Pages(ctx); len(pages) != 1 {
		t.Errorf("pages left: %+v", pages)
	}
}
