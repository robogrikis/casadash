package releases

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v1.2.3", "1.2.3", 0},
		{"v1.10.0", "v1.9.9", 1},
		{"1.2", "1.2.0", 0},
		{"1.2.3", "1.2.3-rc1", 1},
		{"1.2.3-rc2", "1.2.3-rc10", -1},
		{"1.2.3-beta", "1.2.3-alpha", 1},
		{"2.0.0-alpha", "1.9.9", 1},
		{"release-10.9.1", "10.9.0", 1},
		{"jellyfin-10.10.3", "v10.10.2", 1},
		{"2024.12.01", "2024.11.30", 1},
		{"20241201", "20241130", 1},
		{"1.27.3", "1.27.3-alpine", 1},
		{"1.0.0+build5", "1.0.0", 0},
	}
	for _, c := range cases {
		a, oka := ParseVersion(c.a)
		b, okb := ParseVersion(c.b)
		if !oka || !okb {
			t.Fatalf("%q or %q didn't parse", c.a, c.b)
		}
		if got := Compare(a, b); got != c.want {
			t.Errorf("Compare(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
	for _, bad := range []string{"latest", "stable", "", "main", "some-very-long-prefix-without-digits-1.0"} {
		if _, ok := ParseVersion(bad); ok {
			t.Errorf("%q should not parse", bad)
		}
	}
	if v, _ := ParseVersion("v2.0.0-RC.1"); !v.Pre {
		t.Error("rc should be a pre-release")
	}
	if v, _ := ParseVersion("1.2.3-ls45"); v.Pre {
		t.Error("-ls45 is a build, not a pre-release")
	}
	if n, ok := Newer("v1.3.0", "1.2.9"); !n || !ok {
		t.Error("Newer")
	}
	if _, ok := Newer("latest", "1.0"); ok {
		t.Error("Newer must say when it can't tell")
	}
}

func TestPick(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 1, d, 0, 0, 0, 0, time.UTC) }
	list := []Release{
		{Version: "v2.1.0-rc1", Pre: true, Published: day(9)},
		{Version: "v1.9.5", Published: day(8)}, // a fix for the old branch, after 2.0
		{Version: "v2.0.0", Published: day(5)},
	}
	if r := pick(list, Project{Provider: GitHub}); r.Version != "v2.0.0" {
		t.Errorf("highest stable: %v", r.Version)
	}
	if r := pick(list, Project{Provider: GitHub, Pre: true}); r.Version != "v2.1.0-rc1" {
		t.Errorf("with pre-releases: %v", r.Version)
	}
	if r := pick(list, Project{Provider: GitHub, Filter: `^v1\.`}); r.Version != "v1.9.5" {
		t.Errorf("filter: %v", r.Version)
	}
	// tags that don't all parse: the most recent
	odd := []Release{{Version: "spring", Published: day(1)}, {Version: "autumn", Published: day(3)}}
	if r := pick(odd, Project{Provider: GitHub}); r.Version != "autumn" {
		t.Errorf("by date: %v", r.Version)
	}
	// registries: plain versions before variants, never "latest"
	tags := []Release{{Version: "latest"}, {Version: "1.27.4-alpine"}, {Version: "1.27.3"}, {Version: "1.27-perl"}, {Version: "1.28.0-rc1", Pre: true}}
	if r := pick(tags, Project{Provider: Docker}); r.Version != "1.27.3" {
		t.Errorf("registry: %v", r.Version)
	}
	if r := pick(tags, Project{Provider: Docker, Filter: `-alpine$`}); r.Version != "1.27.4-alpine" {
		t.Errorf("registry filter: %v", r.Version)
	}
	if r := pick(nil, Project{Provider: GitHub}); r != nil {
		t.Error("nothing to pick")
	}
}

func TestClean(t *testing.T) {
	in := []any{
		map[string]any{"provider": "github", "repo": "jellyfin/jellyfin", "installed": "10.9.0", "junk": "x"},
		map[string]any{"repo": "https://codeberg.org/forgejo/forgejo"},
		map[string]any{"repo": "https://hub.docker.com/_/nginx"},
		map[string]any{"provider": "ghcr", "repo": "ghcr.io/Home-Assistant/home-assistant", "container": "/homeassistant"},
		map[string]any{"provider": "forgejo", "base": "http://192.168.1.50:3000/", "repo": "me/tool"},
		map[string]any{"provider": "github", "repo": "jellyfin/jellyfin", "installed": "10.9.0"}, // twice
	}
	out, err := Clean(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 5 {
		t.Fatalf("got %d projects", len(out))
	}
	ps := Projects(any(out))
	if ps[0].Install != "10.9.0" || out[0].(map[string]any)["junk"] != nil {
		t.Errorf("first: %+v", out[0])
	}
	if ps[1].Provider != Forgejo || ps[1].Base != "https://codeberg.org" || ps[1].Repo != "forgejo/forgejo" {
		t.Errorf("codeberg address: %+v", ps[1])
	}
	if ps[2].Provider != Docker || ps[2].Repo != "nginx" || ps[2].Page() != "https://hub.docker.com/_/nginx" {
		t.Errorf("docker address: %+v", ps[2])
	}
	if ps[3].Repo != "home-assistant/home-assistant" || ps[3].Container != "homeassistant" {
		t.Errorf("ghcr: %+v", ps[3])
	}
	if ps[4].Base != "http://192.168.1.50:3000" || ps[4].Key() != "forgejo:http://192.168.1.50:3000/me/tool" {
		t.Errorf("self-hosted: %+v %s", ps[4], ps[4].Key())
	}
	for _, bad := range []map[string]any{
		{"repo": "no-slash"},
		{"provider": "forgejo", "base": "ftp://x", "repo": "a/b"},
		{"provider": "forgejo", "base": "https://user:pw@example.com", "repo": "a/b"},
		{"provider": "github", "repo": "a/b", "filter": "("},
		{"provider": "dockerhub", "repo": "Bad Name"},
		{"provider": "svn", "repo": "a/b"},
		{"provider": "github", "repo": "a/b", "container": "a b"},
		{"provider": "github", "repo": "a/b", "icon": "javascript:alert(1)"},
		{"provider": "github", "repo": "a/b", "icon": "x\" onerror=\"y"},
	} {
		if _, err := Clean([]any{bad}); err == nil {
			t.Errorf("%v should be refused", bad)
		}
	}
	if _, err := Clean(make([]any, MaxProjects+1)); err == nil {
		t.Error("too many projects")
	}
}

// fakeGitHub answers like GitHub's releases API, with an ETag.
func fakeGitHub(t *testing.T, hits *atomic.Int32, limit *atomic.Bool) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if limit.Load() {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", fmt.Sprint(time.Now().Add(30*time.Minute).Unix()))
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if r.URL.Path != "/repos/acme/app/releases" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		fmt.Fprint(w, `[{"tag_name":"v1.2.0","name":"One two","body":"<script>x</script> **notes**","html_url":"https://github.com/acme/app/releases/tag/v1.2.0","published_at":"2026-01-02T00:00:00Z"},
			{"tag_name":"v1.3.0-beta","prerelease":true,"published_at":"2026-01-05T00:00:00Z"},
			{"tag_name":"v9","draft":true}]`)
	}))
}

func TestFetchCacheAndETag(t *testing.T) {
	var hits atomic.Int32
	var limit atomic.Bool
	srv := fakeGitHub(t, &hits, &limit)
	defer srv.Close()
	f := New("test")
	f.GitHubAPI = srv.URL
	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	f.Now = func() time.Time { return now }
	p := Project{Provider: GitHub, Repo: "acme/app"}
	st := f.Get(context.Background(), p, "", false)
	if st.Error != "" || st.Latest == nil || st.Latest.Version != "v1.2.0" || !strings.Contains(st.Latest.Notes, "**notes**") {
		t.Fatalf("first: %+v", st)
	}
	// a second widget, another user: the same cached fetch
	f.Get(context.Background(), Project{Provider: GitHub, Repo: "ACME/app", Pre: true}, "", false)
	if hits.Load() != 1 {
		t.Fatalf("shared cache: %d requests", hits.Load())
	}
	if st := f.Peek(Project{Provider: GitHub, Repo: "acme/app", Pre: true}); st.Latest.Version != "v1.3.0-beta" {
		t.Errorf("pre-release from the same list: %+v", st.Latest)
	}
	// after Every: asks again with the ETag, keeps the list on 304
	now = now.Add(Every + time.Minute)
	f.Get(context.Background(), p, "", true)
	if hits.Load() != 2 {
		t.Fatalf("refresh: %d requests", hits.Load())
	}
	if st := f.Peek(p); st.Latest == nil || st.Latest.Version != "v1.2.0" || !st.Fetched.Equal(now) {
		t.Errorf("304 keeps the list: %+v", st)
	}
	// on demand: at most once a minute
	f.Get(context.Background(), p, "", true)
	if hits.Load() != 2 {
		t.Errorf("forced refresh within a minute asked again")
	}
}

func TestRateLimitBackoff(t *testing.T) {
	var hits atomic.Int32
	var limit atomic.Bool
	limit.Store(true)
	srv := fakeGitHub(t, &hits, &limit)
	defer srv.Close()
	f := New("test")
	f.GitHubAPI = srv.URL
	now := time.Now()
	f.Now = func() time.Time { return now }
	p := Project{Provider: GitHub, Repo: "acme/app"}
	st := f.Get(context.Background(), p, "", false)
	if !strings.Contains(st.Error, "rate limit") {
		t.Fatalf("want a rate-limit error, got %+v", st)
	}
	// every repository on that host waits, forced or not
	other := Project{Provider: GitHub, Repo: "acme/other"}
	now = now.Add(5 * time.Minute)
	f.Get(context.Background(), p, "", true)
	f.Get(context.Background(), other, "", true)
	if hits.Load() != 1 {
		t.Fatalf("asked %d times while rate limited", hits.Load())
	}
	if st := f.Peek(other); !strings.Contains(st.Error, "wait") {
		t.Errorf("the other repository should say it waits: %+v", st)
	}
	// after the reset time it asks again
	limit.Store(false)
	now = now.Add(time.Hour)
	if st := f.Get(context.Background(), p, "", true); st.Error != "" || st.Latest == nil {
		t.Errorf("after the wait: %+v", st)
	}
}

func TestRegistries(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v2/repositories/library/nginx/tags":
			fmt.Fprint(w, `{"results":[{"name":"latest","last_updated":"2026-01-03T00:00:00Z"},{"name":"1.27.3","last_updated":"2026-01-02T00:00:00Z"},{"name":"1.27.3-alpine"}]}`)
		case r.URL.Path == "/token":
			if r.URL.Query().Get("scope") != "repository:acme/app:pull" {
				http.Error(w, "bad scope", 400)
				return
			}
			fmt.Fprint(w, `{"token":"0123456789abcdef-test"}`)
		case r.URL.Path == "/v2/acme/app/tags/list":
			if r.Header.Get("Authorization") != "Bearer 0123456789abcdef-test" {
				http.Error(w, "no", 401)
				return
			}
			if r.URL.Query().Get("last") == "" {
				w.Header().Set("Link", `</v2/acme/app/tags/list?last=2.0.0&n=1000>; rel="next"`)
				fmt.Fprint(w, `{"tags":["1.0.0","2.0.0","latest"]}`)
				return
			}
			fmt.Fprint(w, `{"tags":["2.1.0","sha-abc"]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	f := New("test")
	f.DockerAPI, f.GHCRAPI = srv.URL, srv.URL
	if st := f.Get(context.Background(), Project{Provider: Docker, Repo: "nginx"}, "", false); st.Latest == nil || st.Latest.Version != "1.27.3" {
		t.Errorf("docker hub: %+v", st)
	}
	if st := f.Get(context.Background(), Project{Provider: GHCR, Repo: "acme/app"}, "", false); st.Latest == nil || st.Latest.Version != "2.1.0" {
		t.Errorf("ghcr: %+v", st)
	}
	if st := f.Get(context.Background(), Project{Provider: Docker, Repo: "nobody/none"}, "", false); !strings.Contains(st.Error, "not found") {
		t.Errorf("missing image: %+v", st)
	}
}

func TestNoRedirectToOtherHost(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `[]`) }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, strings.Replace(other.URL, "127.0.0.1", "localhost", 1)+"/x", http.StatusFound)
	}))
	defer srv.Close()
	f := New("test")
	st := f.Get(context.Background(), Project{Provider: Forgejo, Base: srv.URL, Repo: "a/b"}, "", false)
	if !strings.Contains(st.Error, "redirect") {
		t.Errorf("want the redirect refused, got %+v", st)
	}
}
