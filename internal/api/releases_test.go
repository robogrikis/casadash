package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/robogrikis/casadash/internal/releases"
	"github.com/robogrikis/casadash/internal/store"
)

const relToken = "ghp_0123456789abcdef-test"

// fakeReleases answers like GitHub's releases API for acme/app (v1.2.0
// with notes holding HTML) and acme/tool (v3.0.0); acme/broken fails.
func fakeReleases(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/app/releases":
			fmt.Fprint(w, `[{"tag_name":"v1.2.0","name":"App 1.2","body":"<img src=x onerror=alert(1)> **bold**","html_url":"https://github.com/acme/app/releases/tag/v1.2.0","published_at":"2026-01-02T00:00:00Z"}]`)
		case "/repos/acme/tool/releases":
			fmt.Fprint(w, `[{"tag_name":"v3.0.0","html_url":"https://github.com/acme/tool/releases/tag/v3.0.0","published_at":"2026-01-03T00:00:00Z"}]`)
		default:
			http.Error(w, "boom", http.StatusInternalServerError)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func relDataOf(t *testing.T, out map[string]any) relData {
	t.Helper()
	b, _ := json.Marshal(out["data"])
	var d relData
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatalf("data: %v", out)
	}
	return d
}

func rowOf(d relData, name string) relRow {
	for _, r := range d.Projects {
		if r.Name == name {
			return r
		}
	}
	return relRow{}
}

// TestReleasesWidget: visitors see only the latest versions; "new" is per
// user and follows the installed version; the token stays a secret;
// only Edit or Plugins add the widget.
func TestReleasesWidget(t *testing.T) {
	s := testServer(t)
	s.rel.GitHubAPI = fakeReleases(t).URL
	owner := setupOwner(t, s)
	addUser(t, owner, "kid", "user", "kid-password-test")
	addUser(t, owner, "ed", "manager", "ed-password-test")
	kid := login(t, s, "kid", "kid-password-test")
	visitor := newClient(t, s)

	projects := []any{
		map[string]any{"repo": "acme/app", "name": "App", "installed": "1.1.0"},
		map[string]any{"repo": "https://github.com/acme/tool", "installed": "v3.0.0"},
		map[string]any{"repo": "acme/broken", "name": "Broken"},
		map[string]any{"provider": "forgejo", "base": "http://git.example.invalid:3000", "repo": "me/thing", "name": "Thing"},
	}
	code, wd, _ := owner.do("POST", "/api/plugins/widgets", map[string]any{"plugin": "releases", "private": false,
		"settings": map[string]any{"projects": projects, "token": relToken}}, true)
	if code != 201 {
		t.Fatalf("create: %d %v", code, wd)
	}
	id := wd["id"].(string)
	if strings.Contains(mustJSON(wd), relToken) {
		t.Fatal("the token came back")
	}
	// a user without Edit or Plugins can't add one, not even as their own
	if code, out, _ := kid.do("POST", "/api/plugins/widgets", map[string]any{"plugin": "releases", "own": true,
		"settings": map[string]any{"projects": projects[:1]}}, true); code != 403 {
		t.Fatalf("plain user added a Releases widget: %d %v", code, out)
	}

	// the owner: New and Up to date
	_, out, _ := owner.do("GET", "/api/widgets/plugin/"+id, nil, false)
	d := relDataOf(t, out)
	if !d.Personal || d.Tracked != 4 || d.New != 1 {
		t.Fatalf("owner: %+v", d)
	}
	app := rowOf(d, "App")
	if app.Status != "new" || app.Version != "v1.2.0" || app.Installed != "1.1.0" || !app.Notes {
		t.Errorf("app: %+v", app)
	}
	if tool := rowOf(d, "acme/tool"); tool.Status != "current" {
		t.Errorf("installed is the latest: %+v", tool)
	}
	if b := rowOf(d, "Broken"); b.Status != "" || b.Error == "" {
		t.Errorf("broken: %+v", b)
	}

	// visitors: the latest only
	code, out, resp := visitor.do("GET", "/api/widgets/plugin/"+id, nil, false)
	if code != 200 {
		t.Fatalf("visitor: %d", code)
	}
	raw, _ := json.Marshal(out)
	_ = resp
	vd := relDataOf(t, out)
	if vd.Personal || vd.New != 0 || rowOf(vd, "App").Version != "v1.2.0" {
		t.Errorf("visitor data: %+v", vd)
	}
	for _, leak := range []string{"1.1.0", "installed", "status", "boom", "git.example.invalid:3000\"", relToken} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("visitor sees %q: %s", leak, raw)
		}
	}
	if rowOf(vd, "Broken").Error != visitorWidgetError {
		t.Errorf("visitor error: %+v", rowOf(vd, "Broken"))
	}
	if code, _, _ := visitor.do("POST", "/api/widgets/plugin/"+id+"/viewed", map[string]any{}, true); code != 401 {
		t.Errorf("visitor marked as viewed: %d", code)
	}

	// release notes: JSON with the Markdown as text (the browser escapes it)
	code, notes, resp := visitor.do("GET", "/api/widgets/plugin/"+id+"/notes?i=0", nil, false)
	if code != 200 || notes["notes"] != "<img src=x onerror=alert(1)> **bold**" || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("notes: %d %v %s", code, notes, resp.Header.Get("Content-Type"))
	}
	if code, _, _ := visitor.do("GET", "/api/widgets/plugin/"+id+"/notes?i=9", nil, false); code != 404 {
		t.Errorf("notes out of range: %d", code)
	}

	// mark as viewed: per user (CSRF header needed)
	if code, _, _ := owner.do("POST", "/api/widgets/plugin/"+id+"/viewed", map[string]any{"keys": []string{app.Key}}, false); code != 403 {
		t.Errorf("without the CSRF header: %d", code)
	}
	code, out, _ = owner.do("POST", "/api/widgets/plugin/"+id+"/viewed", map[string]any{"keys": []string{app.Key}}, true)
	if d := relDataOf(t, out); code != 200 || d.New != 0 || rowOf(d, "App").Status != "current" {
		t.Fatalf("after viewing: %d %+v", code, d)
	}
	_, out, _ = kid.do("GET", "/api/widgets/plugin/"+id, nil, false)
	if d := relDataOf(t, out); !d.Personal || rowOf(d, "App").Status != "new" {
		t.Errorf("another user's view changed: %+v", d)
	}
	_, out, _ = kid.do("POST", "/api/widgets/plugin/"+id+"/viewed", map[string]any{}, true) // all
	if d := relDataOf(t, out); d.New != 0 {
		t.Errorf("mark all: %+v", d)
	}

	// refresh: needs Edit or Plugins
	if code, _, _ := kid.do("POST", "/api/widgets/plugin/"+id+"/refresh", nil, true); code != 403 {
		t.Errorf("plain user refreshed: %d", code)
	}
	if code, _, _ := owner.do("POST", "/api/widgets/plugin/"+id+"/refresh", nil, true); code != 200 {
		t.Errorf("refresh: %d", code)
	}

	// the token: masked for the admin, kept when the mask comes back, not in backups
	_, pl, _ := owner.do("GET", "/api/plugins", nil, false)
	if strings.Contains(mustJSON(pl), relToken) || !strings.Contains(mustJSON(pl), tokenMask) {
		t.Error("plugin list must mask the token")
	}
	if code, out, _ := owner.do("PUT", "/api/plugins/widgets/"+id, map[string]any{"title": "Updates", "private": false,
		"settings": map[string]any{"projects": projects, "token": tokenMask}}, true); code != 200 {
		t.Fatalf("update: %d %v", code, out)
	}
	if tok := widgetToken(s.loadPlugins(context.Background()).Widgets[0]); tok != relToken {
		t.Errorf("token lost on save: %q", tok)
	}
	_, _, resp = owner.do("GET", "/api/export", nil, false)
	if b, _ := io.ReadAll(resp.Body); strings.Contains(string(b), relToken) || !strings.Contains(string(b), "acme/app") {
		t.Error("backup holds the token or lost the projects")
	}
	_, _, resp = owner.do("GET", "/api/diagnostics", nil, false)
	if b, _ := io.ReadAll(resp.Body); strings.Contains(string(b), relToken) || strings.Contains(string(b), "git.example.invalid") {
		t.Errorf("diagnostics leak: %s", b)
	}
	_, _, resp = owner.do("GET", "/api/history", nil, false)
	if b, _ := io.ReadAll(resp.Body); strings.Contains(string(b), relToken) {
		t.Error("history holds the token")
	}

	// deleting a user deletes their viewed state
	views, _ := s.store.ReleaseViews(context.Background(), 2)
	if len(views) == 0 {
		t.Fatal("kid's views missing")
	}
	if code, _, _ := owner.do("DELETE", "/api/users/2", nil, true); code != 200 {
		t.Fatalf("delete user: %d", code)
	}
	if views, _ := s.store.ReleaseViews(context.Background(), 2); len(views) != 0 {
		t.Error("views kept after the user went")
	}
}

func TestReleaseStatus(t *testing.T) {
	for _, c := range []struct{ latest, installed, viewed, want string }{
		{"", "", "", ""},
		{"v1.2.0", "", "", "new"},
		{"v1.2.0", "", "v1.2.0", "current"},
		{"v1.2.0", "", "v1.1.0", "new"},
		{"v1.2.0", "1.2.0", "", "current"},
		{"v1.2.0", "1.3.0", "", "current"},
		{"v1.2.0", "1.1.9", "", "new"},
		{"v1.2.0", "1.1.9", "v1.2.0", "current"},
		{"nightly", "nightly", "", "current"},
	} {
		if got := releaseStatus(c.latest, c.installed, c.viewed); got != c.want {
			t.Errorf("releaseStatus(%q, %q, %q) = %q, want %q", c.latest, c.installed, c.viewed, got, c.want)
		}
	}
	for img, tag := range map[string]string{
		"jellyfin/jellyfin:10.10.3":                   "10.10.3",
		"lscr.io/linuxserver/sonarr:4.0.11@sha256:ab": "4.0.11",
		"nginx":                    "latest",
		"192.168.1.5:5000/app":     "latest",
		"192.168.1.5:5000/app:2.1": "2.1",
	} {
		if got := imageTag(img); got != tag {
			t.Errorf("imageTag(%q) = %q, want %q", img, got, tag)
		}
	}
}

// TestReleasesMerge: the single-repository GitHub releases widgets become
// one Releases widget in the first one's place, with the token; recorded in
// the history.
func TestReleasesMerge(t *testing.T) {
	s := testServer(t)
	s.rel.GitHubAPI = fakeReleases(t).URL
	ctx := context.Background()
	installLight(t, s, "github-releases")
	owner := setupOwner(t, s)
	if code, _, _ := owner.do("POST", "/api/releases/merge", nil, true); code != 404 {
		t.Fatalf("nothing to merge: %d", code)
	}
	var ids []string
	for _, w := range []map[string]any{
		{"plugin": "github-releases", "title": "My app releases", "settings": map[string]any{"repo": "acme/app", "token": relToken}},
		{"plugin": "links", "settings": map[string]any{"links": []any{}}},
		{"plugin": "github-releases", "title": "acme/tool", "private": true, "settings": map[string]any{"repo": "acme/tool"}},
	} {
		code, out, _ := owner.do("POST", "/api/plugins/widgets", w, true)
		if code != 201 {
			t.Fatalf("create: %d %v", code, out)
		}
		ids = append(ids, out["id"].(string))
	}
	g, _ := s.store.CreateGroup(ctx, 1, "Updates")
	if _, err := s.store.CreateTile(ctx, store.Tile{GroupID: g.ID, Name: "w", Widget: "plugin:" + ids[0]}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.CreateTile(ctx, store.Tile{GroupID: g.ID, Name: "w", Widget: "plugin:" + ids[2]}); err != nil {
		t.Fatal(err)
	}
	addUser(t, owner, "ed", "manager", "ed-password-test")
	ed := login(t, s, "ed", "ed-password-test")
	if code, _, _ := ed.do("POST", "/api/releases/merge", nil, true); code != 403 {
		t.Fatalf("merge without Plugins: %d", code)
	}
	code, out, _ := owner.do("POST", "/api/releases/merge", nil, true)
	if code != 200 || out["merged"] != 2.0 || strings.Contains(mustJSON(out), relToken) {
		t.Fatalf("merge: %d %v", code, out)
	}
	ws := s.loadPlugins(ctx).Widgets
	if len(ws) != 2 || ws[0].Plugin != releasesID || ws[1].Plugin != "links" || ws[0].Private {
		t.Fatalf("widgets after merge: %+v", ws)
	}
	ps := widgetProjects(ws[0])
	if len(ps) != 2 || ps[0].Name != "My app" || ps[1].Name != "" || ps[1].Repo != "acme/tool" || widgetToken(ws[0]) != relToken {
		t.Fatalf("projects: %+v token %q", ps, widgetToken(ws[0]))
	}
	tiles, _ := s.store.Tiles(ctx)
	got := tilesWidgets(tiles)
	if !strings.Contains(got, "plugin:"+ws[0].ID) || strings.Contains(got, ids[0]) || strings.Contains(got, ids[2]) {
		t.Errorf("tiles: %s", got)
	}
	for _, tl := range tiles {
		if tl.Widget == "plugin:"+ws[0].ID && tl.Size != "2x3" {
			t.Errorf("merged widget's cell: %q", tl.Size)
		}
	}
	_, hist, _ := owner.do("GET", "/api/history", nil, false)
	if h := mustJSON(hist); !strings.Contains(h, `added widget \"Releases\"`) || !strings.Contains(h, `removed widget \"My app releases\"`) {
		t.Errorf("merge not in the history: %v", hist)
	}
}

// TestMCPReleases: the releases tool says what is new for the token's user.
func TestMCPReleases(t *testing.T) {
	s := testServer(t)
	s.rel.GitHubAPI = fakeReleases(t).URL
	url, cookie, newToken := setupMCP(t, s)
	c, _ := newToken(map[string]any{"name": "laptop"})
	if res, isErr := c.tool("releases", nil); isErr || res["tracked"] != 0.0 || !strings.Contains(mustJSON(res), "no Releases widget") {
		t.Fatalf("no widget: %v", res)
	}
	code, wd := admin(t, url, cookie, "POST", "/api/plugins/widgets", map[string]any{"plugin": "releases",
		"settings": map[string]any{"projects": []any{map[string]any{"repo": "acme/app"}, map[string]any{"repo": "acme/tool", "installed": "3.0.0"}}, "token": relToken}})
	if code != 201 {
		t.Fatalf("create: %d %v", code, wd)
	}
	res, isErr := c.tool("releases", map[string]any{"new_only": true})
	if isErr || res["new"] != 1.0 || res["tracked"] != 2.0 || len(res["projects"].([]any)) != 1 || strings.Contains(mustJSON(res), relToken) {
		t.Fatalf("releases: %v", res)
	}
	if p := res["projects"].([]any)[0].(map[string]any); p["latest"] != "v1.2.0" || p["status"] != "new" {
		t.Errorf("project: %v", p)
	}
	// widget_data shows the latest only, no per-user status
	out, _ := c.tool("widget_data", map[string]any{"widget": wd["id"]})
	if strings.Contains(mustJSON(out), "\"status\"") || !strings.Contains(mustJSON(out), "v1.2.0") {
		t.Errorf("widget_data: %v", out)
	}
}

// TestReleasesNotify: off by default; the first look only notes the
// versions; a newer one is notified once.
func TestReleasesNotify(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	ver := "v1.0.0"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `[{"tag_name":%q,"published_at":"2026-01-02T00:00:00Z","html_url":"https://github.com/acme/app/releases"}]`, ver)
	}))
	defer srv.Close()
	s.rel.GitHubAPI = srv.URL
	owner := setupOwner(t, s)
	if code, out, _ := owner.do("POST", "/api/plugins/widgets", map[string]any{"plugin": "releases",
		"settings": map[string]any{"projects": []any{map[string]any{"repo": "acme/app", "name": "App"}}}}, true); code != 201 {
		t.Fatalf("create: %d %v", code, out)
	}
	if defaultNotify().Projects.On {
		t.Fatal("must be off by default: it asks services in the background")
	}
	st := s.loadSettings(ctx)
	st.Notify.Projects = NotifySource{On: true}
	if err := s.store.SetJSON(ctx, "settings", st); err != nil {
		t.Fatal(err)
	}
	count := func() int {
		list, _, _ := s.store.Notifications(ctx, 100)
		n := 0
		for _, x := range list {
			if x.Source == "projects" {
				n++
			}
		}
		return n
	}
	s.checkProjects(ctx)
	if count() != 0 {
		t.Fatal("the first look must only note the version")
	}
	ver = "v1.1.0"
	s.rel = newFetcherFor(srv.URL) // a fresh cache, as after six hours
	s.checkProjects(ctx)
	s.checkProjects(ctx)
	list, _, _ := s.store.Notifications(ctx, 10)
	if count() != 1 || !strings.Contains(list[0].Title, "App v1.1.0 is out") {
		t.Fatalf("notifications: %+v", list)
	}
}

func newFetcherFor(github string) *releases.Fetcher {
	f := releases.New("test")
	f.GitHubAPI = github
	return f
}
