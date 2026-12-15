package api

// The Links widget: a compact list of links (name, address, icon) the
// admin edits in the GUI. It is part of CasaDash rather than a plugin: it
// contacts nothing, runs no code and holds no secrets; it's dashboard data
// like app tiles. It is stored and placed like a plugin widget (so the
// visitor rules, history, backups and MCP widget tools apply), with this
// built-in manifest that is always there.

import "github.com/robogrikis/casadash/internal/plugins"

const linksID = "links"

var linksManifest = &plugins.Manifest{
	ID: linksID, Name: "Links", Version: "built-in", Icon: "mdi-link-variant",
	Description: "A compact list of links: name, address and an optional icon.",
	Widget:      &plugins.Widget{Type: "links"},
	Settings: []plugins.Field{{Key: "links", Label: "Links", Type: "links",
		Help: "A list of {\"name\", \"url\" (http or https), \"icon\" (optional: an icon name like home-assistant or mdi-home, /uploads/... or an image address)}."}},
}

var linksPkg = &plugins.Package{Manifest: linksManifest}

func linkAddresses(ps pluginState) []string {
	var out []string
	for _, wd := range ps.Widgets {
		if wd.Plugin != linksID {
			continue
		}
		for _, it := range plugins.LinksResult(wd.Settings).Items {
			out = append(out, it.Link)
		}
	}
	return out
}
