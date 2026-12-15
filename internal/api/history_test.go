package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/robogrikis/casadash/internal/store"
)

// TestHistory: changes from the browser and MCP are recorded in plain
// words, undone (also with later changes), redone, and restore points work.
// Secrets never get into the history.
func TestHistory(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	lanSuggester(t, s)
	url, cookie, newToken := setupMCP(t, s)

	// call is admin() with an optional batch header
	call := func(method, path string, body any, batch string) (int, map[string]any) {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req, _ := http.NewRequest(method, url+path, &buf)
		req.Header.Set("X-CasaDash", "1")
		req.Header.Set("Cookie", cookie)
		if batch != "" {
			req.Header.Set("X-CasaDash-Batch", batch)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		var out map[string]any
		_ = json.Unmarshal(b, &out)
		return resp.StatusCode, out
	}
	entries := func() []any {
		t.Helper()
		code, out := call("GET", "/api/history", nil, "")
		if code != 200 {
			t.Fatalf("history: %d %v", code, out)
		}
		return out["entries"].([]any)
	}
	latest := func() map[string]any { return entries()[0].(map[string]any) }
	undo := func(id any, withLater bool) (int, map[string]any) {
		return call("POST", "/api/history/"+itoa(int64(id.(float64)))+"/undo", map[string]any{"withLater": withLater}, "")
	}
	tile := func(id int64) (store.Tile, bool) {
		tiles, _ := s.store.Tiles(ctx)
		for _, tl := range tiles {
			if tl.ID == id {
				return tl, true
			}
		}
		return store.Tile{}, false
	}

	if code, _ := admin(t, url, "", "GET", "/api/history", nil); code != 401 {
		t.Fatalf("visitor sees history: %d", code)
	}

	// 1. recorded in plain words
	_, g := call("POST", "/api/groups", map[string]any{"name": "Media"}, "")
	gid := int64(g["id"].(float64))
	_, tl := call("POST", "/api/tiles", map[string]any{"groupId": gid, "name": "Jellyfin", "url": "http://192.168.1.20:8096"}, "")
	jid := int64(tl["id"].(float64))
	e := latest()
	if e["summary"] != `Added app "Jellyfin" to group "Media"` || e["actor"] != "admin" {
		t.Fatalf("entry: %v", e)
	}
	if n := len(entries()); n != 2 {
		t.Fatalf("%d entries", n)
	}
	// a failed request records nothing
	call("POST", "/api/tiles", map[string]any{"groupId": gid, "name": ""}, "")
	if n := len(entries()); n != 2 {
		t.Fatalf("failed request recorded: %d", n)
	}

	// 2. an edit-mode session is one set
	call("PUT", "/api/tiles/"+itoa(jid), map[string]any{"groupId": gid, "name": "Jellyfin", "url": "http://192.168.1.20:8096", "icon": "jellyfin"}, "edit-1")
	call("PUT", "/api/tiles/"+itoa(jid), map[string]any{"groupId": gid, "name": "Movies", "url": "http://192.168.1.20:8096", "icon": "jellyfin"}, "edit-1")
	if n := len(entries()); n != 3 {
		t.Fatalf("batch made %d entries", n)
	}
	rename := latest()
	if !strings.Contains(rename["summary"].(string), "name, icon") && !strings.Contains(rename["summary"].(string), "icon, name") {
		t.Fatalf("batch summary: %v", rename)
	}

	// 3. a later change to the same app: undo refuses, names it, then does both
	call("PUT", "/api/tiles/"+itoa(jid), map[string]any{"groupId": gid, "name": "Films", "url": "http://192.168.1.20:8096", "icon": "jellyfin"}, "")
	later := latest()
	code, out := undo(rename["id"], false)
	if code != 409 || len(out["conflicts"].([]any)) != 1 || out["conflicts"].([]any)[0].(map[string]any)["id"] != later["id"] {
		t.Fatalf("conflict: %d %v", code, out)
	}
	if code, out := undo(rename["id"], true); code != 200 {
		t.Fatalf("undo with later: %d %v", code, out)
	}
	if j, _ := tile(jid); j.Name != "Jellyfin" || j.Icon != "" {
		t.Fatalf("after undo: %+v", j)
	}
	if code, out := undo(rename["id"], false); code != 409 || !strings.Contains(out["error"].(string), "already") {
		t.Fatalf("undo twice: %d %v", code, out)
	}
	// redo: undo the undo
	if code, out := undo(latest()["id"], false); code != 200 || !strings.HasPrefix(out["entry"].(map[string]any)["summary"].(string), "Redid") {
		t.Fatalf("redo: %d %v", code, out)
	}
	if j, _ := tile(jid); j.Name != "Films" {
		t.Fatalf("after redo: %+v", j)
	}

	// 4. a later reorder doesn't block an undo, and the order stays
	_, tl2 := call("POST", "/api/tiles", map[string]any{"groupId": gid, "name": "Sonarr", "url": "http://192.168.1.20:8989"}, "")
	sid := int64(tl2["id"].(float64))
	call("PUT", "/api/tiles/"+itoa(sid), map[string]any{"groupId": gid, "name": "TV", "url": "http://192.168.1.20:8989"}, "")
	renameTV := latest()
	call("PUT", "/api/order", []map[string]any{{"groupId": gid, "tileIds": []int64{sid, jid}}}, "")
	if !strings.Contains(strings.ToLower(latest()["summary"].(string)), "reordered") {
		t.Fatalf("reorder: %v", latest())
	}
	if code, out := undo(renameTV["id"], false); code != 200 {
		t.Fatalf("undo past a reorder: %d %v", code, out)
	}
	if tv, _ := tile(sid); tv.Name != "Sonarr" || tv.Position != 0 {
		t.Fatalf("after undo: %+v", tv)
	}

	// 5. deleting a group with its apps, and getting them back with their ids
	call("DELETE", "/api/groups/"+itoa(gid), nil, "")
	del := latest()
	if !strings.Contains(del["summary"].(string), "deleted 1 group") && !strings.Contains(del["summary"].(string), `Deleted group "Media"`) {
		t.Fatalf("delete summary: %v", del)
	}
	if code, out := undo(del["id"], false); code != 200 {
		t.Fatalf("undo delete: %d %v", code, out)
	}
	if j, ok := tile(jid); !ok || j.GroupID != gid {
		t.Fatalf("app not back: %+v", j)
	}

	// 6. undoing a group that got apps later names those changes
	_, g2 := call("POST", "/api/groups", map[string]any{"name": "Tools"}, "")
	addTools := latest()
	call("POST", "/api/tiles", map[string]any{"groupId": g2["id"], "name": "Grafana", "url": "http://192.168.1.30:3000"}, "")
	if code, out := undo(addTools["id"], false); code != 409 || len(out["conflicts"].([]any)) != 1 {
		t.Fatalf("child conflict: %d %v", code, out)
	}

	// 7. appearance
	st := s.loadSettings(ctx)
	st.Appearance.Accent = "#ff5d8f"
	call("PUT", "/api/settings", st, "")
	look := latest()
	if !strings.Contains(look["summary"].(string), "appearance (accent)") {
		t.Fatalf("appearance: %v", look)
	}
	undo(look["id"], false)
	if a := s.loadSettings(ctx).Appearance.Accent; a != "#4f8cff" {
		t.Fatalf("accent after undo: %s", a)
	}

	// 8. widgets: secrets never get into history; an undone removal comes
	// back without its secret, and says so
	if code, out := call("POST", "/api/plugins", map[string]any{"id": "sugtest", "grants": []string{"lan"}}, ""); code != 200 {
		t.Fatalf("install: %d %v", code, out)
	}
	_, wd := call("POST", "/api/plugins/widgets", map[string]any{"plugin": "sugtest", "title": "Finder", "settings": map[string]any{"ip": "192.168.1.5", "tok": "0123456789abcdef-test"}}, "")
	wid := wd["id"].(string)
	call("DELETE", "/api/plugins/widgets/"+wid, nil, "")
	code, out = undo(latest()["id"], false)
	if code != 200 || !strings.Contains(mustJSON(out["warnings"]), "Token") {
		t.Fatalf("undo widget removal: %d %v", code, out)
	}
	if w, _, err := s.findWidget(s.loadPlugins(ctx), wid); err != nil || w.Settings["tok"] != nil || w.Settings["ip"] != "192.168.1.5" {
		t.Fatalf("widget back: %+v %v", w, err)
	}
	all, _ := s.store.History(ctx, 0, 500)
	for _, e := range all {
		if bytes.Contains(e.Changes, []byte("0123456789abcdef-test")) {
			t.Fatalf("secret in history entry %d", e.ID)
		}
	}
	points, _ := s.store.RestorePoints(ctx)
	for _, p := range points {
		full, _ := s.store.RestorePoint(ctx, p.ID)
		if bytes.Contains(full.Snapshot, []byte("0123456789abcdef-test")) {
			t.Fatalf("secret in restore point %d", p.ID)
		}
	}

	// 9. restore points: one before deleting a page; going back is itself undoable
	_, pg := call("POST", "/api/pages", map[string]any{"name": "Lab"}, "")
	call("DELETE", "/api/pages/"+itoa(int64(pg["id"].(float64))), nil, "")
	_, h := call("GET", "/api/history", nil, "")
	rp := h["restorePoints"].([]any)[0].(map[string]any)
	if rp["reason"] != "Before deleting a page" {
		t.Fatalf("restore points: %v", h["restorePoints"])
	}
	if code, out := call("POST", "/api/history/points/"+itoa(int64(rp["id"].(float64)))+"/restore", nil, ""); code != 200 {
		t.Fatalf("restore: %d %v", code, out)
	}
	if pages, _ := s.store.Pages(ctx); len(pages) != 2 {
		t.Fatalf("page not back: %+v", pages)
	}

	// 10. MCP: changes are recorded under the token's name and undone through approval
	c, _ := newToken(map[string]any{"name": "Claude Code", "actions": true, "direct": true})
	if res, isErr := c.tool("add_app", map[string]any{"group": "Media", "name": "Plex", "url": "http://192.168.1.21:32400"}); isErr || res["status"] != "done" {
		t.Fatalf("add_app: %v", res)
	}
	e = latest()
	if e["actor"] != "Claude Code" || e["source"] != "mcp" || !strings.Contains(e["summary"].(string), "Plex") {
		t.Fatalf("mcp entry: %v", e)
	}
	res, _ := c.tool("list_history", map[string]any{"limit": 3})
	if l := res["changes"].([]any); len(l) != 3 || l[0].(map[string]any)["by"] != "Claude Code" {
		t.Fatalf("list_history: %v", res)
	}
	res, isErr := c.tool("undo_change", map[string]any{"change": e["id"]})
	if isErr || res["status"] != "done" {
		t.Fatalf("undo_change: %v", res)
	}
	if latest()["actor"] != "Claude Code" {
		t.Fatalf("undo actor: %v", latest())
	}
	tiles, _ := s.store.Tiles(ctx)
	for _, tl := range tiles {
		if tl.Name == "Plex" {
			t.Fatal("Plex still there after undo_change")
		}
	}
	if _, isErr := c.tool("undo_change", map[string]any{"change": e["id"]}); !isErr {
		t.Fatal("undid twice")
	}
}
