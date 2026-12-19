package api

// CasaDash's own widgets: Links, Notes, Embed and Releases. They are part
// of CasaDash rather than plugins. Links, Notes and Embed fetch nothing on
// the server, run no code and hold no secrets; what they show is dashboard
// data the admin typed, like app tiles. Releases (releases.go) reads public
// release lists through a shared cache and may hold a GitHub token as a
// secret setting; only people with Edit or Plugins add it. They are stored and placed like plugin widgets
// (so the visitor rules, history, backups and MCP widget tools apply),
// with these built-in manifests that are always there.

import (
	"strings"

	"github.com/robogrikis/casadash/internal/plugins"
)

const linksID = "links"

func fnum(v float64) *float64 { return &v }

var builtinManifests = []*plugins.Manifest{
	{
		ID: linksID, Name: "Links", Version: "built-in", Icon: "mdi-link-variant",
		Description: "A compact list of links: name, address and an optional icon.",
		Widget:      &plugins.Widget{Type: "links"},
		Settings: []plugins.Field{{Key: "links", Label: "Links", Type: "links",
			Help: "A list of {\"name\", \"url\" (http or https), \"icon\" (optional: an icon name like home-assistant or mdi-home, /uploads/... or an image address)}."}},
	},
	{
		ID: "notes", Name: "Notes", Version: "built-in", Icon: "mdi-note-text-outline",
		Description: "Your own text: reminders, how-tos, a shopping list. Simple Markdown: **bold**, *italic*, lists, links, `code`.",
		Widget:      &plugins.Widget{Type: "notes"},
		Settings: []plugins.Field{{Key: "text", Label: "Text", Type: "note",
			Help: "Markdown: **bold**, *italic*, - lists, 1. numbered lists, [links](https://example.com), `code`, # headings. HTML is shown as text."}},
	},
	{
		ID: "embed", Name: "Embed", Version: "built-in", Icon: "mdi-application-outline",
		Description: "Shows another web page inside the dashboard, such as a Grafana panel or a status page.",
		Widget:      &plugins.Widget{Type: "embed"},
		Settings: []plugins.Field{
			{Key: "url", Label: "Address", Type: "url", Required: true, Placeholder: "https://grafana.example.com/d-solo/...",
				Help: "The page loads in the viewer's browser, straight from that address (visitors' too, if the widget is visible without login). Many sites refuse to be shown inside another page; then the frame stays empty."},
			{Key: "height", Label: "Height in the side column (pixels)", Type: "number", Default: 320.0, Min: fnum(80), Max: fnum(1500)},
			{Key: "scripts", Label: "Let the page run scripts (most apps need this)", Type: "bool", Default: true,
				Help: "Off: the page shows as a still document, without scripts, forms or its own logins."},
		},
	},
	releasesManifest, // releases.go
}

// builtinManifest: one of CasaDash's own widgets by id or name, or nil.
func builtinManifest(idOrName string) *plugins.Manifest {
	for _, m := range builtinManifests {
		if m.ID == idOrName || strings.EqualFold(m.Name, idOrName) {
			return m
		}
	}
	return nil
}

var builtinPkgs = func() map[string]*plugins.Package {
	out := map[string]*plugins.Package{}
	for _, m := range builtinManifests {
		out[m.ID] = &plugins.Package{Manifest: m}
	}
	return out
}()

// widgetAddresses: the addresses typed into Links, Embed and Releases widgets, for
// the diagnostics redactor.
func widgetAddresses(ps pluginState) []string {
	var out []string
	for _, wd := range ps.Widgets {
		switch wd.Plugin {
		case linksID:
			for _, it := range plugins.LinksResult(wd.Settings).Items {
				out = append(out, it.Link)
			}
		case "embed":
			if u, ok := wd.Settings["url"].(string); ok {
				out = append(out, u)
			}
		case releasesID: // self-hosted Forgejo / Gitea servers
			for _, p := range widgetProjects(wd) {
				if p.Base != "" {
					out = append(out, p.Base)
				}
			}
		}
	}
	return out
}
