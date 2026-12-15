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
		"settings":[{"key":"ip","label":"Address","type":"text"},{"key":"tok","label":"Token","type":"secret"}],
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
			Action    string `json:"action"`
			State     struct{ Runs int }
			Dismissed []string
		}
		_ = json.Unmarshal(input, &in)
		var granted struct{ Error string }
		_ = json.Unmarshal(lan([]byte(`{"op":"nothing"}`)), &granted)
		b, _ := json.Marshal(map[string]any{
			"title": "lan: " + granted.Error,
			"link":  "http://192.168.1.x/" + strings.Join(in.Dismissed, ","),
			"state": map[string]int{"Runs": in.State.Runs + 1},
			"found": map[string]string{"ip": "192.168.1.x", "tok": "leak", "other": "x"},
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
	if v := data(false); v["suggestions"] != nil || v["found"] != nil {
		t.Errorf("visitor sees suggestions or found values: %v", v)
	}
	// found values: only for the plugin's own text/url settings
	if f, _ := admin["found"].(map[string]any); len(f) != 1 || f["ip"] != "192.168.1.x" {
		t.Errorf("found: %v", admin["found"])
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
	// the action's result is the widget's latest: no extra run
	if res := s.plugEng.Peek(id); res == nil || len(res.Suggestions) != 2 || !s.pluginSuggests(ctx, s.loadPlugins(ctx)) {
		t.Errorf("action result not kept: %+v", res)
	}
	// a widget off the dashboard still offers its apps in Detected apps
	if code, _ := call(t, s.handleWidgetUpdate, "PUT", "/", map[string]any{"title": "PS5", "enabled": false}, "id", id); code != 200 {
		t.Fatalf("hide: %d", code)
	}
	rec := httptest.NewRecorder()
	s.handleSuggestions(rec, httptest.NewRequest("GET", "/", nil))
	var hidden struct{ Items []suggestion }
	_ = json.Unmarshal(rec.Body.Bytes(), &hidden)
	if len(hidden.Items) != 2 {
		t.Errorf("hidden widget's suggestions: %s", rec.Body.String())
	}
	call(t, s.handleWidgetUpdate, "PUT", "/", map[string]any{"title": "PS5", "enabled": true}, "id", id)

	// dismissed and already-added links are left out
	if code, _ := call(t, s.handleSuggestionDismiss, "POST", "/", map[string]string{"key": "port:6969"}, "id", id); code != 200 {
		t.Fatalf("dismiss: %d", code)
	}
	g, _ := s.store.CreateGroup(ctx, 1, "Games")
	if _, err := s.store.CreateTile(ctx, store.Tile{GroupID: g.ID, Name: "Uploader", URL: "http://192.168.1.x:9180"}); err != nil {
		t.Fatal(err)
	}
	after := data(true)
	if sg := after["suggestions"]; sg != nil {
		t.Errorf("after dismiss and add: %v", sg)
	}
	if after["link"] != "http://192.168.1.x/port:6969" {
		t.Errorf("the plugin should be told what was dismissed (and run again): %v", after["link"])
	}
	if code, _ := call(t, s.handleSuggestionRestore, "DELETE", "/", nil, "id", id); code != 200 {
		t.Fatalf("restore: %d", code)
	}
	rec = httptest.NewRecorder()
	s.handleSuggestions(rec, httptest.NewRequest("GET", "/", nil))
	var resp struct {
		Items     []suggestion
		Dismissed int
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	all := resp.Items
	if len(all) != 1 || all[0].Key != "port:6969" || all[0].Source != "plugin" || all[0].From != "PS5" || all[0].Widget != id {
		t.Errorf("all suggestions: %+v", all)
	}
	if code, _ := call(t, s.handleSuggestionDismiss, "POST", "/", map[string]string{"key": "x"}, "id", "nope"); code != 404 {
		t.Errorf("dismiss on a missing widget: %d", code)
	}

	// one dismiss endpoint for both kinds, one restore for all
	if code, _ := call(t, s.handleDismiss, "POST", "/", map[string]string{"key": "docker|host|qbit|http://192.168.1.x:6881"}); code != 200 {
		t.Fatalf("docker dismiss: %d", code)
	}
	if code, _ := call(t, s.handleDismiss, "POST", "/", map[string]string{"widget": id, "key": "port:6969"}); code != 200 {
		t.Fatalf("plugin dismiss: %d", code)
	}
	if !s.dismissedDocker(ctx)["docker|host|qbit|http://192.168.1.x:6881"] || len(s.loadPlugins(ctx).Widgets[0].Dismissed) != 1 {
		t.Error("not dismissed")
	}
	rec = httptest.NewRecorder()
	s.handleSuggestions(rec, httptest.NewRequest("GET", "/", nil))
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Dismissed != 2 || len(resp.Items) != 0 {
		t.Errorf("after dismissing: %+v", resp)
	}
	if code, _ := call(t, s.handleRestoreAll, "DELETE", "/", nil); code != 200 {
		t.Fatalf("restore all: %d", code)
	}
	if len(s.dismissedDocker(ctx)) != 0 || len(s.loadPlugins(ctx).Widgets[0].Dismissed) != 0 {
		t.Error("restore all left some")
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
