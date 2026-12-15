package api

import (
	"strings"
	"testing"
)

// TestTheme: a theme file round-trips, is checked like typed settings,
// lands in the history, and the tile style follows the same CSS rules.
func TestTheme(t *testing.T) {
	s := testServer(t)
	url, cookie, newToken := setupMCP(t, s)
	call := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		return admin(t, url, cookie, method, path, body)
	}
	// the tile style through the settings
	_, st := call("GET", "/api/settings", nil)
	ap := st["appearance"].(map[string]any)
	ap["tileCss"] = "background: url(https://example.com/x)"
	if code, _ := call("PUT", "/api/settings", st); code != 400 {
		t.Fatalf("url() tile style: %d", code)
	}
	ap["tileCss"] = "border-radius: 4px"
	ap["accent"] = "#22c3e6"
	ap["wallpaper"] = "/uploads/0123456789abcdef.jpg"
	if code, _ := call("PUT", "/api/settings", st); code != 200 {
		t.Fatalf("settings: %d", code)
	}
	// export: no media library files
	code, tf := call("GET", "/api/theme?name=Ocean", nil)
	look := tf["appearance"].(map[string]any)
	if code != 200 || tf["casadashTheme"] != 1.0 || tf["name"] != "Ocean" || look["accent"] != "#22c3e6" || look["tileCss"] != "& { border-radius: 4px; }" {
		t.Fatalf("export: %d %v", code, tf)
	}
	if _, ok := look["wallpaper"]; ok {
		t.Fatalf("exported an upload: %v", look)
	}
	// a theme from elsewhere: checked, then applied
	theme := map[string]any{"casadashTheme": 1, "name": "Sunset", "appearance": map[string]any{
		"theme": "light", "accent": "#FF7A45", "wallpaper": "https://images.example.com/sunset.jpg", "dim": 20,
		"tileCss": "&:hover { transform: scale(1.03) }"}}
	code, chk := call("POST", "/api/theme/check", theme)
	if code != 200 || !strings.Contains(mustString(chk["imageHosts"]), "images.example.com") || !strings.Contains(mustString(chk["changes"]), "tile style") {
		t.Fatalf("check: %d %v", code, chk)
	}
	for _, bad := range []map[string]any{
		{"casadashTheme": 2, "appearance": map[string]any{"theme": "dark"}},
		{"casadashTheme": 1, "appearance": map[string]any{}},
		{"casadashTheme": 1, "appearance": map[string]any{"accent": "red; background: url(x)"}},
		{"casadashTheme": 1, "appearance": map[string]any{"wallpaper": "javascript:alert(1)"}},
		{"casadashTheme": 1, "appearance": map[string]any{"wallpaper": "linear-gradient(red, url(https://example.com/x))"}},
		{"casadashTheme": 1, "appearance": map[string]any{"wallpaper": "/uploads/0123456789abcdef.jpg"}},
		{"casadashTheme": 1, "appearance": map[string]any{"tileCss": "@import 'https://example.com/a.css'"}},
		{"casadashTheme": 1, "appearance": map[string]any{"dim": 300}},
	} {
		if code, _ := call("POST", "/api/theme", map[string]any{"theme": bad}); code != 400 {
			t.Fatalf("applied %v: %d", bad, code)
		}
	}
	// apply without its wallpaper
	if code, out := call("POST", "/api/theme", map[string]any{"theme": theme, "wallpaper": false}); code != 200 {
		t.Fatalf("apply: %d %v", code, out)
	}
	_, st = call("GET", "/api/settings", nil)
	ap = st["appearance"].(map[string]any)
	if ap["theme"] != "light" || ap["accent"] != "#ff7a45" || ap["dim"] != 20.0 || ap["wallpaper"] != "/uploads/0123456789abcdef.jpg" || ap["tileCss"] != "&:hover { transform: scale(1.03); }" {
		t.Fatalf("applied: %v", ap)
	}
	// visitors get the tile style with the appearance
	if _, body := getBody(t, url+"/api/state"); !strings.Contains(body, "scale(1.03)") {
		t.Fatal("visitor state has no tile style")
	}
	// history: undo puts the old look back
	_, h := call("GET", "/api/history", nil)
	last := h["entries"].([]any)[0].(map[string]any)
	if !strings.Contains(last["summary"].(string), "tile style") {
		t.Fatalf("history: %v", last["summary"])
	}
	call("POST", "/api/history/"+itoa(int64(last["id"].(float64)))+"/undo", map[string]any{})
	_, st = call("GET", "/api/settings", nil)
	if st["appearance"].(map[string]any)["accent"] != "#22c3e6" {
		t.Fatal("undo")
	}
	// backups keep it
	_, b := call("GET", "/api/export", nil)
	if !strings.Contains(mustString(b), "border-radius: 4px") {
		t.Fatal("tile style not in the backup")
	}
	// visitors can't export or apply
	if code, _ := getBody(t, url+"/api/theme"); code != 401 && code != 403 {
		t.Fatalf("visitor export: %d", code)
	}
	// MCP
	c, _ := newToken(map[string]any{"name": "Claude Code", "actions": true, "direct": true})
	if res, isErr := c.tool("set_appearance", map[string]any{"tileCss": "background: url(x)"}); !isErr && res["status"] == "done" {
		t.Fatalf("set_appearance took url(): %v", res)
	}
	if res, isErr := c.tool("set_appearance", map[string]any{"tileCss": "opacity: 0.9"}); isErr || res["status"] != "done" {
		t.Fatalf("set_appearance: %v", res)
	}
	res, _ := c.tool("get_appearance", map[string]any{})
	if !strings.Contains(mustString(res), "opacity: 0.9") {
		t.Fatalf("get_appearance: %v", res)
	}
}
