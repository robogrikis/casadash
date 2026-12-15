package api

import (
	"context"
	"testing"

	"github.com/robogrikis/casadash/internal/store"
)

// TestHideDown: the "hide while down" switch needs a health check, is kept
// through the editor, MCP, history and backups, and new apps from an AI
// assistant start with the default from Settings.
func TestHideDown(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	url, cookie, newToken := setupMCP(t, s)
	call := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		return admin(t, url, cookie, method, path, body)
	}
	_, g := call("POST", "/api/groups", map[string]any{"name": "Games"})
	gid := g["id"].(float64)

	// without a health check there's nothing to go by
	_, a := call("POST", "/api/tiles", map[string]any{"groupId": gid, "name": "NAS", "url": "http://192.168.1.5", "ping": false, "hideDown": true})
	if a["hideDown"] == true {
		t.Fatalf("kept without a health check: %v", a)
	}
	_, ps := call("POST", "/api/tiles", map[string]any{"groupId": gid, "name": "PS5", "url": "http://192.168.1.30:1234", "ping": true, "hideDown": true})
	psID := int64(ps["id"].(float64))
	if tl, _ := tile(s, psID); !tl.HideDown {
		t.Fatalf("not stored: %+v", tl)
	}

	// visitors and backups keep it
	if code, b := call("GET", "/api/export", nil); code != 200 || !hasHideDown(b, "PS5") {
		t.Fatalf("backup: %d %v", code, b)
	}

	// history: switching it off and undoing puts it back
	ps["hideDown"] = false
	if code, out := call("PUT", "/api/tiles/"+itoa(psID), ps); code != 200 {
		t.Fatalf("edit: %d %v", code, out)
	}
	_, h := call("GET", "/api/history", nil)
	last := h["entries"].([]any)[0].(map[string]any)
	if code, out := call("POST", "/api/history/"+itoa(int64(last["id"].(float64)))+"/undo", map[string]any{}); code != 200 {
		t.Fatalf("undo: %d %v", code, out)
	}
	if tl, _ := tile(s, psID); !tl.HideDown {
		t.Fatalf("undo didn't bring it back: %+v", tl)
	}

	// MCP: the default from Settings for new apps, unless the AI says otherwise
	st := s.loadSettings(ctx)
	st.Apps.HideDown = true
	_ = s.store.SetJSON(ctx, "settings", st)
	c, _ := newToken(map[string]any{"name": "Claude Code", "actions": true, "direct": true})
	add := func(args map[string]any) map[string]any {
		t.Helper()
		res, isErr := c.tool("add_app", args)
		if isErr || res["status"] != "done" {
			t.Fatalf("add_app %v: %v", args, res)
		}
		return res["result"].(map[string]any)["app"].(map[string]any)
	}
	if r := add(map[string]any{"group": "Games", "name": "Steam Deck", "url": "http://192.168.1.31", "healthCheck": true}); r["hideWhenDown"] != true {
		t.Fatalf("default not used: %v", r)
	}
	if r := add(map[string]any{"group": "Games", "name": "Switch", "url": "http://192.168.1.32", "healthCheck": true, "hideWhenDown": false}); r["hideWhenDown"] != false {
		t.Fatalf("argument ignored: %v", r)
	}
	if res, isErr := c.tool("update_app", map[string]any{"app": "PS5", "hideWhenDown": false}); isErr || res["status"] != "done" {
		t.Fatalf("update_app: %v", res)
	}
	if tl, _ := tile(s, psID); tl.HideDown {
		t.Fatal("update_app didn't switch it off")
	}
	res, _ := c.tool("list_apps", map[string]any{})
	found := 0
	for _, pg := range res["pages"].([]any) {
		for _, gr := range pg.(map[string]any)["groups"].([]any) {
			for _, ap := range gr.(map[string]any)["apps"].([]any) {
				if ap.(map[string]any)["hideWhenDown"] == true {
					found++
				}
			}
		}
	}
	if found != 1 { // only the Steam Deck
		t.Fatalf("list_apps shows %d apps hidden while down: %v", found, res)
	}
}

func tile(s *Server, id int64) (store.Tile, bool) {
	tiles, _ := s.store.Tiles(context.Background())
	for _, t := range tiles {
		if t.ID == id {
			return t, true
		}
	}
	return store.Tile{}, false
}

func hasHideDown(b map[string]any, name string) bool {
	for _, g := range b["groups"].([]any) {
		for _, tl := range g.(map[string]any)["tiles"].([]any) {
			m := tl.(map[string]any)
			if m["name"] == name {
				return m["hideDown"] == true
			}
		}
	}
	return false
}
