package api

import (
	"context"
	"strings"
	"testing"
)

// TestSearchEngines: new installs get the presets; settings from before
// search engines keep their engine as the default; bad entries are dropped,
// shortcuts stay unique, and visitors get the engines.
func TestSearchEngines(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()

	st := s.loadSettings(ctx)
	if len(st.Search.Engines) != len(searchPresets) || st.Search.Default != "duckduckgo" || st.Search.Provider != "https://duckduckgo.com/?q={q}" {
		t.Fatalf("fresh install: %+v", st.Search)
	}

	// an older version's settings: only the provider
	for provider, want := range map[string]string{
		"https://www.google.com/search?q={q}":   "google",
		"https://search.brave.com/search?q={q}": "brave",
		"http://192.168.1.x:8888/search?q={q}":  "custom",
		"https://duckduckgo.com/?q={q}":         "duckduckgo",
		"javascript:alert(1)//{q}":              "duckduckgo",
	} {
		_ = s.store.SetJSON(ctx, "settings", map[string]any{"search": map[string]any{"enabled": true, "provider": provider}})
		got := s.loadSettings(ctx).Search
		if got.Default != want {
			t.Errorf("%s: default %q, want %q (%+v)", provider, got.Default, want, got.Engines)
		}
		for _, e := range got.Engines {
			if e.ID == got.Default && got.Provider != strings.ReplaceAll(e.URL, "%s", "{q}") {
				t.Errorf("%s: provider not kept in step: %q", provider, got.Provider)
			}
		}
	}

	// saving: checked and cleaned
	st = s.loadSettings(ctx)
	st.Search.Engines = []SearchEngine{
		{ID: "yt", Name: "YouTube", URL: "https://www.youtube.com/results?search_query=%s", Shortcut: "!yt"},
		{ID: "bad", Name: "Script", URL: "javascript:alert('%s')", Shortcut: "!x"},
		{ID: "noq", Name: "No placeholder", URL: "https://example.com/", Shortcut: "!n"},
		{ID: "old", Name: "SearXNG", URL: "http://192.168.1.x:8888/search?q={q}", Shortcut: "sx:"},
		{ID: "yt", Name: "Same id", URL: "https://example.com/?q=%s", Shortcut: "!YT"},
		{Name: "", URL: "https://example.com/?q=%s"},
		{Name: "Spaced", URL: "https://example.com/?q=%s", Shortcut: "a b"},
	}
	st.Search.Default = "bad"
	st.normalize(s.loadSettings(ctx))
	e := st.Search.Engines
	if len(e) != 4 {
		t.Fatalf("engines after cleaning: %+v", e)
	}
	if e[1].URL != "http://192.168.1.x:8888/search?q=%s" || e[1].Shortcut != "sx:" {
		t.Errorf("{q} not turned into %%s: %+v", e[1])
	}
	if e[2].ID == "yt" || e[2].Shortcut != "" {
		t.Errorf("duplicate id or shortcut kept: %+v", e[2])
	}
	if e[3].Shortcut != "" {
		t.Errorf("shortcut with a space kept: %+v", e[3])
	}
	if st.Search.Default != "yt" || st.Search.Provider != "https://www.youtube.com/results?search_query={q}" {
		t.Errorf("default not moved to a real engine: %q %q", st.Search.Default, st.Search.Provider)
	}

	// no engines at all: allowed (the bar only finds apps), and stays so
	st.Search.Engines = []SearchEngine{}
	st.normalize(s.loadSettings(ctx))
	_ = s.store.SetJSON(ctx, "settings", st)
	if got := s.loadSettings(ctx).Search; len(got.Engines) != 0 || got.Default != "" || got.Provider != "" {
		t.Errorf("empty list came back as %+v", got)
	}

	// visitors get the engines
	st = s.loadSettings(ctx)
	st.Search.Engines = append([]SearchEngine{}, searchPresets[2])
	st.Search.Default = "youtube"
	_ = s.store.SetJSON(ctx, "settings", st)
	_, state := call(t, s.handleState, "GET", "/", nil)
	search := state["settings"].(map[string]any)["search"].(map[string]any)
	if search["default"] != "youtube" || len(search["engines"].([]any)) != 1 {
		t.Errorf("visitor search settings: %v", search)
	}
}

// TestSearchEnginesAPI: the admin saves the list through Settings.
func TestSearchEnginesAPI(t *testing.T) {
	s := testServer(t)
	url, cookie, _ := setupMCP(t, s)
	_, cur := admin(t, url, cookie, "GET", "/api/settings", nil)
	cur["search"] = map[string]any{"enabled": true, "default": "gh", "engines": []any{
		map[string]any{"id": "gh", "name": "GitHub", "url": "https://github.com/search?q=%s", "shortcut": "!gh"},
		map[string]any{"id": "w", "name": "Wikipedia", "url": "https://en.wikipedia.org/w/index.php?search=%s", "shortcut": "w:"},
	}}
	delete(cur, "_cookie")
	if code, out := admin(t, url, cookie, "PUT", "/api/settings", cur); code != 200 {
		t.Fatalf("save: %d %v", code, out)
	}
	got := s.loadSettings(context.Background()).Search
	if len(got.Engines) != 2 || got.Default != "gh" || got.Engines[1].Shortcut != "w:" || got.Provider != "https://github.com/search?q={q}" {
		t.Fatalf("saved: %+v", got)
	}
}
