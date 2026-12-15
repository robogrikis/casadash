package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robogrikis/casadash/internal/plugins"
	"github.com/robogrikis/casadash/internal/store"
)

// setupMCP starts a server with an admin and returns its URL, the admin's
// cookie and a way to make tokens.
func setupMCP(t *testing.T, s *Server) (string, string, func(map[string]any) (*mcpClient, int64)) {
	t.Helper()
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	_, out := admin(t, srv.URL, "", "POST", "/api/auth/setup", map[string]string{"password": "correct horse"})
	cookie := out["_cookie"].(string)
	return srv.URL, cookie, func(body map[string]any) (*mcpClient, int64) {
		t.Helper()
		code, out := admin(t, srv.URL, cookie, "POST", "/api/tokens", body)
		if code != 201 {
			t.Fatalf("token %v: %d %v", body, code, out)
		}
		return &mcpClient{t: t, url: srv.URL, token: out["token"].(string)}, int64(out["info"].(map[string]any)["id"].(float64))
	}
}

// TestTokenEdit: permission and expiry change in place; the same token
// keeps working with the new permission at once.
func TestTokenEdit(t *testing.T) {
	s := testServer(t)
	url, cookie, newToken := setupMCP(t, s)
	c, id := newToken(map[string]any{"name": "laptop", "days": 30})
	path := "/api/tokens/" + itoa(id)

	if res, isErr := c.tool("create_group", map[string]any{"name": "Media"}); !isErr {
		t.Fatalf("read-only token made a change: %v", res)
	}
	if code, _ := admin(t, url, "", "PUT", path, map[string]any{"actions": true}); code != 401 {
		t.Fatalf("edit without login: %d", code)
	}
	if code, _ := admin(t, url, cookie, "PUT", path, map[string]any{"direct": true}); code != 400 {
		t.Fatalf("direct without actions: %d", code)
	}
	if code, _ := admin(t, url, cookie, "PUT", "/api/tokens/999", map[string]any{}); code != 404 {
		t.Fatalf("unknown token: %d", code)
	}
	// allow changes without approval, never expire: no new token, no reconnect
	if code, out := admin(t, url, cookie, "PUT", path, map[string]any{"actions": true, "direct": true, "days": 0}); code != 200 {
		t.Fatalf("edit: %d %v", code, out)
	}
	_, list := admin(t, url, cookie, "GET", "/api/tokens", nil)
	tok := list["list"].([]any)[0].(map[string]any)
	if tok["name"] != "laptop" || tok["expires"] != nil || len(tok["scopes"].([]any)) != 3 {
		t.Fatalf("after edit: %v", tok)
	}
	if res, isErr := c.tool("create_group", map[string]any{"name": "Media"}); isErr || res["status"] != "done" {
		t.Fatalf("edited token: %v", res)
	}
	// keep the expiry when days is left out; set one again
	if code, _ := admin(t, url, cookie, "PUT", path, map[string]any{"name": "laptop 2"}); code != 200 {
		t.Fatal(code)
	}
	if code, _ := admin(t, url, cookie, "PUT", path, map[string]any{"days": 1}); code != 200 {
		t.Fatal(code)
	}
	toks, _ := s.store.Tokens(context.Background())
	if toks[0].Name != "laptop 2" || toks[0].Expires == nil || toks[0].Has(store.ScopeActions) {
		t.Fatalf("after second edit: %+v", toks[0])
	}
	if res, isErr := c.tool("create_group", map[string]any{"name": "Other"}); !isErr {
		t.Fatalf("back to read-only, still changes: %v", res)
	}
}

// TestMCPSetup: a proposal is approved in parts; prompts and find_icon.
func TestMCPSetup(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	defer func(d time.Duration) { statusWait = d }(statusWait)
	statusWait = 50 * time.Millisecond
	media, _ := s.store.CreateGroup(ctx, 1, "Media")
	if _, err := s.store.CreateTile(ctx, store.Tile{GroupID: media.ID, Name: "Jellyfin", URL: "http://192.168.1.20:8096"}); err != nil {
		t.Fatal(err)
	}
	// a widget placed in a group: a tile without name or link (it once made
	// every proposed app look like it was on the dashboard already)
	if _, err := s.store.CreateTile(ctx, store.Tile{GroupID: media.ID, Widget: "host"}); err != nil {
		t.Fatal(err)
	}
	url, cookie, newToken := setupMCP(t, s)
	c, _ := newToken(map[string]any{"name": "Claude", "actions": true})

	// the prompt
	pl := c.rpc("prompts/list", nil)["prompts"].([]any)
	if len(pl) != 1 || pl[0].(map[string]any)["name"] != "setup_dashboard" {
		t.Fatalf("prompts: %v", pl)
	}
	pg := c.rpc("prompts/get", map[string]any{"name": "setup_dashboard", "arguments": map[string]any{"focus": "media"}})
	text := pg["messages"].([]any)[0].(map[string]any)["content"].(map[string]any)["text"].(string)
	if !strings.Contains(text, "propose_setup") || !strings.Contains(text, "Focus: media") {
		t.Fatalf("prompt: %s", text)
	}

	// find_icon (the icon list is cached, as after the icon picker used it)
	s.icons.data, _ = json.Marshal([]iconEntry{{Name: "jellyfin"}, {Name: "jellyseerr"}, {Name: "home-assistant", Aliases: []string{"hass"}}, {Name: "grafana"}})
	s.icons.fetched = time.Now()
	res, _ := c.tool("find_icon", map[string]any{"query": "Home Assistant"})
	if icons := res["icons"].([]any); len(icons) == 0 || icons[0] != "home-assistant" {
		t.Fatalf("find_icon: %v", res)
	}
	if res, _ := c.tool("find_icon", map[string]any{"query": "hass"}); res["icons"].([]any)[0] != "home-assistant" {
		t.Fatalf("alias: %v", res)
	}
	if res, _ := c.tool("find_icon", map[string]any{"query": "zzz"}); res["note"] == nil {
		t.Fatalf("no match: %v", res)
	}

	// bad proposals are refused at once
	for _, bad := range []map[string]any{
		{"groups": []any{}},
		{"groups": []any{map[string]any{"name": "", "apps": []any{}}}},
		{"groups": []any{map[string]any{"name": "X", "apps": []any{map[string]any{"name": "Y", "url": "ftp://y"}}}}},
		{"groups": []any{map[string]any{"name": "X", "page": "Nope"}}},
		{"groups": []any{map[string]any{"name": "X"}, map[string]any{"name": "x"}}},
		{"groups": []any{map[string]any{"name": "Media", "apps": []any{map[string]any{"key": "nope"}}}}},
	} {
		if res, isErr := c.tool("propose_setup", bad); !isErr {
			t.Fatalf("%v: %v", bad, res)
		}
	}

	// a proposal: an existing group with a duplicate and a new app, and a new group
	res, _ = c.tool("propose_setup", map[string]any{
		"note": "Sorted by purpose.",
		"groups": []any{
			map[string]any{"name": "media", "apps": []any{
				map[string]any{"name": "Jellyfin", "url": "http://192.168.1.20:8096/"},
				map[string]any{"name": "Plex", "url": "http://192.168.1.21:32400", "icon": "plex"},
			}},
			map[string]any{"name": "Monitoring", "apps": []any{
				map[string]any{"name": "Grafana", "url": "http://192.168.1.30:3000", "icon": "grafana", "healthCheck": false},
				map[string]any{"name": "Uptime Kuma", "url": "http://192.168.1.30:3001"},
			}},
			map[string]any{"name": "Empty new"},
		},
	})
	if res["status"] != "pending" || !strings.Contains(res["summary"].(string), "4 apps in 3 groups (2 new); 1 already") {
		t.Fatalf("proposal: %v", res)
	}
	id := res["request"].(string)
	_, out := admin(t, url, cookie, "GET", "/api/actions", nil)
	card := out["list"].([]any)[0].(map[string]any)
	items := card["details"].(map[string]any)["items"].([]any)
	if card["selectable"] != true || len(items) != 7 {
		t.Fatalf("card: %v", card)
	}
	byID := map[string]map[string]any{}
	for _, it := range items {
		m := it.(map[string]any)
		byID[m["id"].(string)] = m
	}
	if byID["0.0"]["duplicate"] != true || byID["0.0"]["ticked"] != false || byID["0"]["new"] == true || byID["1"]["new"] != true {
		t.Fatalf("items: %v", byID)
	}
	// the admin ticks Plex and Grafana only
	code, out := admin(t, url, cookie, "POST", "/api/actions/"+id+"/approve", map[string]any{"select": []string{"0.1", "1.0"}})
	if code != 200 || out["status"] != "done" {
		t.Fatalf("approve: %d %v", code, out)
	}
	r := out["result"].(map[string]any)
	if strings.Join(toStrings(r["groupsCreated"]), ",") != "Monitoring" || strings.Join(toStrings(r["appsAdded"]), ",") != "Plex,Grafana" {
		t.Fatalf("result: %v", r)
	}
	_, groups, _ := s.layout(ctx)
	names := map[string][]string{}
	for _, g := range groups {
		for _, tl := range g.Tiles {
			if tl.Widget != "" {
				continue
			}
			names[g.Name] = append(names[g.Name], tl.Name)
			if tl.Name == "Grafana" && tl.Ping {
				t.Error("Grafana: health check should be off")
			}
			if tl.Name == "Plex" && (!tl.Ping || tl.Icon != "plex") {
				t.Errorf("Plex: %+v", tl)
			}
		}
	}
	if len(groups) != 2 || strings.Join(names["Media"], ",") != "Jellyfin,Plex" || strings.Join(names["Monitoring"], ",") != "Grafana" {
		t.Fatalf("layout: %v (%d groups)", names, len(groups))
	}
	if st, _ := c.tool("action_status", map[string]any{"request": id}); st["status"] != "done" {
		t.Fatalf("status: %v", st)
	}

	// create_group: refuses a name the page has
	if res, isErr := c.tool("create_group", map[string]any{"name": "monitoring"}); !isErr {
		t.Fatalf("duplicate group: %v", res)
	}
}

func toStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

// TestNetworkScan: only private networks, results as detected apps
// (without what Docker or the dashboard has), admin only, rate-limited.
func TestNetworkScan(t *testing.T) {
	for _, bad := range []string{"8.8.8.0/24", "192.168.0.0/16", "fe80::/64", "nonsense"} {
		if _, err := parseScanNet(bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	if p, err := parseScanNet("192.168.1.77"); err != nil || p.String() != "192.168.1.0/24" {
		t.Fatalf("plain address: %v %v", p, err)
	}
	if hostPort("https://nas.lan/x") != "nas.lan:443" || hostPort("http://192.168.1.5:8080/") != "192.168.1.5:8080" {
		t.Fatal("hostPort")
	}

	s := testServer(t)
	ctx := context.Background()
	g, _ := s.store.CreateGroup(ctx, 1, "Home")
	if _, err := s.store.CreateTile(ctx, store.Tile{GroupID: g.ID, Name: "Router", URL: "http://192.168.1.1"}); err != nil {
		t.Fatal(err)
	}
	// a fake network: the router (on the dashboard), a NAS, a printer
	open := map[string]bool{"192.168.1.1:80": true, "192.168.1.10:5001": true, "192.168.1.20:80": true}
	var dialMu sync.Mutex
	var dialed []netip.Addr
	s.scanDial = func(_ context.Context, a netip.Addr, port int) bool {
		if port == 80 {
			dialMu.Lock()
			dialed = append(dialed, a)
			dialMu.Unlock()
		}
		return open[netip.AddrPortFrom(a, uint16(port)).String()]
	}
	titles := map[string]string{"192.168.1.10:5001": "NAS", "192.168.1.20:80": ""}
	sniff := func(_ context.Context, a netip.Addr, port int) (plugins.LANPage, bool) {
		hp := netip.AddrPortFrom(a, uint16(port)).String()
		scheme := "http"
		if port == 5001 {
			scheme = "https"
		}
		return plugins.LANPage{Port: port, URL: scheme + "://" + hp + "/", Title: titles[hp], Server: "test"}, true
	}
	s.scanNets = func() []netip.Prefix { return nil }

	url, cookie, newToken := setupMCP(t, s)
	if code, _ := admin(t, url, "", "POST", "/api/scan", map[string]any{}); code != 401 {
		t.Fatalf("visitor scan: %d", code)
	}
	if code, out := admin(t, url, cookie, "POST", "/api/scan", map[string]any{}); code != 400 || !strings.Contains(out["error"].(string), "192.168.1.0/24") {
		t.Fatalf("no own network: %d %v", code, out)
	}
	if code, _ := admin(t, url, cookie, "POST", "/api/scan", map[string]any{"network": "1.2.3.0/24"}); code != 400 {
		t.Fatalf("public network: %d", code)
	}

	// run the scan directly (the endpoint starts the same thing in the background)
	found, err := scanNetworks(ctx, []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24")}, s.scanDial, sniff)
	if err != nil || len(found) != 3 || len(dialed) != 254 {
		t.Fatalf("scan: %v %v, %d addresses", found, err, len(dialed))
	}
	s.lan.found = found
	c, _ := newToken(map[string]any{"name": "Claude", "actions": true, "direct": true})
	det, _ := c.tool("detected_apps", nil)
	var got []string
	key := ""
	for _, x := range det["apps"].([]any) {
		m := x.(map[string]any)
		if m["source"] == "network" {
			got = append(got, m["name"].(string)+" "+m["url"].(string))
			if m["name"] == "NAS" {
				key = m["key"].(string)
			}
		}
	}
	if strings.Join(got, "|") != "192.168.1.20 http://192.168.1.20|NAS https://192.168.1.10:5001" {
		t.Fatalf("network apps: %v", got)
	}
	// dismissing hides it; adding works like any detected app
	if res, isErr := c.tool("dismiss_detected_app", map[string]any{"key": key}); isErr {
		t.Fatal(res)
	}
	det, _ = c.tool("detected_apps", nil)
	if len(det["apps"].([]any)) != 1 {
		t.Fatalf("after dismiss: %v", det)
	}

	// the AI asks for a scan: started after approval (direct here), then rate-limited
	s.scanNets = func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24")} }
	if res, isErr := c.tool("scan_network", nil); isErr || res["status"] != "done" {
		t.Fatalf("scan_network: %v", res)
	}
	for i := 0; s.lan.status().Running; i++ {
		if i > 500 {
			t.Fatal("scan doesn't finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st, _ := c.tool("network_scan_status", nil); st["networks"].([]any)[0] != "192.168.1.0/24" {
		t.Fatalf("status: %v", st)
	}
	if code, out := admin(t, url, cookie, "POST", "/api/scan", map[string]any{}); code != 400 || !strings.Contains(out["error"].(string), "wait") {
		t.Fatalf("second scan right away: %d %v", code, out)
	}
}
