package plugins

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	testWasmOnce sync.Once
	testWasm     []byte
	testWasmErr  error
)

// buildTestPlugin compiles testdata/codeplugin to WebAssembly once.
func buildTestPlugin(t *testing.T) []byte {
	t.Helper()
	testWasmOnce.Do(func() {
		out := filepath.Join(os.TempDir(), fmt.Sprintf("casadash-codeplugin-%d.wasm", os.Getpid()))
		cmd := exec.Command("go", "build", "-buildmode=c-shared", "-o", out, "./testdata/codeplugin")
		cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
		if b, err := cmd.CombinedOutput(); err != nil {
			testWasmErr = fmt.Errorf("%v: %s", err, b)
			return
		}
		testWasm, testWasmErr = os.ReadFile(out)
		os.Remove(out)
	})
	if testWasmErr != nil {
		t.Skipf("cannot build the test plugin: %v", testWasmErr)
	}
	return testWasm
}

func codeManifest(t *testing.T, wasm []byte) *Manifest {
	sum := sha256.Sum256(wasm)
	return mustParse(t, `{"api":1,"id":"codetest","name":"Code test","version":"1.0.0",
		"settings":[{"key":"url","label":"URL","type":"url"},{"key":"key","label":"Key","type":"secret"},{"key":"mode","label":"Mode","type":"text"}],
		"code":{"wasm":"codetest.wasm","sha256":"`+hex.EncodeToString(sum[:])+`"}}`)
}

func codeEngine(wasm []byte) *Engine {
	e := engine()
	e.LoadCode = func(*Manifest) ([]byte, error) { return wasm, nil }
	return e
}

func TestCodePluginRuns(t *testing.T) {
	wasm := buildTestPlugin(t)
	const key = "0123456789abcdef-test"
	var gotSid string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/login":
			_, _ = w.Write([]byte(`{"Sid":"sid-1"}`))
		case r.URL.Path == "/stats":
			gotSid = r.Header.Get("X-Sid")
			_, _ = w.Write([]byte(`{"Blocked":1234,"Queries":5}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	m := codeManifest(t, wasm)
	if m.Widget == nil || m.Widget.Type != "auto" {
		t.Fatalf("code plugin widget default: %+v", m.Widget)
	}
	res, err := codeEngine(wasm).Run(context.Background(), m, map[string]any{"url": srv.URL, "key": key})
	if err != nil {
		t.Fatal(err)
	}
	if gotSid != "sid-1" {
		t.Errorf("second request did not carry the session: %q", gotSid)
	}
	if res.Title != "Test" || len(res.Stats) != 2 || res.Stats[0].Value != "1234" {
		t.Errorf("result: %+v", res)
	}
	if res.Link != "" {
		t.Errorf("javascript: link not removed: %q", res.Link)
	}
	if len(res.Meters) != 1 || res.Meters[0].Percent != 100 {
		t.Errorf("meter not clamped: %+v", res.Meters)
	}
	if len(res.Items) != 1 || strings.Contains(res.Items[0].Title, key) || !strings.Contains(res.Items[0].Title, "••••") {
		t.Errorf("secret leaked into output: %+v", res.Items)
	}
}

func TestCodePluginSandbox(t *testing.T) {
	wasm := buildTestPlugin(t)
	m := codeManifest(t, wasm)
	e := codeEngine(wasm)
	ctx := context.Background()

	// other hosts are refused, so a secret can't be sent anywhere else
	_, err := e.Run(ctx, m, map[string]any{"url": "http://192.168.1.10", "key": "0123456789abcdef-test", "mode": "evil"})
	if err == nil || !strings.Contains(err.Error(), "may not contact evil.example") {
		t.Errorf("evil fetch: %v", err)
	}
	if err != nil && strings.Contains(err.Error(), "0123456789abcdef-test") {
		t.Errorf("secret in error: %v", err)
	}

	if _, err := e.Run(ctx, m, map[string]any{"mode": "fail"}); err == nil || err.Error() != "it broke" {
		t.Errorf("plugin error: %v", err)
	}

	// memory is capped
	if _, err := e.Run(ctx, m, map[string]any{"mode": "alloc"}); err == nil {
		t.Error("memory hog was not stopped")
	}

	// runaway code is stopped by the context
	tctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	start := time.Now()
	if _, err := e.Run(tctx, m, map[string]any{"mode": "loop"}); err == nil {
		t.Error("endless loop returned no error")
	}
	if time.Since(start) > 10*time.Second {
		t.Errorf("endless loop ran %s", time.Since(start))
	}

	// a module that does not match its checksum is refused
	bad := append([]byte{}, wasm...)
	bad[len(bad)-1] ^= 1
	e2 := codeEngine(bad)
	if _, err := e2.Run(ctx, m, map[string]any{}); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Errorf("checksum: %v", err)
	}
}

func TestCodePluginDataAndActions(t *testing.T) {
	wasm := buildTestPlugin(t)
	sum := sha256.Sum256(wasm)
	m := mustParse(t, `{"api":1,"id":"codetest","name":"Code test","version":"1.0.0","ui":"ui.html",
		"settings":[{"key":"key","label":"Key","type":"secret"},{"key":"mode","label":"Mode","type":"text"}],
		"actions":[{"id":"ping","label":"Ping","confirm":"Really?"}],
		"code":{"wasm":"codetest.wasm","sha256":"`+hex.EncodeToString(sum[:])+`"}}`)
	e := codeEngine(wasm)
	ctx := context.Background()
	const key = "0123456789abcdef-test"
	res, err := e.Run(ctx, m, map[string]any{"mode": "data", "key": key})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(res.Data), key) || !strings.Contains(string(res.Data), "secret is ••••") {
		t.Errorf("data not scrubbed: %s", res.Data)
	}
	if res, err := e.RunAction(ctx, m, map[string]any{}, "ping"); err != nil || res.Title != "did ping" {
		t.Errorf("action: %+v %v", res, err)
	}
	if _, err := e.RunAction(ctx, m, map[string]any{}, "rm-rf"); err == nil {
		t.Error("undeclared action ran")
	}
	// without a UI, data is not passed on
	m2 := codeManifest(t, wasm)
	if res, _ := e.Run(ctx, m2, map[string]any{"mode": "data", "key": key}); res == nil || res.Data != nil {
		t.Errorf("data without ui: %+v", res)
	}
}

func TestCodeManifestValidation(t *testing.T) {
	for _, s := range []string{
		`{"api":1,"id":"x","name":"X","version":"1.0.0","code":{"wasm":"x.wasm","sha256":"abc"}}`,
		`{"api":1,"id":"x","name":"X","version":"1.0.0","code":{"wasm":"../x.wasm","sha256":"` + strings.Repeat("a", 64) + `"}}`,
		`{"api":1,"id":"x","name":"X","version":"1.0.0","code":{"wasm":"x.wasm","sha256":"` + strings.Repeat("a", 64) + `"},"fetch":{"url":"https://a","format":"json"}}`,
		`{"api":1,"id":"x","name":"X","version":"1.0.0","code":{"wasm":"x.wasm","sha256":"` + strings.Repeat("a", 64) + `"},"widget":{"type":"list"}}`,
		`{"api":1,"id":"x","name":"X","version":"1.0.0","actions":[{"id":"a","label":"A","request":{"method":"POST","url":"https://a"}}],"code":{"wasm":"x.wasm","sha256":"` + strings.Repeat("a", 64) + `"}}`,
		`{"api":1,"id":"x","name":"X","version":"1.0.0","ui":"../ui.html","code":{"wasm":"x.wasm","sha256":"` + strings.Repeat("a", 64) + `"}}`,
		`{"api":1,"id":"x","name":"X","version":"1.0.0","actions":[{"id":"a","label":"A"},{"id":"a","label":"B"}],"code":{"wasm":"x.wasm","sha256":"` + strings.Repeat("a", 64) + `"}}`,
	} {
		if _, err := Parse([]byte(s)); err == nil {
			t.Errorf("accepted: %s", s)
		}
	}
}
