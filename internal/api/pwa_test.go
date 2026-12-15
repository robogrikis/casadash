package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// TestManifest: the app manifest is public, named after the dashboard and
// holds nothing but names, colours and icon paths.
func TestManifest(t *testing.T) {
	s := testServer(t)
	url, cookie, _ := setupMCP(t, s)
	admin(t, url, cookie, "PUT", "/api/settings", map[string]any{"title": "Our Homelab Dashboard"})
	resp, err := http.Get(url + "/manifest.webmanifest")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/manifest+json" {
		t.Fatalf("%d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	var m map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		t.Fatal(err)
	}
	if m["name"] != "Our Homelab Dashboard" || m["short_name"] != "Our Homelab " || m["display"] != "standalone" || m["start_url"] != "/" {
		t.Fatalf("%v", m)
	}
	b, _ := json.Marshal(m)
	if strings.Contains(string(b), "192.168.") || len(m["icons"].([]any)) != 3 {
		t.Fatalf("%s", b)
	}
}
