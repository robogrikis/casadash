package plugins

import (
	"slices"
	"strings"
	"testing"
)

func TestConnSpec(t *testing.T) {
	m := &Manifest{ID: "pihole", Settings: []Field{
		{Key: "url", Type: "url"}, {Key: "password", Type: "secret"}, {Key: "insecure", Type: "bool"}, {Key: "count", Type: "number"},
	}}
	c := m.ConnSpec()
	if c == nil || c.Kind != "pihole" || c.URL != "url" || !slices.Equal(c.Secrets, []string{"password"}) || !slices.Equal(c.Values, []string{"insecure"}) {
		t.Fatalf("pihole: %+v", c)
	}
	if c.Has("count") || !c.Has("insecure") {
		t.Fatal("count is the widget's, insecure the connection's")
	}
	// only an address (a feed): each widget keeps its own
	if c := (&Manifest{ID: "rss", Settings: []Field{{Key: "url", Type: "url"}}}).ConnSpec(); c != nil {
		t.Fatalf("rss got a connection: %+v", c)
	}
	// GitHub token: the plugin and CasaDash's Releases widget share a kind
	gh := (&Manifest{ID: "github-releases", Settings: []Field{{Key: "repo", Type: "text"}, {Key: "token", Type: "secret"}}}).ConnSpec()
	rel := (&Manifest{ID: "releases", Settings: []Field{{Key: "projects", Type: "projects"}, {Key: "token", Type: "secret"}}}).ConnSpec()
	if gh == nil || rel == nil || gh.Kind != "github" || rel.Kind != "github" || gh.URL != "" || gh.Has("repo") {
		t.Fatalf("github: %+v %+v", gh, rel)
	}
	// a declared kind and keys
	d := &Manifest{ID: "my-dns", Settings: []Field{{Key: "addr", Type: "url"}, {Key: "zone", Type: "text"}},
		Connection: &ConnectionSpec{Kind: "pihole", Keys: []string{"addr", "zone"}}}
	if c := d.ConnSpec(); c == nil || c.Kind != "pihole" || c.URL != "addr" || !slices.Equal(c.Values, []string{"zone"}) {
		t.Fatalf("declared: %+v", c)
	}
}

func TestConnectionManifestField(t *testing.T) {
	base := `{"api":1,"id":"x","name":"X","version":"1.0.0","minCasaDash":"0.20.0","settings":[{"key":"url","label":"A","type":"url"},{"key":"list","label":"L","type":"urls"}],
		"fetch":{"url":"{{url}}","format":"json"},"widget":{"type":"stats","stats":[{"label":"a","value":"b"}]},"connection":%s}`
	ok := []string{`{"kind":"svc"}`, `{"kind":"svc","keys":["url"]}`}
	for _, c := range ok {
		if _, err := Parse([]byte(strings.Replace(base, "%s", c, 1))); err != nil {
			t.Errorf("%s: %v", c, err)
		}
	}
	bad := map[string]string{
		`{"kind":"Bad Kind"}`:                 "connection.kind",
		`{"kind":"svc","keys":["nope"]}`:      "not a setting",
		`{"kind":"svc","keys":["list"]}`:      "urls setting",
		`{"kind":"svc","keys":["url","url"]}`: "twice",
		`{"kind":"svc","other":1}`:            "unknown field",
	}
	noMin := strings.Replace(strings.Replace(base, "%s", `{"kind":"svc"}`, 1), `"minCasaDash":"0.20.0",`, "", 1)
	if _, err := Parse([]byte(noMin)); err == nil || !strings.Contains(err.Error(), "minCasaDash") {
		t.Errorf("connection without minCasaDash: %v", err)
	}
	for c, want := range bad {
		if _, err := Parse([]byte(strings.Replace(base, "%s", c, 1))); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q, got %v", c, want, err)
		}
	}
}
