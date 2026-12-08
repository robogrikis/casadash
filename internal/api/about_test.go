package api

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestNewerVersion(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"v0.7.0", "v0.6.2", true},
		{"v0.6.10", "v0.6.9", true},
		{"v1.0.0", "v0.99.0", true},
		{"v0.6.2", "v0.6.2", false},
		{"v0.6.1", "v0.6.2", false},
		{"v0.7.0", "dev", false},
		{"v0.7.0-rc1", "v0.6.2", true},
		{"nonsense", "v0.6.2", false},
	} {
		if got := newerVersion(c.a, c.b); got != c.want {
			t.Errorf("newerVersion(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

// The release check asks GitHub at most every 12 hours (or a minute, when
// the admin presses Check now), and says when a newer version is out.
func TestAboutChecksReleaseRarely(t *testing.T) {
	var calls atomic.Int32
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"tag_name":"v9.0.0","html_url":"https://github.com/robogrikis/casadash/releases/tag/v9.0.0","published_at":"2026-12-01T10:00:00Z"}`))
	}))
	defer gh.Close()
	s := testServer(t)
	s.version = "v0.7.0"
	if code, out := call(t, s.handlePluginInstall, "POST", "/", map[string]string{"id": "pulse"}); code != 200 {
		t.Fatalf("install pulse: %d %v", code, out)
	}
	s.releaseURL = gh.URL
	for range 3 {
		code, out := call(t, s.handleAbout, "GET", "/api/about", nil)
		if code != 200 || out["newer"] != true || out["latest"].(map[string]any)["version"] != "v9.0.0" {
			t.Fatalf("%d %v", code, out)
		}
	}
	call(t, s.handleAbout, "GET", "/api/about?check=1", nil) // within a minute: still cached
	if n := calls.Load(); n != 1 {
		t.Errorf("GitHub asked %d times", n)
	}
	if _, out := call(t, s.handleAbout, "GET", "/", nil); len(out["plugins"].([]any)) == 0 {
		t.Errorf("no plugins listed: %v", out)
	}
}
