package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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

func TestNativePluginIsBuiltIn(t *testing.T) {
	s := testServer(t)
	if code, out := call(t, s.handlePluginUninstall, "DELETE", "/", nil, "id", "pulse"); code != 400 {
		t.Errorf("uninstall: %d %v", code, out)
	}
	_, out := call(t, s.handlePluginsList, "GET", "/", nil)
	found := false
	for _, v := range out["installed"].([]any) {
		p := v.(map[string]any)
		if p["manifest"].(map[string]any)["id"] == "pulse" {
			found = p["native"] == true
		}
	}
	if !found {
		t.Errorf("pulse not listed as built in: %v", out["installed"])
	}
	// a downloaded package can't take its place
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
		t.Errorf("install over the built-in plugin: %d %v", code, out)
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
