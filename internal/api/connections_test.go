package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/robogrikis/casadash/internal/plugins"
)

const (
	testPiholePW  = "0123456789abcdef-pihole"
	testPiholePW2 = "0123456789abcdef-other"
	testGHToken   = "0123456789abcdef-github"
)

// oldWidgets is plugin state as CasaDash 0.19 saved it: every widget with its
// own address and secret.
func oldWidgets(t *testing.T, s *Server) {
	t.Helper()
	installLight(t, s, "github-releases", "rss")
	ps := s.loadPlugins(context.Background())
	ps.Installed = append(ps.Installed, installedPlugin{ID: "pihole", Source: sourceNative}, installedPlugin{ID: "pulse", Source: sourceNative})
	ps.Widgets = []pluginWidget{
		{ID: "wp1", Plugin: "pihole", Title: "DNS", Enabled: true, Settings: map[string]any{"url": "http://192.168.1.2", "password": testPiholePW, "insecure": false}},
		{ID: "wp2", Plugin: "pihole", Title: "DNS 2", Enabled: true, Settings: map[string]any{"url": "http://192.168.1.2/", "password": testPiholePW, "insecure": false}},
		{ID: "wp3", Plugin: "pihole", Title: "Other", Enabled: true, Settings: map[string]any{"url": "http://192.168.1.2", "password": testPiholePW2, "insecure": false}},
		{ID: "wr", Plugin: "rss", Enabled: true, Settings: map[string]any{"url": "https://example.com/feed", "count": float64(5)}},
		{ID: "wg1", Plugin: "github-releases", Enabled: true, Settings: map[string]any{"repo": "a/b", "count": float64(3), "token": testGHToken}},
		{ID: "wg2", Plugin: "releases", Enabled: true, Settings: map[string]any{"projects": []any{map[string]any{"provider": "github", "repo": "c/d"}}, "token": testGHToken}},
		{ID: "wn", Plugin: "pulse", Enabled: true, Settings: map[string]any{"count": float64(5)}}, // nothing to share
	}
	ps.ConnectionsSet = false
	if err := s.savePlugins(context.Background(), ps); err != nil {
		t.Fatal(err)
	}
}

func widgetByID(ps pluginState, id string) pluginWidget {
	for _, wd := range ps.Widgets {
		if wd.ID == id {
			return wd
		}
	}
	return pluginWidget{}
}

// TestConnectionsMigration: widget settings become connections once; equal
// address + secret + options share one; widgets still run with the same
// settings; the old state is kept.
func TestConnectionsMigration(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	oldWidgets(t, s)
	before := s.loadPlugins(ctx)
	for range 2 {
		if err := s.migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	ps := s.loadPlugins(ctx)
	if !ps.ConnectionsSet || len(ps.Connections) != 3 {
		t.Fatalf("connections: %+v", ps.Connections)
	}
	w1, w2, w3 := widgetByID(ps, "wp1"), widgetByID(ps, "wp2"), widgetByID(ps, "wp3")
	if w1.Connection == "" || w1.Connection != w2.Connection || w3.Connection == w1.Connection {
		t.Fatalf("pi-hole widgets: %q %q %q", w1.Connection, w2.Connection, w3.Connection)
	}
	if g1, g2 := widgetByID(ps, "wg1"), widgetByID(ps, "wg2"); g1.Connection == "" || g1.Connection != g2.Connection {
		t.Fatalf("GitHub token not shared: %q %q", g1.Connection, g2.Connection)
	}
	if wr, wn := widgetByID(ps, "wr"), widgetByID(ps, "wn"); wr.Connection != "" || wn.Connection != "" {
		t.Fatalf("feed or empty widget got a connection: %+v %+v", wr, wn)
	}
	for _, wd := range ps.Widgets {
		for k := range wd.Settings {
			if k == "password" || k == "token" || (k == "url" && wd.Plugin == "pihole") {
				t.Errorf("widget %s still holds %s", wd.ID, k)
			}
		}
		// the same settings as before reach the plugin
		want := widgetByID(before, wd.ID).Settings
		if mustJSON(s.effective(ps, wd)) != mustJSON(want) && wd.ID != "wp2" {
			t.Errorf("widget %s runs with %v, was %v", wd.ID, s.effective(ps, wd), want)
		}
	}
	c, _ := ps.conn(w1.Connection)
	if c.Kind != "pihole" || c.Name != "Pi-hole (192.168.1.2)" || c.Secrets["password"] != testPiholePW {
		t.Fatalf("pi-hole connection: %+v", c)
	}
	if c3, _ := ps.conn(w3.Connection); c3.Name != "Pi-hole (192.168.1.2) 2" {
		t.Fatalf("second name: %q", c3.Name)
	}
	var kept pluginState
	if ok, _ := s.store.GetJSON(ctx, preConnectionsKey, &kept); !ok || len(kept.Widgets) != len(before.Widgets) || kept.ConnectionsSet {
		t.Fatalf("old state not kept: %v %+v", ok, kept)
	}
}

func TestConnectionsAPI(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	pulse := fakePulse(t)
	ps := s.loadPlugins(ctx)
	ps.Installed = append(ps.Installed, installedPlugin{ID: "pulse", Source: sourceNative})
	_ = s.savePlugins(ctx, ps)

	code, out := call(t, s.handleConnectionCreate, "POST", "/", map[string]any{"kind": "pulse", "url": pulse.URL, "secrets": map[string]any{"token": testPulseToken}})
	if code != 201 {
		t.Fatalf("create: %d %v", code, out)
	}
	id := out["id"].(string)
	if strings.Contains(mustJSON(out), testPulseToken) || out["secrets"].(map[string]any)["token"] != tokenMask {
		t.Fatalf("create answer: %v", out)
	}
	if code, out := call(t, s.handleConnectionCreate, "POST", "/", map[string]any{"kind": "pulse", "url": "ftp://x"}); code != 400 {
		t.Fatalf("bad address accepted: %d %v", code, out)
	}
	if code, out := call(t, s.handleConnectionCreate, "POST", "/", map[string]any{"kind": "nothing", "url": pulse.URL}); code != 400 {
		t.Fatalf("unknown kind accepted: %d %v", code, out)
	}
	// the mask sent back keeps the secret; the kind can't change
	code, out = call(t, s.handleConnectionUpdate, "PUT", "/", map[string]any{"name": "Lab Pulse", "kind": "pulse", "url": pulse.URL,
		"externalUrl": "https://pulse.example.com", "secrets": map[string]any{"token": tokenMask}}, "id", id)
	if code != 200 || out["name"] != "Lab Pulse" {
		t.Fatalf("update: %d %v", code, out)
	}
	if c, _ := s.loadPlugins(ctx).conn(id); c.Secrets["token"] != testPulseToken {
		t.Fatalf("mask overwrote the secret: %+v", c)
	}
	if code, _ := call(t, s.handleConnectionUpdate, "PUT", "/", map[string]any{"kind": "pihole", "url": pulse.URL}, "id", id); code != 400 {
		t.Fatalf("kind changed: %d", code)
	}
	if code, out := call(t, s.handleConnectionTest, "POST", "/", map[string]any{"id": id, "url": pulse.URL, "secrets": map[string]any{"token": tokenMask}}); code != 200 || out["ok"] != true {
		t.Fatalf("test: %d %v", code, out)
	}
	if code, out := call(t, s.handleConnectionTest, "POST", "/", map[string]any{"kind": "pulse", "url": pulse.URL, "secrets": map[string]any{"token": "wrong-token"}}); code != 200 || out["ok"] != false {
		t.Fatalf("test with a wrong token: %d %v", code, out)
	}

	// a widget that uses it: holds only its own settings, runs with both
	code, out = call(t, s.handleWidgetCreate, "POST", "/", map[string]any{"plugin": "pulse", "connection": id, "settings": map[string]any{"count": 3}})
	if code != 201 || out["connection"] != id {
		t.Fatalf("widget: %d %v", code, out)
	}
	wid := out["id"].(string)
	wd := widgetByID(s.loadPlugins(ctx), wid)
	if wd.Settings["url"] != nil || wd.Settings["token"] != nil || wd.Settings["count"] != float64(3) {
		t.Fatalf("widget settings: %v", wd.Settings)
	}
	if code, out := call(t, s.handlePluginTest(), "POST", "/", map[string]any{"plugin": "pulse", "id": wid, "connection": id, "settings": map[string]any{"count": 3}}); code != 200 || out["error"] != nil {
		t.Fatalf("widget test: %d %v", code, out)
	}
	// "new" with the same service reuses the connection
	code, out = call(t, s.handleWidgetCreate, "POST", "/", map[string]any{"plugin": "pulse", "connection": "new",
		"settings": map[string]any{"url": pulse.URL, "token": testPulseToken, "count": 5}})
	if code != 201 || out["connection"] != id {
		t.Fatalf("new connection not merged: %d %v", code, out)
	}
	// own settings still work
	code, out = call(t, s.handleWidgetCreate, "POST", "/", map[string]any{"plugin": "pulse", "settings": map[string]any{"url": pulse.URL, "token": testPulseToken}})
	if code != 201 || out["connection"] != nil {
		t.Fatalf("own settings: %d %v", code, out)
	}
	// switching a widget to its own settings keeps the connection's secret
	code, out = call(t, s.handleWidgetUpdate, "PUT", "/", map[string]any{"title": "Mine", "connection": ""}, "id", wid)
	if code != 200 || out["connection"] != nil || out["settings"].(map[string]any)["token"] != tokenMask {
		t.Fatalf("to own settings: %d %v", code, out)
	}
	if wd := widgetByID(s.loadPlugins(ctx), wid); wd.Settings["token"] != testPulseToken || wd.Settings["url"] != pulse.URL {
		t.Fatalf("own settings after switch: %v", wd.Settings)
	}

	// no secret in the lists
	for name, h := range map[string]http.HandlerFunc{"connections": s.handleConnections, "plugins": s.handlePluginsList} {
		if _, out := call(t, h, "GET", "/", nil); strings.Contains(mustJSON(out), testPulseToken) {
			t.Errorf("%s leaks the secret", name)
		}
	}
	// in use: can't be deleted
	if code, out := call(t, s.handleConnectionDelete, "DELETE", "/", nil, "id", id); code != 409 || !strings.Contains(out["error"].(string), "used by") {
		t.Fatalf("delete in use: %d %v", code, out)
	}
}

// handlePluginTest is the widget test handler (named for readability).
func (s *Server) handlePluginTest() http.HandlerFunc { return s.handleWidgetTest }

func TestConnectionExternalLinks(t *testing.T) {
	s := testServer(t)
	ps := pluginState{Connections: []connection{{ID: "c1", Kind: "radarr", URL: "http://10.0.0.5:7878/", ExternalURL: "https://radarr.example.com"}}}
	res := plugins.Result{Link: "http://10.0.0.5:7878", Items: []plugins.Item{
		{Link: "http://10.0.0.5:7878/activity/queue"}, {Link: "http://10.0.0.5:78789/x"}, {Link: "https://elsewhere.example.com/"}}}
	out := s.externalLinks(ps, pluginWidget{Connection: "c1"}, res)
	want := []string{"https://radarr.example.com/activity/queue", "http://10.0.0.5:78789/x", "https://elsewhere.example.com/"}
	if out.Link != "https://radarr.example.com" {
		t.Errorf("link: %s", out.Link)
	}
	for i, it := range out.Items {
		if it.Link != want[i] {
			t.Errorf("item %d: %s", i, it.Link)
		}
	}
	if res.Items[0].Link != "http://10.0.0.5:7878/activity/queue" {
		t.Error("the cached result was changed")
	}
}

// TestConnectionsBackup: backups hold connections without secrets; restoring
// keeps the secrets here; an old backup links its widgets to the existing
// connections again.
func TestConnectionsBackup(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	setupMCP(t, s) // restoring needs an owner
	oldWidgets(t, s)
	oldBackup := s.stripSecrets(s.loadPlugins(ctx)) // as 0.19 exported it
	if err := s.migrate(ctx); err != nil {
		t.Fatal(err)
	}
	ps := s.loadPlugins(ctx)
	conns := len(ps.Connections)

	rec := httptest.NewRecorder()
	s.handleExport(rec, httptest.NewRequest("GET", "/", nil))
	body := rec.Body.String()
	if strings.Contains(body, testPiholePW) || strings.Contains(body, testGHToken) || !strings.Contains(body, `"connections"`) {
		t.Fatalf("export: secrets or connections wrong: %s", body)
	}
	restore := func(b []byte) {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/", strings.NewReader(string(b)))
		s.handleImportBackup(rec, req)
		if rec.Code != 200 {
			t.Fatalf("restore: %d %s", rec.Code, rec.Body)
		}
	}
	restore([]byte(body))
	ps = s.loadPlugins(ctx)
	w1 := widgetByID(ps, "wp1")
	if len(ps.Connections) != conns || s.effective(ps, w1)["password"] != testPiholePW {
		t.Fatalf("after restore: %d connections, %v", len(ps.Connections), s.effective(ps, w1))
	}

	// a backup from 0.19: no connections, widgets without secrets
	var b map[string]any
	_ = json.Unmarshal([]byte(body), &b)
	b["plugins"] = oldBackup
	raw, _ := json.Marshal(b)
	restore(raw)
	ps = s.loadPlugins(ctx)
	if len(ps.Connections) != conns {
		t.Fatalf("old backup made new connections: %+v", ps.Connections)
	}
	for _, id := range []string{"wp1", "wp2", "wp3", "wg1", "wg2"} {
		wd := widgetByID(ps, id)
		if wd.Connection == "" {
			t.Errorf("%s not linked again: %+v", id, wd)
		}
	}
	if s.effective(ps, widgetByID(ps, "wp3"))["password"] != testPiholePW2 || s.effective(ps, widgetByID(ps, "wg2"))["token"] != testGHToken {
		t.Fatal("secrets lost after restoring an old backup")
	}
}

// TestConnectionsHistory: changes are recorded without secrets, undo works
// across the migration, a connection taken back by undo leaves its widgets
// working.
func TestConnectionsHistory(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	pulse := fakePulse(t)
	url, cookie, _ := setupMCP(t, s)
	req := func(method, path string, body any) map[string]any {
		t.Helper()
		code, out := admin(t, url, cookie, method, path, body)
		if code >= 300 {
			t.Fatalf("%s %s: %d %v", method, path, code, out)
		}
		return out
	}
	latest := func() map[string]any {
		return req("GET", "/api/history", nil)["entries"].([]any)[0].(map[string]any)
	}
	undo := func(e map[string]any) (int, map[string]any) {
		return admin(t, url, cookie, "POST", "/api/history/"+itoa(int64(e["id"].(float64)))+"/undo", map[string]any{})
	}
	req("POST", "/api/plugins", map[string]any{"id": "pulse"})

	// a widget from before connections (own settings), renamed, then migrated
	wid := req("POST", "/api/plugins/widgets", map[string]any{"plugin": "pulse", "title": "One", "settings": map[string]any{"url": pulse.URL, "token": testPulseToken}})["id"].(string)
	req("PUT", "/api/plugins/widgets/"+wid, map[string]any{"title": "Two"})
	renamed := latest()
	ps := s.loadPlugins(ctx)
	ps.ConnectionsSet = false
	_ = s.savePlugins(ctx, ps)
	if err := s.migrateConnections(ctx); err != nil {
		t.Fatal(err)
	}
	cid := widgetByID(s.loadPlugins(ctx), wid).Connection
	if cid == "" {
		t.Fatal("not migrated")
	}
	if code, out := undo(renamed); code != 200 {
		t.Fatalf("undo across the migration: %d %v", code, out)
	}
	ps = s.loadPlugins(ctx)
	wd := widgetByID(ps, wid)
	if wd.Title != "One" || wd.Connection != cid || s.effective(ps, wd)["token"] != testPulseToken || wd.Settings["url"] != nil {
		t.Fatalf("after undo: %+v (effective %v)", wd, s.effective(ps, wd))
	}

	// connection changes are recorded, without secrets
	req("PUT", "/api/connections/"+cid, map[string]any{"name": "Pulse lab", "kind": "pulse", "url": pulse.URL, "secrets": map[string]any{"token": tokenMask}})
	if e := latest(); !strings.Contains(e["summary"].(string), `connection "Pulse lab"`) {
		t.Fatalf("summary: %v", e["summary"])
	}
	all, _ := s.store.HistoryAfter(ctx, 0)
	hist := mustJSON(all)
	if len(all) == 0 || strings.Contains(hist, testPulseToken) {
		t.Fatalf("history holds the secret (or nothing): %d bytes", len(hist))
	}

	// a new connection, a widget moved onto it, then the connection undone:
	// the widget keeps working with a copy of its settings
	c2 := req("POST", "/api/connections", map[string]any{"name": "Second", "kind": "pulse", "url": pulse.URL + "/", "secrets": map[string]any{"token": testPulseToken}})["id"].(string)
	added := latest()
	req("PUT", "/api/plugins/widgets/"+wid, map[string]any{"title": "One", "connection": c2})
	if code, out := undo(added); code != 409 {
		t.Fatalf("undo without the later change: %d %v", code, out)
	}
	if code, out := admin(t, url, cookie, "POST", "/api/history/"+itoa(int64(added["id"].(float64)))+"/undo", map[string]any{"withLater": true}); code != 200 {
		t.Fatalf("undo with later: %d %v", code, out)
	}
	ps = s.loadPlugins(ctx)
	if _, ok := ps.conn(c2); ok || widgetByID(ps, wid).Connection != cid {
		t.Fatalf("after undoing the new connection: %+v", widgetByID(ps, wid))
	}

	// deleting an unused connection, undone: it comes back without its secret
	req("PUT", "/api/plugins/widgets/"+wid, map[string]any{"title": "One", "connection": ""})
	req("DELETE", "/api/connections/"+cid, nil)
	code, out := undo(latest())
	if code != 200 || !strings.Contains(mustJSON(out), "without its secrets") {
		t.Fatalf("undo delete: %d %v", code, out)
	}
	if c, ok := s.loadPlugins(ctx).conn(cid); !ok || len(c.Secrets) != 0 || c.URL != pulse.URL {
		t.Fatalf("connection back: %v %+v", ok, c)
	}
}

// TestConnectionsMCPAndDiagnostics: list_connections never shows secrets,
// add_widget can use a connection, update_widget can't change its address;
// the diagnostics report holds neither secrets nor addresses.
func TestConnectionsMCPAndDiagnostics(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	oldWidgets(t, s)
	if err := s.migrate(ctx); err != nil {
		t.Fatal(err)
	}
	url, cookie, newToken := setupMCP(t, s)
	c, _ := newToken(map[string]any{"name": "ai", "actions": true, "direct": true})
	res, isErr := c.tool("list_connections", nil)
	if isErr || len(res["connections"].([]any)) != 3 {
		t.Fatalf("list_connections: %v", res)
	}
	j := mustJSON(res)
	if strings.Contains(j, testPiholePW) || strings.Contains(j, testGHToken) || !strings.Contains(j, "App password") {
		t.Fatalf("list_connections: %s", j)
	}
	cid := widgetByID(s.loadPlugins(ctx), "wp1").Connection
	res, isErr = c.tool("add_widget", map[string]any{"plugin": "pihole", "connection": "Pi-hole (192.168.1.2)", "title": "From AI"})
	if isErr {
		t.Fatalf("add_widget with a connection: %v", res)
	}
	var wid string
	for _, wd := range s.loadPlugins(ctx).Widgets {
		if wd.Title == "From AI" {
			wid = wd.ID
			if wd.Connection != cid || wd.Settings["password"] != nil {
				t.Fatalf("AI widget: %+v", wd)
			}
		}
	}
	if res, isErr := c.tool("add_widget", map[string]any{"plugin": "pihole", "connection": cid, "settings": map[string]any{"url": "http://203.0.113.9"}}); !isErr {
		t.Fatalf("address next to a connection accepted: %v", res)
	}
	if res, isErr := c.tool("add_widget", map[string]any{"plugin": "rss", "connection": cid, "settings": map[string]any{"url": "https://example.com/f"}}); !isErr {
		t.Fatalf("connection for a plugin without one: %v", res)
	}
	if res, isErr := c.tool("update_widget", map[string]any{"widget": wid, "settings": map[string]any{"url": "http://203.0.113.9"}}); !isErr {
		t.Fatalf("connection address changed through MCP: %v", res)
	}
	if res, isErr := c.tool("update_widget", map[string]any{"widget": wid, "title": "Renamed"}); isErr {
		t.Fatalf("rename: %v", res)
	}
	if out, _ := c.tool("list_widgets", nil); !strings.Contains(mustJSON(out), "Pi-hole (192.168.1.2)") {
		t.Fatalf("list_widgets doesn't name the connection: %v", out)
	}

	code, rep := admin(t, url, cookie, "GET", "/api/diagnostics", nil)
	j = mustJSON(rep)
	if code != 200 || strings.Contains(j, testPiholePW) || strings.Contains(j, testGHToken) || strings.Contains(j, "192.168.1.2") || !strings.Contains(j, `"connections"`) {
		t.Fatalf("diagnostics: %d %s", code, j)
	}
}

// The GitHub token test asks GitHub's rate limit with the token, and says
// when GitHub refuses it.
func TestConnectionGitHubTest(t *testing.T) {
	s := testServer(t)
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rate_limit" || r.Header.Get("Authorization") != "Bearer "+testGHToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"rate":{"limit":5000,"remaining":4999}}`))
	}))
	defer gh.Close()
	old := githubAPI
	githubAPI = gh.URL
	defer func() { githubAPI = old }()
	code, out := call(t, s.handleConnectionTest, "POST", "/", map[string]any{"kind": "github", "secrets": map[string]any{"token": testGHToken}})
	if code != 200 || out["ok"] != true || !strings.Contains(out["message"].(string), "4999 of 5000") {
		t.Fatalf("good token: %d %v", code, out)
	}
	code, out = call(t, s.handleConnectionTest, "POST", "/", map[string]any{"kind": "github", "secrets": map[string]any{"token": "nope-nope"}})
	if code != 200 || out["ok"] != false || strings.Contains(mustJSON(out), "nope-nope") {
		t.Fatalf("bad token: %d %v", code, out)
	}
}
