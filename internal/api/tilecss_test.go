package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestCleanTileCSS(t *testing.T) {
	good := map[string]string{
		"":                                      "",
		"background: #223 ; border-radius: 4px": "& { background: #223; border-radius: 4px; }",
		"&:hover { transform: scale(1.05) }  & .name{font-weight:700;color:rgb(255 0 0 / 50%)}": "&:hover { transform: scale(1.05); }\n& .name { font-weight: 700; color: rgb(255 0 0 / 50%); }",
		"&::after { content: \"NEW\"; }":                                            "&::after { content: \"NEW\"; }",
		"& { background: linear-gradient(135deg, var(--accent), #000) !important }": "& { background: linear-gradient(135deg, var(--accent), #000) !important; }",
		"/* hi */ & .appicon, & .desc { filter: grayscale(1) }":                     "& .appicon, & .desc { filter: grayscale(1); }",
		"&::before { content: 'url(x)'; }":                                          "&::before { content: 'url(x)'; }",
		"--glow: 0 0 8px #0f0; box-shadow: var(--glow)":                             "& { --glow: 0 0 8px #0f0; box-shadow: var(--glow); }",
	}
	for in, want := range good {
		got, err := cleanTileCSS(in)
		if err != nil || got != want {
			t.Errorf("%q: got %q, %v; want %q", in, got, err, want)
		}
	}
	bad := []string{
		"background: url(https://example.com/x.png)",
		"background: URL(//example.com/x)",
		"background-image: image-set('x.png' 1x)",
		"@import 'https://example.com/a.css';",
		"& { color: red } @media (min-width: 1px) { & { color: blue } }",
		"body { display: none }",
		"& ~ * { display: none }",
		".page { display: none }",
		"&, body { color: red }",
		"position: fixed; inset: 0",
		"z-index: 9999",
		"top: 0",
		"color: red; } body { display: none",
		"& { & { color: red } }",
		"content: \"x",
		"content: \"a\\\"b\"",
		"content: \"</style><script>alert(1)</script>\"",
		"color: expression(alert(1))",
		"background: -webkit-image-set(x)",
		"color: red; behavior: url(x.htc)",
		"content: \"&\"",
		"color: (red)",
		"width: calc(1px",
		"color red",
		strings.Repeat("color: red;", 500),
	}
	for _, in := range bad {
		if got, err := cleanTileCSS(in); err == nil {
			t.Errorf("accepted %q as %q", in, got)
		}
	}
}

// TestTileCSS: a tile's custom CSS is checked on every way in (API,
// backups, MCP), reaches visitors only with the tile, and the history can
// undo it.
func TestTileCSS(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	url, cookie, newToken := setupMCP(t, s)
	call := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		return admin(t, url, cookie, method, path, body)
	}
	cssOf := func(name string) string {
		t.Helper()
		gs, _ := s.store.Layout(ctx)
		for _, g := range gs {
			for _, tl := range g.Tiles {
				if tl.Name == name {
					return tl.CSS
				}
			}
		}
		t.Fatalf("no app %q", name)
		return ""
	}
	_, g := call("POST", "/api/groups", map[string]any{"name": "Media"})
	gid := g["id"].(float64)
	if code, out := call("POST", "/api/tiles", map[string]any{"groupId": gid, "name": "Jellyfin", "url": "http://192.168.1.10", "css": "background: url(https://example.com/x)"}); code != 400 {
		t.Fatalf("url() accepted: %d %v", code, out)
	}
	code, tl := call("POST", "/api/tiles", map[string]any{"groupId": gid, "name": "Jellyfin", "url": "http://192.168.1.10", "css": "background:#123"})
	if code != 201 && code != 200 {
		t.Fatalf("create: %d %v", code, tl)
	}
	id := itoa(int64(tl["id"].(float64)))
	if cssOf("Jellyfin") != "& { background: #123; }" {
		t.Fatalf("stored: %q", cssOf("Jellyfin"))
	}
	call("PUT", "/api/tiles/"+id, map[string]any{"groupId": gid, "name": "Jellyfin", "url": "http://192.168.1.10", "css": "&:hover { opacity: 0.8 }"})
	// history: undo brings the old CSS back
	_, h := call("GET", "/api/history", nil)
	last := h["entries"].([]any)[0].(map[string]any)
	call("POST", "/api/history/"+itoa(int64(last["id"].(float64)))+"/undo", map[string]any{})
	if cssOf("Jellyfin") != "& { background: #123; }" {
		t.Fatalf("undo: %q", cssOf("Jellyfin"))
	}
	// visitors get it with the tile, not for a private one
	call("POST", "/api/tiles", map[string]any{"groupId": gid, "name": "Secret", "url": "http://192.168.1.11", "private": true, "css": "color: #f0f"})
	if _, body := getBody(t, url+"/api/state"); !strings.Contains(body, "background: #123") || strings.Contains(body, "#f0f") {
		t.Fatalf("visitor state: %s", body)
	}
	// backups: kept, and checked on restore
	_, b := call("GET", "/api/export", nil)
	if !strings.Contains(mustString(b), "background: #123") {
		t.Fatal("not in the backup")
	}
	if code, _ := call("POST", "/api/import/backup", b); code != 200 || cssOf("Jellyfin") != "& { background: #123; }" {
		t.Fatalf("restore: %d", code)
	}
	bad := strings.Replace(mustString(b), "background: #123;", "background: url(https://example.com/x);", 1)
	var badB map[string]any
	_ = json.Unmarshal([]byte(bad), &badB)
	if code, _ := call("POST", "/api/import/backup", badB); code != 400 {
		t.Fatalf("restore with url(): %d", code)
	}
	// MCP
	c, _ := newToken(map[string]any{"name": "Claude Code", "actions": true, "direct": true})
	if res, isErr := c.tool("update_app", map[string]any{"app": "Jellyfin", "css": "@import 'https://example.com/a.css'"}); !isErr && res["status"] == "done" {
		t.Fatalf("update_app took @import: %v", res)
	}
	if res, isErr := c.tool("update_app", map[string]any{"app": "Jellyfin", "css": "border-radius: 4px"}); isErr || res["status"] != "done" {
		t.Fatalf("update_app: %v", res)
	}
	if cssOf("Jellyfin") != "& { border-radius: 4px; }" {
		t.Fatalf("mcp: %q", cssOf("Jellyfin"))
	}
}

func TestTileCSSMixed(t *testing.T) {
	got, err := cleanTileCSS("background: #123;\n&:hover { opacity: 0.9 } & .name { color: #fff } color: #eee")
	if want := "& { background: #123; color: #eee; }\n&:hover { opacity: 0.9; }\n& .name { color: #fff; }"; err != nil || got != want {
		t.Fatalf("got %q %v", got, err)
	}
	for _, bad := range []string{"color: red; body { display: none }", "content: 'a;b'; .page { display: none }"} {
		if got, err := cleanTileCSS(bad); err == nil {
			t.Errorf("accepted %q as %q", bad, got)
		}
	}
}

func TestTileCSSMessage(t *testing.T) {
	if _, err := cleanTileCSS("background: url(https://example.com/x.png)"); err == nil || !strings.Contains(err.Error(), "url() isn't allowed") {
		t.Fatalf("%v", err)
	}
}
