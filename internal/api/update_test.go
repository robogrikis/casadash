package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robogrikis/casadash/internal/updater"
)

// TestUpdateAPI: only installs with the update units can ask for an
// update, only to the latest release when it's newer, one at a time; the
// result lands in the bell once.
func TestUpdateAPI(t *testing.T) {
	t.Setenv("CASADASH_IN_DOCKER", "")
	s := testServer(t)
	ctx := context.Background()
	s.version = "v0.15.1"
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v0.16.0", "html_url": repoURL + "/releases/tag/v0.16.0",
			"published_at": time.Now(), "body": "## What's new\n<script>alert(1)</script>"})
	}))
	defer gh.Close()
	s.releaseURL = gh.URL
	s.updaterDir = filepath.Join(t.TempDir(), "casadash-update")
	url, cookie, _ := setupMCP(t, s)
	call := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		return admin(t, url, cookie, method, path, body)
	}

	// visitors can't see or start anything
	for _, m := range []string{"GET", "POST"} {
		req, _ := http.NewRequest(m, url+"/api/update", strings.NewReader(`{"version":"v0.16.0"}`))
		req.Header.Set("X-CasaDash", "1")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 401 {
			t.Fatalf("visitor %s: %d", m, resp.StatusCode)
		}
	}

	// the About page has the notes, as plain text
	_, about := call("GET", "/api/about?check=1", nil)
	if l := about["latest"].(map[string]any); !strings.Contains(l["notes"].(string), "What's new") {
		t.Fatalf("notes: %v", l)
	}
	if k := about["update"].(map[string]any)["kind"]; k != "manual" {
		t.Fatalf("kind %v", k)
	}
	if code, _ := call("POST", "/api/update", map[string]any{"version": "v0.16.0"}); code != 409 {
		t.Fatalf("manual install could ask: %d", code)
	}

	// with the update units
	if err := os.MkdirAll(s.updaterDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(s.updaterDir, updater.EnabledFile), nil, 0o644)
	if _, out := call("GET", "/api/update", nil); out["kind"] != "script" {
		t.Fatalf("kind: %v", out)
	}
	for _, v := range []string{"v0.17.0", "v0.15.0", "latest"} {
		if code, _ := call("POST", "/api/update", map[string]any{"version": v}); code != 400 {
			t.Fatalf("%s accepted: %d", v, code)
		}
	}
	if code, out := call("POST", "/api/update", map[string]any{"version": "v0.16.0"}); code != 202 || out["running"] != true {
		t.Fatalf("ask: %d %v", code, out)
	}
	b, err := os.ReadFile(filepath.Join(s.dataDir, updater.RequestFile))
	if err != nil || !strings.Contains(string(b), `"v0.16.0"`) {
		t.Fatalf("request: %s %v", b, err)
	}
	if code, _ := call("POST", "/api/update", map[string]any{"version": "v0.16.0"}); code != 409 {
		t.Fatalf("second request: %d", code)
	}

	// the result, once in the bell
	_ = os.Remove(filepath.Join(s.dataDir, updater.RequestFile))
	st := updater.Status{State: "rolledback", From: "v0.15.1", To: "v0.16.0", Message: "v0.16.0 didn't start; v0.15.1 and its database are back",
		Started: time.Now().Add(-time.Minute), Finished: time.Now()}
	sb, _ := json.Marshal(st)
	_ = os.WriteFile(filepath.Join(s.updaterDir, updater.StatusFile), sb, 0o644)
	s.noticeUpdate(ctx)
	s.noticeUpdate(ctx)
	l, _, _ := s.store.Notifications(ctx, 10)
	if len(l) != 1 || l[0].Title != "The update to v0.16.0 didn't work" || l[0].Level != "warn" {
		t.Fatalf("notifications: %+v", l)
	}

	// Docker: the command instead
	t.Setenv("CASADASH_IN_DOCKER", "1")
	if _, out := call("GET", "/api/update", nil); out["kind"] != "docker" {
		t.Fatalf("docker kind: %v", out)
	}
	if code, _ := call("POST", "/api/update", map[string]any{"version": "v0.16.0"}); code != 409 {
		t.Fatalf("docker could ask: %d", code)
	}
}
