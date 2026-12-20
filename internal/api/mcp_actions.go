package api

// The MCP tools that change things. Each one checks its arguments and
// returns a plan (what will happen, in plain words); requestAction then
// waits for the admin's approval before running it. See actions.go.

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/robogrikis/casadash/internal/store"
)

func boolProp(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

// appProps are the fields of an app the AI may set.
func appProps(extra map[string]any) map[string]any {
	p := map[string]any{
		"name":        strProp("The app's name on its tile."),
		"url":         strProp("The link, starting with http:// or https://."),
		"description": strProp("A short line under the name."),
		"icon":        strProp("An icon name from dashboard-icons (e.g. \"jellyfin\"), or \"mdi-<name>\", \"si-<name>\" or \"sh-<name>\" for Material Design, Simple Icons or selfh.st icons."),
		"healthCheck": boolProp("Check every so often whether the link answers (up/down dot)."),
		"healthCheckUrl": strProp("Another address to check instead of the link, starting with http:// or https://, e.g. the app's LAN address " +
			"or a /health page when the link is a public URL behind a login. Empty: check the link itself. Visitors never see it."),
		"private": boolProp("Show it only to the logged-in admin, never to visitors."),
		"newTab":  boolProp("Open the link in a new tab."),
		"css": strProp("Custom CSS for this tile only, e.g. \"background: #1d2b3a; border-radius: 4px\" or \"&:hover { transform: scale(1.05) }\". " +
			"Selectors: " + TileSelectors + ". No url(), @-rules or position. Empty removes it."),
		"hideWhenDown": boolProp("Hide the app from the dashboard while its health check says it's down (after 2 failed checks), and show it " +
			"again when it answers; edit mode still shows it. Only with healthCheck. For things that are often off, such as a console. " +
			"New apps get the user's default from Settings when left out."),
	}
	for k, v := range extra {
		p[k] = v
	}
	return p
}

var mcpActionTools = []mcpTool{
	{
		Name: "add_app", Title: "Add app", Scope: store.ScopeActions,
		Description: "Adds an app (a link tile) to a group on the dashboard. Use list_apps to see the pages and groups. " +
			"Needs the user's approval in CasaDash unless this token may skip it.",
		Props: appProps(map[string]any{
			"group": strProp("The group to add it to: its name or id (from list_apps)."),
			"page":  strProp("The page the group is on (name or id), when several pages have a group with that name."),
		}),
		Required: []string{"group", "name", "url"},
		plan:     (*Server).planAddApp,
	},
	{
		Name: "update_app", Title: "Edit app", Scope: store.ScopeActions,
		Description: "Changes an app on the dashboard: give the app and only the fields to change. " +
			"To move it, give another group. Needs the user's approval in CasaDash unless this token may skip it.",
		Props: appProps(map[string]any{
			"app":   strProp("The app to change: its id (from list_apps) or its exact name."),
			"group": strProp("Move it to this group (name or id)."),
			"page":  strProp("The page of that group, when several pages have a group with that name."),
		}),
		Required: []string{"app"},
		plan:     (*Server).planUpdateApp,
	},
	{
		Name: "remove_app", Title: "Remove app", Scope: store.ScopeActions, Destructive: true,
		Description: "Removes an app from the dashboard. Needs the user's approval in CasaDash unless this token may skip it.",
		Props:       map[string]any{"app": strProp("The app to remove: its id (from list_apps) or its exact name.")},
		Required:    []string{"app"},
		plan:        (*Server).planRemoveApp,
	},
	{
		Name: "add_detected_app", Title: "Add detected app", Scope: store.ScopeActions,
		Description: "Adds one of the apps from detected_apps to a group, with the name, link, icon and description CasaDash found " +
			"(the name can be changed). Needs the user's approval in CasaDash unless this token may skip it.",
		Props: map[string]any{
			"key":          strProp("The detected app's key (from detected_apps)."),
			"group":        strProp("The group to add it to: name or id. Leave out to use the group the container suggests, if it exists."),
			"page":         strProp("The page of that group, when several pages have a group with that name."),
			"name":         strProp("Another name for the tile."),
			"healthCheck":  boolProp("Check whether the link answers (default: yes)."),
			"hideWhenDown": boolProp("Hide it while it's down (default: the user's setting for new apps)."),
		},
		Required: []string{"key"},
		plan:     (*Server).planAddDetected,
	},
	{
		Name: "dismiss_detected_app", Title: "Dismiss detected app", Scope: store.ScopeActions,
		Description: "Hides one of the apps from detected_apps, so it is no longer offered (the user can bring all of them back in CasaDash). " +
			"Needs the user's approval in CasaDash unless this token may skip it.",
		Props:    map[string]any{"key": strProp("The detected app's key (from detected_apps).")},
		Required: []string{"key"},
		plan:     (*Server).planDismissDetected,
	},
	{
		Name: "container_action", Title: "Start, stop or restart a container", Scope: store.ScopeActions, Destructive: true,
		Description: "Starts, stops or restarts a Docker container on a Docker host set up in CasaDash (see docker_containers). " +
			"Needs the user's approval in CasaDash unless this token may skip it.",
		Props: map[string]any{
			"container": strProp("The container's name."),
			"action":    map[string]any{"type": "string", "enum": []string{"start", "stop", "restart"}, "description": "What to do."},
			"host":      strProp("The Docker host (its name in CasaDash). Needed only when several hosts have a container with that name."),
		},
		Required: []string{"container", "action"},
		plan:     (*Server).planContainer,
	},
	{
		Name: "action_status", Title: "Request status", Scope: store.ScopeActions,
		Description: "Tells whether a change request was approved, rejected, done, failed or is still waiting for the user. " +
			"Waits a little while it is pending.",
		Props:    map[string]any{"request": strProp("The request id a change tool returned.")},
		Required: []string{"request"},
	},
}

// argBool reads a boolean argument; ok is false when it is missing.
func argBool(args map[string]any, key string) (v, ok bool) {
	switch b := args[key].(type) {
	case bool:
		return b, true
	case string:
		switch strings.ToLower(b) {
		case "true", "yes":
			return true, true
		case "false", "no":
			return false, true
		}
	}
	return false, false
}

// where says where a group is, for summaries.
type where struct {
	pages  map[int64]string
	groups []store.Group
	all    []store.Page
}

func (s *Server) where(ctx context.Context) (where, error) {
	pages, groups, err := s.layout(ctx)
	if err != nil {
		return where{}, err
	}
	w := where{pages: map[int64]string{}, groups: groups, all: pages}
	for _, p := range pages {
		w.pages[p.ID] = p.Name
	}
	return w, nil
}

func (w where) groupLabel(g store.Group) string {
	return fmt.Sprintf("group %q on page %q", g.Name, w.pages[g.PageID])
}

// group finds a group by id or name, narrowed by page (name or id).
func (w where) group(name, page string) (store.Group, error) {
	if page != "" {
		if p, err := anyPage(page, w.all); err == nil && p.PhoneOf != 0 {
			return store.Group{}, phoneErr(p, w.all)
		}
	}
	var found []store.Group
	for _, g := range w.groups {
		if page != "" && !strings.EqualFold(w.pages[g.PageID], page) && strconv.FormatInt(g.PageID, 10) != page {
			continue
		}
		if strconv.FormatInt(g.ID, 10) == name || strings.EqualFold(g.Name, name) {
			found = append(found, g)
		}
	}
	switch len(found) {
	case 0:
		return store.Group{}, fmt.Errorf("no group %q (see list_apps)", name)
	case 1:
		return found[0], nil
	}
	var list []string
	for _, g := range found {
		list = append(list, fmt.Sprintf("%q (id %d)", w.pages[g.PageID], g.ID))
	}
	return store.Group{}, fmt.Errorf("several pages have a group %q: %s; give the page or the group id", name, strings.Join(list, ", "))
}

// app finds an app (not a widget) by id or exact name.
func (w where) app(name string) (store.Tile, store.Group, error) {
	if name == "" {
		return store.Tile{}, store.Group{}, errors.New("say which app (its id or name; see list_apps)")
	}
	var t []store.Tile
	var g []store.Group
	for _, gr := range w.groups {
		for _, tl := range gr.Tiles {
			if tl.Widget == "" && (strconv.FormatInt(tl.ID, 10) == name || strings.EqualFold(tl.Name, name)) {
				t, g = append(t, tl), append(g, gr)
			}
		}
	}
	switch len(t) {
	case 0:
		return store.Tile{}, store.Group{}, fmt.Errorf("no app %q (see list_apps)", name)
	case 1:
		return t[0], g[0], nil
	}
	var ids []string
	for i := range t {
		ids = append(ids, fmt.Sprintf("%d (%s)", t[i].ID, w.groupLabel(g[i])))
	}
	return store.Tile{}, store.Group{}, fmt.Errorf("several apps are called %q: give the id, one of %s", name, strings.Join(ids, ", "))
}

// applyApp sets the app fields given in args; it returns what changed.
func applyApp(t *store.Tile, args map[string]any) []string {
	var changed []string
	for _, f := range []struct {
		key   string
		field *string
	}{{"name", &t.Name}, {"url", &t.URL}, {"healthCheckUrl", &t.StatusURL}, {"description", &t.Description}, {"icon", &t.Icon}, {"css", &t.CSS}} {
		if _, ok := args[f.key]; !ok {
			continue
		}
		v := clip(argString(args, f.key), 500)
		if f.key == "css" {
			v = clip(argString(args, f.key), MaxTileCSS+1) // too long: validTile says so
		}
		if v != *f.field {
			changed = append(changed, fmt.Sprintf("%s: %q → %q", f.key, *f.field, v))
			*f.field = v
		}
	}
	for _, f := range []struct {
		key   string
		field *bool
	}{{"healthCheck", &t.Ping}, {"private", &t.Private}, {"newTab", &t.NewTab}, {"hideWhenDown", &t.HideDown}} {
		if v, ok := argBool(args, f.key); ok && v != *f.field {
			changed = append(changed, fmt.Sprintf("%s: %v → %v", f.key, *f.field, v))
			*f.field = v
		}
	}
	return changed
}

func tileInfo(t store.Tile) map[string]any {
	return map[string]any{"id": t.ID, "name": t.Name, "url": t.URL, "icon": t.Icon, "description": t.Description,
		"healthCheck": t.Ping, "healthCheckUrl": t.StatusURL, "private": t.Private, "newTab": t.NewTab, "hideWhenDown": t.HideDown, "css": t.CSS}
}

// createApp adds a checked tile and starts its health check.
func (s *Server) createApp(ctx context.Context, t store.Tile) (map[string]any, error) {
	t, err := s.store.CreateTile(ctx, t)
	if err != nil {
		return nil, fmt.Errorf("adding the app: %w", err)
	}
	s.pinger.Kick()
	return map[string]any{"app": tileInfo(t)}, nil
}

func (s *Server) planAddApp(ctx context.Context, args map[string]any) (*actionPlan, error) {
	w, err := s.where(ctx)
	if err != nil {
		return nil, err
	}
	g, err := w.group(argString(args, "group"), argString(args, "page"))
	if err != nil {
		return nil, err
	}
	t := store.Tile{GroupID: g.ID, HideDown: s.loadSettings(ctx).Apps.HideDown}
	applyApp(&t, args)
	if err := validTile(&t); err != nil {
		return nil, err
	}
	if t.URL == "" {
		return nil, errors.New("give the app's link (url)")
	}
	details := tileInfo(t)
	delete(details, "id")
	details["where"] = w.groupLabel(g)
	if s.tileIndex(ctx)(t.URL, "") {
		details["warning"] = "An app with this link is already on the dashboard."
	}
	return &actionPlan{
		Summary: fmt.Sprintf("Add app %q (%s) to %s", t.Name, t.URL, w.groupLabel(g)),
		Details: details,
		run:     func(ctx context.Context) (map[string]any, error) { return s.createApp(ctx, t) },
	}, nil
}

func (s *Server) planUpdateApp(ctx context.Context, args map[string]any) (*actionPlan, error) {
	w, err := s.where(ctx)
	if err != nil {
		return nil, err
	}
	t, g, err := w.app(argString(args, "app"))
	if err != nil {
		return nil, err
	}
	changes := applyApp(&t, args)
	to := g
	if name := argString(args, "group"); name != "" {
		if to, err = w.group(name, argString(args, "page")); err != nil {
			return nil, err
		}
		if to.ID != g.ID {
			changes = append(changes, fmt.Sprintf("moved from %s to %s", w.groupLabel(g), w.groupLabel(to)))
		}
	}
	if len(changes) == 0 {
		return nil, errors.New("nothing to change: give the fields with their new values")
	}
	if err := validTile(&t); err != nil {
		return nil, err
	}
	id, name := t.ID, t.Name
	return &actionPlan{
		Summary: fmt.Sprintf("Change app %q: %s", name, strings.Join(changes, "; ")),
		Details: map[string]any{"app": id, "changes": changes},
		run: func(ctx context.Context) (map[string]any, error) {
			// apply the same changes to the app as it is now, so edits made
			// in the meantime to other fields are kept
			w, err := s.where(ctx)
			if err != nil {
				return nil, err
			}
			cur, _, err := w.app(strconv.FormatInt(id, 10))
			if err != nil {
				return nil, errors.New("the app is gone")
			}
			applyApp(&cur, args)
			cur.GroupID = to.ID
			if err := validTile(&cur); err != nil {
				return nil, err
			}
			if err := s.store.UpdateTile(ctx, cur); err != nil {
				return nil, fmt.Errorf("saving the app: %w", err)
			}
			s.pinger.Kick()
			return map[string]any{"app": tileInfo(cur)}, nil
		},
	}, nil
}

func (s *Server) planRemoveApp(ctx context.Context, args map[string]any) (*actionPlan, error) {
	w, err := s.where(ctx)
	if err != nil {
		return nil, err
	}
	t, g, err := w.app(argString(args, "app"))
	if err != nil {
		return nil, err
	}
	return &actionPlan{
		Summary: fmt.Sprintf("Remove app %q (%s) from %s", t.Name, t.URL, w.groupLabel(g)),
		Details: tileInfo(t),
		run: func(ctx context.Context) (map[string]any, error) {
			if err := s.store.DeleteTile(ctx, t.ID); err != nil {
				return nil, fmt.Errorf("removing the app: %w", err)
			}
			return map[string]any{"removed": t.Name}, nil
		},
	}, nil
}

// detected finds an open suggestion by key.
func (s *Server) detected(ctx context.Context, key string) (suggestion, error) {
	if key == "" {
		return suggestion{}, errors.New("give the detected app's key (see detected_apps)")
	}
	items, _ := s.detectedApps(ctx)
	for _, sg := range items {
		if sg.Key == key {
			return sg, nil
		}
	}
	return suggestion{}, fmt.Errorf("no detected app with key %q: it may be on the dashboard or dismissed already (see detected_apps)", key)
}

func (s *Server) planAddDetected(ctx context.Context, args map[string]any) (*actionPlan, error) {
	sg, err := s.detected(ctx, argString(args, "key"))
	if err != nil {
		return nil, err
	}
	w, err := s.where(ctx)
	if err != nil {
		return nil, err
	}
	gname := argString(args, "group")
	if gname == "" {
		gname = sg.Group
	}
	if gname == "" {
		return nil, errors.New("say which group to add it to (see list_apps)")
	}
	g, err := w.group(gname, argString(args, "page"))
	if err != nil {
		return nil, err
	}
	t := store.Tile{GroupID: g.ID, Name: sg.Name, URL: sg.URL, Icon: sg.Icon, Description: sg.Description, Ping: true, HideDown: s.loadSettings(ctx).Apps.HideDown}
	if n := clip(argString(args, "name"), 200); n != "" {
		t.Name = n
	}
	if v, ok := argBool(args, "healthCheck"); ok {
		t.Ping = v
	}
	if v, ok := argBool(args, "hideWhenDown"); ok {
		t.HideDown = v
	}
	if err := validTile(&t); err != nil {
		return nil, err
	}
	details := tileInfo(t)
	delete(details, "id")
	details["where"], details["foundBy"] = w.groupLabel(g), sg.From
	return &actionPlan{
		Summary: fmt.Sprintf("Add detected app %q (%s) to %s", t.Name, t.URL, w.groupLabel(g)),
		Details: details,
		run:     func(ctx context.Context) (map[string]any, error) { return s.createApp(ctx, t) },
	}, nil
}

func (s *Server) planDismissDetected(ctx context.Context, args map[string]any) (*actionPlan, error) {
	sg, err := s.detected(ctx, argString(args, "key"))
	if err != nil {
		return nil, err
	}
	return &actionPlan{
		Summary: fmt.Sprintf("Hide detected app %q (%s), found by %s", sg.Name, sg.URL, sg.From),
		Details: map[string]any{"name": sg.Name, "url": sg.URL, "foundBy": sg.From},
		run: func(ctx context.Context) (map[string]any, error) {
			found, err := s.dismissSuggestion(ctx, sg.Widget, sg.Key)
			if err == nil && !found {
				err = errors.New("the plugin widget that found it is gone")
			}
			if err != nil {
				return nil, err
			}
			return map[string]any{"dismissed": sg.Name}, nil
		},
	}, nil
}

func (s *Server) planContainer(ctx context.Context, args map[string]any) (*actionPlan, error) {
	name, host := argString(args, "container"), argString(args, "host")
	action := strings.ToLower(argString(args, "action"))
	if action != "start" && action != "stop" && action != "restart" {
		return nil, errors.New(`action must be "start", "stop" or "restart"`)
	}
	if name == "" {
		return nil, errors.New("say which container (see docker_containers)")
	}
	type match struct{ epID, ep, id, image, state string }
	var found []match
	var errs []string
	for _, ep := range s.listAll(ctx) {
		if host != "" && !strings.EqualFold(ep.Name, host) {
			continue
		}
		if ep.Error != "" {
			errs = append(errs, ep.Name+": "+ep.Error)
		}
		for _, c := range ep.Containers {
			if strings.EqualFold(strings.TrimPrefix(c.Name, "/"), strings.TrimPrefix(name, "/")) {
				found = append(found, match{ep.ID, ep.Name, c.ID, c.Image, c.State})
			}
		}
	}
	switch {
	case len(found) == 0 && len(errs) > 0:
		return nil, fmt.Errorf("no container %q found; some Docker hosts didn't answer (%s)", name, strings.Join(errs, "; "))
	case len(found) == 0:
		return nil, fmt.Errorf("no container %q (see docker_containers)", name)
	case len(found) > 1:
		var hosts []string
		for _, m := range found {
			hosts = append(hosts, m.ep)
		}
		return nil, fmt.Errorf("several Docker hosts have a container %q (%s): give the host", name, strings.Join(hosts, ", "))
	}
	m := found[0]
	verb := map[string]string{"start": "Start", "stop": "Stop", "restart": "Restart"}[action]
	return &actionPlan{
		Summary: fmt.Sprintf("%s container %q (%s, now %s) on Docker host %q", verb, name, m.image, m.state, m.ep),
		Details: map[string]any{"container": name, "image": m.image, "state": m.state, "host": m.ep, "action": action},
		run: func(ctx context.Context) (map[string]any, error) {
			for _, ep := range s.loadSettings(ctx).Docker {
				if ep.ID != m.epID {
					continue
				}
				c, err := s.dockerClient(ep)
				if err != nil {
					return nil, err
				}
				if err := c.Action(ctx, m.id, action); err != nil {
					return nil, fmt.Errorf("%s %s: %w", action, name, err)
				}
				return map[string]any{"container": name, "host": m.ep, "done": action}, nil
			}
			return nil, errors.New("that Docker host is no longer set up in CasaDash")
		},
	}, nil
}

// mcpActionStatus answers action_status, waiting a while for a decision.
func (s *Server) mcpActionStatus(ctx context.Context, args map[string]any) (map[string]any, bool) {
	a := s.actions.find(argString(args, "request"))
	if a == nil {
		return map[string]any{"error": "no such request: it expired more than an hour ago, or CasaDash restarted"}, true
	}
	return s.waitAction(ctx, a)
}
