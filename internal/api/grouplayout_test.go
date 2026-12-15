package api

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// TestGroupLayout: a group's layout is checked, kept by history, backups,
// duplicates and visitors, and MCP can change it.
func TestGroupLayout(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	url, cookie, newToken := setupMCP(t, s)
	call := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		return admin(t, url, cookie, method, path, body)
	}
	layoutOf := func(name string) string {
		t.Helper()
		gs, _ := s.store.Groups(ctx)
		for _, g := range gs {
			if g.Name == name {
				return g.Layout
			}
		}
		t.Fatalf("no group %q", name)
		return ""
	}
	_, g := call("POST", "/api/groups", map[string]any{"name": "Links"})
	gid := itoa(int64(g["id"].(float64)))
	if code, _ := call("PUT", "/api/groups/"+gid, map[string]any{"name": "", "layout": "grid"}); code != 400 {
		t.Fatalf("unknown layout: %d", code)
	}
	if code, out := call("PUT", "/api/groups/"+gid, map[string]any{"name": "", "layout": "list"}); code != 200 || layoutOf("Links") != "list" {
		t.Fatalf("layout: %d %v", code, out)
	}
	// renaming keeps it
	call("PUT", "/api/groups/"+gid, map[string]any{"name": "Bookmarks"})
	if layoutOf("Bookmarks") != "list" {
		t.Fatal("rename dropped the layout")
	}
	// history
	call("PUT", "/api/groups/"+gid, map[string]any{"name": "", "layout": "compact"})
	_, h := call("GET", "/api/history", nil)
	last := h["entries"].([]any)[0].(map[string]any)
	if !strings.Contains(last["summary"].(string), "as compact") {
		t.Fatalf("history: %v", last["summary"])
	}
	call("POST", "/api/history/"+itoa(int64(last["id"].(float64)))+"/undo", map[string]any{})
	if layoutOf("Bookmarks") != "list" {
		t.Fatal("undo")
	}
	// visitors see it (the home page is public)
	if _, body := getBody(t, url+"/api/state"); !strings.Contains(body, `"layout":"list"`) {
		t.Fatalf("visitor state: %s", body)
	}
	// duplicate and backup
	home, _ := s.store.HomePage(ctx)
	call("POST", "/api/pages/"+itoa(home.ID)+"/duplicate", map[string]any{})
	_, b := call("GET", "/api/export", nil)
	if strings.Count(mustString(b), `"layout":"list"`) != 2 {
		t.Fatalf("backup: %s", mustString(b["groups"]))
	}
	if code, _ := call("POST", "/api/import/backup", b); code != 200 || layoutOf("Bookmarks") != "list" {
		t.Fatalf("restore: %d", code)
	}
	// MCP
	c, _ := newToken(map[string]any{"name": "Claude Code", "actions": true, "direct": true})
	if res, isErr := c.tool("update_group", map[string]any{"group": "Bookmarks", "page": home.Name, "layout": "tiles"}); isErr || res["status"] != "done" {
		t.Fatalf("update_group: %v", res)
	}
	gs, _ := s.store.Groups(ctx)
	for _, g := range gs {
		if g.PageID == home.ID && g.Layout != "" {
			t.Fatalf("not back to tiles: %+v", g)
		}
	}
	if res, isErr := c.tool("update_group", map[string]any{"group": "Bookmarks", "page": home.Name, "layout": "masonry"}); !isErr && res["status"] == "done" {
		t.Fatal("unknown layout accepted")
	}
	res, _ := c.tool("list_apps", map[string]any{})
	if !strings.Contains(mustString(res), `"layout":"tiles"`) {
		t.Fatalf("list_apps: %v", res)
	}
}

func getBody(t *testing.T, u string) (int, string) {
	t.Helper()
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}
