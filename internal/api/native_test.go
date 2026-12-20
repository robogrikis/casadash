package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robogrikis/casadash/internal/health"
	"github.com/robogrikis/casadash/internal/store"
)

const testPulseToken = "0123456789abcdef-test"

// a Pulse that answers /api/state; it puts the token into a name to check
// that the plugin's output is scrubbed of secrets
func fakePulse(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/state" || r.Header.Get("X-API-Token") != testPulseToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"resources":[
			{"id":"h","type":"agent","name":"pve","status":"online","cpu":{"current":12}},
			{"id":"c1","type":"app-container","name":"jellyfin","parentId":"h","status":"running"},
			{"id":"c2","type":"app-container","name":"leak-` + testPulseToken + `","parentId":"h","status":"exited"},
			{"id":"i1","type":"docker-image","name":"nginx","parentId":"h","status":"online"}],
			"activeAlerts":[]}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// The old built-in Pulse widget becomes a widget of the built-in Pulse
// plugin, in the same grid place, and runs natively.
func TestBuiltinPulseMigration(t *testing.T) {
	pulse := fakePulse(t)
	s := testServer(t)
	ctx := context.Background()
	st := s.loadSettings(ctx)
	st.Pulse = &PulseConfig{URL: pulse.URL, Token: testPulseToken}
	st.Widgets.Pulse = true
	if err := s.store.SetJSON(ctx, "settings", st); err != nil {
		t.Fatal(err)
	}
	g, _ := s.store.CreateGroup(ctx, 1, "Infra")
	if _, err := s.store.CreateTile(ctx, store.Tile{GroupID: g.ID, Widget: "pulse", Size: "2x2"}); err != nil {
		t.Fatal(err)
	}

	for range 2 { // running it again changes nothing
		if err := s.migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if st := s.loadSettings(ctx); st.Pulse != nil || st.Widgets.Pulse {
		t.Errorf("old settings kept: %+v", st)
	}
	ps := s.loadPlugins(ctx)
	if len(ps.Widgets) != 1 || ps.Widgets[0].Plugin != "pulse" || ps.Widgets[0].Settings["token"] != testPulseToken {
		t.Fatalf("widgets: %+v", ps.Widgets)
	}
	wid := ps.Widgets[0].ID
	tiles, _ := s.store.Tiles(ctx)
	if len(tiles) != 1 || tiles[0].Widget != "plugin:"+wid || tiles[0].Size != "2x2" {
		t.Errorf("grid tile: %+v", tiles)
	}

	code, out := call(t, s.handleWidgetData, "GET", "/", nil, "id", wid)
	if code != 200 || out["error"] != nil {
		t.Fatalf("%d %v", code, out)
	}
	stats := map[string]any{}
	for _, v := range out["stats"].([]any) {
		m := v.(map[string]any)
		stats[m["label"].(string)] = m["value"]
	}
	if stats["Containers"] != "1/2" { // the image is not a container
		t.Errorf("stats: %v", stats)
	}
	raw := mustJSON(out)
	if strings.Contains(raw, testPulseToken) || !strings.Contains(raw, "leak-••••") {
		t.Errorf("token not scrubbed from native output")
	}
}

// Native plugins are offered, installed and removed like others, without a
// download; a downloaded package can't take a native plugin's id.
func TestNativePluginInstall(t *testing.T) {
	s := testServer(t)
	if code, _ := call(t, s.handlePluginUninstall, "DELETE", "/", nil, "id", "pulse"); code != 404 {
		t.Errorf("uninstall before install: %d", code)
	}
	if code, out := call(t, s.handlePluginInstall, "POST", "/", map[string]string{"id": "pulse"}); code != 200 || out["verified"] != true {
		t.Fatalf("install: %d %v", code, out)
	}
	_, out := call(t, s.handlePluginsList, "GET", "/", nil)
	found := false
	for _, v := range out["installed"].([]any) {
		p := v.(map[string]any)
		if p["manifest"].(map[string]any)["id"] == "pulse" {
			found = p["native"] == true && p["kind"] == "native" && p["verified"] == true && p["source"] == sourceNative
		}
	}
	if !found {
		t.Errorf("pulse not listed as native: %v", out["installed"])
	}
	pkg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "manifest.json") {
			_, _ = w.Write([]byte(`{"api":1,"id":"pulse","name":"Fake","version":"9.0.0",
				"fetch":{"url":"https://example.com/x","format":"json"},
				"widget":{"type":"stats","stats":[{"label":"a","value":"b"}]}}`))
			return
		}
		w.WriteHeader(404)
	}))
	defer pkg.Close()
	if code, out := call(t, s.handlePluginInstall, "POST", "/", map[string]string{"url": pkg.URL + "/pulse/manifest.json"}); code != 409 {
		t.Errorf("install over the native plugin: %d %v", code, out)
	}
	if code, _ := call(t, s.handlePluginUninstall, "DELETE", "/", nil, "id", "pulse"); code != 200 {
		t.Errorf("uninstall: %d", code)
	}
}

// Setups from CasaDash 0.7 and older keep working without a download:
// bundled Light plugins become installs from the plugin repository, native
// plugins with widgets stay installed, and a WebAssembly install of a
// plugin that is native now switches to the native one.
func TestUpgradeFromBundled(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	old := pluginState{
		Installed: []installedPlugin{
			{ID: "rss", Source: "bundled"},
			{ID: "pihole", Source: "https://example.com/dist/pihole/manifest.json"},
		},
		Widgets: []pluginWidget{
			{ID: "w1", Plugin: "rss", Enabled: true, Settings: map[string]any{"url": "https://example.com/feed"}},
			{ID: "w2", Plugin: "pulse", Enabled: true, Settings: map[string]any{"url": "http://192.168.1.10:7655"}},
			{ID: "w3", Plugin: "pihole", Enabled: true, Settings: map[string]any{"url": "http://192.168.1.2"}},
		},
		PrivacySet: true,
	}
	if err := s.store.SetJSON(ctx, "plugins", old); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var saved pluginState
	if _, err := s.store.GetJSON(ctx, "plugins", &saved); err != nil {
		t.Fatal(err)
	}
	src := map[string]string{}
	for _, ip := range saved.Installed {
		src[ip.ID] = ip.Source
		if ip.ID == "rss" && (ip.Manifest == nil || ip.Manifest.ID != "rss" || ip.Readme == "") {
			t.Errorf("rss package not stored: %+v", ip)
		}
	}
	if src["rss"] != s.officialManifest("rss") || src["pulse"] != sourceNative || src["pihole"] != sourceNative || len(saved.Installed) != 3 {
		t.Errorf("sources: %v", src)
	}
	// the Pulse address moved into a connection (0.20) and still reaches the widget
	if len(saved.Widgets) != 3 || s.effective(saved, saved.Widgets[1])["url"] != "http://192.168.1.10:7655" {
		t.Errorf("widgets changed: %+v", saved.Widgets)
	}
}

// A fresh install gets one widget: CasaDash's release notes.
func TestStarter(t *testing.T) {
	ctx := context.Background()
	if ps := testServer(t).loadPlugins(ctx); len(ps.Widgets) != 0 {
		t.Fatalf("tests run without the starter: %+v", ps)
	}
	open := func(dir string, password bool) *Server {
		st, err := store.Open(filepath.Join(dir, "test.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		if password {
			_ = st.SetJSON(ctx, "auth", authData{Hash: "x"})
		}
		pinger := health.New(func(context.Context) ([]health.Target, error) { return nil, nil }, time.Minute)
		s, err := New(Options{Store: st, Pinger: pinger, DataDir: dir, Version: "test", Starter: true})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open(t.TempDir(), false)
	ps := s.loadPlugins(ctx)
	if len(ps.Widgets) != 1 || ps.Widgets[0].Plugin != "rss" || ps.Widgets[0].Settings["url"] != starterFeed || len(ps.Installed) != 1 {
		t.Fatalf("starter: %+v", ps)
	}
	// removed widgets stay removed
	ps.Widgets = nil
	_ = s.savePlugins(ctx, ps)
	_ = s.migrate(ctx)
	if ps := s.loadPlugins(ctx); len(ps.Widgets) != 0 {
		t.Errorf("starter came back: %+v", ps.Widgets)
	}
	// not for an existing dashboard that never had plugins
	if ps := open(t.TempDir(), true).loadPlugins(ctx); len(ps.Widgets) != 0 {
		t.Errorf("starter added to an existing dashboard: %+v", ps.Widgets)
	}
}

func TestActionRateLimit(t *testing.T) {
	var l rateLimit
	now := time.Now()
	for i := range actionsPerMinute {
		if !l.allow("w1", now.Add(time.Duration(i)*time.Second)) {
			t.Fatalf("run %d refused", i)
		}
	}
	if l.allow("w1", now.Add(20*time.Second)) {
		t.Error("over the limit allowed")
	}
	if !l.allow("w2", now.Add(20*time.Second)) {
		t.Error("limit is per widget")
	}
	if !l.allow("w1", now.Add(61*time.Second)) {
		t.Error("limit not lifted after a minute")
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
