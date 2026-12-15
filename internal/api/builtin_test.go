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
	if b := pl["builtin"].([]any); len(b) != 3 || b[0].(map[string]any)["id"] != "links" {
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

// TestNotesAndEmbed: the Notes and Embed widgets need no install, keep
// only text and http(s) addresses, follow the visitor rules, and are in
// backups and MCP; the embed address stays out of the diagnostics.
func TestNotesAndEmbed(t *testing.T) {
	s := testServer(t)
	url, cookie, newToken := setupMCP(t, s)
	call := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		return admin(t, url, cookie, method, path, body)
	}
	// notes: any text, as text
	code, n := call("POST", "/api/plugins/widgets", map[string]any{"plugin": "notes", "title": "Todo",
		"settings": map[string]any{"text": "**Backup** the NAS\r\n<script>alert(1)</script>"}})
	if code != 201 {
		t.Fatalf("notes: %d %v", code, n)
	}
	_, data := call("GET", "/api/widgets/plugin/"+n["id"].(string), nil)
	if txt, _ := data["data"].(map[string]any)["text"].(string); data["type"] != "notes" || txt != "**Backup** the NAS\n<script>alert(1)</script>" {
		t.Fatalf("notes data: %v", data)
	}
	if code, _ := call("POST", "/api/plugins/widgets", map[string]any{"plugin": "notes", "settings": map[string]any{"text": strings.Repeat("x", 20001)}}); code != 400 {
		t.Fatalf("too long note: %d", code)
	}
	// embed: http(s) only, height bounded
	for _, bad := range []map[string]any{{"url": "javascript:alert(1)"}, {"url": "file:///etc/passwd"}, {}, {"url": "https://example.com", "height": 5000}} {
		if code, _ := call("POST", "/api/plugins/widgets", map[string]any{"plugin": "embed", "settings": bad}); code != 400 {
			t.Fatalf("embed accepted %v: %d", bad, code)
		}
	}
	code, e := call("POST", "/api/plugins/widgets", map[string]any{"plugin": "embed", "title": "Grafana", "private": true,
		"settings": map[string]any{"url": "https://grafana.example.com/d-solo/abc", "height": 400}})
	if code != 201 {
		t.Fatalf("embed: %d %v", code, e)
	}
	eid := e["id"].(string)
	_, data = call("GET", "/api/widgets/plugin/"+eid, nil)
	if data["type"] != "embed" || data["link"] != "https://grafana.example.com/d-solo/abc" || !strings.Contains(mustString(data["data"]), `"scripts":true`) {
		t.Fatalf("embed data: %v", data)
	}
	// a private embed: visitors get nothing, not even the address
	if code, body := getBody(t, url+"/api/widgets/plugin/"+eid); code == 200 {
		t.Fatalf("visitor: %s", body)
	}
	if _, body := getBody(t, url+"/api/state"); strings.Contains(body, "grafana.example.com") || strings.Contains(body, eid) {
		t.Fatalf("visitor state: %s", body)
	}
	// diagnostics
	_, diag := call("GET", "/api/diagnostics", nil)
	if strings.Contains(mustString(diag), "grafana.example.com") {
		t.Fatal("diagnostics show the embed address")
	}
	// backups
	_, b := call("GET", "/api/export", nil)
	if d := mustString(b); !strings.Contains(d, "grafana.example.com") || !strings.Contains(d, "Backup") {
		t.Fatal("not in the backup")
	}
	// MCP
	c, _ := newToken(map[string]any{"name": "Claude Code", "actions": true, "direct": true})
	if res, isErr := c.tool("add_widget", map[string]any{"plugin": "Notes", "title": "Ideas", "settings": map[string]any{"text": "- more RAM"}}); isErr || res["status"] != "done" {
		t.Fatalf("add_widget notes: %v", res)
	}
	if res, isErr := c.tool("add_widget", map[string]any{"plugin": "embed", "settings": map[string]any{"url": "data:text/html,x"}}); !isErr && res["status"] == "done" {
		t.Fatalf("add_widget took a data: address: %v", res)
	}
	if res, isErr := c.tool("uninstall_plugin", map[string]any{"plugin": "embed"}); !isErr && res["status"] == "done" {
		t.Fatalf("uninstall: %v", res)
	}
	res, _ := c.tool("widget_data", map[string]any{"widget": "Ideas"})
	if !strings.Contains(mustString(res), "more RAM") {
		t.Fatalf("widget_data: %v", res)
	}
}
