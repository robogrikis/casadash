package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/robogrikis/casadash/internal/store"
)

func TestIconSource(t *testing.T) {
	for _, c := range []struct{ name, format, src, file string }{
		{"jellyfin", "", dashIconsCDN + "/png/jellyfin.png", "jellyfin.png"},
		{"jellyfin.png", "svg", dashIconsCDN + "/svg/jellyfin.svg", "jellyfin.svg"},
		{"mdi-floppy", "", "https://api.iconify.design/mdi/floppy.svg?color=%23ffffff", "mdi-floppy.svg"},
		{"si-github", "", "https://api.iconify.design/simple-icons/github.svg?color=%23ffffff", "si-github.svg"},
		{"sh-immich", "", "https://cdn.jsdelivr.net/gh/selfhst/icons/png/immich.png", "sh-immich.png"},
	} {
		src, file, ok := iconSource(c.name, c.format)
		if !ok || src != c.src || file != c.file {
			t.Errorf("%s: %q %q %v", c.name, src, file, ok)
		}
	}
	for _, bad := range []string{"", "../etc/passwd", "a/b", "https://example.com/x.png", "x..y", ".hidden", "UPPER CASE"} {
		if _, _, ok := iconSource(bad, ""); ok {
			t.Errorf("%q accepted", bad)
		}
	}
}

// rewrite sends every request to one test server, keeping the path.
type rewrite struct{ to *url.URL }

func (rw rewrite) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host = rw.to.Scheme, rw.to.Host
	return http.DefaultTransport.RoundTrip(r)
}

const tinyPNG = "\x89PNG\r\n\x1a\n0000"

func TestIconFilesCachedAndLimited(t *testing.T) {
	s := testServer(t)
	var hits atomic.Int32
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/gh/homarr-labs/dashboard-icons/png/jellyfin.png", "/gh/homarr-labs/dashboard-icons/png/sonarr.png":
			_, _ = w.Write([]byte(tinyPNG))
		case "/gh/homarr-labs/dashboard-icons/png/fake.png":
			_, _ = w.Write([]byte("<html>not a png</html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer cdn.Close()
	u, _ := url.Parse(cdn.URL)
	s.iconClient = &http.Client{Transport: rewrite{u}}

	ctx := context.Background()
	home, _ := s.store.HomePage(ctx)
	g, _ := s.store.CreateGroup(ctx, home.ID, "Apps")
	s.store.CreateTile(ctx, store.Tile{GroupID: g.ID, Name: "Jellyfin", URL: "http://192.168.1.x", Icon: "jellyfin"})

	get := func(r *http.Request, name string) *httptest.ResponseRecorder {
		r.SetPathValue("name", name)
		rec := httptest.NewRecorder()
		s.handleIconFile(rec, r)
		return rec
	}
	visitor := func(name string) *httptest.ResponseRecorder { return get(httptest.NewRequest("GET", "/", nil), name) }

	// an icon in use: fetched once, then served from the data folder
	for range 2 {
		if rec := visitor("jellyfin"); rec.Code != 200 || rec.Body.String() != tinyPNG {
			t.Fatalf("jellyfin: %d %q", rec.Code, rec.Body.String())
		}
	}
	if hits.Load() != 1 {
		t.Errorf("icon site asked %d times, want 1", hits.Load())
	}
	if _, err := os.Stat(filepath.Join(s.dataDir, "icons", "jellyfin.png")); err != nil {
		t.Error(err)
	}
	// visitors can't make the server fetch icons nobody uses
	if rec := visitor("sonarr"); rec.Code != 404 || hits.Load() != 1 {
		t.Errorf("unused icon for visitor: %d, %d fetches", rec.Code, hits.Load())
	}
	// the admin can (icon picker previews)
	if rec := get(adminRequest(t, s, "GET", "/"), "sonarr"); rec.Code != 200 {
		t.Errorf("admin: %d", rec.Code)
	}
	// wrong content is refused and not kept
	if rec := get(adminRequest(t, s, "GET", "/"), "fake"); rec.Code != http.StatusBadGateway {
		t.Errorf("fake png: %d", rec.Code)
	}
	if _, err := os.Stat(filepath.Join(s.dataDir, "icons", "fake.png")); err == nil {
		t.Error("fake png was kept")
	}
	// a missing icon is remembered for a while
	before := hits.Load()
	for range 3 {
		if rec := get(adminRequest(t, s, "GET", "/"), "nope"); rec.Code != 404 {
			t.Errorf("missing: %d", rec.Code)
		}
	}
	if hits.Load() != before+1 {
		t.Errorf("missing icon asked %d times", hits.Load()-before)
	}
	if rec := visitor("..%2Fsecret"); rec.Code != 404 {
		t.Errorf("bad name: %d", rec.Code)
	}
}
