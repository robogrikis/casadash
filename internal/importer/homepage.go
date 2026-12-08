// Package importer converts gethomepage/homepage YAML (services.yaml, bookmarks.yaml) into CasaDash groups.
package importer

import (
	"fmt"
	"strings"

	"github.com/robogrikis/casadash/internal/store"
	"gopkg.in/yaml.v3"
)

// Services parses a homepage services.yaml:
//
//   - Group:
//   - Service:
//     href: ...
//     icon: x.png
//
// Nested groups ("- Group: [- Subgroup: [...]]") are flattened into "Group / Subgroup".
func Services(data []byte) ([]store.Group, error) {
	var root []map[string]yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("services.yaml: %w", err)
	}
	var out []store.Group
	for _, item := range root {
		for name, node := range item {
			out = append(out, parseGroup(name, &node)...)
		}
	}
	return out, nil
}

func parseGroup(name string, node *yaml.Node) []store.Group {
	g := store.Group{Name: name}
	var nested []store.Group
	if node.Kind != yaml.SequenceNode {
		return nil
	}
	for _, entry := range node.Content {
		if entry.Kind != yaml.MappingNode {
			continue
		}
		for i := 0; i+1 < len(entry.Content); i += 2 {
			svcName := entry.Content[i].Value
			val := entry.Content[i+1]
			// A sequence under a name is a nested group, a mapping is a service.
			if val.Kind == yaml.SequenceNode {
				nested = append(nested, parseGroup(name+" / "+svcName, val)...)
				continue
			}
			var svc struct {
				Href        string `yaml:"href"`
				Icon        string `yaml:"icon"`
				Description string `yaml:"description"`
				SiteMonitor string `yaml:"siteMonitor"`
				Target      string `yaml:"target"`
			}
			if err := val.Decode(&svc); err != nil {
				continue
			}
			g.Tiles = append(g.Tiles, store.Tile{
				Name:        svcName,
				URL:         svc.Href,
				Icon:        NormalizeIcon(svc.Icon),
				Description: svc.Description,
				StatusURL:   svc.SiteMonitor,
				NewTab:      svc.Target != "_self",
				Ping:        svc.Href != "",
			})
		}
	}
	var out []store.Group
	if len(g.Tiles) > 0 || len(nested) == 0 {
		out = append(out, g)
	}
	return append(out, nested...)
}

// Bookmarks parses a homepage bookmarks.yaml:
//
//   - Group:
//   - Name:
//   - abbr: GH
//     href: https://...
func Bookmarks(data []byte) ([]store.Group, error) {
	var root []map[string][]map[string][]struct {
		Abbr        string `yaml:"abbr"`
		Href        string `yaml:"href"`
		Icon        string `yaml:"icon"`
		Description string `yaml:"description"`
	}
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("bookmarks.yaml: %w", err)
	}
	var out []store.Group
	for _, item := range root {
		for gname, entries := range item {
			g := store.Group{Name: gname}
			for _, e := range entries {
				for name, vals := range e {
					if len(vals) == 0 {
						continue
					}
					v := vals[0]
					g.Tiles = append(g.Tiles, store.Tile{
						Name:        name,
						URL:         v.Href,
						Icon:        NormalizeIcon(v.Icon),
						Description: v.Description,
						NewTab:      true,
						Ping:        false, // external sites: no need to ping
					})
				}
			}
			out = append(out, g)
		}
	}
	return out, nil
}

// NormalizeIcon maps homepage icon syntax onto CasaDash's:
// "jellyfin.png" -> "jellyfin" (dashboard-icons), "mdi-floppy"/"si-github" kept, URLs and /paths kept.
func NormalizeIcon(icon string) string {
	icon = strings.TrimSpace(icon)
	if icon == "" || strings.Contains(icon, "://") || strings.HasPrefix(icon, "/") {
		return icon
	}
	if strings.HasPrefix(icon, "mdi-") || strings.HasPrefix(icon, "si-") || strings.HasPrefix(icon, "sh-") {
		// homepage allows a trailing colour: "mdi-flask-#f0d453"
		if i := strings.Index(icon, "-#"); i > 0 {
			icon = icon[:i]
		}
		return icon
	}
	for _, ext := range []string{".png", ".svg", ".webp"} {
		icon = strings.TrimSuffix(icon, ext)
	}
	return icon
}
