package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// TestPageLook: a page keeps only valid settings of its own; duplicates,
// visitors, backups, the history and MCP all carry them.
func TestPageLook(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	url, cookie, newToken := setupMCP(t, s)
	call := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		return admin(t, url, cookie, method, path, body)
	}
	home, _ := s.store.HomePage(ctx)
	_, lab := call("POST", "/api/pages", map[string]any{"name": "Lab"})
	labID := int64(lab["id"].(float64))
	if lab["look"] != nil {
		t.Fatalf("a new page has its own look: %v", lab)
	}

	// invalid values are dropped, valid ones kept
	look := map[string]any{"theme": "light", "accent": "#FF7A45", "blur": 99, "tileSize": "xl", "wallpaper": " /uploads/a.jpg ",
		"fallback": "/uploads/b.mp4", "clock": false, "search": false, "nonsense": 1}
	if code, out := call("PUT", "/api/pages/"+itoa(labID), map[string]any{"look": look}); code != 200 {
		t.Fatalf("save: %d %v", code, out)
	}
	p, _ := s.page(ctx, labID)
	got := lookOf(p)
	if got.Theme == nil || *got.Theme != "light" || *got.Accent != "#ff7a45" || *got.Blur != 40 || got.TileSize != nil ||
		*got.Wallpaper != "/uploads/a.jpg" || got.Fallback != nil || *got.Clock != false || *got.Search != false {
		t.Fatalf("stored: %s", p.Look)
	}
	if strings.Contains(string(p.Look), "nonsense") {
		t.Fatalf("unknown key kept: %s", p.Look)
	}
	// renaming leaves it alone; {} resets the page
	call("PUT", "/api/pages/"+itoa(labID), map[string]any{"name": "Lab 2"})
	if p, _ := s.page(ctx, labID); lookOf(p).Theme == nil {
		t.Fatal("rename dropped the look")
	}

	// the media library knows the page's wallpaper
	if uses := s.uploadUses(ctx)["a.jpg"]; len(uses) != 1 || !strings.Contains(uses[0], "Lab 2") {
		t.Fatalf("uses: %v", uses)
	}

	// duplicate copies it
	_, cp := call("POST", "/api/pages/"+itoa(labID)+"/duplicate", map[string]any{})
	if c, _ := s.page(ctx, int64(cp["id"].(float64))); string(c.Look) != string(p.Look) {
		t.Fatalf("copy: %s", c.Look)
	}

	// visitors: a public page's own look, nothing of private pages
	call("PUT", "/api/pages/"+itoa(labID), map[string]any{"public": true})
	resp, err := http.Get(url + "/api/state")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var vs struct {
		Pages []struct {
			Name string          `json:"name"`
			Look json.RawMessage `json:"look"`
		} `json:"pages"`
	}
	_ = json.Unmarshal(body, &vs)
	seen := false
	for _, vp := range vs.Pages {
		if vp.Name == "Lab 2 copy" {
			t.Fatal("visitor sees a private page")
		}
		if vp.Name == "Lab 2" {
			seen = strings.Contains(string(vp.Look), `"light"`)
		}
	}
	if !seen {
		t.Fatalf("visitor doesn't get the page's look: %s", body)
	}

	// history: the change is described and undone
	call("PUT", "/api/pages/"+itoa(labID), map[string]any{"look": map[string]any{"theme": "dark"}})
	_, h := call("GET", "/api/history", nil)
	last := h["entries"].([]any)[0].(map[string]any)
	if !strings.Contains(last["summary"].(string), "look of page") {
		t.Fatalf("history: %v", last)
	}
	if code, out := call("POST", "/api/history/"+itoa(int64(last["id"].(float64)))+"/undo", map[string]any{}); code != 200 {
		t.Fatalf("undo: %d %v", code, out)
	}
	if p, _ := s.page(ctx, labID); lookOf(p).Theme == nil || *lookOf(p).Theme != "light" {
		t.Fatalf("undo: %s", p.Look)
	}

	// backups keep it, and a bad one is cleaned on restore
	_, b := call("GET", "/api/export", nil)
	for _, bp := range b["pages"].([]any) {
		m := bp.(map[string]any)
		if m["name"] == "Lab 2" {
			if m["look"] == nil {
				t.Fatalf("backup: %v", m)
			}
			m["look"] = map[string]any{"theme": "light", "accent": "url(x)"}
		}
	}
	if code, out := call("POST", "/api/import/backup", b); code != 200 {
		t.Fatalf("restore: %d %v", code, out)
	}
	pages, _ := s.store.Pages(ctx)
	for _, rp := range pages {
		if rp.Name == "Lab 2" {
			if l := lookOf(rp); l.Theme == nil || l.Accent != nil {
				t.Fatalf("restored: %s", rp.Look)
			}
			labID = rp.ID
		}
	}

	// MCP: per page, reset, global-only settings refused
	c, _ := newToken(map[string]any{"name": "Claude Code", "actions": true, "direct": true})
	res, isErr := c.tool("set_appearance", map[string]any{"page": "Lab 2", "wallpaper": "linear-gradient(135deg,#1e3c72,#e96443)", "hostStats": false, "reset": []any{"theme"}})
	if isErr || res["status"] != "done" {
		t.Fatalf("set_appearance page: %v", res)
	}
	p, _ = s.page(ctx, labID)
	if l := lookOf(p); l.Theme != nil || l.Wallpaper == nil || l.Host == nil || *l.Host {
		t.Fatalf("after MCP: %s", p.Look)
	}
	if hp, _ := s.page(ctx, home.ID); len(hp.Look) != 0 {
		t.Fatalf("home changed: %s", hp.Look)
	}
	if st := s.loadSettings(ctx); strings.Contains(st.Appearance.Wallpaper, "e96443") {
		t.Fatal("the default changed")
	}
	for _, bad := range []map[string]any{
		{"page": "Lab 2", "title": "x"},
		{"page": "Lab 2", "wallpaper": "url(javascript:x)"},
		{"page": "Lab 2", "reset": []any{"timeZone"}},
		{"search": false},
		{"page": "Nope", "theme": "dark"},
	} {
		if res, isErr := c.tool("set_appearance", bad); !isErr && res["status"] == "done" {
			t.Fatalf("accepted %v: %v", bad, res)
		}
	}
	res, _ = c.tool("get_appearance", map[string]any{})
	if ps := res["pages"].([]any); len(ps) != 2 || !strings.Contains(mustString(ps), "hostStats") {
		t.Fatalf("get_appearance pages: %v", res["pages"])
	}
	res, _ = c.tool("set_appearance", map[string]any{"page": "Lab 2", "reset": []any{"all"}})
	if p, _ := s.page(ctx, labID); res["status"] != "done" || len(p.Look) != 0 {
		t.Fatalf("reset all: %v %s", res, p.Look)
	}
}

func mustString(v any) string { return string(mustRaw(v)) }
