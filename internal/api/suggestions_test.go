package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/robogrikis/casadash/internal/plugins"
	"github.com/robogrikis/casadash/internal/store"
)

// lanSuggester is a native plugin that needs LAN access, counts its runs in
// its state and suggests two links.
func lanSuggester(t *testing.T, s *Server) {
	t.Helper()
	m, err := plugins.ParseNative([]byte(`{"api":1,"id":"sugtest","name":"Suggest test","version":"1.0.0",
		"permissions":{"lan":true},"actions":[{"id":"scan","label":"Scan"}],"code":{"every":"1m"}}`))
	if err != nil {
		t.Fatal(err)
	}
	s.natives = append(s.natives, plugins.Package{Manifest: m, Readme: "test", Native: true})
	if s.plugEng.Natives == nil {
		s.plugEng.Natives = map[string]plugins.NativeFunc{}
	}
	s.plugEng.Natives["sugtest"] = func(_ context.Context, input []byte, _ func([]byte) []byte, lan func([]byte) []byte, _ func(string)) []byte {
		var in struct {
			Action string `json:"action"`
			State  struct{ Runs int }
		}
		_ = json.Unmarshal(input, &in)
		var granted struct{ Error string }
		_ = json.Unmarshal(lan([]byte(`{"op":"nothing"}`)), &granted)
		b, _ := json.Marshal(map[string]any{
			"title": "lan: " + granted.Error,
			"state": map[string]int{"Runs": in.State.Runs + 1},
			"suggestions": []map[string]string{
				{"key": "port:6969", "name": "Web UI", "url": "http://192.168.1.x:6969/"},
				{"key": "port:9180", "name": "Upload", "url": "http://192.168.1.x:9180/"},
			}})
		return b
	}
}

func TestPluginSuggestions(t *testing.T) {
	s := testServer(t)
	lanSuggester(t, s)
	ctx := context.Background()

	// LAN access must be confirmed at install
	if code, out := call(t, s.handlePluginInstall, "POST", "/", map[string]any{"id": "sugtest"}); code != 400 || !strings.Contains(out["error"].(string), "local network") {
		t.Fatalf("install without grant: %d %v", code, out)
	}
	if code, out := call(t, s.handlePluginInstall, "POST", "/", map[string]any{"id": "sugtest", "grants": []string{"lan"}}); code != 200 {
		t.Fatalf("install: %d %v", code, out)
	}
	_, w := call(t, s.handleWidgetCreate, "POST", "/", map[string]any{"plugin": "sugtest", "title": "PS5"})
	id := w["id"].(string)

	data := func(admin bool) map[string]any {
		req := httptest.NewRequest("GET", "/", nil)
		if admin {
			req = adminRequest(t, s, "GET", "/")
		}
		req.SetPathValue("id", id)
		rec := httptest.NewRecorder()
		s.handleWidgetData(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}

	admin := data(true)
	if sg, _ := admin["suggestions"].([]any); len(sg) != 2 {
		t.Fatalf("admin suggestions: %v", admin)
	}
	if !strings.Contains(admin["title"].(string), "unknown LAN operation") {
		t.Errorf("granted plugin should reach the LAN code: %v", admin["title"])
	}
	if _, ok := admin["state"]; ok {
		t.Errorf("state sent to the browser: %v", admin)
	}
	if v := data(false); v["suggestions"] != nil {
		t.Errorf("visitor sees suggestions: %v", v)
	}
	// state is saved and given back
	if ps := s.loadPlugins(ctx); string(ps.Widgets[0].State) != `{"Runs":1}` {
		t.Errorf("state: %s", ps.Widgets[0].State)
	}
	if code, _ := call(t, s.handleWidgetAction, "POST", "/", map[string]string{"action": "scan"}, "id", id); code != 200 {
		t.Fatalf("action: %d", code)
	}
	if ps := s.loadPlugins(ctx); string(ps.Widgets[0].State) != `{"Runs":2}` {
		t.Errorf("state after action: %s", ps.Widgets[0].State)
	}

	// dismissed and already-added links are left out
	if code, _ := call(t, s.handleSuggestionDismiss, "POST", "/", map[string]string{"key": "port:6969"}, "id", id); code != 200 {
		t.Fatalf("dismiss: %d", code)
	}
	g, _ := s.store.CreateGroup(ctx, 1, "Games")
	if _, err := s.store.CreateTile(ctx, store.Tile{GroupID: g.ID, Name: "Uploader", URL: "http://192.168.1.x:9180"}); err != nil {
		t.Fatal(err)
	}
	if sg := data(true)["suggestions"]; sg != nil {
		t.Errorf("after dismiss and add: %v", sg)
	}
	if code, _ := call(t, s.handleSuggestionRestore, "DELETE", "/", nil, "id", id); code != 200 {
		t.Fatalf("restore: %d", code)
	}
	rec := httptest.NewRecorder()
	s.handleSuggestions(rec, httptest.NewRequest("GET", "/", nil))
	var all []suggestion
	_ = json.Unmarshal(rec.Body.Bytes(), &all)
	if len(all) != 1 || all[0].Key != "port:6969" || all[0].Source != "plugin" || all[0].From != "PS5" || all[0].Widget != id {
		t.Errorf("all suggestions: %+v", all)
	}
	if code, _ := call(t, s.handleSuggestionDismiss, "POST", "/", map[string]string{"key": "x"}, "id", "nope"); code != 404 {
		t.Errorf("dismiss on a missing widget: %d", code)
	}

	// without the grant the plugin runs, but every LAN call is refused
	ps := s.loadPlugins(ctx)
	ps.Installed[0].Grants = nil
	_ = s.savePlugins(ctx, ps)
	s.plugEng.Forget("")
	if title := data(true)["title"].(string); !strings.Contains(title, "not granted") {
		t.Errorf("without grant: %q", title)
	}
}
