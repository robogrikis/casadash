package api

import (
	"bytes"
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

func testServer(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	pinger := health.New(func(context.Context) ([]health.Target, error) { return nil, nil }, time.Minute)
	s, err := New(Options{Store: st, Pinger: pinger, DataDir: dir, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func call(t *testing.T, h http.HandlerFunc, method, target string, body any, pathVals ...string) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, target, &buf)
	for i := 0; i+1 < len(pathVals); i += 2 {
		req.SetPathValue(pathVals[i], pathVals[i+1])
	}
	rec := httptest.NewRecorder()
	h(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

const feedXML = `<?xml version="1.0"?><rss version="2.0"><channel><title>Test feed</title>
<item><title>Hello</title><link>https://example.com/hello</link></item></channel></rss>`

func TestPluginLifecycle(t *testing.T) {
	s := testServer(t)
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(feedXML)) }))
	defer feed.Close()

	// catalog lists the bundled plugins as available
	_, list := call(t, s.handlePluginsList, "GET", "/api/plugins", nil)
	if n := len(list["available"].([]any)); n < 2 {
		t.Fatalf("available: %v", list["available"])
	}
	if code, _ := call(t, s.handlePluginInstall, "POST", "/", map[string]string{"id": "nope"}); code != 404 {
		t.Errorf("unknown bundled plugin: %d", code)
	}
	for _, id := range []string{"rss", "github-releases"} {
		if code, out := call(t, s.handlePluginInstall, "POST", "/", map[string]string{"id": id}); code != 200 {
			t.Fatalf("install %s: %d %v", id, code, out)
		}
	}

	// widgets: settings validated, secrets masked and kept
	if code, _ := call(t, s.handleWidgetCreate, "POST", "/", map[string]any{"plugin": "rss", "settings": map[string]any{"url": "ftp://x"}}); code != 400 {
		t.Errorf("bad url accepted: %d", code)
	}
	code, rssW := call(t, s.handleWidgetCreate, "POST", "/", map[string]any{"plugin": "rss", "title": "News", "settings": map[string]any{"url": feed.URL}})
	if code != 201 {
		t.Fatalf("create rss widget: %d %v", code, rssW)
	}
	_, ghW := call(t, s.handleWidgetCreate, "POST", "/", map[string]any{"plugin": "github-releases", "settings": map[string]any{"repo": "a/b", "token": "ghp_secret"}})
	ghID := ghW["id"].(string)
	if ghW["settings"].(map[string]any)["token"] != tokenMask {
		t.Errorf("token not masked on create: %v", ghW)
	}
	_, list = call(t, s.handlePluginsList, "GET", "/api/plugins", nil)
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), "ghp_secret") {
		t.Error("secret leaked in plugin list")
	}
	// saving with the mask keeps the token; title change applies
	code, upd := call(t, s.handleWidgetUpdate, "PUT", "/", map[string]any{"title": "Releases", "settings": map[string]any{"repo": "a/b", "token": tokenMask}}, "id", ghID)
	if code != 200 || upd["title"] != "Releases" {
		t.Fatalf("update: %d %v", code, upd)
	}
	ps := s.loadPlugins(context.Background())
	for _, wd := range ps.Widgets {
		if wd.ID == ghID && wd.Settings["token"] != "ghp_secret" {
			t.Errorf("token lost on update: %v", wd.Settings)
		}
	}

	// public data: rendered widget, visible to visitors (Public is on by default)
	rssID := rssW["id"].(string)
	code, data := call(t, s.handleWidgetData, "GET", "/", nil, "id", rssID)
	if code != 200 || data["title"] != "Test feed" || len(data["items"].([]any)) != 1 {
		t.Errorf("widget data: %d %v", code, data)
	}
	visible := func() int {
		_, st := call(t, s.handleState, "GET", "/", nil)
		return len(st["widgets"].([]any))
	}
	if n := visible(); n != 2 { // in the side column of the public Home page
		t.Errorf("visible widgets: %d", n)
	}
	// a private widget is hidden from visitors
	if code, _ := call(t, s.handleWidgetUpdate, "PUT", "/", map[string]any{"title": "Feed", "private": true}, "id", rssID); code != 200 {
		t.Fatalf("make private: %d", code)
	}
	if code, _ := call(t, s.handleWidgetData, "GET", "/", nil, "id", rssID); code != 404 {
		t.Errorf("private widget served to visitor: %d", code)
	}
	if n := visible(); n != 1 {
		t.Errorf("private widget listed: %d", n)
	}

	// backup has no secrets
	bp := s.stripSecrets(s.loadPlugins(context.Background()))
	raw, _ = json.Marshal(bp)
	if strings.Contains(string(raw), "ghp_secret") || len(bp.Widgets) != 2 {
		t.Errorf("backup: %s", raw)
	}

	// uninstall removes the plugin's widgets
	if code, _ := call(t, s.handlePluginUninstall, "DELETE", "/", nil, "id", "github-releases"); code != 200 {
		t.Fatal("uninstall failed")
	}
	ps = s.loadPlugins(context.Background())
	if len(ps.Installed) != 2 || len(ps.Widgets) != 1 || ps.Widgets[0].Plugin != "rss" { // rss + built-in pulse
		t.Errorf("after uninstall: %+v", ps)
	}
}
