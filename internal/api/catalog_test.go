package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPluginCatalog(t *testing.T) {
	hits := 0
	official := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"api":1,"plugins":[
			{"id":"sonarr","name":"Sonarr","version":"1.0.0","kind":"light","manifest":"sonarr/manifest.json","homepage":"javascript:alert(1)"},
			{"id":"pulse","name":"Pulse","version":"1.1.0","kind":"native","manifest":"pulse/manifest.json","homepage":"https://example.com/pulse"}]}`))
	}))
	defer official.Close()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"api":1,"name":"Someone's plugins","plugins":[
			{"id":"weather","name":"Weather","version":"0.1.0","kind":"sandboxed","manifest":"weather/manifest.json"},
			{"id":"fast","name":"Fast","version":"0.1.0","kind":"native","manifest":"fast/manifest.json"},
			{"id":"bad","name":"Bad","version":"0.1.0","manifest":"file:///etc/passwd"}]}`))
	}))
	defer other.Close()
	s := testServer(t)
	s.catalogURL = official.URL + "/dist/catalog.json"

	// extra repositories: links only, no duplicates, not the official one
	for _, bad := range [][]string{{"ftp://example.com/c.json"}, {"https://user:pw@example.com/c.json"}, {"not a link"}} {
		if code, _ := call(t, s.handlePluginRepos, "PUT", "/", map[string]any{"repos": bad}); code != 400 {
			t.Errorf("accepted %v", bad)
		}
	}
	code, out := call(t, s.handlePluginRepos, "PUT", "/", map[string]any{"repos": []string{other.URL + "/catalog.json", " " + other.URL + "/catalog.json", s.catalogURL, ""}})
	if code != 200 || len(out["repos"].([]any)) != 1 {
		t.Fatalf("repos: %d %v", code, out)
	}

	code, out = call(t, s.handlePluginCatalog, "GET", "/", nil)
	if code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	repos := out["repos"].([]any)
	if len(repos) != 2 {
		t.Fatalf("repos: %v", repos)
	}
	off, oth := repos[0].(map[string]any), repos[1].(map[string]any)
	if off["verified"] != true || oth["verified"] != false || oth["name"] != "Someone's plugins ("+strings.TrimPrefix(other.URL, "http://")+")" {
		t.Errorf("verified flags / names: %v %v", off, oth)
	}
	ps := off["plugins"].([]any)
	if len(ps) != 1 {
		t.Fatalf("Pulse is built in and should not be offered: %v", ps)
	}
	first := ps[0].(map[string]any)
	if first["manifest"] != official.URL+"/dist/sonarr/manifest.json" || first["homepage"] != nil || first["kind"] != "light" {
		t.Errorf("entry: %v", first)
	}
	// another repository can't offer native code, nor non-http links
	ops := oth["plugins"].([]any)
	if len(ops) != 1 || ops[0].(map[string]any)["id"] != "weather" {
		t.Errorf("other repo: %v", ops)
	}
	call(t, s.handlePluginCatalog, "GET", "/", nil)
	if hits != 1 {
		t.Errorf("catalog not cached: %d fetches", hits)
	}
	// plugins from it install, but are not verified
	if !s.verified(official.URL+"/dist/sonarr/manifest.json") || s.verified(other.URL+"/weather/manifest.json") || !s.verified(sourceNative) {
		t.Error("verified()")
	}
	if strings.Contains(mustJSON(out), "passwd") {
		t.Error("file link listed")
	}
}
