package agent

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const token = "0123456789abcdef-test"

// fakeDocker listens on a unix socket and records what reached it.
func fakeDocker(t *testing.T) (endpoint string, seen func() []string) {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "docker.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []string
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.RequestURI()+" auth="+r.Header.Get("Authorization")+" body="+string(body))
		mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/containers/json") {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})}
	go srv.Serve(ln) //nolint:errcheck
	t.Cleanup(func() { srv.Close() })
	return "unix://" + sock, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), got...) }
}

func do(t *testing.T, h http.Handler, method, target, tok, body string) int {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func TestAgentAllowList(t *testing.T) {
	ep, seen := fakeDocker(t)
	a, err := New(ep, token)
	if err != nil {
		t.Fatal(err)
	}

	// allowed
	for _, c := range []struct{ m, p string }{
		{"GET", "/_ping"},
		{"GET", "/containers/json?all=1&filters=evil"},
		{"GET", "/v1.45/containers/json"},
		{"POST", "/containers/abc123/start"},
		{"POST", "/v1.45/containers/media-jellyfin-1/restart?t=10"},
		{"POST", "/containers/abc/stop?t=x;rm"},
	} {
		if code := do(t, a, c.m, c.p, token, `{"evil":true}`); code >= 300 {
			t.Errorf("%s %s should pass, got %d", c.m, c.p, code)
		}
	}

	// denied, never reaching docker
	before := len(seen())
	for _, c := range []struct{ m, p string }{
		{"POST", "/containers/create"},
		{"POST", "/containers/abc/exec"},
		{"POST", "/containers/abc/kill"},
		{"DELETE", "/containers/abc"},
		{"POST", "/containers/abc/update"},
		{"GET", "/containers/abc/logs"},
		{"GET", "/containers/abc/archive?path=/etc/shadow"},
		{"POST", "/images/create?fromImage=evil"},
		{"POST", "/exec/abc/start"},
		{"GET", "/volumes"},
		{"POST", "/containers/../images/create/start"},
		{"POST", "/containers/abc%2F..%2F..%2Fimages/start"},
		{"GET", "/containers/json/../../secrets"},
		{"PUT", "/containers/abc/start"},
	} {
		if code := do(t, a, c.m, c.p, token, ""); code != http.StatusForbidden {
			t.Errorf("%s %s should be 403, got %d", c.m, c.p, code)
		}
	}
	if n := len(seen()); n != before {
		t.Errorf("denied requests reached docker: %v", seen()[before:])
	}

	// what docker actually saw: no token, no body, sanitized query
	for _, s := range seen() {
		if strings.Contains(s, token) || strings.Contains(s, "evil") || strings.Contains(s, "rm") {
			t.Errorf("leaked to docker: %s", s)
		}
	}
	if s := seen(); !strings.Contains(strings.Join(s, "\n"), "POST /v1.45/containers/media-jellyfin-1/restart?t=10") {
		t.Errorf("restart with timeout not forwarded: %v", s)
	}
}

func TestAgentAuth(t *testing.T) {
	ep, seen := fakeDocker(t)
	a, _ := New(ep, token)
	for _, tok := range []string{"", "wrong", token + "x", strings.ToUpper(token)} {
		if code := do(t, a, "GET", "/containers/json", tok, ""); code != http.StatusUnauthorized {
			t.Errorf("token %q: got %d", tok, code)
		}
	}
	if len(seen()) != 0 {
		t.Errorf("unauthenticated requests reached docker: %v", seen())
	}
	if _, err := New(ep, "short"); err == nil {
		t.Error("short token accepted")
	}
	if _, err := New("ftp://x", token); err == nil {
		t.Error("bad endpoint accepted")
	}
}
