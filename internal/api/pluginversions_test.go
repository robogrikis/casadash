package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/robogrikis/casadash/internal/plugins"
)

func TestMeetsVersion(t *testing.T) {
	for _, c := range []struct {
		have, min string
		want      bool
	}{
		{"v0.19.3", "", true},
		{"v0.19.3", "0.20.0", false},
		{"v0.20.0", "0.20.0", true},
		{"0.20.1", "0.20.0", true},
		{"v1.0.0", "0.20.0", true},
		{"v0.20.0-rc1", "0.20.0", true}, // pre-release suffix is ignored, as for releases
		{"dev", "9.0.0", true},          // development builds run anything
		{"test", "0.20.0", true},
		{"v0.19.3", "soon", false}, // unreadable requirement never fits
	} {
		if got := meetsVersion(c.have, c.min); got != c.want {
			t.Errorf("meetsVersion(%q, %q) = %v", c.have, c.min, got)
		}
	}
}

func TestResolveEntry(t *testing.T) {
	base, _ := url.Parse("https://example.com/dist/catalog.json")
	rss := catalogEntry{ID: "rss", Name: "RSS", Version: "1.0.0", Kind: "light", Manifest: "rss/manifest.json",
		Releases: []catalogRelease{
			{Version: "1.0.0", Manifest: "rss/manifest.json"},
			{Version: "1.10.0", Manifest: "rss/1.10.0/manifest.json", MinCasaDash: "0.21.0"},
			{Version: "1.2.0", Manifest: "rss/1.2.0/manifest.json", MinCasaDash: "0.20.0", Description: "With pictures"},
			{Version: "9.0.0", Manifest: "rss/9/manifest.json", MinCasaDash: "later"}, // unreadable: never offered
			{Version: "8.0.0", Manifest: "file:///etc/passwd"},
		}}
	for _, c := range []struct {
		have, version, manifest, later, needs string
	}{
		{"v0.19.3", "1.0.0", "rss/manifest.json", "1.10.0", ""},
		{"v0.20.0", "1.2.0", "rss/1.2.0/manifest.json", "1.10.0", ""},
		{"v0.21.4", "1.10.0", "rss/1.10.0/manifest.json", "", ""}, // 1.10.0 > 1.2.0: semver, not text
		{"dev", "1.10.0", "rss/1.10.0/manifest.json", "", ""},
	} {
		e, ok := resolveEntry(rss, base, c.have)
		wantDesc := ""
		if c.version == "1.2.0" {
			wantDesc = "With pictures"
		}
		if !ok || e.Version != c.version || e.Manifest != "https://example.com/dist/"+c.manifest || e.Needs != c.needs || e.Releases != nil || e.Kind != "light" {
			t.Errorf("%s: %+v", c.have, e)
		}
		if e.Description != wantDesc {
			t.Errorf("%s: description %q", c.have, e.Description)
		}
		if (e.Later == nil) != (c.later == "") || e.Later != nil && e.Later.Version != c.later {
			t.Errorf("%s: later %+v", c.have, e.Later)
		}
	}

	// only for newer CasaDash: listed, but not installable
	fresh := catalogEntry{ID: "new", Version: "1.0.0", Manifest: "new/manifest.json", MinCasaDash: "0.20.0"}
	e, ok := resolveEntry(fresh, base, "v0.19.3")
	if !ok || e.Needs != "0.20.0" || e.Manifest != "" || e.Version != "1.0.0" || e.MinCasaDash != "" {
		t.Errorf("needs newer: %+v", e)
	}
	if e, _ := resolveEntry(fresh, base, "v0.20.0"); e.Needs != "" || e.Manifest != "https://example.com/dist/new/manifest.json" {
		t.Errorf("runs here: %+v", e)
	}
	// the oldest requirement that would do is named
	two := catalogEntry{ID: "two", Releases: []catalogRelease{
		{Version: "2.0.0", Manifest: "a", MinCasaDash: "0.22.0"}, {Version: "1.0.0", Manifest: "b", MinCasaDash: "0.21.0"}}}
	if e, _ := resolveEntry(two, base, "v0.20.0"); e.Needs != "0.21.0" || e.Version != "2.0.0" {
		t.Errorf("needs: %+v", e)
	}
	// nothing usable at all: dropped
	if _, ok := resolveEntry(catalogEntry{ID: "x", Manifest: "javascript:alert(1)"}, base, "v0.20.0"); ok {
		t.Error("kept an entry without a usable release")
	}
	// a plain entry (third-party catalogs, CasaDash 0.19's format) is unchanged
	if e, ok := resolveEntry(catalogEntry{ID: "w", Version: "0.1.0", Kind: "sandboxed", Manifest: "w/manifest.json"}, base, "v0.19.3"); !ok ||
		e.Version != "0.1.0" || e.Kind != "sandboxed" || e.Manifest != "https://example.com/dist/w/manifest.json" || e.Later != nil {
		t.Errorf("plain: %+v", e)
	}
}

// A catalog as casadash-plugins publishes it after the change: "plugins" is
// what CasaDash 0.19 and older read (only versions they can run), releases
// and newerPlugins are for 0.20 and newer.
const versionedCatalog = `{"api":1,"name":"casadash-plugins","plugins":[
	{"id":"rss","name":"RSS feed","version":"1.0.0","kind":"light","manifest":"rss/manifest.json","releases":[
		{"version":"1.1.0","manifest":"rss/1.1.0/manifest.json","minCasaDash":"0.20.0"},
		{"version":"1.0.0","manifest":"rss/manifest.json"}]},
	{"id":"sonarr","name":"Sonarr","version":"1.0.0","kind":"light","manifest":"sonarr/manifest.json"}],
 "newerPlugins":[
	{"id":"fresh","name":"Fresh","version":"1.0.0","kind":"light","manifest":"fresh/1.0.0/manifest.json","minCasaDash":"0.20.0",
	 "releases":[{"version":"1.0.0","manifest":"fresh/1.0.0/manifest.json","minCasaDash":"0.20.0"}]},
	{"id":"rss","name":"duplicate","version":"5.0.0","manifest":"rss/5/manifest.json"}]}`

func lightManifest(id, version, extra string) string {
	return `{"api":1,"id":"` + id + `","name":"` + id + `","version":"` + version + `"` + extra +
		`,"fetch":{"url":"https://example.com/feed","format":"feed"},"widget":{"type":"list","items":"items","item":{"title":"{{.title}}"}}}`
}

func catalogServer(t *testing.T) *httptest.Server {
	t.Helper()
	files := map[string]string{
		"/dist/catalog.json":              versionedCatalog,
		"/dist/rss/manifest.json":         lightManifest("rss", "1.0.0", ""),
		"/dist/rss/1.1.0/manifest.json":   lightManifest("rss", "1.1.0", `,"minCasaDash":"0.20.0"`),
		"/dist/sonarr/manifest.json":      lightManifest("sonarr", "1.0.0", ""),
		"/dist/fresh/1.0.0/manifest.json": lightManifest("fresh", "1.0.0", `,"minCasaDash":"0.20.0","futureField":true`),
		"/dist/future/manifest.json":      lightManifest("future", "1.0.0", `,"minCasaDash":"0.99.0","futureField":true`),
		"/dist/broken/manifest.json":      lightManifest("broken", "1.0.0", `,"futureField":true`),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(b))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func catalogPlugins(t *testing.T, s *Server) map[string]map[string]any {
	t.Helper()
	code, out := call(t, s.handlePluginCatalog, "GET", "/", nil)
	if code != 200 {
		t.Fatalf("catalog: %d %v", code, out)
	}
	got := map[string]map[string]any{}
	for _, p := range out["repos"].([]any)[0].(map[string]any)["plugins"].([]any) {
		e := p.(map[string]any)
		got[e["id"].(string)] = e
	}
	return got
}

func TestPluginCatalogVersions(t *testing.T) {
	srv := catalogServer(t)
	root := srv.URL + "/dist/"

	// CasaDash 0.19.x: the RSS release made for 0.20 is not offered, Fresh
	// is listed as needing 0.20, nothing new can be installed by mistake
	old := testServer(t)
	old.version, old.catalogURL = "v0.19.3", root+"catalog.json"
	got := catalogPlugins(t, old)
	if got["rss"]["version"] != "1.0.0" || got["rss"]["manifest"] != root+"rss/manifest.json" || got["rss"]["name"] != "RSS feed" {
		t.Errorf("rss on 0.19: %v", got["rss"])
	}
	if l, _ := got["rss"]["later"].(map[string]any); l["version"] != "1.1.0" || l["needs"] != "0.20.0" {
		t.Errorf("later on 0.19: %v", got["rss"])
	}
	if got["fresh"]["needs"] != "0.20.0" || got["fresh"]["manifest"] != "" {
		t.Errorf("fresh on 0.19: %v", got["fresh"])
	}
	if _, leaked := got["rss"]["releases"]; leaked {
		t.Error("releases passed to the browser")
	}
	if code, out := call(t, old.handlePluginInstall, "POST", "/", map[string]string{"url": root + "rss/1.1.0/manifest.json"}); code != 400 ||
		!strings.Contains(out["error"].(string), "needs CasaDash 0.20.0 or newer") {
		t.Errorf("installed a plugin for a newer CasaDash: %d %v", code, out)
	}
	// a manifest with fields this CasaDash doesn't know: named by its
	// minimum, not by the field
	if code, out := call(t, old.handlePluginInstall, "POST", "/", map[string]string{"url": root + "fresh/1.0.0/manifest.json"}); code != 400 ||
		!strings.Contains(out["error"].(string), "needs CasaDash 0.20.0") {
		t.Errorf("fresh: %d %v", code, out)
	}
	if code, out := call(t, old.handlePluginInstall, "POST", "/", map[string]string{"url": root + "broken/manifest.json"}); code != 400 ||
		!strings.Contains(out["error"].(string), "futureField") {
		t.Errorf("no minimum: the parse error stays: %d %v", code, out)
	}
	if code, out := call(t, old.handlePluginInstall, "POST", "/", map[string]string{"url": root + "rss/manifest.json"}); code != 200 {
		t.Fatalf("install rss 1.0.0: %d %v", code, out)
	}
	if got := catalogPlugins(t, old); got["rss"]["update"] == true {
		t.Errorf("0.19 offered an update it can't run: %v", got["rss"])
	}

	// CasaDash 0.20: RSS 1.1.0 is offered as an update and installs
	s := testServer(t)
	s.version, s.catalogURL = "v0.20.0", root+"catalog.json"
	if code, out := call(t, s.handlePluginInstall, "POST", "/", map[string]string{"url": root + "rss/manifest.json"}); code != 200 {
		t.Fatalf("install rss 1.0.0: %d %v", code, out)
	}
	got = catalogPlugins(t, s)
	if got["rss"]["version"] != "1.1.0" || got["rss"]["update"] != true || got["rss"]["later"] != nil {
		t.Errorf("rss on 0.20: %v", got["rss"])
	}
	if got["sonarr"]["update"] == true {
		t.Error("update offered for a plugin that isn't installed")
	}
	if got["fresh"]["needs"] != nil || got["fresh"]["manifest"] != root+"fresh/1.0.0/manifest.json" {
		t.Errorf("fresh on 0.20: %v", got["fresh"])
	}
	if code, out := call(t, s.handlePluginInstall, "POST", "/", map[string]string{"url": got["rss"]["manifest"].(string)}); code != 200 || out["updated"] != true {
		t.Fatalf("update rss: %d %v", code, out)
	}
	if got := catalogPlugins(t, s); got["rss"]["update"] == true {
		t.Error("update offered for the version already installed")
	}
	if code, out := call(t, s.handlePluginInstall, "POST", "/", map[string]string{"url": root + "future/manifest.json"}); code != 400 ||
		!strings.Contains(out["error"].(string), "needs CasaDash 0.99.0 or newer (this is v0.20.0)") {
		t.Errorf("future: %d %v", code, out)
	}
}

// The Update button offered any version that differed from the installed
// one, also older ones. Only newer versions from the plugin's own
// repository may be offered.
func TestPluginUpdateOnlyNewer(t *testing.T) {
	srv := catalogServer(t)
	root := srv.URL + "/dist/"
	s := testServer(t)
	s.version, s.catalogURL = "v0.20.0", root+"catalog.json"
	install := func(version, source string) {
		t.Helper()
		mp, err := plugins.Parse([]byte(lightManifest("rss", version, "")))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.addInstalled(t.Context(), installedPlugin{ID: "rss", Source: source, Manifest: mp}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		installed, source string
		want              bool
	}{
		{"1.0.0", root + "rss/manifest.json", true},
		{"1.0.9", root + "rss/manifest.json", true},
		{"1.1.0", root + "rss/1.1.0/manifest.json", false},              // the same
		{"1.2.0", root + "rss/manifest.json", false},                    // newer than the catalog: no downgrade
		{"1.10.0", root + "rss/manifest.json", false},                   // 1.10 > 1.1 (not a text compare)
		{"1.0.0", "https://example.com/other/rss/manifest.json", false}, // from somewhere else
	} {
		install(c.installed, c.source)
		if got := catalogPlugins(t, s)["rss"]["update"] == true; got != c.want {
			t.Errorf("installed %s from %s: update offered = %v", c.installed, c.source, got)
		}
	}
}
