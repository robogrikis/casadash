package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/robogrikis/casadash/internal/health"
	"github.com/robogrikis/casadash/internal/store"
)

// TestHealthCheckURL: an app may be checked at another address than its
// link. Empty checks the link; the address is http(s) only, kept through the
// editor, MCP, history, backups and page copies, and never reaches visitors,
// not even inside a health error.
func TestHealthCheckURL(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()

	// what gets pinged
	got := HealthTargets([]store.Tile{
		{ID: 1, URL: "https://app.example.com", StatusURL: "http://192.168.1.x:8080/health", Ping: true},
		{ID: 2, URL: "https://wiki.example.com", Ping: true},
		{ID: 3, URL: "https://off.example.com", StatusURL: "http://192.168.1.x:1", Ping: false},
		{ID: 4, Widget: "host", Ping: true},
		{ID: 5, Ping: true},
	})
	if len(got) != 2 || got[0].URL != "http://192.168.1.x:8080/health" || got[1].URL != "https://wiki.example.com" {
		t.Fatalf("targets: %+v", got)
	}

	url, cookie, newToken := setupMCP(t, s)
	call := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		return admin(t, url, cookie, method, path, body)
	}
	home, _ := s.store.HomePage(ctx)
	_, g := call("POST", "/api/groups", map[string]any{"name": "Apps", "pageId": home.ID})
	gid := g["id"].(float64)
	if code, _ := call("POST", "/api/tiles", map[string]any{"groupId": gid, "name": "Bad", "url": "https://x.example.com", "statusUrl": "ftp://192.168.1.x"}); code != 400 {
		t.Fatalf("ftp health check address accepted: %d", code)
	}
	// a check address nothing answers on, so the error names it
	const check = "http://127.0.0.1:1/health"
	code, a := call("POST", "/api/tiles", map[string]any{"groupId": gid, "name": "Wiki", "url": "https://wiki.example.com", "statusUrl": " " + check + " ", "ping": true})
	if code != 201 && code != 200 || a["statusUrl"] != check {
		t.Fatalf("create: %d %v", code, a)
	}
	id := int64(a["id"].(float64))

	// visitors: the app, but not where it's checked
	_, vis := admin(t, url, "", "GET", "/api/state", nil)
	_, own := call("GET", "/api/state", nil)
	if v := findTile(vis, "Wiki"); v == nil || v["statusUrl"] != "" {
		t.Errorf("visitor sees the check address: %v", v)
	}
	if v := findTile(own, "Wiki"); v == nil || v["statusUrl"] != check {
		t.Errorf("admin doesn't see the check address: %v", v)
	}

	// health errors: the admin sees them, visitors only that it's down
	s.pinger = health.New(func(ctx context.Context) ([]health.Target, error) {
		tiles, err := s.store.Tiles(ctx)
		return HealthTargets(tiles), err
	}, time.Hour)
	pctx, stop := context.WithCancel(ctx)
	defer stop()
	go s.pinger.Run(pctx)
	for i := 0; len(s.pinger.Results()) == 0; i++ {
		if i > 500 {
			t.Fatal("no health result")
		}
		time.Sleep(10 * time.Millisecond)
	}
	_, hv := admin(t, url, "", "GET", "/api/health", nil)
	_, ha := call("GET", "/api/health", nil)
	rv, _ := hv[itoa(id)].(map[string]any)
	ra, _ := ha[itoa(id)].(map[string]any)
	if rv == nil || rv["up"] != false || strings.Contains(rv["error"].(string), "127.0.0.1") {
		t.Errorf("visitor health: %v", rv)
	}
	if ra == nil || !strings.Contains(ra["error"].(string), "127.0.0.1:1") {
		t.Errorf("admin health: %v", ra)
	}

	// backups and page copies keep it
	if _, b := call("GET", "/api/export", nil); findTile(b, "Wiki")["statusUrl"] != check {
		t.Errorf("backup lost it: %v", findTile(b, "Wiki"))
	}
	if code, cp := call("POST", "/api/pages/"+itoa(home.ID)+"/duplicate", map[string]any{"name": "Copy"}); code != 201 && code != 200 {
		t.Fatalf("duplicate: %d %v", code, cp)
	}
	copies := 0
	tiles, _ := s.store.Tiles(ctx)
	for _, tl := range tiles {
		if tl.Name == "Wiki" && tl.StatusURL == check {
			copies++
		}
	}
	if copies != 2 {
		t.Errorf("page copy: %d apps with the check address", copies)
	}

	// MCP: set, refuse ftp, list, then undo through the history
	c, _ := newToken(map[string]any{"name": "Claude Code", "actions": true, "direct": true})
	if res, isErr := c.tool("update_app", map[string]any{"app": itoa(id), "healthCheckUrl": "ftp://192.168.1.x"}); !isErr {
		t.Errorf("update_app took ftp: %v", res)
	}
	if res, isErr := c.tool("update_app", map[string]any{"app": itoa(id), "healthCheckUrl": "http://192.168.1.x:8080/health"}); isErr || res["status"] != "done" {
		t.Fatalf("update_app: %v", res)
	}
	if tl, _ := tile(s, id); tl.StatusURL != "http://192.168.1.x:8080/health" {
		t.Fatalf("not stored: %+v", tl)
	}
	res, _ := c.tool("list_apps", map[string]any{"page": itoa(home.ID)})
	listed := ""
	for _, gr := range res["pages"].([]any)[0].(map[string]any)["groups"].([]any) {
		for _, ap := range gr.(map[string]any)["apps"].([]any) {
			if m := ap.(map[string]any); m["id"] == float64(id) {
				listed, _ = m["healthCheckUrl"].(string)
			}
		}
	}
	if listed != "http://192.168.1.x:8080/health" {
		t.Errorf("list_apps: %q", listed)
	}
	if res, isErr := c.tool("add_app", map[string]any{"group": itoa(int64(gid)), "name": "NAS", "url": "https://nas.example.com", "healthCheckUrl": "http://192.168.1.x:5000"}); isErr ||
		res["result"].(map[string]any)["app"].(map[string]any)["healthCheckUrl"] != "http://192.168.1.x:5000" {
		t.Errorf("add_app: %v", res)
	}
	_, h := call("GET", "/api/history", nil)
	var undoID int64
	for _, e := range h["entries"].([]any) {
		m := e.(map[string]any)
		if strings.Contains(m["summary"].(string), "Wiki") {
			undoID = int64(m["id"].(float64))
			break
		}
	}
	if code, out := call("POST", "/api/history/"+itoa(undoID)+"/undo", map[string]any{}); code != 200 {
		t.Fatalf("undo: %d %v", code, out)
	}
	if tl, _ := tile(s, id); tl.StatusURL != check {
		t.Errorf("undo didn't put it back: %+v", tl)
	}
}

func findTile(b map[string]any, name string) map[string]any {
	gs, _ := b["groups"].([]any)
	for _, g := range gs {
		for _, tl := range g.(map[string]any)["tiles"].([]any) {
			if m := tl.(map[string]any); m["name"] == name {
				return m
			}
		}
	}
	return nil
}
