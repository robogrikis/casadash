package api

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// TestLinksWidget: the built-in Links widget needs no install, keeps only
// http(s) links, follows the visitor rules, and is in backups, the
// history, MCP and (hidden) the diagnostics report.
func TestLinksWidget(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	url, cookie, newToken := setupMCP(t, s)
	call := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		return admin(t, url, cookie, method, path, body)
	}
	visitor := func(path string) (int, string) {
		t.Helper()
		resp, err := http.Get(url + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	for _, bad := range []any{
		[]any{map[string]any{"name": "x", "url": "javascript:alert(1)"}},
		[]any{map[string]any{"name": "x", "url": "ftp://192.168.1.5"}},
		[]any{map[string]any{"name": "x", "url": "https://example.com", "icon": "x\" onerror=\"y"}},
		"https://example.com",
	} {
		if code, out := call("POST", "/api/plugins/widgets", map[string]any{"plugin": "links", "settings": map[string]any{"links": bad}}); code != 400 {
			t.Fatalf("accepted %v: %d %v", bad, code, out)
		}
	}
	links := []any{
		map[string]any{"name": "Router", "url": "http://192.168.1.1", "icon": "mdi-router"},
		map[string]any{"name": "", "url": ""}, // an empty row is dropped
		map[string]any{"name": "Docs", "url": "https://example.com/docs"},
	}
	code, wd := call("POST", "/api/plugins/widgets", map[string]any{"plugin": "links", "title": "Bookmarks", "private": true, "settings": map[string]any{"links": links}})
	if code != 201 {
		t.Fatalf("create: %d %v", code, wd)
	}
	id := wd["id"].(string)
	_, data := call("GET", "/api/widgets/plugin/"+id, nil)
	items, _ := data["items"].([]any)
	if data["type"] != "links" || len(items) != 2 || items[0].(map[string]any)["icon"] != "mdi-router" {
		t.Fatalf("data: %v", data)
	}

	// visitors: a private widget is not there
	if code, body := visitor("/api/widgets/plugin/" + id); code == 200 {
		t.Fatalf("visitor got a private widget: %s", body)
	}
	if _, body := visitor("/api/state"); strings.Contains(body, id) || strings.Contains(body, "192.168.1.1") {
		t.Fatalf("visitor state: %s", body)
	}
	call("PUT", "/api/plugins/widgets/"+id, map[string]any{"title": "Bookmarks", "private": false})
	if code, body := visitor("/api/widgets/plugin/" + id); code != 200 || !strings.Contains(body, "example.com/docs") {
		t.Fatalf("visitor, public widget on the public home page: %d %s", code, body)
	}

	// the plugin list shows it as part of CasaDash; it can't be uninstalled
	_, pl := call("GET", "/api/plugins", nil)
	if b := pl["builtin"].([]any); len(b) != 1 || b[0].(map[string]any)["id"] != "links" {
		t.Fatalf("builtin: %v", pl["builtin"])
	}
	if code, _ := call("DELETE", "/api/plugins/links", nil); code == 200 {
		t.Fatal("uninstalled the built-in")
	}

	// backups and history
	_, b := call("GET", "/api/export", nil)
	if !strings.Contains(mustString(b), "example.com/docs") {
		t.Fatal("not in the backup")
	}
	_, h := call("GET", "/api/history", nil)
	if !strings.Contains(mustString(h), "Bookmarks") {
		t.Fatalf("history: %v", h["entries"])
	}

	// the diagnostics report doesn't name the addresses
	_, diag := call("GET", "/api/diagnostics", nil)
	if d := mustString(diag); strings.Contains(d, "example.com/docs") || strings.Contains(d, "192.168.1.1\"") {
		t.Fatalf("diagnostics: %s", d)
	}

	// MCP: listed, added and changed like other widgets; never uninstalled
	c, _ := newToken(map[string]any{"name": "Claude Code", "actions": true, "direct": true})
	res, _ := c.tool("list_plugins", map[string]any{})
	if !strings.Contains(mustString(res), `"links"`) {
		t.Fatalf("list_plugins: %v", res)
	}
	res, isErr := c.tool("add_widget", map[string]any{"plugin": "Links", "title": "Tools",
		"settings": map[string]any{"links": []any{map[string]any{"name": "NAS", "url": "http://192.168.1.5:5000"}}}})
	if isErr || res["status"] != "done" {
		t.Fatalf("add_widget: %v", res)
	}
	if res, isErr := c.tool("add_widget", map[string]any{"plugin": "Links", "settings": map[string]any{"links": []any{map[string]any{"name": "x", "url": "javascript:x"}}}}); !isErr && res["status"] == "done" {
		t.Fatalf("add_widget took a javascript: link: %v", res)
	}
	if res, isErr := c.tool("update_widget", map[string]any{"widget": "Tools", "settings": map[string]any{"links": []any{
		map[string]any{"name": "NAS", "url": "http://192.168.1.5:5000"}, map[string]any{"name": "Printer", "url": "http://192.168.1.9"}}}}); isErr || res["status"] != "done" {
		t.Fatalf("update_widget: %v", res)
	}
	res, _ = c.tool("list_widgets", map[string]any{})
	if !strings.Contains(mustString(res), "Tools") {
		t.Fatalf("list_widgets: %v", res)
	}
	if res, isErr := c.tool("uninstall_plugin", map[string]any{"plugin": "links"}); !isErr && res["status"] == "done" {
		t.Fatalf("uninstall: %v", res)
	}
	ps := s.loadPlugins(ctx)
	n := 0
	for _, w := range ps.Widgets {
		if w.Plugin == "links" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("links widgets: %d", n)
	}
}
