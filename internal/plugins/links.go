package plugins

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// MaxLinks is the most links one Links widget holds.
const MaxLinks = 100

// iconRef: an icon name like on tiles (home-assistant, mdi-home), an
// /uploads/ file or an http(s) image address; nothing that ends up as
// anything but an image source.
var iconRef = regexp.MustCompile(`^([a-z0-9][a-z0-9._-]{0,90}|/uploads/[A-Za-z0-9._-]{1,120}|https?://[^\s"'<>\\]{1,500})$`)

// cleanLinks checks a "links" setting: a list of {name, url, icon}. Every
// address must be http(s).
func cleanLinks(v any) ([]any, error) {
	list, ok := v.([]any)
	if !ok {
		return nil, errors.New("must be a list of links")
	}
	if len(list) > MaxLinks {
		return nil, fmt.Errorf("at most %d links", MaxLinks)
	}
	out := []any{}
	for i, x := range list {
		m, ok := x.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("link %d is not {name, url, icon}", i+1)
		}
		str := func(k string) string { s, _ := m[k].(string); return strings.TrimSpace(s) }
		name, url, icon := str("name"), str("url"), str("icon")
		if name == "" && url == "" {
			continue // an empty row
		}
		if !isWebURL(url) || len(url) > 2000 {
			return nil, fmt.Errorf("link %d (%s) needs an http(s) address", i+1, clipText(name, 40))
		}
		if len([]rune(name)) > 80 {
			name = string([]rune(name)[:80])
		}
		if !strings.Contains(icon, "/") {
			icon = strings.ToLower(icon) // names, like on tiles
		}
		if icon != "" && !iconRef.MatchString(icon) {
			return nil, fmt.Errorf("link %d (%s): the icon is an icon name, /uploads/... or an image address", i+1, clipText(name, 40))
		}
		l := map[string]any{"name": name, "url": url}
		if icon != "" {
			l["icon"] = icon
		}
		out = append(out, l)
	}
	return out, nil
}

// LinksResult: what a Links widget shows, straight from its settings.
func LinksResult(settings map[string]any) *Result {
	res := &Result{Type: "links", Items: []Item{}}
	list, _ := settings["links"].([]any)
	for _, x := range list {
		m, _ := x.(map[string]any)
		name, _ := m["name"].(string)
		url, _ := m["url"].(string)
		icon, _ := m["icon"].(string)
		if !isWebURL(url) {
			continue
		}
		if name == "" {
			name = strings.TrimPrefix(strings.TrimPrefix(url, "https://"), "http://")
		}
		res.Items = append(res.Items, Item{Title: name, Link: url, Icon: icon})
	}
	return res
}

func clipText(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// MaxNote is the longest text a Notes widget holds.
const MaxNote = 20000

// BuiltinType: widget types of CasaDash's own widgets (links, notes,
// embed, releases). The engine fetches nothing for them: what Links, Notes
// and Embed show comes from their settings; the server fills in Releases
// (internal/api/releases.go).
func BuiltinType(t string) bool {
	return t == "links" || t == "notes" || t == "embed" || t == "releases"
}

// BuiltinResult: what a built-in widget shows.
func BuiltinResult(typ string, settings map[string]any) *Result {
	switch typ {
	case "releases":
		return &Result{Type: "releases"}
	case "notes":
		text, _ := settings["text"].(string)
		b, _ := json.Marshal(map[string]any{"text": text})
		return &Result{Type: "notes", Data: b}
	case "embed":
		u, _ := settings["url"].(string)
		if !isWebURL(u) {
			u = ""
		}
		h, _ := toFloat(settings["height"])
		if h < 80 || h > 1500 {
			h = 320
		}
		scripts, ok := settings["scripts"].(bool)
		if !ok {
			scripts = true
		}
		b, _ := json.Marshal(map[string]any{"height": int(h), "scripts": scripts})
		return &Result{Type: "embed", Link: u, Data: b}
	}
	return LinksResult(settings)
}
