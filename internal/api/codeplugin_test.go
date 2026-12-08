package api

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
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
	manifest := `{"api":1,"id":"codetest","name":"Code test","version":"1.0.0",
		"settings":[{"key":"mode","label":"Mode","type":"text"}],
		"code":{"wasm":"codetest.wasm","sha256":"` + sha + `"}}`
	tampered := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/p/manifest.json":
			_, _ = w.Write([]byte(manifest))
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
	if code, _ := call(t, s.handlePluginUninstall, "DELETE", "/", nil, "id", "codetest"); code != 200 {
		t.Fatalf("uninstall: %d", code)
	}
	if _, err := os.Stat(stored); !os.IsNotExist(err) {
		t.Errorf("code not removed on uninstall: %v", err)
	}
}
