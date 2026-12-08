package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	bundled "github.com/robogrikis/casadash/plugins"
)

var now = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

func engine() *Engine {
	e := NewEngine("CasaDash-test")
	e.Now = func() time.Time { return now }
	return e
}

func mustParse(t *testing.T, s string) *Manifest {
	t.Helper()
	m, err := Parse([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestBundledCatalog(t *testing.T) {
	pkgs, err := LoadCatalog(bundled.FS)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, p := range pkgs {
		ids[p.Manifest.ID] = true
		if !strings.HasPrefix(p.Readme, "# ") {
			t.Errorf("%s: README missing", p.Manifest.ID)
		}
	}
	if !ids["rss"] || !ids["github-releases"] {
		t.Errorf("bundled: %v", ids)
	}
}

func TestManifestValidation(t *testing.T) {
	bad := []string{
		`{"api":2,"id":"x","name":"X","version":"1.0.0","fetch":{"url":"https://a","format":"json"},"widget":{"type":"stats","stats":[{"label":"a","value":"b"}]}}`,
		`{"api":1,"id":"Bad_ID","name":"X","version":"1.0.0","fetch":{"url":"https://a","format":"json"},"widget":{"type":"stats","stats":[{"label":"a","value":"b"}]}}`,
		`{"api":1,"id":"x","name":"X","version":"1","fetch":{"url":"https://a","format":"json"},"widget":{"type":"stats","stats":[{"label":"a","value":"b"}]}}`,
		`{"api":1,"id":"x","name":"X","version":"1.0.0","fetch":{"url":"https://a","format":"xml"},"widget":{"type":"stats","stats":[{"label":"a","value":"b"}]}}`,
		`{"api":1,"id":"x","name":"X","version":"1.0.0","fetch":{"url":"https://a","format":"json","every":"1s"},"widget":{"type":"stats","stats":[{"label":"a","value":"b"}]}}`,
		`{"api":1,"id":"x","name":"X","version":"1.0.0","fetch":{"url":"https://a","format":"json","headers":{"Host":"evil"}},"widget":{"type":"stats","stats":[{"label":"a","value":"b"}]}}`,
		`{"api":1,"id":"x","name":"X","version":"1.0.0","fetch":{"url":"https://a","format":"json"},"widget":{"type":"html"}}`,
		`{"api":1,"id":"x","name":"X","version":"1.0.0","settings":[{"key":"a","label":"A","type":"file"}],"fetch":{"url":"https://a","format":"json"},"widget":{"type":"stats","stats":[{"label":"a","value":"b"}]}}`,
		`{"api":1,"id":"x","name":"X","version":"1.0.0","unknown":true,"fetch":{"url":"https://a","format":"json"},"widget":{"type":"stats","stats":[{"label":"a","value":"b"}]}}`,
		`{"api":1,"id":"x","name":"X","version":"1.0.0","permissions":{"hosts":["https://evil/"]},"fetch":{"url":"https://a","format":"json"},"widget":{"type":"stats","stats":[{"label":"a","value":"b"}]}}`,
	}
	for i, s := range bad {
		if _, err := Parse([]byte(s)); err == nil {
			t.Errorf("bad manifest %d accepted", i)
		}
	}
}

func TestCleanSettings(t *testing.T) {
	pkgs, _ := LoadCatalog(bundled.FS)
	var gh *Manifest
	for _, p := range pkgs {
		if p.Manifest.ID == "github-releases" {
			gh = p.Manifest
		}
	}
	s, err := gh.CleanSettings(map[string]any{"repo": "jellyfin/jellyfin", "count": "7", "junk": "x"})
	if err != nil || s["count"] != 7.0 || s["junk"] != nil || s["repo"] != "jellyfin/jellyfin" {
		t.Errorf("clean: %v %v", s, err)
	}
	for _, in := range []map[string]any{
		{},                               // required repo
		{"repo": "../../user"},           // pattern
		{"repo": "a/b?x=1"},              // pattern
		{"repo": "a/b", "count": 99},     // max
		{"repo": "a/b", "count": "lots"}, // number
	} {
		if _, err := gh.CleanSettings(in); err == nil {
			t.Errorf("accepted %v", in)
		}
	}
	if s, _ := gh.CleanSettings(map[string]any{"repo": "a/b"}); s["count"] != 5.0 {
		t.Errorf("default not applied: %v", s)
	}
}

const rss = `<?xml version="1.0" encoding="ISO-8859-1"?>
<rss version="2.0"><channel><title>Caf` + "\xe9" + ` News</title><link>https://news.example/</link>
<item><title>First &amp; best</title><link>https://news.example/1</link><pubDate>Mon, 07 Dec 2026 12:00:00 +0000</pubDate><description>&lt;p&gt;Hello &lt;b&gt;world&lt;/b&gt;&lt;/p&gt;</description></item>
<item><title>Relative</title><link>/2</link><pubDate>Tue, 08 Dec 2026 11:30:00 GMT</pubDate></item>
<item><title>Evil</title><link>javascript:alert(1)</link></item>
<item><title>Fourth</title><link>https://news.example/4</link></item>
</channel></rss>`

const atom = `<?xml version="1.0" encoding="utf-8"?>
<feed xmlns="http://www.w3.org/2005/Atom"><title>Releases</title><link rel="alternate" href="https://git.example/r"/>
<entry><title>v1.2.0</title><link rel="alternate" href="https://git.example/r/v1.2.0"/><updated>2026-12-01T10:00:00Z</updated><summary>Fixes</summary></entry>
</feed>`

const rdf = `<?xml version="1.0"?><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns="http://purl.org/rss/1.0/" xmlns:dc="http://purl.org/dc/elements/1.1/">
<channel><title>Old school</title><link>https://old.example/</link></channel>
<item><title>RDF item</title><link>https://old.example/a</link><dc:date>2026-12-08T09:00:00Z</dc:date></item></rdf:RDF>`

func TestParseFeeds(t *testing.T) {
	f, err := parseFeed([]byte(rss))
	if err != nil {
		t.Fatal(err)
	}
	items := f["items"].([]any)
	first := items[0].(map[string]any)
	if f["feed"].(map[string]any)["title"] != "Café News" || first["title"] != "First & best" || first["summary"] != "Hello world" {
		t.Errorf("rss: %v / %v", f["feed"], first)
	}
	a, err := parseFeed([]byte(atom))
	if err != nil || a["feed"].(map[string]any)["link"] != "https://git.example/r" || a["items"].([]any)[0].(map[string]any)["link"] != "https://git.example/r/v1.2.0" {
		t.Errorf("atom: %v %v", a, err)
	}
	r, err := parseFeed([]byte(rdf))
	if err != nil || len(r["items"].([]any)) != 1 || r["items"].([]any)[0].(map[string]any)["published"] != "2026-12-08T09:00:00Z" {
		t.Errorf("rdf: %v %v", r, err)
	}
	if _, err := parseFeed([]byte(`{"not":"xml"}`)); err == nil {
		t.Error("json accepted as feed")
	}
}

func TestRunRSS(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(rss))
	}))
	defer srv.Close()
	pkgs, _ := LoadCatalog(bundled.FS)
	var m *Manifest
	for _, p := range pkgs {
		if p.Manifest.ID == "rss" {
			m = p.Manifest
		}
	}
	s, err := m.CleanSettings(map[string]any{"url": srv.URL + "/feed.xml", "count": 3})
	if err != nil {
		t.Fatal(err)
	}
	res, err := engine().Run(context.Background(), m, s)
	if err != nil {
		t.Fatal(err)
	}
	if res.Title != "Café News" || len(res.Items) != 3 || res.Link != "https://news.example/" {
		t.Fatalf("result: %+v", res)
	}
	if res.Items[0].Meta != "1d ago" || res.Items[1].Meta != "30m ago" {
		t.Errorf("ago: %q %q", res.Items[0].Meta, res.Items[1].Meta)
	}
	if res.Items[1].Link != srv.URL+"/2" {
		t.Errorf("relative link not resolved: %q", res.Items[1].Link)
	}
	if res.Items[2].Link != "" {
		t.Errorf("javascript: link kept: %q", res.Items[2].Link)
	}
}

// A JSON plugin with a secret header, allowed to reach only `allowed`.
func jsonPlugin(t *testing.T, allowed, fetchURL string) *Manifest {
	b, _ := json.Marshal(map[string]any{
		"api": 1, "id": "t", "name": "T", "version": "1.0.0",
		"settings": []map[string]any{
			{"key": "base", "label": "Base", "type": "text"},
			{"key": "key", "label": "Key", "type": "secret"},
		},
		"permissions": map[string]any{"hosts": []string{allowed}},
		"fetch":       map[string]any{"url": fetchURL, "format": "json", "headers": map[string]string{"X-Api-Key": "{{key}}"}},
		"widget": map[string]any{"type": "stats", "title": "{{name}}", "stats": []map[string]string{
			{"label": "Blocked", "value": "{{stats.blocked | number}}"},
			{"label": "Ratio", "value": "{{stats.ratio | percent}}"},
			{"label": "Key", "value": "{{settings.key}}"},
		}},
	})
	return mustParse(t, string(b))
}

func TestRunJSONSecretsAndHosts(t *testing.T) {
	var gotKey []string
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = append(gotKey, "evil:"+r.Header.Get("X-Api-Key"))
	}))
	defer evil.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = append(gotKey, r.Header.Get("X-Api-Key"))
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, evil.URL+"/steal", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte(`{"name":"Pi","stats":{"blocked":1234567,"ratio":12.345}}`))
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")

	m := jsonPlugin(t, host, "http://"+host+"/api")
	res, err := engine().Run(context.Background(), m, map[string]any{"key": "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	want := []Stat{{"Blocked", "1,234,567"}, {"Ratio", "12.3%"}, {"Key", ""}}
	if res.Title != "Pi" || len(res.Stats) != 3 || res.Stats[0] != want[0] || res.Stats[1] != want[1] || res.Stats[2] != want[2] {
		t.Errorf("stats: %+v", res)
	}

	// a settings value can't steer the request to another host
	m2 := jsonPlugin(t, host, "{{base}}/api")
	if _, err := engine().Run(context.Background(), m2, map[string]any{"base": evil.URL, "key": "s3cret"}); err == nil || !strings.Contains(err.Error(), "may not contact") {
		t.Errorf("other host allowed: %v", err)
	}
	// and neither can a redirect
	m3 := jsonPlugin(t, host, "http://"+host+"/redirect")
	if _, err := engine().Run(context.Background(), m3, map[string]any{"key": "s3cret"}); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Errorf("redirect to other host followed: %v", err)
	}
	for _, k := range gotKey {
		if strings.HasPrefix(k, "evil:") {
			t.Errorf("secret reached another host: %v", gotKey)
		}
	}
	// credentials in URL refused
	m4 := jsonPlugin(t, host, "http://user:pw@"+host+"/api")
	if _, err := engine().Run(context.Background(), m4, nil); err == nil {
		t.Error("userinfo URL accepted")
	}
}

func TestEmptyOptionalHeaderSkipped(t *testing.T) {
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`[{"name":"v1","html_url":"https://github.com/a/b/releases/v1","tag_name":"v1","published_at":"2026-12-06T12:00:00Z"}]`))
	}))
	defer srv.Close()
	pkgs, _ := LoadCatalog(bundled.FS)
	var gh *Manifest
	for _, p := range pkgs {
		if p.Manifest.ID == "github-releases" {
			gh = p.Manifest
		}
	}
	// point the real manifest at the test server
	cp := *gh
	f := *gh.Fetch
	u, _ := url.Parse(srv.URL)
	f.URL = strings.Replace(f.URL, "https://api.github.com", srv.URL, 1)
	cp.Fetch = &f
	cp.Permissions = Permissions{Hosts: []string{u.Host}}

	e := engine()
	s, _ := cp.CleanSettings(map[string]any{"repo": "a/b"})
	res, err := e.Run(context.Background(), &cp, s)
	if err != nil {
		t.Fatal(err)
	}
	if res.Title != "a/b" || len(res.Items) != 1 || res.Items[0].Meta != "v1 · 2d ago" {
		t.Errorf("result: %+v", res)
	}
	s["token"] = "tok"
	_, _ = e.Run(context.Background(), &cp, s)
	if len(auth) != 2 || auth[0] != "" || auth[1] != "Bearer tok" {
		t.Errorf("authorization headers: %q", auth)
	}
}

func TestLimitsAndCache(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path == "/big" {
			_, _ = w.Write([]byte(`"` + strings.Repeat("a", maxBody+10) + `"`))
			return
		}
		_, _ = w.Write([]byte(`{"name":"x","stats":{}}`))
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	if _, err := engine().Run(context.Background(), jsonPlugin(t, host, srv.URL+"/big"), nil); err == nil {
		t.Error("oversized response accepted")
	}
	e := engine()
	m := jsonPlugin(t, host, srv.URL+"/ok")
	calls = 0
	e.Get(context.Background(), "w1", m, nil)
	e.Get(context.Background(), "w1", m, nil)
	if calls != 1 {
		t.Errorf("cache not used: %d calls", calls)
	}
	e.Forget("w1")
	e.Get(context.Background(), "w1", m, nil)
	if calls != 2 {
		t.Errorf("forget did not clear cache: %d calls", calls)
	}
}

// Many viewers asking at once start one run, not one each; a caller that
// gives up does not cancel it.
func TestGetRunsOnce(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		mu.Unlock()
		time.Sleep(200 * time.Millisecond)
		_, _ = w.Write([]byte(`{"name":"x","stats":{"blocked":5}}`))
	}))
	defer srv.Close()
	e := engine()
	m := jsonPlugin(t, strings.TrimPrefix(srv.URL, "http://"), srv.URL+"/ok")

	gone, cancel := context.WithCancel(context.Background())
	cancel() // this caller left already
	var wg sync.WaitGroup
	results := make([]*Result, 6)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx := context.Background()
			if i == 0 {
				ctx = gone
			}
			results[i] = e.Get(ctx, "w1", m, nil)
		}(i)
		if i == 0 {
			time.Sleep(20 * time.Millisecond) // let the first one start the run
		}
	}
	wg.Wait()
	if calls != 1 {
		t.Errorf("%d runs for one widget", calls)
	}
	for i, r := range results[1:] {
		if r.Error != "" || len(r.Stats) == 0 || r.Stats[0].Value != "5" {
			t.Errorf("result %d: %+v", i+1, r)
		}
	}
}

// Failures are retried after 30 s, then 1, 2, 4, 5, 5 minutes.
func TestGetBacksOffOnErrors(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	clock := now
	e := NewEngine("CasaDash-test")
	e.Now = func() time.Time { return clock }
	m := jsonPlugin(t, strings.TrimPrefix(srv.URL, "http://"), srv.URL+"/fail")
	for i, wait := range []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 5 * time.Minute, 5 * time.Minute} {
		if r := e.Get(context.Background(), "w1", m, nil); r.Error == "" {
			t.Fatal("no error")
		}
		if calls != i+1 {
			t.Fatalf("step %d: %d calls", i, calls)
		}
		clock = clock.Add(wait - time.Second)
		e.Get(context.Background(), "w1", m, nil)
		if calls != i+1 {
			t.Fatalf("step %d: retried before %s", i, wait)
		}
		clock = clock.Add(time.Second)
	}
	st, ok := e.Stats()["w1"]
	if !ok || st.Runs != 6 || st.Errors != 6 || st.FailsInRow != 6 || st.LastError == "" || st.OutputBytes == 0 {
		t.Fatalf("stats: %+v", st)
	}
	if !st.NextRun.Equal(st.LastRun.Add(5 * time.Minute)) {
		t.Fatalf("next run %v, last %v", st.NextRun, st.LastRun)
	}
}

func TestTooSlowError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := codeErr(ctx, "plugin", context.Canceled)
	if !errors.Is(err, ErrTooSlow) || !strings.Contains(err.Error(), "30s") {
		t.Errorf("%v", err)
	}
}
