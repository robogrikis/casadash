package api

// AI-assisted setup through MCP: the user's own assistant looks at what
// CasaDash found (Docker, plugins, the network scan), sorts it into groups
// with names and icons, and files one proposal. The admin reviews it on
// the dashboard, ticking off the groups and apps to add.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/robogrikis/casadash/internal/store"
)

const (
	maxProposalGroups = 30
	maxProposalApps   = 200
)

func init() {
	mcpTools = append(mcpTools, mcpTool{
		Name: "find_icon", Title: "Find icon",
		Description: "Searches the dashboard-icons collection CasaDash uses for app icons. Returns icon names to use as an app's icon. " +
			"If nothing fits, \"mdi-<name>\" (Material Design Icons) or \"si-<name>\" (Simple Icons) also work.",
		Props:    map[string]any{"query": strProp("The app or product, e.g. \"jellyfin\" or \"home assistant\".")},
		Required: []string{"query"},
		run:      (*Server).mcpFindIcon,
	}, mcpTool{
		Name: "network_scan_status", Title: "Network scan status",
		Description: "Whether a network scan is running, when the last one finished, which networks it covered and how many web pages it found " +
			"(they appear in detected_apps).",
		run: func(s *Server, _ context.Context, _ map[string]any) (map[string]any, error) {
			b, _ := json.Marshal(s.lan.status())
			var out map[string]any
			return out, json.Unmarshal(b, &out)
		},
	})
	mcpActionTools = append(mcpActionTools, mcpTool{
		Name: "create_group", Title: "Create group", Scope: store.ScopeActions,
		Description: "Creates an empty group on a page. To set up several groups with their apps at once, use propose_setup instead. " +
			"Needs the user's approval in CasaDash unless this token may skip it.",
		Props: map[string]any{
			"name": strProp("The group's name, e.g. \"Media\"."),
			"page": strProp("The page (name or id; see list_apps). Leave out for the first page."),
		},
		Required: []string{"name"},
		plan:     (*Server).planCreateGroup,
	}, mcpTool{
		Name: "propose_setup", Title: "Propose a dashboard setup", Scope: store.ScopeActions,
		Description: "Proposes many groups and apps at once, e.g. to set up or tidy the dashboard. The user reviews the proposal in CasaDash and ticks " +
			"what to add. Groups that exist (same name on the page) are reused; others are created. For apps from detected_apps, give their key " +
			"(missing fields are filled in from it). Apps already on the dashboard are shown unticked. Health checks are on unless you say otherwise.",
		Props: map[string]any{
			"groups": map[string]any{
				"type":        "array",
				"description": "The groups, each with its apps.",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"name": strProp("The group's name."),
						"page": strProp("The page (name or id). Leave out for the first page."),
						"apps": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type": "object",
								"properties": appProps(map[string]any{
									"key": strProp("The key of a detected app (from detected_apps), if it is one."),
								}),
							},
						},
					},
					"required": []string{"name"},
				},
			},
			"note": strProp("One or two sentences for the user: how you sorted things."),
		},
		Required: []string{"groups"},
		plan:     (*Server).planProposeSetup,
	}, mcpTool{
		Name: "scan_network", Title: "Scan the network", Scope: store.ScopeActions,
		Description: "Asks CasaDash to look for web pages on its local network (private addresses, common web ports), for routers, NAS boxes, printers " +
			"and other things not in Docker. Takes up to a minute and a half after approval; then the pages appear in detected_apps " +
			"(see network_scan_status). Needs the user's approval in CasaDash unless this token may skip it.",
		Props: map[string]any{"network": strProp("A network such as 192.168.1.0/24. Leave out for CasaDash's own network.")},
		plan:  (*Server).planScan,
	})
}

// ---------- prompts ----------

const setupPrompt = `Help me set up my CasaDash dashboard.

1. Look at what is there: list_apps (pages, groups, apps), detected_apps (apps CasaDash found in Docker, plugins and network scans, with image and compose stack), and docker_containers.
2. If detected_apps finds little, offer to scan the network with scan_network (I approve it in CasaDash), then check network_scan_status and detected_apps again.
3. Sort the apps into a few clear groups by purpose (for example Media, Downloads, Network, Smart home, Monitoring, Admin), reusing my existing groups where they fit. Leave out things that are not web interfaces people open (databases, APIs, exporters, duplicates on another port).
4. Give each app a short name, a one-line description and an icon (use find_icon; if nothing fits, use an "mdi-" icon). Turn health checks on for web apps.
5. Show me the plan in a short list, then file it with propose_setup in one call, with a short note. I'll review and tick it off in CasaDash.
6. Afterwards, check action_status and tell me what was added.

Never remove or change existing apps unless I ask.`

func mcpPromptList() []map[string]any {
	return []map[string]any{{
		"name": "setup_dashboard", "title": "Set up my dashboard",
		"description": "Sort what CasaDash found into groups with names, icons and health checks, and propose it for review.",
		"arguments":   []map[string]any{{"name": "focus", "description": "Optional: what to focus on, e.g. \"only the media server\".", "required": false}},
	}}
}

func mcpPromptGet(params json.RawMessage) (any, *rpcError) {
	var p struct {
		Name      string            `json:"name"`
		Arguments map[string]string `json:"arguments"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.Name != "setup_dashboard" {
		return nil, &rpcError{rpcInvalidParams, "unknown prompt"}
	}
	text := setupPrompt
	if f := clip(p.Arguments["focus"], 300); f != "" {
		text += "\n\nFocus: " + f
	}
	return map[string]any{
		"description": "Set up my CasaDash dashboard",
		"messages":    []map[string]any{{"role": "user", "content": map[string]any{"type": "text", "text": text}}},
	}, nil
}

// ---------- find_icon ----------

func (s *Server) mcpFindIcon(ctx context.Context, args map[string]any) (map[string]any, error) {
	q := strings.ToLower(argString(args, "query"))
	if q == "" {
		return nil, errors.New("say what to look for")
	}
	data, err := s.iconList(ctx)
	if err != nil {
		return nil, fmt.Errorf("the icon list is unavailable (%v); use an \"mdi-\" icon instead", err)
	}
	var list []iconEntry
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	norm := func(x string) string {
		return strings.NewReplacer(" ", "-", "_", "-", ".", "-").Replace(strings.ToLower(x))
	}
	nq := norm(q)
	type hit struct {
		name  string
		score int
	}
	var hits []hit
	for _, e := range list {
		score := 0
		switch n := norm(e.Name); {
		case n == nq:
			score = 100
		case strings.HasPrefix(n, nq):
			score = 60 - min(len(n)-len(nq), 30)
		case strings.Contains(n, nq):
			score = 30 - min(len(n)-len(nq), 20)
		}
		for _, a := range e.Aliases {
			if norm(a) == nq && score < 90 {
				score = 90
			} else if strings.Contains(norm(a), nq) && score < 20 {
				score = 20
			}
		}
		if score > 0 {
			hits = append(hits, hit{e.Name, score})
		}
	}
	// best first, then by name
	for i := 1; i < len(hits); i++ {
		for j := i; j > 0 && (hits[j].score > hits[j-1].score || hits[j].score == hits[j-1].score && hits[j].name < hits[j-1].name); j-- {
			hits[j], hits[j-1] = hits[j-1], hits[j]
		}
	}
	out := []string{}
	for i := 0; i < len(hits) && i < 8; i++ {
		out = append(out, hits[i].name)
	}
	res := map[string]any{"icons": out}
	if len(out) == 0 {
		res["note"] = "No dashboard icon matches. Try another word, or use \"mdi-<name>\" (e.g. mdi-router-wireless)."
	}
	return res, nil
}

// ---------- create_group ----------

// page finds a page by name or id; "" is the first page.
func (w where) page(name string, pages []store.Page) (store.Page, error) {
	p, err := anyPage(name, pages)
	if err == nil && p.PhoneOf != 0 {
		return p, phoneErr(p, pages)
	}
	return p, err
}

// phoneErr: groups and apps of a phone version are its full page's.
func phoneErr(p store.Page, pages []store.Page) error {
	full := "its full page"
	for _, o := range pages {
		if o.ID == p.PhoneOf {
			full = fmt.Sprintf("%q", o.Name)
		}
	}
	return fmt.Errorf("%q is the phone version of %s: it shows that page's groups and apps (the same ones), so name %s to change them. The phone's own order and hidden apps are changed in the dashboard's edit mode", p.Name, full, full)
}

// anyPage finds a page by name or id, phone versions included.
func anyPage(name string, pages []store.Page) (store.Page, error) {
	if len(pages) == 0 {
		return store.Page{}, errors.New("the dashboard has no pages")
	}
	if name == "" {
		return pages[0], nil
	}
	for _, p := range pages {
		if strings.EqualFold(p.Name, name) || strconv.FormatInt(p.ID, 10) == name {
			return p, nil
		}
	}
	return store.Page{}, fmt.Errorf("no page %q (see list_apps)", name)
}

// groupOn finds a group by name on one page.
func (w where) groupOn(pageID int64, name string) (store.Group, bool) {
	for _, g := range w.groups {
		if g.PageID == pageID && strings.EqualFold(g.Name, name) {
			return g, true
		}
	}
	return store.Group{}, false
}

func (s *Server) planCreateGroup(ctx context.Context, args map[string]any) (*actionPlan, error) {
	name := clip(argString(args, "name"), 80)
	if name == "" {
		return nil, errors.New("give the group a name")
	}
	pages, _, err := s.layout(ctx)
	if err != nil {
		return nil, err
	}
	w, err := s.where(ctx)
	if err != nil {
		return nil, err
	}
	p, err := w.page(argString(args, "page"), pages)
	if err != nil {
		return nil, err
	}
	if _, ok := w.groupOn(p.ID, name); ok {
		return nil, fmt.Errorf("page %q already has a group %q", p.Name, name)
	}
	return &actionPlan{
		Summary: fmt.Sprintf("Create group %q on page %q", name, p.Name),
		Details: map[string]any{"name": name, "page": p.Name},
		run: func(ctx context.Context) (map[string]any, error) {
			g, err := s.store.CreateGroup(ctx, p.ID, name)
			if err != nil {
				return nil, fmt.Errorf("creating the group: %w", err)
			}
			return map[string]any{"group": map[string]any{"id": g.ID, "name": g.Name, "page": p.Name}}, nil
		},
	}, nil
}

// ---------- propose_setup ----------

// proposalItem is one tick box on the review panel: a group, or an app in it.
type proposalItem struct {
	ID    string `json:"id"`   // "2" for a group, "2.5" for an app in it
	Kind  string `json:"kind"` // group or app
	Group string `json:"group,omitempty"`
	// groups
	Name   string `json:"name"`
	Page   string `json:"page,omitempty"`
	New    bool   `json:"new,omitempty"`
	pageID int64
	gid    int64
	// apps
	URL         string `json:"url,omitempty"`
	Icon        string `json:"icon,omitempty"`
	Description string `json:"description,omitempty"`
	HealthCheck bool   `json:"healthCheck,omitempty"`
	Private     bool   `json:"private,omitempty"`
	// Duplicate: a link already on the dashboard (unticked at first)
	Duplicate bool `json:"duplicate,omitempty"`
	Ticked    bool `json:"ticked"`
}

func (s *Server) planProposeSetup(ctx context.Context, args map[string]any) (*actionPlan, error) {
	raw, ok := args["groups"].([]any)
	if !ok || len(raw) == 0 {
		return nil, errors.New("give the groups to propose, each with its apps")
	}
	if len(raw) > maxProposalGroups {
		return nil, fmt.Errorf("at most %d groups at once", maxProposalGroups)
	}
	pages, _, err := s.layout(ctx)
	if err != nil {
		return nil, err
	}
	w, err := s.where(ctx)
	if err != nil {
		return nil, err
	}
	detected := map[string]suggestion{}
	needDetected := false
	for _, g := range raw {
		gm, _ := g.(map[string]any)
		apps, _ := gm["apps"].([]any)
		for _, a := range apps {
			if am, _ := a.(map[string]any); argString(am, "key") != "" {
				needDetected = true
			}
		}
	}
	if needDetected {
		items, _ := s.detectedApps(ctx)
		for _, d := range items {
			detected[d.Key] = d
		}
	}
	onDash := s.tileIndex(ctx)
	var items []proposalItem
	newGroups, apps, dups := 0, 0, 0
	seenGroup := map[string]bool{}
	for gi, g := range raw {
		gm, ok := g.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("group %d is not an object", gi+1)
		}
		name := clip(argString(gm, "name"), 80)
		if name == "" {
			return nil, fmt.Errorf("group %d has no name", gi+1)
		}
		p, err := w.page(argString(gm, "page"), pages)
		if err != nil {
			return nil, err
		}
		k := strconv.FormatInt(p.ID, 10) + "|" + strings.ToLower(name)
		if seenGroup[k] {
			return nil, fmt.Errorf("group %q is in the proposal twice; put its apps together", name)
		}
		seenGroup[k] = true
		gid := strconv.Itoa(gi)
		gItem := proposalItem{ID: gid, Kind: "group", Name: name, Page: p.Name, pageID: p.ID, Ticked: true}
		if eg, ok := w.groupOn(p.ID, name); ok {
			gItem.gid, gItem.Name = eg.ID, eg.Name
		} else {
			gItem.New = true
			newGroups++
		}
		items = append(items, gItem)
		rawApps, _ := gm["apps"].([]any)
		for ai, a := range rawApps {
			am, ok := a.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("app %d of group %q is not an object", ai+1, name)
			}
			t := store.Tile{Ping: true}
			if key := argString(am, "key"); key != "" {
				d, ok := detected[key]
				if !ok {
					return nil, fmt.Errorf("no detected app with key %q (see detected_apps)", key)
				}
				t.Name, t.URL, t.Icon, t.Description = d.Name, d.URL, d.Icon, d.Description
			}
			applyApp(&t, am)
			if err := validTile(&t); err != nil {
				return nil, fmt.Errorf("app %q in group %q: %w", t.Name, name, err)
			}
			if t.URL == "" {
				return nil, fmt.Errorf("app %q in group %q has no link", t.Name, name)
			}
			if apps++; apps > maxProposalApps {
				return nil, fmt.Errorf("at most %d apps at once", maxProposalApps)
			}
			it := proposalItem{ID: gid + "." + strconv.Itoa(ai), Kind: "app", Group: gid, Name: t.Name, URL: t.URL, Icon: t.Icon,
				Description: t.Description, HealthCheck: t.Ping, Private: t.Private, Ticked: true}
			if onDash(t.URL, "") {
				it.Duplicate, it.Ticked = true, false
				dups++
			}
			items = append(items, it)
		}
	}
	if apps == 0 && newGroups == 0 {
		return nil, errors.New("the proposal adds nothing: give new groups or apps")
	}
	summary := fmt.Sprintf("Set up %d apps in %d groups (%d new)", apps, len(raw), newGroups)
	if dups > 0 {
		summary += fmt.Sprintf("; %d already on the dashboard", dups)
	}
	note := clip(argString(args, "note"), 500)
	return &actionPlan{
		Summary: summary,
		Details: map[string]any{"note": note, "items": items},
		runSel: func(ctx context.Context, sel []string) (map[string]any, error) {
			return s.applyProposal(ctx, items, sel)
		},
	}, nil
}

// applyProposal adds the ticked groups and apps (sel nil: those ticked at
// first). A new group is made if it or any of its apps is ticked.
func (s *Server) applyProposal(ctx context.Context, items []proposalItem, sel []string) (map[string]any, error) {
	want := map[string]bool{}
	if sel == nil {
		for _, it := range items {
			want[it.ID] = it.Ticked
		}
	} else {
		for _, id := range sel {
			want[id] = true
		}
	}
	for _, it := range items {
		if it.Kind == "app" && want[it.ID] {
			want[it.Group] = true
		}
	}
	w, err := s.where(ctx)
	if err != nil {
		return nil, err
	}
	groupID := map[string]int64{}
	var made, added []string
	for _, it := range items {
		switch {
		case !want[it.ID]:
			continue
		case it.Kind == "group":
			if !it.New {
				groupID[it.ID] = it.gid
				continue
			}
			if g, ok := w.groupOn(it.pageID, it.Name); ok { // made in the meantime
				groupID[it.ID] = g.ID
				continue
			}
			g, err := s.store.CreateGroup(ctx, it.pageID, it.Name)
			if err != nil {
				return nil, fmt.Errorf("creating group %q: %w", it.Name, err)
			}
			groupID[it.ID] = g.ID
			made = append(made, it.Name)
		default:
			gid, ok := groupID[it.Group]
			if !ok {
				continue
			}
			t := store.Tile{GroupID: gid, Name: it.Name, URL: it.URL, Icon: it.Icon, Description: it.Description, Ping: it.HealthCheck, Private: it.Private,
				HideDown: it.HealthCheck && s.loadSettings(ctx).Apps.HideDown}
			if _, err := s.store.CreateTile(ctx, t); err != nil {
				return nil, fmt.Errorf("adding app %q: %w", it.Name, err)
			}
			added = append(added, it.Name)
		}
	}
	s.pinger.Kick()
	if made == nil {
		made = []string{}
	}
	if added == nil {
		added = []string{}
	}
	return map[string]any{"groupsCreated": made, "appsAdded": added}, nil
}

// ---------- scan_network ----------

func (s *Server) planScan(ctx context.Context, args map[string]any) (*actionPlan, error) {
	network := argString(args, "network")
	target := "CasaDash's own network"
	if network != "" {
		p, err := parseScanNet(network)
		if err != nil {
			return nil, err
		}
		target = p.String()
	}
	if st := s.lan.status(); st.Running {
		return nil, errors.New("a network scan is already running; check network_scan_status")
	}
	return &actionPlan{
		Summary: "Scan " + target + " for web pages (common web ports, private addresses only)",
		Details: map[string]any{"network": target},
		run: func(context.Context) (map[string]any, error) {
			st, err := s.startScan(network)
			if err != nil {
				return nil, err
			}
			return map[string]any{"scan": st, "note": "The scan runs for up to a minute and a half. Check network_scan_status, then detected_apps."}, nil
		},
	}, nil
}
