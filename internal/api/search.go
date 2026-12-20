package api

import (
	"fmt"
	"net/url"
	"strings"
	"unicode"
)

// SearchEngine is one web search engine of the header search. Browsers open
// its address with the query in place of %s; CasaDash itself never contacts
// it.
type SearchEngine struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	URL      string `json:"url"`      // http(s), with %s for the query
	Shortcut string `json:"shortcut"` // typed before the query: "!yt cats" or "yt: cats"
}

const maxSearchEngines = 20

// searchPresets are the engines a new install starts with, and the ones the
// Settings tab offers to add back.
var searchPresets = []SearchEngine{
	{ID: "duckduckgo", Name: "DuckDuckGo", URL: "https://duckduckgo.com/?q=%s", Shortcut: "!d"},
	{ID: "google", Name: "Google", URL: "https://www.google.com/search?q=%s", Shortcut: "!g"},
	{ID: "youtube", Name: "YouTube", URL: "https://www.youtube.com/results?search_query=%s", Shortcut: "!yt"},
	{ID: "wikipedia", Name: "Wikipedia", URL: "https://en.wikipedia.org/w/index.php?search=%s", Shortcut: "!w"},
	{ID: "github", Name: "GitHub", URL: "https://github.com/search?q=%s", Shortcut: "!gh"},
}

// engines the old single choice offered that aren't presets any more
var legacyEngines = []SearchEngine{
	{ID: "brave", Name: "Brave", URL: "https://search.brave.com/search?q=%s", Shortcut: "!b"},
	{ID: "startpage", Name: "Startpage", URL: "https://www.startpage.com/do/search?q=%s", Shortcut: "!sp"},
}

// migrate gives settings from before search engines (no engines at all, not
// even an empty list) the presets, with the old single engine as the default.
func (s *Search) migrate() {
	if s.Engines != nil {
		return
	}
	s.Engines = append([]SearchEngine{}, searchPresets...)
	s.Default = "duckduckgo"
	old := searchTemplate(s.Provider)
	if old == "" {
		s.normalize()
		return
	}
	for _, e := range append(append([]SearchEngine{}, searchPresets...), legacyEngines...) {
		if e.URL == old {
			if !s.has(e.ID) {
				s.Engines = append(s.Engines, e)
			}
			s.Default = e.ID
			s.normalize()
			return
		}
	}
	// an address the admin typed into an older version's settings file
	s.Engines = append(s.Engines, SearchEngine{ID: "custom", Name: "My search", URL: old, Shortcut: "!s"})
	s.Default = "custom"
	s.normalize()
}

func (s *Search) has(id string) bool {
	for _, e := range s.Engines {
		if e.ID == id {
			return true
		}
	}
	return false
}

// normalize checks the engines: http(s) addresses with %s, short names, one
// shortcut each and no two alike. Bad entries are dropped (the UI checks
// first, so only hand-made backups lose anything).
func (s *Search) normalize() {
	if s.Engines == nil {
		s.migrate()
		return
	}
	out := []SearchEngine{}
	ids := map[string]bool{}
	cuts := map[string]bool{}
	for i, e := range s.Engines {
		if len(out) == maxSearchEngines {
			break
		}
		e.Name = clip(strings.TrimSpace(e.Name), 40)
		e.URL = searchTemplate(e.URL)
		if e.Name == "" || e.URL == "" {
			continue
		}
		e.Shortcut = cleanShortcut(e.Shortcut)
		if cuts[strings.ToLower(e.Shortcut)] {
			e.Shortcut = ""
		}
		if e.Shortcut != "" {
			cuts[strings.ToLower(e.Shortcut)] = true
		}
		e.ID = clip(strings.TrimSpace(e.ID), 40)
		if e.ID == "" || ids[e.ID] {
			e.ID = slug(e.Name, i)
			for n := 2; ids[e.ID]; n++ {
				e.ID = fmt.Sprintf("%s-%d", slug(e.Name, i), n)
			}
		}
		ids[e.ID] = true
		out = append(out, e)
	}
	s.Engines = out
	if !ids[s.Default] {
		s.Default = ""
		if len(out) > 0 {
			s.Default = out[0].ID
		}
	}
	s.Provider = ""
	for _, e := range out {
		if e.ID == s.Default {
			s.Provider = strings.ReplaceAll(e.URL, "%s", "{q}")
		}
	}
}

// searchTemplate checks an engine's address and returns it with %s for the
// query ({q}, the old placeholder, is turned into %s), or "" if it can't be
// used: not http(s), no host, no placeholder or too long.
func searchTemplate(raw string) string {
	raw = strings.ReplaceAll(strings.TrimSpace(raw), "{q}", "%s")
	if len(raw) > 500 || !strings.Contains(raw, "%s") || strings.ContainsAny(raw, " \t\r\n\"'<>\\") {
		return ""
	}
	u, err := url.Parse(strings.ReplaceAll(raw, "%s", "x"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return raw
}

// cleanShortcut: up to 12 visible characters without spaces, such as "!yt"
// or "yt:"; anything else means no shortcut.
func cleanShortcut(c string) string {
	c = strings.TrimSpace(c)
	if c == "" || len(c) > 12 {
		return ""
	}
	for _, r := range c {
		if unicode.IsSpace(r) || !unicode.IsPrint(r) || r == '%' {
			return ""
		}
	}
	return c
}
