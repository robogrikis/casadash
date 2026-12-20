package api

// Managing the dashboard through MCP: pages, groups and their order, the
// look (theme, wallpaper, uploaded images), plugins and their widgets.
// Every change goes through the same approval as the other change tools.
// Plugins run code, so installing or removing one always waits for the
// admin, only plugins built into CasaDash or from the official repository
// can be installed here, and secret plugin settings (API keys, passwords)
// are never read or written: a widget that holds one is edited in CasaDash.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/robogrikis/casadash/internal/plugins"
	"github.com/robogrikis/casadash/internal/store"
)

// maxMCPImage is the largest image upload_image takes (decoded).
const maxMCPImage = 5 << 20

func listProp(desc string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
}

func numProp(desc string) map[string]any {
	return map[string]any{"type": "number", "description": desc}
}

func objProp(desc string) map[string]any {
	return map[string]any{"type": "object", "description": desc}
}

func init() {
	mcpTools = append(mcpTools, mcpTool{
		Name: "get_appearance", Title: "Appearance",
		Description: "The dashboard's look: title, theme, accent colour, wallpaper, blur and dim, tile size, clock and greeting, logo, " +
			"plus suggested accent colours and wallpaper gradients. These are the default for every page; \"pages\" lists the pages " +
			"that have some settings of their own (everything else follows the default).",
		run: (*Server).mcpGetAppearance,
	}, mcpTool{
		Name: "list_media", Title: "Media library",
		Description: "Images and videos uploaded to CasaDash, with the address to use (\"/uploads/...\") and where each is used.",
		run:         (*Server).mcpListMedia,
	}, mcpTool{
		Name: "list_plugins", Title: "Installed plugins",
		Description: "Installed plugins: id, name, version, kind, whether verified, the hosts they may contact, their settings " +
			"(for add_widget) and how many widgets each has. Also lists plugins built into CasaDash that are not installed yet.",
		run: (*Server).mcpListPlugins,
	}, mcpTool{
		Name: "plugin_catalog", Title: "Plugin catalog",
		Description: "Plugins that install_plugin can install: the official casadash-plugins catalog (read from GitHub, cached " +
			"10 minutes) and the plugins built into CasaDash.",
		run: (*Server).mcpPluginCatalog,
	})

	approval := " Needs the user's approval in CasaDash unless this token may skip it."
	mcpActionTools = append(mcpActionTools,
		// pages
		mcpTool{
			Name: "create_page", Title: "Create page", Scope: store.ScopeActions,
			Description: "Creates an empty page. New pages are private (only the logged-in user sees them) unless public is true." + approval,
			Props: map[string]any{
				"name":    strProp("The page's name."),
				"public":  boolProp("Visitors who are not logged in may see it. Default false."),
				"sidebar": boolProp("Show the side column of widgets on this page. Default true."),
			},
			Required: []string{"name"},
			plan:     (*Server).planCreatePage,
		}, mcpTool{
			Name: "update_page", Title: "Change page", Scope: store.ScopeActions,
			Description: "Renames a page, makes it public or private, or shows or hides its side column of widgets." + approval,
			Props: map[string]any{
				"page":    strProp("The page (name or id; see list_apps)."),
				"name":    strProp("The new name."),
				"public":  boolProp("Visitors who are not logged in may see it."),
				"sidebar": boolProp("Show the side column of widgets on this page."),
			},
			Required: []string{"page"},
			plan:     (*Server).planUpdatePage,
		}, mcpTool{
			Name: "delete_page", Title: "Delete page", Scope: store.ScopeActions, Destructive: true,
			Description: "Deletes a page with all its groups and apps, and its phone version if it has one. Deleting a phone version itself only removes that arrangement: its apps stay on the full page. The last page can't be deleted." + approval,
			Props:       map[string]any{"page": strProp("The page (name or id).")},
			Required:    []string{"page"},
			plan:        (*Server).planDeletePage,
		}, mcpTool{
			Name: "reorder_pages", Title: "Reorder pages", Scope: store.ScopeActions,
			Description: "Puts pages in a new order; the first is the home page. Pages you leave out keep their order after the listed ones." + approval,
			Props:       map[string]any{"pages": listProp("Page names or ids, in the new order.")},
			Required:    []string{"pages"},
			plan:        (*Server).planReorderPages,
		},
		// groups
		mcpTool{
			Name: "update_group", Title: "Change group", Scope: store.ScopeActions,
			Description: "Renames a group, changes how its apps are shown (layout), or moves it, with its apps, to another page (it goes last there)." + approval,
			Props: map[string]any{
				"group":  strProp("The group (name or id; see list_apps)."),
				"page":   strProp("The page the group is on, if several pages have a group with that name."),
				"name":   strProp("The new name."),
				"moveTo": strProp("The page to move the group to (name or id)."),
				"layout": map[string]any{"type": "string", "enum": []string{"tiles", "list", "compact"},
					"description": "tiles (the default), list (one app per row with its description) or compact (small icons with names)."},
			},
			Required: []string{"group"},
			plan:     (*Server).planUpdateGroup,
		}, mcpTool{
			Name: "delete_group", Title: "Delete group", Scope: store.ScopeActions, Destructive: true,
			Description: "Deletes a group with the apps in it. Widgets placed in it go back to the side column." + approval,
			Props: map[string]any{
				"group": strProp("The group (name or id)."),
				"page":  strProp("The page it is on, if several pages have a group with that name."),
			},
			Required: []string{"group"},
			plan:     (*Server).planDeleteGroup,
		}, mcpTool{
			Name: "reorder_groups", Title: "Reorder groups", Scope: store.ScopeActions,
			Description: "Puts the groups of one page in a new order. Groups you leave out keep their order after the listed ones." + approval,
			Props: map[string]any{
				"page":   strProp("The page (name or id). Leave out for the first page."),
				"groups": listProp("Group names or ids, in the new order."),
			},
			Required: []string{"groups"},
			plan:     (*Server).planReorderGroups,
		}, mcpTool{
			Name: "reorder_apps", Title: "Reorder apps", Scope: store.ScopeActions,
			Description: "Puts the apps of one group in a new order. Apps you leave out keep their order after the listed ones. " +
				"To move an app to another group, use update_app with group." + approval,
			Props: map[string]any{
				"group": strProp("The group (name or id)."),
				"page":  strProp("The page it is on, if several pages have a group with that name."),
				"apps":  listProp("App names or ids, in the new order."),
			},
			Required: []string{"group", "apps"},
			plan:     (*Server).planReorderApps,
		},
		// appearance
		mcpTool{
			Name: "set_appearance", Title: "Change appearance", Scope: store.ScopeActions,
			Description: "Changes how the dashboard looks. Give only what should change (see get_appearance). The wallpaper can be an image " +
				"address (http(s) or /uploads/... from list_media or upload_image), a colour like #1d2b44, or a CSS gradient " +
				"(linear-, radial- or conic-gradient, colours only). Without page it changes the default for every page; with page, " +
				"only that page's own look (the title, greeting text and logo are the same on every page), and reset puts settings " +
				"of that page back to the default." + approval,
			Props: map[string]any{
				"title":        strProp("The dashboard's title."),
				"theme":        map[string]any{"type": "string", "enum": []string{"dark", "light"}},
				"accent":       strProp("Accent colour, e.g. #4f8cff."),
				"wallpaper":    strProp("Image address, colour or gradient; empty for the default."),
				"blur":         numProp("Wallpaper blur in pixels, 0 to 40."),
				"dim":          numProp("Wallpaper dimming in percent, 0 to 90."),
				"tileSize":     map[string]any{"type": "string", "enum": []string{"s", "m", "l"}, "description": "App tile size (density)."},
				"descriptions": boolProp("Show app descriptions on tiles."),
				"clock":        boolProp("Show the clock and date."),
				"showGreeting": boolProp("Show a greeting under the clock."),
				"greeting":     strProp("The greeting text; empty for Good morning / afternoon / evening."),
				"brand":        boolProp("Show the logo and title at the top left."),
				"logo":         strProp("The logo: an icon name (see find_icon), an image address or /uploads/...; empty for CasaDash's."),
				"tileCss": strProp("Without page only: custom CSS for every app tile, e.g. \"border-radius: 6px; background: #1d2b3a\" or " +
					"\"&:hover { transform: scale(1.04) }\". Selectors: " + TileSelectors + ". No url(), @-rules or position. Empty removes it."),
				"page": strProp("Only this page (name or id): it gets its own value for these settings."),
				"reset": map[string]any{"type": "array", "items": map[string]any{"type": "string"},
					"description": "With page: settings that go back to the default, e.g. [\"wallpaper\", \"theme\"], or [\"all\"]."},
				"weather":   boolProp("With page: show the weather on that page (when it's on in the settings)."),
				"search":    boolProp("With page: show the search bar on that page (when it's on in the settings)."),
				"hostStats": boolProp("With page: show the host stats widget on that page (when it's on in the settings)."),
			},
			plan: (*Server).planSetAppearance,
		}, mcpTool{
			Name: "upload_image", Title: "Upload image", Scope: store.ScopeActions,
			Description: "Uploads an image (png, jpg, webp, gif, avif or svg, up to 5 MB) to the media library, and can use it right away as " +
				"the wallpaper, the logo or an app's icon. Send the file as base64." + approval,
			Props: map[string]any{
				"data":  strProp("The image file, base64-encoded (a data: URL also works)."),
				"name":  strProp("The file name, e.g. \"nas.png\" (helps recognise svg)."),
				"useAs": map[string]any{"type": "string", "enum": []string{"wallpaper", "logo"}, "description": "Use it as the wallpaper or logo."},
				"app":   strProp("Use it as this app's icon (name or id)."),
			},
			Required: []string{"data"},
			plan:     (*Server).planUploadImage,
		},
		// plugins and widgets
		mcpTool{
			Name: "install_plugin", Title: "Install plugin", Scope: store.ScopeActions, Approve: true,
			Description: "Installs (or updates) a plugin built into CasaDash or from the official casadash-plugins catalog (see plugin_catalog). " +
				"Plugins from other places can only be installed in CasaDash itself. Always needs the user's approval in CasaDash, " +
				"whatever the token may do. Then add a widget with add_widget.",
			Props:    map[string]any{"plugin": strProp("The plugin's id or name.")},
			Required: []string{"plugin"},
			plan:     (*Server).planInstallPlugin,
		}, mcpTool{
			Name: "uninstall_plugin", Title: "Uninstall plugin", Scope: store.ScopeActions, Approve: true, Destructive: true,
			Description: "Uninstalls a plugin and removes all its widgets. Always needs the user's approval in CasaDash.",
			Props:       map[string]any{"plugin": strProp("The plugin's id or name (see list_plugins).")},
			Required:    []string{"plugin"},
			plan:        (*Server).planUninstallPlugin,
		}, mcpTool{
			Name: "add_widget", Title: "Add widget", Scope: store.ScopeActions,
			Description: "Adds a widget of an installed plugin, in the side column or placed in a group. Settings are the plugin's " +
				"(see list_plugins). Secret settings (API keys, passwords) can't be set here: a plugin that needs one is set up in " +
				"CasaDash (Settings → Plugins and connections), or uses a connection the user made there (see list_connections)." + approval,
			Props: map[string]any{
				"plugin":     strProp("The plugin's id or name."),
				"connection": strProp("A connection (name or id, see list_connections) of the plugin's kind: the widget takes its address and secrets from it. Leave out to give the settings here."),
				"title":      strProp("A title; empty for the plugin's own."),
				"settings":   objProp("The plugin's settings by key, e.g. {\"url\": \"http://192.168.1.x\"}."),
				"private":    boolProp("Only the logged-in user sees it. Default false."),
				"group":      strProp("Place it in this group (name or id) instead of the side column."),
				"page":       strProp("The page of that group, if several pages have one with that name."),
			},
			Required: []string{"plugin"},
			plan:     (*Server).planAddWidget,
		}, mcpTool{
			Name: "update_widget", Title: "Change widget", Scope: store.ScopeActions,
			Description: "Changes a widget: title, shown or hidden, private, settings (merged with the current ones), or where it is: " +
				"in a group or back in the side column. Settings of a widget that holds a secret (API key, password) can only be " +
				"changed in CasaDash; a widget that uses a connection can change its other settings, never the connection's." + approval,
			Props: map[string]any{
				"widget":     strProp("The widget (id, title or plugin name; see list_widgets)."),
				"connection": strProp("Use this connection (name or id, see list_connections) for the widget's address and secrets."),
				"title":      strProp("The new title."),
				"shown":      boolProp("Show (true) or hide (false) the widget."),
				"private":    boolProp("Only the logged-in user sees it."),
				"settings":   objProp("Settings to change, by key."),
				"group":      strProp("Move it into this group (name or id)."),
				"page":       strProp("The page of that group, if several pages have one with that name."),
				"sidebar":    boolProp("true: move it back to the side column."),
			},
			Required: []string{"widget"},
			plan:     (*Server).planUpdateWidget,
		}, mcpTool{
			Name: "remove_widget", Title: "Remove widget", Scope: store.ScopeActions, Destructive: true,
			Description: "Removes a widget (the plugin stays installed)." + approval,
			Props:       map[string]any{"widget": strProp("The widget (id, title or plugin name).")},
			Required:    []string{"widget"},
			plan:        (*Server).planRemoveWidget,
		}, mcpTool{
			Name: "reorder_widgets", Title: "Reorder widgets", Scope: store.ScopeActions,
			Description: "Puts the widgets of the side column in a new order. Widgets you leave out keep their order after the listed ones." + approval,
			Props:       map[string]any{"widgets": listProp("Widget ids, titles or plugin names, in the new order.")},
			Required:    []string{"widgets"},
			plan:        (*Server).planReorderWidgets,
		},
	)
}

// ---------- small helpers ----------

// argStrings reads a list of names (or a comma-separated string).
func argStrings(args map[string]any, key string) []string {
	var out []string
	switch v := args[key].(type) {
	case []any:
		for _, x := range v {
			switch y := x.(type) {
			case string:
				if y = strings.TrimSpace(y); y != "" {
					out = append(out, y)
				}
			case float64:
				out = append(out, strconv.FormatInt(int64(y), 10))
			}
		}
	case string:
		for _, p := range strings.Split(v, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

func argNum(args map[string]any, key string) (int, bool, error) {
	switch v := args[key].(type) {
	case nil:
		return 0, false, nil
	case float64:
		return int(v), true, nil
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return 0, false, fmt.Errorf("%s must be a number", key)
		}
		return n, true, nil
	}
	return 0, false, fmt.Errorf("%s must be a number", key)
}

// argObject reads an object argument (or one sent as a JSON string).
func argObject(args map[string]any, key string) (map[string]any, error) {
	switch v := args[key].(type) {
	case nil:
		return nil, nil
	case map[string]any:
		return v, nil
	case string:
		var m map[string]any
		if err := json.Unmarshal([]byte(v), &m); err == nil {
			return m, nil
		}
	}
	return nil, fmt.Errorf("%s must be an object", key)
}

// ordered puts the listed items first, in the order given, then the rest as
// they were.
func ordered[T any](all []T, listed []string, match func(T, string) bool, what string) ([]T, error) {
	if len(listed) == 0 {
		return nil, fmt.Errorf("list the %ss in the new order", what)
	}
	used := make([]bool, len(all))
	out := make([]T, 0, len(all))
	for _, name := range listed {
		idx := -1
		for i, x := range all {
			if match(x, name) {
				if idx >= 0 {
					return nil, fmt.Errorf("several %ss match %q: give ids", what, name)
				}
				idx = i
			}
		}
		if idx < 0 {
			return nil, fmt.Errorf("no %s %q here", what, name)
		}
		if used[idx] {
			return nil, fmt.Errorf("%q is listed twice", name)
		}
		used[idx] = true
		out = append(out, all[idx])
	}
	for i, x := range all {
		if !used[i] {
			out = append(out, x)
		}
	}
	return out, nil
}

func idOrName(id int64, name, want string) bool {
	return strconv.FormatInt(id, 10) == want || strings.EqualFold(name, want)
}

func pageInfo(p store.Page) map[string]any {
	return map[string]any{"id": p.ID, "name": p.Name, "public": p.Public, "sidebar": p.Sidebar}
}

func visibility(public bool) string {
	if public {
		return "public (visitors see it)"
	}
	return "private (only you see it)"
}

// namePage finds a page by name or id; unlike where.page an empty name is
// an error.
func (s *Server) namePage(ctx context.Context, name string) (store.Page, []store.Page, error) {
	pages, err := s.store.Pages(ctx)
	if err != nil {
		return store.Page{}, nil, fmt.Errorf("reading pages: %w", err)
	}
	if name == "" {
		return store.Page{}, nil, errors.New("say which page (its name or id; see list_apps)")
	}
	p, err := anyPage(name, pages)
	return p, pages, err
}

// pageOrder is the current order of every group on a page with its tiles,
// for SetOrder (which numbers the groups it is given from 0).
func pageOrder(groups []store.Group, pageID int64, swap map[int64][]int64) store.LayoutOrder {
	var o store.LayoutOrder
	for _, g := range groups {
		if g.PageID != pageID {
			continue
		}
		ids := swap[g.ID]
		if ids == nil {
			for _, t := range g.Tiles {
				ids = append(ids, t.ID)
			}
		}
		o = append(o, struct {
			GroupID int64   `json:"groupId"`
			TileIDs []int64 `json:"tileIds"`
		}{g.ID, ids})
	}
	return o
}

// byIDs orders items by a list of ids taken earlier; new items go last.
func byIDs[T any](all []T, ids []int64, id func(T) int64) []T {
	pos := map[int64]int{}
	for i, x := range ids {
		pos[x] = i
	}
	out := slices.Clone(all)
	slices.SortStableFunc(out, func(a, b T) int {
		pa, oka := pos[id(a)]
		pb, okb := pos[id(b)]
		switch {
		case oka && okb:
			return pa - pb
		case oka:
			return -1
		case okb:
			return 1
		}
		return 0
	})
	return out
}

func names[T any](items []T, name func(T) string) string {
	var out []string
	for _, x := range items {
		out = append(out, name(x))
	}
	return strings.Join(out, ", ")
}

// ---------- pages ----------

func (s *Server) planCreatePage(ctx context.Context, args map[string]any) (*actionPlan, error) {
	name := clip(argString(args, "name"), 40)
	if name == "" {
		return nil, errors.New("give the page a name")
	}
	pages, err := s.store.Pages(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading pages: %w", err)
	}
	for _, p := range pages {
		if strings.EqualFold(p.Name, name) {
			return nil, fmt.Errorf("there is a page %q already", p.Name)
		}
	}
	p := store.Page{Name: name, Sidebar: true}
	p.Public, _ = argBool(args, "public")
	if v, ok := argBool(args, "sidebar"); ok {
		p.Sidebar = v
	}
	return &actionPlan{
		Summary: fmt.Sprintf("Create page %q, %s", name, visibility(p.Public)),
		Details: map[string]any{"name": name, "public": p.Public, "sidebar": p.Sidebar},
		run: func(ctx context.Context) (map[string]any, error) {
			np, err := s.store.CreatePage(ctx, p)
			if err != nil {
				return nil, fmt.Errorf("creating the page: %w", err)
			}
			return map[string]any{"page": pageInfo(np)}, nil
		},
	}, nil
}

func (s *Server) planUpdatePage(ctx context.Context, args map[string]any) (*actionPlan, error) {
	p, pages, err := s.namePage(ctx, argString(args, "page"))
	if err != nil {
		return nil, err
	}
	var changes []string
	name := clip(argString(args, "name"), 40)
	if name != "" && name != p.Name {
		for _, o := range pages {
			if o.ID != p.ID && strings.EqualFold(o.Name, name) {
				return nil, fmt.Errorf("there is a page %q already", o.Name)
			}
		}
		changes = append(changes, fmt.Sprintf("rename to %q", name))
	}
	public, setPublic := argBool(args, "public")
	if setPublic && public != p.Public {
		if p.PhoneOf != 0 {
			return nil, errors.New("a phone version is visible to whoever sees its full page: change that page instead")
		}
		changes = append(changes, "make it "+visibility(public))
	}
	sidebar, setSidebar := argBool(args, "sidebar")
	if setSidebar && sidebar != p.Sidebar {
		changes = append(changes, map[bool]string{true: "show the side column", false: "hide the side column"}[sidebar])
	}
	if len(changes) == 0 {
		return nil, errors.New("nothing to change: give the new name, public or sidebar")
	}
	id := p.ID
	return &actionPlan{
		Summary: fmt.Sprintf("Change page %q: %s", p.Name, strings.Join(changes, "; ")),
		Details: map[string]any{"page": p.Name, "changes": changes},
		run: func(ctx context.Context) (map[string]any, error) {
			cur, ok := s.page(ctx, id)
			if !ok {
				return nil, errors.New("the page is gone")
			}
			if name != "" {
				cur.Name = name
			}
			if setPublic {
				cur.Public = public
			}
			if setSidebar {
				cur.Sidebar = sidebar
			}
			if err := s.store.UpdatePage(ctx, cur); err != nil {
				return nil, fmt.Errorf("saving the page: %w", err)
			}
			return map[string]any{"page": pageInfo(cur)}, nil
		},
	}, nil
}

func (s *Server) planDeletePage(ctx context.Context, args map[string]any) (*actionPlan, error) {
	p, pages, err := s.namePage(ctx, argString(args, "page"))
	if err != nil {
		return nil, err
	}
	full := 0
	var phone string
	for _, o := range pages {
		if o.PhoneOf == 0 && o.Owner == 0 {
			full++
		}
		if o.PhoneOf == p.ID {
			phone = o.Name
		}
	}
	if p.PhoneOf != 0 {
		id := p.ID
		return &actionPlan{
			Summary: fmt.Sprintf("Remove %q, the phone version of a page (its apps stay on the full page; phones show the full page again)", p.Name),
			Details: map[string]any{"page": p.Name},
			run: func(ctx context.Context) (map[string]any, error) {
				if err := s.store.DeletePage(ctx, id); err != nil {
					return nil, fmt.Errorf("deleting the phone version: %w", err)
				}
				return map[string]any{"deleted": p.Name}, nil
			},
		}, nil
	}
	if full <= 1 && p.Owner == 0 {
		return nil, errors.New("the last page can't be deleted")
	}
	_, groups, err := s.layout(ctx)
	if err != nil {
		return nil, err
	}
	var gs []string
	apps := 0
	for _, g := range groups {
		if g.PageID == p.ID {
			gs = append(gs, g.Name)
			for _, t := range g.Tiles {
				if t.Widget == "" {
					apps++
				}
			}
		}
	}
	what := "it is empty"
	if len(gs) > 0 {
		what = fmt.Sprintf("with its %d groups (%s) and %d apps", len(gs), strings.Join(gs, ", "), apps)
	}
	if phone != "" {
		what += fmt.Sprintf(", and its phone version %q", phone)
	}
	id := p.ID
	return &actionPlan{
		Summary: fmt.Sprintf("Delete page %q, %s", p.Name, what),
		Details: map[string]any{"page": p.Name, "groups": gs, "apps": apps},
		run: func(ctx context.Context) (map[string]any, error) {
			if err := s.store.DeletePage(ctx, id); err != nil {
				return nil, fmt.Errorf("deleting the page: %w", err)
			}
			s.pinger.Kick()
			return map[string]any{"deleted": p.Name}, nil
		},
	}, nil
}

func (s *Server) planReorderPages(ctx context.Context, args map[string]any) (*actionPlan, error) {
	pages, err := s.store.Pages(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading pages: %w", err)
	}
	// phone versions aren't in the page tabs: they keep their places
	pages = slices.DeleteFunc(pages, func(p store.Page) bool { return p.PhoneOf != 0 })
	order, err := ordered(pages, argStrings(args, "pages"), func(p store.Page, n string) bool { return idOrName(p.ID, p.Name, n) }, "page")
	if err != nil {
		return nil, err
	}
	var ids []int64
	for _, p := range order {
		ids = append(ids, p.ID)
	}
	list := names(order, func(p store.Page) string { return p.Name })
	return &actionPlan{
		Summary: "Put the pages in this order: " + list + " (the first is the home page)",
		run: func(ctx context.Context) (map[string]any, error) {
			cur, err := s.store.Pages(ctx)
			if err != nil {
				return nil, err
			}
			cur = byIDs(cur, ids, func(p store.Page) int64 { return p.ID })
			var all []int64
			var phones []int64
			for _, p := range cur {
				if p.PhoneOf != 0 {
					phones = append(phones, p.ID)
				} else {
					all = append(all, p.ID)
				}
			}
			all = append(all, phones...)
			cur = slices.DeleteFunc(cur, func(p store.Page) bool { return p.PhoneOf != 0 })
			if err := s.store.SetPageOrder(ctx, all); err != nil {
				return nil, fmt.Errorf("saving the order: %w", err)
			}
			return map[string]any{"pages": names(cur, func(p store.Page) string { return p.Name })}, nil
		},
	}, nil
}

// ---------- groups ----------

func (s *Server) planUpdateGroup(ctx context.Context, args map[string]any) (*actionPlan, error) {
	pages, _, err := s.layout(ctx)
	if err != nil {
		return nil, err
	}
	w, err := s.where(ctx)
	if err != nil {
		return nil, err
	}
	g, err := w.group(argString(args, "group"), argString(args, "page"))
	if err != nil {
		return nil, err
	}
	target := store.Page{ID: g.PageID, Name: w.pages[g.PageID]}
	var changes []string
	if to := argString(args, "moveTo"); to != "" {
		if target, err = w.page(to, pages); err != nil {
			return nil, err
		}
		if target.ID != g.PageID {
			changes = append(changes, fmt.Sprintf("move to page %q", target.Name))
		}
	}
	name := clip(argString(args, "name"), 80)
	if name != "" && name != g.Name {
		changes = append(changes, fmt.Sprintf("rename to %q", name))
	}
	if name == "" {
		name = g.Name
	}
	if o, ok := w.groupOn(target.ID, name); ok && o.ID != g.ID {
		return nil, fmt.Errorf("page %q already has a group %q", target.Name, o.Name)
	}
	layout, setLayout := argString(args, "layout"), false
	if _, ok := args["layout"]; ok {
		if layout == "tiles" {
			layout = ""
		}
		if !store.GroupLayout(layout) {
			return nil, errors.New("layout is tiles, list or compact")
		}
		if layout != g.Layout {
			setLayout = true
			changes = append(changes, "show it as "+layoutWord(layout))
		}
	}
	if len(changes) == 0 {
		return nil, errors.New("nothing to change: give the new name, layout or moveTo")
	}
	id, from := g.ID, g.PageID
	return &actionPlan{
		Summary: fmt.Sprintf("Change %s: %s", w.groupLabel(g), strings.Join(changes, "; ")),
		Details: map[string]any{"group": g.Name, "changes": changes},
		run: func(ctx context.Context) (map[string]any, error) {
			if name != g.Name {
				if err := s.store.RenameGroup(ctx, id, name); err != nil {
					return nil, fmt.Errorf("renaming the group: %w", err)
				}
			}
			if target.ID != from {
				if err := s.store.MoveGroup(ctx, id, target.ID); err != nil {
					return nil, fmt.Errorf("moving the group: %w", err)
				}
			}
			if setLayout {
				if err := s.store.SetGroupLayout(ctx, id, layout); err != nil {
					return nil, fmt.Errorf("changing the layout: %w", err)
				}
			}
			return map[string]any{"group": map[string]any{"id": id, "name": name, "page": target.Name}}, nil
		},
	}, nil
}

func (s *Server) planDeleteGroup(ctx context.Context, args map[string]any) (*actionPlan, error) {
	w, err := s.where(ctx)
	if err != nil {
		return nil, err
	}
	g, err := w.group(argString(args, "group"), argString(args, "page"))
	if err != nil {
		return nil, err
	}
	var apps []string
	widgets := 0
	for _, t := range g.Tiles {
		if t.Widget == "" {
			apps = append(apps, t.Name)
		} else {
			widgets++
		}
	}
	what := "it is empty"
	if len(apps) > 0 {
		what = fmt.Sprintf("with its %d apps (%s)", len(apps), strings.Join(apps, ", "))
	}
	if widgets > 0 {
		what += fmt.Sprintf("; %d widgets go back to the side column", widgets)
	}
	id := g.ID
	return &actionPlan{
		Summary: fmt.Sprintf("Delete %s, %s", w.groupLabel(g), what),
		Details: map[string]any{"group": g.Name, "apps": apps},
		run: func(ctx context.Context) (map[string]any, error) {
			if err := s.store.DeleteGroup(ctx, id); err != nil {
				return nil, fmt.Errorf("deleting the group: %w", err)
			}
			s.pinger.Kick()
			return map[string]any{"deleted": g.Name, "appsRemoved": len(apps)}, nil
		},
	}, nil
}

func (s *Server) planReorderGroups(ctx context.Context, args map[string]any) (*actionPlan, error) {
	pages, groups, err := s.layout(ctx)
	if err != nil {
		return nil, err
	}
	p, err := where{}.page(argString(args, "page"), pages)
	if err != nil {
		return nil, err
	}
	var on []store.Group
	for _, g := range groups {
		if g.PageID == p.ID {
			on = append(on, g)
		}
	}
	order, err := ordered(on, argStrings(args, "groups"), func(g store.Group, n string) bool { return idOrName(g.ID, g.Name, n) }, "group")
	if err != nil {
		return nil, err
	}
	var ids []int64
	for _, g := range order {
		ids = append(ids, g.ID)
	}
	return &actionPlan{
		Summary: fmt.Sprintf("Put the groups on page %q in this order: %s", p.Name, names(order, func(g store.Group) string { return g.Name })),
		run: func(ctx context.Context) (map[string]any, error) {
			_, groups, err := s.layout(ctx)
			if err != nil {
				return nil, err
			}
			groups = byIDs(groups, ids, func(g store.Group) int64 { return g.ID })
			if err := s.store.SetOrder(ctx, pageOrder(groups, p.ID, nil)); err != nil {
				return nil, fmt.Errorf("saving the order: %w", err)
			}
			return map[string]any{"page": p.Name, "groups": names(order, func(g store.Group) string { return g.Name })}, nil
		},
	}, nil
}

func (s *Server) planReorderApps(ctx context.Context, args map[string]any) (*actionPlan, error) {
	w, err := s.where(ctx)
	if err != nil {
		return nil, err
	}
	g, err := w.group(argString(args, "group"), argString(args, "page"))
	if err != nil {
		return nil, err
	}
	match := func(t store.Tile, n string) bool { return t.Widget == "" && idOrName(t.ID, t.Name, n) }
	order, err := ordered(g.Tiles, argStrings(args, "apps"), match, "app")
	if err != nil {
		return nil, err
	}
	var ids []int64
	var list []string
	for _, t := range order {
		ids = append(ids, t.ID)
		if t.Widget == "" {
			list = append(list, t.Name)
		}
	}
	gid, pid := g.ID, g.PageID
	return &actionPlan{
		Summary: fmt.Sprintf("Put the apps in %s in this order: %s", w.groupLabel(g), strings.Join(list, ", ")),
		run: func(ctx context.Context) (map[string]any, error) {
			_, groups, err := s.layout(ctx)
			if err != nil {
				return nil, err
			}
			var tiles []store.Tile
			for _, cg := range groups {
				if cg.ID == gid {
					tiles = cg.Tiles
				}
			}
			if tiles == nil {
				return nil, errors.New("the group is gone or empty")
			}
			tiles = byIDs(tiles, ids, func(t store.Tile) int64 { return t.ID })
			var now []int64
			for _, t := range tiles {
				now = append(now, t.ID)
			}
			if err := s.store.SetOrder(ctx, pageOrder(groups, pid, map[int64][]int64{gid: now})); err != nil {
				return nil, fmt.Errorf("saving the order: %w", err)
			}
			return map[string]any{"group": g.Name, "apps": list}, nil
		},
	}, nil
}

// ---------- appearance ----------

var (
	hexColor   = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)
	bgColor    = regexp.MustCompile(`^#[0-9a-fA-F]{3,8}$`)
	bgGradient = regexp.MustCompile(`^(linear|radial|conic)-gradient\([a-zA-Z0-9#%.,() -]{1,400}\)$`)
)

var wallpaperPresets = map[string]string{
	"Dusk":   "linear-gradient(135deg,#1e3c72,#2a5298 40%,#e96443)",
	"Aurora": "linear-gradient(160deg,#0f2027,#203a43 45%,#2c5364 70%,#3ecf8e)",
	"Grape":  "linear-gradient(135deg,#41295a,#2f0743 50%,#ff6a88)",
	"Ocean":  "linear-gradient(180deg,#00c6ff,#0072ff 60%,#0b1a3a)",
	"Sand":   "linear-gradient(135deg,#f6d365,#fda085 60%,#a16b8f)",
	"Night":  "radial-gradient(ellipse at top,#26304a,#0d1017 70%)",
}

// checkImageRef accepts an http(s) address or a file in the media library.
func (s *Server) checkImageRef(v string) error {
	if name, ok := strings.CutPrefix(v, "/uploads/"); ok {
		if !uploadName.MatchString(name) {
			return fmt.Errorf("%q is not a media library address", v)
		}
		if _, err := os.Stat(filepath.Join(s.uploadDir, name)); err != nil {
			return fmt.Errorf("%s is not in the media library (see list_media)", v)
		}
		return nil
	}
	if !strings.HasPrefix(v, "http://") && !strings.HasPrefix(v, "https://") || len(v) > 500 || strings.ContainsAny(v, " \"'<>\\") {
		return fmt.Errorf("%q is not an http(s) address or /uploads/...", v)
	}
	return nil
}

// checkBackground: empty, a colour, a gradient of colours (nothing that
// loads anything: it ends up in a style attribute) or an image address.
func (s *Server) checkBackground(v string) error {
	switch {
	case v == "", bgColor.MatchString(v):
		return nil
	case strings.Contains(v, "gradient("):
		if !bgGradient.MatchString(v) || strings.Contains(strings.ToLower(v), "url") {
			return errors.New("a gradient may only hold colours, angles and percentages, e.g. linear-gradient(135deg,#1e3c72,#e96443)")
		}
		return nil
	}
	return s.checkImageRef(v)
}

// applyAppearance changes settings as the arguments say and describes it.
func (s *Server) applyAppearance(st *Settings, args map[string]any) ([]string, error) {
	ap := &st.Appearance
	var ch []string
	if _, ok := args["title"]; ok {
		st.Title = clip(argString(args, "title"), 60)
		ch = append(ch, fmt.Sprintf("title %q", st.Title))
	}
	if v := argString(args, "theme"); v != "" {
		if v != "dark" && v != "light" {
			return nil, errors.New("theme is dark or light")
		}
		ap.Theme = v
		ch = append(ch, v+" theme")
	}
	if v := argString(args, "accent"); v != "" {
		if !hexColor.MatchString(v) {
			return nil, errors.New("accent must be a colour like #4f8cff")
		}
		ap.Accent = strings.ToLower(v)
		ch = append(ch, "accent "+ap.Accent)
	}
	if _, ok := args["wallpaper"]; ok {
		v := argString(args, "wallpaper")
		if err := s.checkBackground(v); err != nil {
			return nil, err
		}
		ap.Wallpaper = v
		if v == "" {
			v = "the default"
		}
		ch = append(ch, "wallpaper "+v)
	}
	for _, f := range []struct {
		key     string
		dst     *int
		lo, hi  int
		what    string
		postfix string
	}{{"blur", &ap.Blur, 0, 40, "blur", "px"}, {"dim", &ap.Dim, 0, 90, "dim", "%"}} {
		n, ok, err := argNum(args, f.key)
		if err != nil {
			return nil, err
		}
		if ok {
			if n < f.lo || n > f.hi {
				return nil, fmt.Errorf("%s is %d to %d", f.key, f.lo, f.hi)
			}
			*f.dst = n
			ch = append(ch, fmt.Sprintf("%s %d%s", f.what, n, f.postfix))
		}
	}
	if v := strings.ToLower(argString(args, "tileSize")); v != "" {
		if long, ok := map[string]string{"small": "s", "medium": "m", "large": "l"}[v]; ok {
			v = long
		}
		if v != "s" && v != "m" && v != "l" {
			return nil, errors.New("tileSize is s, m or l")
		}
		ap.TileSize = v
		ch = append(ch, "tile size "+v)
	}
	for _, f := range []struct {
		key string
		dst *bool
		on  string
	}{{"descriptions", &ap.Descriptions, "app descriptions"}, {"clock", &ap.Clock, "clock"},
		{"showGreeting", &ap.ShowGreeting, "greeting"}, {"brand", &ap.Brand, "logo and title"}} {
		if v, ok := argBool(args, f.key); ok {
			*f.dst = v
			ch = append(ch, map[bool]string{true: "show ", false: "hide "}[v]+f.on)
		}
	}
	if _, ok := args["greeting"]; ok {
		ap.Greeting = clip(argString(args, "greeting"), 80)
		ch = append(ch, fmt.Sprintf("greeting %q", ap.Greeting))
	}
	if _, ok := args["logo"]; ok {
		v := argString(args, "logo")
		if strings.HasPrefix(v, "/") || strings.Contains(v, "://") {
			if err := s.checkImageRef(v); err != nil {
				return nil, err
			}
		} else if len(v) > 100 || strings.ContainsAny(v, " \"'<>\\") {
			return nil, errors.New("logo is an icon name, an image address or /uploads/...")
		}
		ap.Logo = v
		ch = append(ch, fmt.Sprintf("logo %q", v))
	}
	if _, ok := args["tileCss"]; ok {
		c, err := cleanTileCSS(clip(argString(args, "tileCss"), MaxTileCSS+1))
		if err != nil {
			return nil, fmt.Errorf("tileCss: %w", err)
		}
		ap.TileCSS = c
		ch = append(ch, "tile style")
	}
	return ch, nil
}

// saveAppearance applies the arguments to the settings as they are now.
func (s *Server) saveAppearance(ctx context.Context, args map[string]any) (map[string]any, error) {
	prev := s.loadSettings(ctx)
	next := prev
	if _, err := s.applyAppearance(&next, args); err != nil {
		return nil, err
	}
	next.normalize(prev)
	if err := s.store.SetJSON(ctx, "settings", next); err != nil {
		return nil, fmt.Errorf("saving settings: %w", err)
	}
	return appearanceInfo(next), nil
}

func appearanceInfo(st Settings) map[string]any {
	ap := st.Appearance
	return map[string]any{
		"title": st.Title, "theme": ap.Theme, "accent": ap.Accent, "wallpaper": ap.Wallpaper, "blur": ap.Blur, "dim": ap.Dim, "tileCss": ap.TileCSS,
		"tileSize": ap.TileSize, "descriptions": ap.Descriptions, "clock": ap.Clock, "showGreeting": ap.ShowGreeting,
		"greeting": ap.Greeting, "brand": ap.Brand, "logo": ap.Logo,
	}
}

func (s *Server) mcpGetAppearance(ctx context.Context, _ map[string]any) (map[string]any, error) {
	out := appearanceInfo(s.loadSettings(ctx))
	own := []map[string]any{}
	if pages, err := s.store.Pages(ctx); err == nil {
		for _, p := range pages {
			if l := lookOf(p); !l.empty() {
				own = append(own, map[string]any{"page": p.Name, "id": p.ID, "own": lookInfo(l)})
			}
		}
	}
	out["pages"] = own
	out["suggestedAccents"] = []string{"#4f8cff", "#3ecf8e", "#f5b942", "#ff5d8f", "#a46bff", "#ff7a45", "#22c3e6"}
	out["wallpaperGradients"] = wallpaperPresets
	return out, nil
}

func (s *Server) planSetAppearance(ctx context.Context, args map[string]any) (*actionPlan, error) {
	if argString(args, "page") != "" {
		if _, ok := args["tileCss"]; ok {
			return nil, errors.New("tileCss is the same on every page: leave out page")
		}
		return s.planPageLook(ctx, args)
	}
	for _, k := range append([]string{"reset"}, pageShownArgs...) {
		if _, ok := args[k]; ok {
			return nil, fmt.Errorf("%s needs page: say which page", k)
		}
	}
	st := s.loadSettings(ctx)
	ch, err := s.applyAppearance(&st, args)
	if err != nil {
		return nil, err
	}
	if len(ch) == 0 {
		return nil, errors.New("nothing to change: give the settings with their new values (see get_appearance)")
	}
	return &actionPlan{
		Summary: "Change the appearance: " + strings.Join(ch, "; "),
		Details: map[string]any{"changes": ch},
		run: func(ctx context.Context) (map[string]any, error) {
			out, err := s.saveAppearance(ctx, args)
			if err != nil {
				return nil, err
			}
			return map[string]any{"appearance": out}, nil
		},
	}, nil
}

func (s *Server) mcpListMedia(ctx context.Context, _ map[string]any) (map[string]any, error) {
	files, err := s.uploadList(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{"files": files}, nil
}

func (s *Server) planUploadImage(ctx context.Context, args map[string]any) (*actionPlan, error) {
	raw := argString(args, "data")
	if i := strings.Index(raw, ";base64,"); strings.HasPrefix(raw, "data:") && i > 0 {
		raw = raw[i+len(";base64,"):]
	}
	raw = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, raw)
	if raw == "" {
		return nil, errors.New("send the image as base64 in data")
	}
	if len(raw) > maxMCPImage/3*4+8 {
		return nil, fmt.Errorf("the image is larger than %d MB", maxMCPImage>>20)
	}
	var b []byte
	var err error
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err = enc.DecodeString(raw); err == nil {
			break
		}
	}
	if err != nil || len(b) == 0 {
		return nil, errors.New("data is not valid base64")
	}
	if len(b) > maxMCPImage {
		return nil, fmt.Errorf("the image is larger than %d MB", maxMCPImage>>20)
	}
	ctype := sniffUpload(b[:min(len(b), 512)], argString(args, "name"))
	ext, ok := allowedUpload[ctype]
	if !ok {
		return nil, errors.New("only png, jpg, webp, gif, avif or svg images")
	}
	use := argString(args, "useAs")
	if use != "" && use != "wallpaper" && use != "logo" {
		return nil, errors.New("useAs is wallpaper or logo")
	}
	var app store.Tile
	if a := argString(args, "app"); a != "" {
		if use != "" {
			return nil, errors.New("give useAs or app, not both")
		}
		w, err := s.where(ctx)
		if err != nil {
			return nil, err
		}
		if app, _, err = w.app(a); err != nil {
			return nil, err
		}
	}
	summary := fmt.Sprintf("Upload a %s image (%s) to the media library", strings.ToUpper(strings.TrimPrefix(ext, ".")), sizeText(len(b)))
	switch {
	case use != "":
		summary += " and use it as the " + use
	case app.ID != 0:
		summary += fmt.Sprintf(" and use it as the icon of app %q", app.Name)
	}
	return &actionPlan{
		Summary: summary,
		Details: map[string]any{"type": ctype, "size": len(b), "useAs": use, "app": app.Name},
		run: func(ctx context.Context) (map[string]any, error) {
			name := randomName() + ext
			if err := os.WriteFile(filepath.Join(s.uploadDir, name), b, 0o644); err != nil {
				return nil, fmt.Errorf("saving the image: %w", err)
			}
			u := "/uploads/" + name
			out := map[string]any{"url": u}
			switch {
			case use != "":
				if _, err := s.saveAppearance(ctx, map[string]any{use: u}); err != nil {
					return out, err
				}
				out["usedAs"] = use
			case app.ID != 0:
				w, err := s.where(ctx)
				if err != nil {
					return out, err
				}
				cur, _, err := w.app(strconv.FormatInt(app.ID, 10))
				if err != nil {
					return out, errors.New("the image is uploaded, but the app is gone")
				}
				cur.Icon = u
				if err := s.store.UpdateTile(ctx, cur); err != nil {
					return out, fmt.Errorf("saving the app: %w", err)
				}
				out["usedAs"] = "icon of " + cur.Name
			}
			return out, nil
		},
	}, nil
}

func sizeText(n int) string {
	if n >= 1<<20 {
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d KB", (n+1023)/1024)
}

// ---------- plugins ----------

// settingFields describes a plugin's settings for the assistant; secret
// ones are marked as set by the user in CasaDash.
func settingFields(m *plugins.Manifest) []map[string]any {
	out := []map[string]any{}
	for _, f := range m.Settings {
		e := map[string]any{"key": f.Key, "label": f.Label, "type": f.Type}
		if f.Required {
			e["required"] = true
		}
		if f.Help != "" {
			e["help"] = f.Help
		}
		if f.Default != nil {
			e["default"] = f.Default
		}
		if len(f.Options) > 0 {
			var opts []string
			for _, o := range f.Options {
				opts = append(opts, o.Value)
			}
			e["options"] = opts
		}
		if f.Type == "secret" {
			e["note"] = "secret: only the user can set it, in CasaDash (in a connection under Settings → Plugins and connections, or in the widget's own settings)"
		}
		out = append(out, e)
	}
	return out
}

func (s *Server) mcpListPlugins(ctx context.Context, _ map[string]any) (map[string]any, error) {
	ps := s.loadPlugins(ctx)
	count := map[string]int{}
	for _, wd := range ps.Widgets {
		count[wd.Plugin]++
	}
	installed := []map[string]any{}
	have := map[string]bool{}
	for _, ip := range ps.Installed {
		have[ip.ID] = true
		p := s.pkg(ip)
		if p == nil {
			installed = append(installed, map[string]any{"id": ip.ID, "missing": true, "widgets": count[ip.ID]})
			continue
		}
		m := p.Manifest
		e := map[string]any{"id": m.ID, "name": m.Name, "version": m.Version, "description": m.Description, "kind": pluginKind(m),
			"verified": s.verified(ip.Source), "settings": settingFields(m), "widgets": count[ip.ID]}
		if len(m.Permissions.Hosts) > 0 {
			e["hosts"] = m.Permissions.Hosts
		}
		if m.Permissions.LAN {
			e["searchesLocalNetwork"] = true
		}
		installed = append(installed, e)
	}
	builtIn := []map[string]any{}
	for _, p := range s.natives {
		if !have[p.Manifest.ID] {
			builtIn = append(builtIn, map[string]any{"id": p.Manifest.ID, "name": p.Manifest.Name, "version": p.Manifest.Version, "description": p.Manifest.Description})
		}
	}
	for _, m := range builtinManifests { // part of CasaDash: always there, nothing to install
		installed = append(installed, map[string]any{"id": m.ID, "name": m.Name, "version": m.Version, "description": m.Description,
			"kind": "built-in", "verified": true, "settings": settingFields(m), "widgets": count[m.ID]})
	}
	return map[string]any{"installed": installed, "builtInNotInstalled": builtIn}, nil
}

func (s *Server) mcpPluginCatalog(ctx context.Context, _ map[string]any) (map[string]any, error) {
	ps := s.loadPlugins(ctx)
	have := map[string]bool{}
	for _, ip := range ps.Installed {
		have[ip.ID] = true
	}
	list := []map[string]any{}
	for _, p := range s.natives {
		list = append(list, map[string]any{"id": p.Manifest.ID, "name": p.Manifest.Name, "version": p.Manifest.Version,
			"description": p.Manifest.Description, "kind": "native (built in)", "installed": have[p.Manifest.ID]})
	}
	out := map[string]any{"plugins": list}
	doc, err := s.catalogFor(ctx, s.catalogURL)
	if err != nil {
		out["catalogError"] = err.Error()
	}
	for _, e := range doc.Entries {
		if s.native(e.ID) != nil || e.Kind == "native" {
			continue
		}
		item := map[string]any{"id": e.ID, "name": e.Name, "version": e.Version, "description": e.Description,
			"kind": e.Kind, "installed": have[e.ID]}
		if e.Needs != "" {
			item["needsCasaDash"] = e.Needs
		}
		list = append(list, item)
	}
	out["plugins"] = list
	return out, nil
}

// findInstalled finds an installed plugin by id or name.
func (s *Server) findInstalled(ps pluginState, name string) (*plugins.Manifest, error) {
	if name == "" {
		return nil, errors.New("say which plugin (its id or name; see list_plugins)")
	}
	if m := builtinManifest(name); m != nil {
		return m, nil
	}
	for _, ip := range ps.Installed {
		if p := s.pkg(ip); p != nil && (ip.ID == name || strings.EqualFold(p.Manifest.Name, name)) {
			return p.Manifest, nil
		}
	}
	return nil, fmt.Errorf("no installed plugin %q (see list_plugins; install it with install_plugin)", name)
}

func (s *Server) planInstallPlugin(ctx context.Context, args map[string]any) (*actionPlan, error) {
	want := argString(args, "plugin")
	if want == "" {
		return nil, errors.New("say which plugin (see plugin_catalog)")
	}
	ps := s.loadPlugins(ctx)
	verb := func(id string) string {
		if _, ok := ps.find(id); ok {
			return "Update"
		}
		return "Install"
	}
	// built into CasaDash: nothing to download
	for _, p := range s.natives {
		m := p.Manifest
		if m.ID != want && !strings.EqualFold(m.Name, want) {
			continue
		}
		ip := installedPlugin{ID: m.ID, Source: sourceNative}
		summary := fmt.Sprintf("%s plugin %q %s (built into CasaDash, verified)", verb(m.ID), m.Name, m.Version)
		if m.Permissions.LAN {
			ip.Grants = []string{"lan"}
			summary += ". It searches your local network for devices"
		}
		return &actionPlan{
			Summary: summary,
			Details: map[string]any{"plugin": m.ID, "description": m.Description, "hosts": m.Permissions.Hosts},
			run: func(ctx context.Context) (map[string]any, error) {
				updated, err := s.addInstalled(ctx, ip)
				if err != nil {
					return nil, fmt.Errorf("installing: %w", err)
				}
				return map[string]any{"installed": m.ID, "version": m.Version, "updated": updated}, nil
			},
		}, nil
	}
	doc, err := s.catalogFor(ctx, s.catalogURL)
	if err != nil {
		return nil, err
	}
	var entry *catalogEntry
	for i, e := range doc.Entries {
		if e.ID == want || strings.EqualFold(e.Name, want) {
			entry = &doc.Entries[i]
		}
	}
	if entry == nil || entry.Kind == "native" {
		return nil, fmt.Errorf("%q is not in the official casadash-plugins catalog (see plugin_catalog). Plugins from other "+
			"repositories or links can only be installed in CasaDash itself (Settings → Plugins and connections)", want)
	}
	if entry.Needs != "" {
		return nil, fmt.Errorf("%s %s needs CasaDash %s or newer (this is %s): update CasaDash first", entry.Name, entry.Version, entry.Needs, s.version)
	}
	if !s.verified(entry.Manifest) {
		return nil, errors.New("this catalog entry points outside the official repository; install it in CasaDash if you trust it")
	}
	// download now, so the approval card can show what the plugin may contact
	m, readme, ui, code, err := fetchPluginPackage(ctx, entry.Manifest, s.version)
	if err != nil {
		return nil, err
	}
	if m.ID != entry.ID {
		return nil, fmt.Errorf("the catalog says %q but the manifest is %q", entry.ID, m.ID)
	}
	if s.native(m.ID) != nil {
		return nil, fmt.Errorf("%s is built into CasaDash", m.Name)
	}
	hosts := "nothing on the internet"
	if len(m.Permissions.Hosts) > 0 {
		hosts = strings.Join(m.Permissions.Hosts, ", ")
	}
	src := entry.Manifest
	return &actionPlan{
		Summary: fmt.Sprintf("%s plugin %q %s from casadash-plugins (verified, %s). It may contact: %s, plus addresses you type into its settings",
			verb(m.ID), m.Name, m.Version, pluginKind(m), hosts),
		Details: map[string]any{"plugin": m.ID, "description": m.Description, "source": src},
		run: func(ctx context.Context) (map[string]any, error) {
			if code != nil {
				if err := s.saveCode(m, code); err != nil {
					return nil, err
				}
			}
			updated, err := s.addInstalled(ctx, installedPlugin{ID: m.ID, Source: src, Manifest: m, Readme: readme, UI: ui})
			if err != nil {
				return nil, fmt.Errorf("installing: %w", err)
			}
			return map[string]any{"installed": m.ID, "version": m.Version, "updated": updated}, nil
		},
	}, nil
}

func (s *Server) planUninstallPlugin(ctx context.Context, args map[string]any) (*actionPlan, error) {
	ps := s.loadPlugins(ctx)
	want := argString(args, "plugin")
	id, name := "", want
	if m := builtinManifest(want); m != nil {
		return nil, fmt.Errorf("the %s widget is part of CasaDash: remove its widgets with remove_widget instead", m.Name)
	}
	if m, err := s.findInstalled(ps, want); err == nil {
		id, name = m.ID, m.Name
	} else if _, ok := ps.find(want); ok { // its package is missing
		id = want
	} else {
		return nil, err
	}
	n := 0
	for _, wd := range ps.Widgets {
		if wd.Plugin == id {
			n++
		}
	}
	return &actionPlan{
		Summary: fmt.Sprintf("Uninstall plugin %q and remove its %d widgets", name, n),
		Details: map[string]any{"plugin": id, "widgets": n},
		run: func(ctx context.Context) (map[string]any, error) {
			if err := s.uninstallPlugin(ctx, id); err != nil {
				return nil, err
			}
			return map[string]any{"uninstalled": id, "widgetsRemoved": n}, nil
		},
	}, nil
}

// ---------- widgets ----------

func widgetName(wd pluginWidget, m *plugins.Manifest) string {
	switch {
	case wd.Title != "":
		return wd.Title
	case m != nil:
		return m.Name
	}
	return wd.Plugin
}

// findWidget finds a plugin widget by id, title or plugin.
func (s *Server) findWidget(ps pluginState, want string) (pluginWidget, *plugins.Manifest, error) {
	if want == "" {
		return pluginWidget{}, nil, errors.New("say which widget (its id or title; see list_widgets)")
	}
	var found []pluginWidget
	for _, wd := range ps.Widgets {
		if wd.ID == want {
			return wd, s.manifestFor(ps, wd.Plugin), nil
		}
		m := s.manifestFor(ps, wd.Plugin)
		if strings.EqualFold(wd.Title, want) || wd.Plugin == want || m != nil && strings.EqualFold(m.Name, want) {
			found = append(found, wd)
		}
	}
	switch len(found) {
	case 0:
		return pluginWidget{}, nil, fmt.Errorf("no widget %q (see list_widgets)", want)
	case 1:
		return found[0], s.manifestFor(ps, found[0].Plugin), nil
	}
	var ids []string
	for _, wd := range found {
		ids = append(ids, wd.ID)
	}
	return pluginWidget{}, nil, fmt.Errorf("several widgets match %q: give the id, one of %s", want, strings.Join(ids, ", "))
}

var errSecretSetting = errors.New("secret settings (API keys, passwords) can only be set by the user in CasaDash (in a connection under Settings → Plugins and connections, or in the widget's own settings)")

// holdsSecret: a widget with a stored secret is edited only in CasaDash, so
// a changed address can't send the secret elsewhere.
func holdsSecret(m *plugins.Manifest, settings map[string]any) bool {
	for k, v := range settings {
		if m != nil && m.Secret(k) && v != nil && v != "" {
			return true
		}
	}
	return false
}

// placeWidget puts a widget in a group (gid > 0) or back in the side column.
func (s *Server) placeWidget(ctx context.Context, id string, gid int64) error {
	ref := "plugin:" + id
	if err := s.store.DeleteWidgetTiles(ctx, ref); err != nil {
		return err
	}
	if gid == 0 {
		return nil
	}
	t := store.Tile{GroupID: gid, Widget: ref}
	if err := validTile(&t); err != nil {
		return err
	}
	_, err := s.store.CreateTile(ctx, t)
	return err
}

// widgetGroup reads the group/page arguments, if given.
func (s *Server) widgetGroup(ctx context.Context, args map[string]any) (store.Group, string, error) {
	name := argString(args, "group")
	if name == "" {
		return store.Group{}, "", nil
	}
	w, err := s.where(ctx)
	if err != nil {
		return store.Group{}, "", err
	}
	g, err := w.group(name, argString(args, "page"))
	if err != nil {
		return store.Group{}, "", err
	}
	return g, w.groupLabel(g), nil
}

func (s *Server) planAddWidget(ctx context.Context, args map[string]any) (*actionPlan, error) {
	ps := s.loadPlugins(ctx)
	m, err := s.findInstalled(ps, argString(args, "plugin"))
	if err != nil {
		return nil, err
	}
	in, err := argObject(args, "settings")
	if err != nil {
		return nil, err
	}
	for k := range in {
		if m.Secret(k) {
			return nil, errSecretSetting
		}
	}
	var conn connection
	if want := argString(args, "connection"); want != "" {
		if conn, err = mcpConnFor(ps, m, want); err != nil {
			return nil, err
		}
		for k := range in {
			if m.ConnSpec().Has(k) {
				return nil, fmt.Errorf("%q comes from connection %q: leave it out", k, conn.Name)
			}
		}
	} else {
		for _, f := range m.Settings {
			if f.Type == "secret" && f.Required {
				return nil, fmt.Errorf("%s needs %s, a secret only the user can enter: ask them to add a %s connection in CasaDash (Settings → Plugins and connections → Connections) and use it here", m.Name, f.Label, m.Name)
			}
		}
	}
	merged := map[string]any{}
	for k, v := range in {
		merged[k] = v
	}
	if conn.ID != "" {
		for k, v := range connValues(conn, m.ConnSpec()) {
			merged[k] = v
		}
	}
	clean, err := m.CleanSettings(merged)
	if err != nil {
		return nil, err
	}
	if conn.ID != "" {
		clean = without(clean, m.ConnSpec())
	}
	g, label, err := s.widgetGroup(ctx, args)
	if err != nil {
		return nil, err
	}
	title := clip(argString(args, "title"), 60)
	private, _ := argBool(args, "private")
	where := "in the side column"
	if g.ID != 0 {
		where = "in " + label
	}
	shown := title
	if shown == "" {
		shown = m.Name
	}
	details := map[string]any{"plugin": m.Name, "private": private}
	for k, v := range clean {
		details[k] = v
	}
	if conn.ID != "" {
		details["connection"] = conn.Name
	}
	pid, cid := m.ID, conn.ID
	return &actionPlan{
		Summary: fmt.Sprintf("Add a %s widget %q %s", m.Name, shown, where),
		Details: details,
		run: func(ctx context.Context) (map[string]any, error) {
			ps := s.loadPlugins(ctx)
			if s.manifestFor(ps, pid) == nil {
				return nil, errors.New("the plugin is not installed any more")
			}
			if _, ok := ps.conn(cid); cid != "" && !ok {
				return nil, errors.New("the connection is gone")
			}
			wd := pluginWidget{ID: newWidgetID(), Plugin: pid, Title: title, Enabled: true, Private: private, Settings: clean, Connection: cid}
			ps.Widgets = append(ps.Widgets, wd)
			if err := s.savePlugins(ctx, ps); err != nil {
				return nil, fmt.Errorf("saving the widget: %w", err)
			}
			if g.ID != 0 {
				if err := s.placeWidget(ctx, wd.ID, g.ID); err != nil {
					return nil, fmt.Errorf("the widget is in the side column; placing it in the group failed: %w", err)
				}
			}
			return map[string]any{"widget": map[string]any{"id": wd.ID, "title": shown, "placed": where}}, nil
		},
	}, nil
}

func (s *Server) planUpdateWidget(ctx context.Context, args map[string]any) (*actionPlan, error) {
	ps := s.loadPlugins(ctx)
	wd, m, err := s.findWidget(ps, argString(args, "widget"))
	if err != nil {
		return nil, err
	}
	in, err := argObject(args, "settings")
	if err != nil {
		return nil, err
	}
	var ch []string
	var conn connection
	if want := argString(args, "connection"); want != "" {
		if m == nil {
			return nil, errors.New("the widget's plugin is not installed")
		}
		if conn, err = mcpConnFor(ps, m, want); err != nil {
			return nil, err
		}
		if conn.ID != wd.Connection {
			ch = append(ch, fmt.Sprintf("use connection %q", conn.Name))
		}
	}
	if len(in) > 0 || conn.ID != "" {
		if m == nil {
			return nil, errors.New("the widget's plugin is not installed")
		}
		for k := range in {
			if m.Secret(k) {
				return nil, errSecretSetting
			}
			if (wd.Connection != "" || conn.ID != "") && m.ConnSpec().Has(k) {
				return nil, fmt.Errorf("%q comes from the widget's connection: change it in CasaDash (Settings → Plugins and connections → Connections)", k)
			}
		}
		// the widget's own settings: a connection's address can't change
		// here, so only a secret the widget holds itself stops this
		if holdsSecret(m, wd.Settings) {
			return nil, errors.New("this widget holds a secret (API key or password), so its settings can only be changed in CasaDash (Settings → Widgets)")
		}
		if _, err := mcpWidgetSettings(ps, m, wd, in, conn.ID); err != nil {
			return nil, err
		}
		keys := slices.Sorted(func(yield func(string) bool) {
			for k := range in {
				if !yield(k) {
					return
				}
			}
		})
		for _, k := range keys {
			ch = append(ch, fmt.Sprintf("%s = %v", k, in[k]))
		}
	}
	_, setTitle := args["title"]
	title := clip(argString(args, "title"), 60)
	if setTitle {
		ch = append(ch, fmt.Sprintf("title %q", title))
	}
	shown, setShown := argBool(args, "shown")
	if setShown {
		ch = append(ch, map[bool]string{true: "show it", false: "hide it"}[shown])
	}
	private, setPrivate := argBool(args, "private")
	if setPrivate {
		ch = append(ch, map[bool]string{true: "only you see it", false: "visitors may see it on public pages"}[private])
	}
	g, label, err := s.widgetGroup(ctx, args)
	if err != nil {
		return nil, err
	}
	toSide, _ := argBool(args, "sidebar")
	switch {
	case g.ID != 0 && toSide:
		return nil, errors.New("give group or sidebar, not both")
	case g.ID != 0:
		ch = append(ch, "move it into "+label)
	case toSide:
		ch = append(ch, "move it to the side column")
	}
	if len(ch) == 0 {
		return nil, errors.New("nothing to change")
	}
	id, cid := wd.ID, conn.ID
	return &actionPlan{
		Summary: fmt.Sprintf("Change widget %q: %s", widgetName(wd, m), strings.Join(ch, "; ")),
		Details: map[string]any{"widget": id, "changes": ch},
		run: func(ctx context.Context) (map[string]any, error) {
			ps := s.loadPlugins(ctx)
			i := slices.IndexFunc(ps.Widgets, func(w pluginWidget) bool { return w.ID == id })
			if i < 0 {
				return nil, errors.New("the widget is gone")
			}
			cur := &ps.Widgets[i]
			if len(in) > 0 || cid != "" {
				m := s.manifestFor(ps, cur.Plugin)
				if m == nil || holdsSecret(m, cur.Settings) {
					return nil, errors.New("the widget's settings can only be changed in CasaDash now")
				}
				clean, err := mcpWidgetSettings(ps, m, *cur, in, cid)
				if err != nil {
					return nil, err
				}
				cur.Settings = clean
				if cid != "" {
					cur.Connection = cid
				}
			}
			if setTitle {
				cur.Title = title
			}
			if setShown {
				cur.Enabled = shown
			}
			if setPrivate {
				cur.Private = private
			}
			if err := s.savePlugins(ctx, ps); err != nil {
				return nil, fmt.Errorf("saving the widget: %w", err)
			}
			s.plugEng.Forget(id)
			if g.ID != 0 || toSide {
				if err := s.placeWidget(ctx, id, g.ID); err != nil {
					return nil, fmt.Errorf("moving the widget: %w", err)
				}
			}
			return map[string]any{"widget": id, "changed": ch}, nil
		},
	}, nil
}

func (s *Server) planRemoveWidget(ctx context.Context, args map[string]any) (*actionPlan, error) {
	ps := s.loadPlugins(ctx)
	wd, m, err := s.findWidget(ps, argString(args, "widget"))
	if err != nil {
		return nil, err
	}
	id, name := wd.ID, widgetName(wd, m)
	return &actionPlan{
		Summary: fmt.Sprintf("Remove widget %q (the plugin stays installed)", name),
		Details: map[string]any{"widget": id},
		run: func(ctx context.Context) (map[string]any, error) {
			ps := s.loadPlugins(ctx)
			n := len(ps.Widgets)
			ps.Widgets = slices.DeleteFunc(ps.Widgets, func(w pluginWidget) bool { return w.ID == id })
			if len(ps.Widgets) == n {
				return nil, errors.New("the widget is gone already")
			}
			if err := s.savePlugins(ctx, ps); err != nil {
				return nil, fmt.Errorf("removing the widget: %w", err)
			}
			s.plugEng.Forget(id)
			_ = s.store.DeleteWidgetTiles(ctx, "plugin:"+id)
			return map[string]any{"removed": name}, nil
		},
	}, nil
}

func (s *Server) planReorderWidgets(ctx context.Context, args map[string]any) (*actionPlan, error) {
	ps := s.loadPlugins(ctx)
	match := func(wd pluginWidget, n string) bool {
		if wd.ID == n {
			return true
		}
		m := s.manifestFor(ps, wd.Plugin)
		return strings.EqualFold(widgetName(wd, m), n) || wd.Plugin == n
	}
	order, err := ordered(ps.Widgets, argStrings(args, "widgets"), match, "widget")
	if err != nil {
		return nil, err
	}
	var ids []string
	var list []string
	for _, wd := range order {
		ids = append(ids, wd.ID)
		list = append(list, widgetName(wd, s.manifestFor(ps, wd.Plugin)))
	}
	return &actionPlan{
		Summary: "Put the widgets in this order: " + strings.Join(list, ", "),
		run: func(ctx context.Context) (map[string]any, error) {
			ps := s.loadPlugins(ctx)
			pos := map[string]int{}
			for i, id := range ids {
				pos[id] = i
			}
			slices.SortStableFunc(ps.Widgets, func(a, b pluginWidget) int {
				pa, oka := pos[a.ID]
				pb, okb := pos[b.ID]
				switch {
				case oka && okb:
					return pa - pb
				case oka:
					return -1
				case okb:
					return 1
				}
				return 0
			})
			if err := s.savePlugins(ctx, ps); err != nil {
				return nil, fmt.Errorf("saving the order: %w", err)
			}
			return map[string]any{"widgets": list}, nil
		},
	}, nil
}

// mcpConnFor finds a connection (id or name) a widget of plugin m can use.
func mcpConnFor(ps pluginState, m *plugins.Manifest, want string) (connection, error) {
	spec := m.ConnSpec()
	if spec == nil {
		return connection{}, fmt.Errorf("%s widgets don't use connections", m.Name)
	}
	var found []connection
	for _, c := range ps.Connections {
		if c.ID == want || strings.EqualFold(c.Name, want) {
			found = append(found, c)
		}
	}
	switch {
	case len(found) == 0:
		return connection{}, fmt.Errorf("no connection %q (see list_connections)", want)
	case len(found) > 1:
		return connection{}, fmt.Errorf("several connections are called %q: give the id", want)
	case found[0].Kind != spec.Kind:
		return connection{}, fmt.Errorf("connection %q is for %s, not %s", found[0].Name, found[0].Kind, m.Name)
	}
	return found[0], nil
}

// mcpWidgetSettings: a widget's settings with in merged, checked, for
// saving (without the connection's part if it uses one). conn: switch to
// this connection ("": keep the widget's).
func mcpWidgetSettings(ps pluginState, m *plugins.Manifest, wd pluginWidget, in map[string]any, conn string) (map[string]any, error) {
	if conn == "" {
		conn = wd.Connection
	}
	merged := map[string]any{}
	for k, v := range wd.Settings {
		merged[k] = v
	}
	for k, v := range in {
		merged[k] = v
	}
	c, ok := ps.conn(conn)
	if !ok {
		return m.CleanSettings(merged)
	}
	spec := m.ConnSpec()
	merged = without(merged, spec)
	for k, v := range connValues(c, spec) {
		merged[k] = v
	}
	clean, err := m.CleanSettings(merged)
	if err != nil {
		return nil, err
	}
	return without(clean, spec), nil
}
