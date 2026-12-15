package api

// Per-page appearance: Settings → Appearance is the default for every
// page; a page can give some of those settings its own value. What a page
// leaves out (nil) follows the default, so a later change to the default
// still reaches it. Time zone and formats, the title and logo, the search
// engine and the weather place stay global.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/robogrikis/casadash/internal/store"
)

type PageLook struct {
	Wallpaper    *string `json:"wallpaper,omitempty"`
	Blur         *int    `json:"blur,omitempty"`
	Dim          *int    `json:"dim,omitempty"`
	Fallback     *string `json:"fallback,omitempty"`
	VideoPaused  *bool   `json:"videoPaused,omitempty"`
	Theme        *string `json:"theme,omitempty"`
	Accent       *string `json:"accent,omitempty"`
	TileSize     *string `json:"tileSize,omitempty"`
	Descriptions *bool   `json:"descriptions,omitempty"`
	Clock        *bool   `json:"clock,omitempty"`
	ShowGreeting *bool   `json:"showGreeting,omitempty"`
	Brand        *bool   `json:"brand,omitempty"`
	// shown on this page; only when they're on in the settings (a page
	// can hide them, not turn on what's off for the dashboard)
	Weather *bool `json:"weather,omitempty"`
	Search  *bool `json:"search,omitempty"`
	Host    *bool `json:"host,omitempty"`
}

// normalize drops values that aren't valid, so they follow the default.
func (l *PageLook) normalize() {
	if l.Wallpaper != nil {
		if v := strings.TrimSpace(*l.Wallpaper); len(v) > 2000 {
			l.Wallpaper = nil
		} else {
			l.Wallpaper = &v
		}
	}
	if l.Fallback != nil {
		if v := strings.TrimSpace(*l.Fallback); len(v) > 500 || videoExt(v) {
			l.Fallback = nil
		} else {
			l.Fallback = &v
		}
	}
	if l.Blur != nil {
		v := clamp(*l.Blur, 0, 40)
		l.Blur = &v
	}
	if l.Dim != nil {
		v := clamp(*l.Dim, 0, 90)
		l.Dim = &v
	}
	if l.Theme != nil && *l.Theme != "dark" && *l.Theme != "light" {
		l.Theme = nil
	}
	if l.Accent != nil {
		if v := strings.ToLower(strings.TrimSpace(*l.Accent)); hexColor.MatchString(v) {
			l.Accent = &v
		} else {
			l.Accent = nil
		}
	}
	if l.TileSize != nil && *l.TileSize != "s" && *l.TileSize != "m" && *l.TileSize != "l" {
		l.TileSize = nil
	}
}

func (l PageLook) empty() bool { return l == PageLook{} }

// raw: the stored form (nil when the page has no settings of its own).
func (l PageLook) raw() json.RawMessage {
	l.normalize()
	if l.empty() {
		return nil
	}
	b, _ := json.Marshal(l)
	return b
}

// cleanLook checks a look sent by the admin, a backup or an MCP client.
func cleanLook(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var l PageLook
	if json.Unmarshal(raw, &l) != nil {
		return nil
	}
	return l.raw()
}

func lookOf(p store.Page) PageLook {
	var l PageLook
	if len(p.Look) > 0 {
		_ = json.Unmarshal(p.Look, &l)
	}
	return l
}

// lookNames: the settings a page can have, as the UI, MCP and history name them.
var lookNames = map[string]string{
	"wallpaper": "wallpaper", "blur": "blur", "dim": "dim", "fallback": "wallpaper", "videoPaused": "video",
	"theme": "theme", "accent": "accent", "tileSize": "tile size", "descriptions": "descriptions",
	"clock": "clock", "showGreeting": "greeting", "brand": "logo and title", "weather": "weather", "search": "search bar",
	"host": "host stats",
}

// effective: the default with the page's own settings on top.
func (l PageLook) effective(ap Appearance) Appearance {
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = *v
		}
	}
	setB := func(dst *bool, v *bool) {
		if v != nil {
			*dst = *v
		}
	}
	setI := func(dst *int, v *int) {
		if v != nil {
			*dst = *v
		}
	}
	set(&ap.Wallpaper, l.Wallpaper)
	set(&ap.Fallback, l.Fallback)
	set(&ap.Theme, l.Theme)
	set(&ap.Accent, l.Accent)
	set(&ap.TileSize, l.TileSize)
	setI(&ap.Blur, l.Blur)
	setI(&ap.Dim, l.Dim)
	setB(&ap.VideoPaused, l.VideoPaused)
	setB(&ap.Descriptions, l.Descriptions)
	setB(&ap.Clock, l.Clock)
	setB(&ap.ShowGreeting, l.ShowGreeting)
	setB(&ap.Brand, l.Brand)
	return ap
}

// lookArgs: the set_appearance arguments a page can have, and the ones
// that stay the same for every page.
var (
	pageLookArgs   = []string{"wallpaper", "blur", "dim", "theme", "accent", "tileSize", "descriptions", "clock", "showGreeting", "brand"}
	pageShownArgs  = []string{"weather", "search", "hostStats"}
	globalLookArgs = []string{"title", "greeting", "logo"}
)

// applyPageLook changes a page's own look as set_appearance's arguments
// say (with "page"), and describes it.
func (s *Server) applyPageLook(st Settings, l *PageLook, args map[string]any) ([]string, error) {
	for _, k := range globalLookArgs {
		if _, ok := args[k]; ok {
			return nil, fmt.Errorf("%s is the same on every page: leave out page to change it", k)
		}
	}
	var ch []string
	// reset first, so "reset everything, then a dark theme" works
	for _, k := range argStrings(args, "reset") {
		switch k {
		case "all":
			*l = PageLook{}
			ch = append(ch, "everything back to the default")
			continue
		case "hostStats":
			k = "host"
		}
		if _, ok := lookNames[k]; !ok {
			return nil, fmt.Errorf("can't reset %q: use all or one of %s", k, strings.Join(append(append([]string{}, pageLookArgs...), pageShownArgs...), ", "))
		}
		m := map[string]any{}
		_ = json.Unmarshal(mustRaw(*l), &m)
		delete(m, k)
		*l = PageLook{}
		_ = json.Unmarshal(mustRaw(m), l)
		ch = append(ch, lookNames[k]+" back to the default")
	}
	// the appearance tool's own checks, on what the page shows now
	sub := map[string]any{}
	for _, k := range pageLookArgs {
		if v, ok := args[k]; ok {
			sub[k] = v
		}
	}
	scratch := st
	scratch.Appearance = l.effective(st.Appearance)
	more, err := s.applyAppearance(&scratch, sub)
	if err != nil {
		return nil, err
	}
	ch = append(ch, more...)
	ap := scratch.Appearance
	for k := range sub {
		switch k {
		case "wallpaper":
			l.Wallpaper = &ap.Wallpaper
		case "blur":
			l.Blur = &ap.Blur
		case "dim":
			l.Dim = &ap.Dim
		case "theme":
			l.Theme = &ap.Theme
		case "accent":
			l.Accent = &ap.Accent
		case "tileSize":
			l.TileSize = &ap.TileSize
		case "descriptions":
			l.Descriptions = &ap.Descriptions
		case "clock":
			l.Clock = &ap.Clock
		case "showGreeting":
			l.ShowGreeting = &ap.ShowGreeting
		case "brand":
			l.Brand = &ap.Brand
		}
	}
	for _, f := range []struct {
		key  string
		dst  **bool
		what string
	}{{"weather", &l.Weather, "weather"}, {"search", &l.Search, "search bar"}, {"hostStats", &l.Host, "host stats"}} {
		if v, ok := argBool(args, f.key); ok {
			*f.dst = &v
			ch = append(ch, map[bool]string{true: "show ", false: "hide "}[v]+f.what)
		}
	}
	return ch, nil
}

// lookInfo: a page's own settings for MCP (the names set_appearance takes).
func lookInfo(l PageLook) map[string]any {
	m := map[string]any{}
	_ = json.Unmarshal(mustRaw(l), &m)
	if v, ok := m["host"]; ok {
		m["hostStats"] = v
		delete(m, "host")
	}
	return m
}

func (s *Server) planPageLook(ctx context.Context, args map[string]any) (*actionPlan, error) {
	p, _, err := s.namePage(ctx, argString(args, "page"))
	if err != nil {
		return nil, err
	}
	l := lookOf(p)
	ch, err := s.applyPageLook(s.loadSettings(ctx), &l, args)
	if err != nil {
		return nil, err
	}
	if len(ch) == 0 {
		return nil, errors.New("nothing to change: give the settings with their new values, or reset (see get_appearance)")
	}
	id := p.ID
	return &actionPlan{
		Summary: fmt.Sprintf("Change the look of page %q: %s", p.Name, strings.Join(ch, "; ")),
		Details: map[string]any{"page": p.Name, "changes": ch},
		run: func(ctx context.Context) (map[string]any, error) {
			cur, ok := s.page(ctx, id)
			if !ok {
				return nil, errors.New("the page is gone")
			}
			l := lookOf(cur) // as it is now: apply the same change
			if _, err := s.applyPageLook(s.loadSettings(ctx), &l, args); err != nil {
				return nil, err
			}
			cur.Look = l.raw()
			if err := s.store.UpdatePage(ctx, cur); err != nil {
				return nil, fmt.Errorf("saving the page: %w", err)
			}
			return map[string]any{"page": cur.Name, "own": lookInfo(lookOf(cur))}, nil
		},
	}, nil
}
