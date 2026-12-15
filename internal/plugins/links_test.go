package plugins

import "testing"

func TestCleanLinks(t *testing.T) {
	m := &Manifest{Settings: []Field{{Key: "links", Label: "Links", Type: "links"}}}
	ok := []any{map[string]any{"name": " NAS ", "url": "http://192.168.1.5", "icon": "mdi-nas"}, map[string]any{"name": "", "url": ""},
		map[string]any{"url": "https://example.com/x?y=1", "icon": "/uploads/a1.png"}}
	out, err := m.CleanSettings(map[string]any{"links": ok})
	if err != nil {
		t.Fatal(err)
	}
	l := out["links"].([]any)
	if len(l) != 2 || l[0].(map[string]any)["name"] != "NAS" {
		t.Fatalf("cleaned: %v", l)
	}
	if r := LinksResult(out); len(r.Items) != 2 || r.Items[1].Title != "example.com/x?y=1" || r.Items[1].Icon != "/uploads/a1.png" {
		t.Fatalf("result: %+v", r.Items)
	}
	for _, bad := range []any{
		"x", []any{"x"},
		[]any{map[string]any{"name": "a", "url": "javascript:alert(1)"}},
		[]any{map[string]any{"name": "a", "url": "data:text/html,x"}},
		[]any{map[string]any{"name": "a", "url": "//example.com"}},
		[]any{map[string]any{"name": "a", "url": "https://example.com", "icon": "javascript:x"}},
		[]any{map[string]any{"name": "a", "url": "https://example.com", "icon": "a b"}},
	} {
		if _, err := m.CleanSettings(map[string]any{"links": bad}); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
	many := make([]any, MaxLinks+1)
	for i := range many {
		many[i] = map[string]any{"name": "a", "url": "https://example.com"}
	}
	if _, err := m.CleanSettings(map[string]any{"links": many}); err == nil {
		t.Fatal("too many links accepted")
	}
	// a downloaded plugin can't use the type or the id
	dl := &Manifest{API: 1, ID: "links", Name: "x", Version: "1.0.0", Settings: []Field{{Key: "l", Label: "L", Type: "links"}},
		Fetch: &Fetch{URL: "https://example.com", Format: "json"}, Widget: &Widget{Type: "links"}}
	if err := dl.Validate(); err == nil {
		t.Fatal("downloaded manifest with links accepted")
	}
}
