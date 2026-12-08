package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Installing a code plugin from a URL: the .wasm is fetched next to the
// manifest, checked against its SHA-256, stored by checksum, run, and
// removed again on uninstall.
func TestCodePluginInstall(t *testing.T) {
	out := filepath.Join(t.TempDir(), "p.wasm")
	cmd := exec.Command("go", "build", "-buildmode=c-shared", "-o", out, "../plugins/testdata/codeplugin")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("cannot build the test plugin: %v: %s", err, b)
	}
	wasm, _ := os.ReadFile(out)
	sum := sha256.Sum256(wasm)
	sha := hex.EncodeToString(sum[:])
	manifest := `{"api":1,"id":"codetest","name":"Code test","version":"1.0.0","ui":"ui.html",
		"actions":[{"id":"ping","label":"Ping"}],
		"settings":[{"key":"mode","label":"Mode","type":"text"}],
		"code":{"wasm":"codetest.wasm","sha256":"` + sha + `"}}`
	tampered := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/p/manifest.json":
			_, _ = w.Write([]byte(manifest))
		case "/p/ui.html":
			_, _ = w.Write([]byte("<p>hello</p>"))
		case "/p/README.md":
			_, _ = w.Write([]byte("# Code test\n"))
		case "/p/codetest.wasm":
			b := wasm
			if tampered {
				b = append([]byte{}, wasm...)
				b[100] ^= 1
			}
			_, _ = w.Write(b)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	s := testServer(t)
	tampered = true
	if code, out := call(t, s.handlePluginInstall, "POST", "/", map[string]string{"url": srv.URL + "/p/manifest.json"}); code != 400 {
		t.Fatalf("tampered code installed: %d %v", code, out)
	}
	tampered = false
	if code, out := call(t, s.handlePluginInstall, "POST", "/", map[string]string{"url": srv.URL + "/p/manifest.json"}); code != 200 {
		t.Fatalf("install: %d %v", code, out)
	}
	stored := filepath.Join(s.codeDir, sha+".wasm")
	if _, err := os.Stat(stored); err != nil {
		t.Fatalf("code not stored: %v", err)
	}
	code, res := call(t, s.handleWidgetTest, "POST", "/", map[string]any{"plugin": "codetest", "settings": map[string]any{"mode": "fail"}})
	if code != http.StatusBadGateway || res["error"] != "it broke" {
		t.Fatalf("run: %d %v", code, res)
	}
	// a widget: its UI is served with the sandbox CSP; actions run
	code, wd := call(t, s.handleWidgetCreate, "POST", "/", map[string]any{"plugin": "codetest", "settings": map[string]any{}})
	if code != 200 && code != 201 {
		t.Fatalf("widget: %d %v", code, wd)
	}
	wid := wd["id"].(string)
	if err := s.store.SetJSON(context.Background(), "settings", map[string]any{"widgets": map[string]any{"public": true}}); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.SetPathValue("id", wid)
	rec := httptest.NewRecorder()
	s.handleWidgetUI(rec, req)
	if rec.Code != 200 || rec.Body.String() != "<p>hello</p>" || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "sandbox allow-scripts") ||
		!strings.Contains(rec.Header().Get("Content-Security-Policy"), "connect-src 'none'") {
		t.Fatalf("ui: %d %q %q", rec.Code, rec.Body.String(), rec.Header().Get("Content-Security-Policy"))
	}
	if code, res := call(t, s.handleWidgetAction, "POST", "/", map[string]string{"action": "ping"}, "id", wid); code != 200 || res["title"] != "did ping" {
		t.Fatalf("action: %d %v", code, res)
	}
	if code, _ := call(t, s.handleWidgetAction, "POST", "/", map[string]string{"action": "nope"}, "id", wid); code != http.StatusBadGateway {
		t.Fatalf("unknown action: %d", code)
	}

	if code, _ := call(t, s.handlePluginUninstall, "DELETE", "/", nil, "id", "codetest"); code != 200 {
		t.Fatalf("uninstall: %d", code)
	}
	if _, err := os.Stat(stored); !os.IsNotExist(err) {
		t.Errorf("code not removed on uninstall: %v", err)
	}
}
