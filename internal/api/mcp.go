package api

// An MCP server (Model Context Protocol), so AI assistants such as Claude
// Code or Claude Desktop can look at the dashboard, and, with a token that
// may, ask for changes the admin approves (see actions.go).
//
// Transport: Streamable HTTP, stateless. Each POST /mcp carries one
// JSON-RPC message and gets one JSON reply (no event stream, no sessions).
// Every request needs "Authorization: Bearer <token>" with an API token the
// admin made in Settings, so the endpoint is closed until one exists.
//
// A token sees what the logged-in admin sees, never secrets: tokens and
// plugin secret settings are not in any of the data used here.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/robogrikis/casadash/internal/plugins"
	"github.com/robogrikis/casadash/internal/store"
)

// mcpVersions are the protocol revisions we speak, newest first.
var mcpVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26"}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

const (
	rpcParseError     = -32700
	rpcInvalidRequest = -32600
	rpcMethodNotFound = -32601
	rpcInvalidParams  = -32602
)

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	// DNS rebinding guard (the spec asks servers to check Origin): browsers
	// send Origin, MCP clients usually don't.
	if o := r.Header.Get("Origin"); o != "" {
		if u, err := url.Parse(o); err != nil || !strings.EqualFold(u.Host, r.Host) {
			httpErr(w, http.StatusForbidden, "cross-origin requests are not allowed")
			return
		}
	}
	tok, err := s.bearerToken(r)
	if err != nil {
		if !errors.Is(err, store.ErrBadToken) {
			log.Printf("mcp: checking token: %v", err)
		}
		w.Header().Set("WWW-Authenticate", `Bearer realm="CasaDash"`)
		httpErr(w, http.StatusUnauthorized, "a valid API token is required (Settings → API tokens)")
		return
	}
	if !tok.Has(store.ScopeRead) {
		httpErr(w, http.StatusForbidden, "this token can't read the dashboard")
		return
	}
	// a token works with its user's rights, as they are now
	if _, ok := s.tokenUser(r.Context(), tok); !ok {
		httpErr(w, http.StatusForbidden, "this token's user may no longer use API tokens (or was removed)")
		return
	}
	if r.Method != http.MethodPost {
		// no server-sent event stream and no sessions to end
		w.Header().Set("Allow", "POST")
		httpErr(w, http.StatusMethodNotAllowed, "use POST")
		return
	}
	if v := r.Header.Get("MCP-Protocol-Version"); v != "" && !slices.Contains(mcpVersions, v) {
		httpErr(w, http.StatusBadRequest, "unsupported MCP-Protocol-Version "+v)
		return
	}
	// 8 MB: upload_image sends images of up to 5 MB as base64
	raw, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		httpErr(w, http.StatusBadRequest, "bad request")
		return
	}
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		writeJSON(w, http.StatusOK, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{rpcParseError, "parse error (one JSON-RPC message per request; batches are not supported)"}})
		return
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		if len(req.ID) == 0 { // a response or junk: nothing to answer
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeJSON(w, http.StatusOK, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{rpcInvalidRequest, "invalid request"}})
		return
	}
	if len(req.ID) == 0 || string(req.ID) == "null" {
		// a notification (e.g. notifications/initialized): accepted, no reply
		w.WriteHeader(http.StatusAccepted)
		return
	}
	result, rerr := s.mcpCall(r.Context(), tok, req)
	resp := rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: result, Error: rerr}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) mcpCall(ctx context.Context, tok store.APIToken, req rpcRequest) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		v := mcpVersions[0]
		if slices.Contains(mcpVersions, p.ProtocolVersion) {
			v = p.ProtocolVersion
		}
		instr := "CasaDash is a homelab dashboard. These tools read it: the apps (links) on its pages, " +
			"their health checks, Docker containers, plugin widgets and apps it detected but that aren't on the dashboard yet. "
		// the same for every token: clients keep it, and the admin may change
		// the token's permission later
		instr += "Change tools (apps, groups, pages and their order, a whole proposed setup, detected apps, the appearance and images, " +
			"plugins and widgets, network scans, starting, stopping or restarting containers) work only if the user allowed it for this " +
			"API token; otherwise they say so. Usually nothing changes until the user approves the request in CasaDash (a card appears " +
			"on their dashboard); installing or removing a plugin always needs that. A change tool answers at once: if it says 'pending', " +
			"tell the user and follow it with action_status. Secret plugin settings (API keys, passwords) are set only by the user, in CasaDash. " +
			"Every change is recorded in the dashboard's history (list_history) and can be taken back with undo_change. " +
			"Only ask for changes the user wants. To set up or tidy the whole dashboard, follow the setup_dashboard prompt."
		return map[string]any{
			"protocolVersion": v,
			"capabilities": map[string]any{
				"tools":   map[string]any{"listChanged": false},
				"prompts": map[string]any{"listChanged": false},
			},
			"serverInfo":   map[string]any{"name": "casadash", "title": "CasaDash", "version": s.version},
			"instructions": instr,
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "prompts/list":
		return map[string]any{"prompts": mcpPromptList()}, nil
	case "prompts/get":
		return mcpPromptGet(req.Params)
	case "tools/list":
		return map[string]any{"tools": mcpToolList()}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &rpcError{rpcInvalidParams, "bad params"}
		}
		t := findTool(p.Name)
		if t == nil {
			return nil, &rpcError{rpcInvalidParams, "unknown tool " + strconv.Quote(p.Name)}
		}
		who, ok := s.tokenUser(ctx, tok)
		if !ok || !who.can(mcpToolPerm(t.Name)) {
			return toolResult(map[string]any{"error": "The CasaDash user this token belongs to (" + cmp.Or(who.Name, "a removed user") + ") isn't allowed to do this. " +
				"An admin can change their group in CasaDash: Settings → Users."}, true), nil
		}
		if t.Scope != "" && !tok.Has(t.Scope) {
			// listed for every token (clients cache the list, and the admin
			// can change a token's permission any time), refused here
			return toolResult(map[string]any{"error": "This API token may only read. To let it ask for changes, the user can edit it in CasaDash: " +
				"Settings → API tokens → Edit. No need to reconnect."}, true), nil
		}
		args := map[string]any{}
		if len(p.Arguments) > 0 && string(p.Arguments) != "null" {
			if err := json.Unmarshal(p.Arguments, &args); err != nil {
				return nil, &rpcError{rpcInvalidParams, "arguments must be an object"}
			}
		}
		if t.plan != nil {
			pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			p, err := t.plan(s, pctx, args)
			cancel()
			if err != nil {
				return toolResult(map[string]any{"error": err.Error()}, true), nil
			}
			out, isErr := s.requestAction(ctx, t, tok, p)
			return toolResult(out, isErr), nil
		}
		if t.Name == "action_status" {
			// waits for the admin, longer than the usual tool timeout
			out, isErr := s.mcpActionStatus(ctx, args)
			return toolResult(out, isErr), nil
		}
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if t.Name == "releases" { // "new" is per user: the token's
			ctx = withUser(ctx, who)
		}
		out, err := t.run(s, ctx, args)
		if err != nil {
			return toolResult(map[string]any{"error": err.Error()}, true), nil
		}
		return toolResult(out, false), nil
	}
	return nil, &rpcError{rpcMethodNotFound, "method not found: " + req.Method}
}

// toolResult gives the data both as text (every client reads it) and as
// structured content (newer clients).
func toolResult(out map[string]any, isErr bool) map[string]any {
	b, _ := json.MarshalIndent(out, "", "  ")
	res := map[string]any{
		"content":           []map[string]any{{"type": "text", "text": string(b)}},
		"structuredContent": out,
	}
	if isErr {
		res["isError"] = true
	}
	return res
}

// ---------- tools ----------

type mcpTool struct {
	Name        string
	Title       string
	Description string
	Props       map[string]any // input properties (all optional unless in Required)
	Required    []string
	// Scope the token needs to see and call it ("" = every token).
	Scope string
	// Destructive: it removes or interrupts something (a hint for clients,
	// and shown on the admin's approval card).
	Destructive bool
	// Approve: always wait for the admin's approval, even for tokens that
	// may skip it (installing or removing plugins, which run code).
	Approve bool
	// run answers a read tool; plan checks an action and says what it will
	// do (it runs once approved).
	run  func(s *Server, ctx context.Context, args map[string]any) (map[string]any, error)
	plan func(s *Server, ctx context.Context, args map[string]any) (*actionPlan, error)
}

func strProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

var mcpTools = []mcpTool{
	{
		Name: "list_apps", Title: "List apps",
		Description: "Lists the dashboard's pages with their groups and apps (name, link, description, whether it is private (hidden from visitors and users who can't edit the dashboard) whether it has a health check and the address that check uses when it isn't the link), and each page's owner (for users' own pages) and who it is shared with. A page can have a phone version (phoneVersion), which phones open instead: it shows the same apps in its own order (phoneOf names its page).",
		Props:       map[string]any{"page": strProp("Only this page (name or id). Leave out for all pages.")},
		run:         (*Server).mcpListApps,
	},
	{
		Name: "app_status", Title: "App status",
		Description: "Health-check results of the apps: up or down, HTTP status, response time, error and when it was checked. Apps without a health check are listed as not checked.",
		Props:       map[string]any{"app": strProp("Only apps whose name contains this text, or this app id. Leave out for all apps.")},
		run:         (*Server).mcpAppStatus,
	},
	{
		Name: "docker_containers", Title: "Docker containers",
		Description: "Containers on the Docker hosts set up in CasaDash: name, image, state, status text, compose stack and published ports.",
		Props:       map[string]any{"host": strProp("Only this Docker host (its name in CasaDash). Leave out for all hosts.")},
		run:         (*Server).mcpDocker,
	},
	{
		Name: "list_widgets", Title: "List widgets",
		Description: "The plugin widgets on the dashboard: id, plugin, title, type, whether it is shown, private, whose it is (users' own widgets), how untitled notes start, and where it is placed.",
		run:         (*Server).mcpListWidgets,
	},
	{
		Name: "list_connections", Title: "List connections",
		Description: "The connections set up in CasaDash: services (a Pi-hole, a Sonarr, a GitHub token, ...) whose address and secrets plugin widgets share. " +
			"Each has an id, name, kind, the address CasaDash calls, the address browsers open, the linked app, which secrets are set (never their values), " +
			"the plugins that can use it and the widgets that do. Pass a connection to add_widget to add a widget without needing its secrets.",
		run: (*Server).mcpListConnections,
	},
	{
		Name: "widget_data", Title: "Widget data",
		Description: "What a plugin widget currently shows (items, stats, meters, the plugin's own data or its error). Use list_widgets to find the widget.",
		Props:       map[string]any{"widget": strProp("The widget's id or title.")},
		Required:    []string{"widget"},
		run:         (*Server).mcpWidgetData,
	},
	{
		Name: "detected_apps", Title: "Detected apps",
		Description: "Apps CasaDash found (from Docker containers and plugins) that are not on the dashboard yet and were not dismissed.",
		run:         (*Server).mcpDetected,
	},
	{
		Name: "releases", Title: "Releases",
		Description: "What has new releases: the projects tracked in Releases widgets (GitHub, Forgejo / Gitea / Codeberg, Docker Hub, GHCR) with their latest version, when it came out, the version installed here (if known) and whether it is new for the token's user (newer than what they marked as viewed, or than the installed version).",
		Props:       map[string]any{"new_only": map[string]any{"type": "boolean", "description": "Only projects with a new release."}},
		run:         (*Server).mcpReleases,
	},
	{
		Name: "host_stats", Title: "Host stats",
		Description: "CPU, memory, disk and uptime of the machine CasaDash runs on (when the host widget is turned on).",
		run:         (*Server).mcpHostStats,
	},
}

func allTools() []*mcpTool {
	out := make([]*mcpTool, 0, len(mcpTools)+len(mcpActionTools))
	for i := range mcpTools {
		out = append(out, &mcpTools[i])
	}
	for i := range mcpActionTools {
		out = append(out, &mcpActionTools[i])
	}
	return out
}

func findTool(name string) *mcpTool {
	for _, t := range allTools() {
		if t.Name == name {
			return t
		}
	}
	return nil
}

// mcpToolList is the same for every token: clients cache it, and a token's
// permission can change any time. Calls check the permission.
func mcpToolList() []map[string]any {
	out := []map[string]any{}
	for _, t := range allTools() {
		props := t.Props
		if props == nil {
			props = map[string]any{}
		}
		schema := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
		if len(t.Required) > 0 {
			schema["required"] = t.Required
		}
		out = append(out, map[string]any{
			"name": t.Name, "title": t.Title, "description": t.Description, "inputSchema": schema,
			"annotations": map[string]any{"title": t.Title, "readOnlyHint": t.plan == nil, "destructiveHint": t.Destructive, "idempotentHint": t.plan == nil, "openWorldHint": false},
		})
	}
	return out
}

func argString(args map[string]any, key string) string {
	switch v := args[key].(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatInt(int64(v), 10)
	}
	return ""
}

type mcpApp struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url,omitempty"`
	Description string `json:"description,omitempty"`
	Private     bool   `json:"private,omitempty"`
	HealthCheck bool   `json:"healthCheck"`
	// HealthCheckURL: checked instead of the link ("" checks the link)
	HealthCheckURL string `json:"healthCheckUrl,omitempty"`
	// HideWhenDown: hidden from the dashboard while down
	HideWhenDown bool `json:"hideWhenDown,omitempty"`
	// HiddenOnPhone: left out on the phone version (listed there only)
	HiddenOnPhone bool `json:"hiddenOnPhone,omitempty"`
}

// layout loads pages and groups.
func (s *Server) layout(ctx context.Context) ([]store.Page, []store.Group, error) {
	pages, err := s.store.Pages(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("reading pages: %w", err)
	}
	groups, err := s.store.Layout(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("reading groups: %w", err)
	}
	return pages, groups, nil
}

func (s *Server) mcpListApps(ctx context.Context, args map[string]any) (map[string]any, error) {
	pages, groups, err := s.layout(ctx)
	if err != nil {
		return nil, err
	}
	want := argString(args, "page")
	type mcpGroup struct {
		ID     int64    `json:"id"`
		Name   string   `json:"name"`
		Layout string   `json:"layout"` // tiles, list or compact
		Apps   []mcpApp `json:"apps"`
		// on a phone version: the group isn't shown on phones
		HiddenOnPhone bool `json:"hiddenOnPhone,omitempty"`
	}
	type mcpPage struct {
		ID     int64      `json:"id"`
		Name   string     `json:"name"`
		Public bool       `json:"public"`
		Owner  string     `json:"owner,omitempty"`  // a user's own page: whose
		Shared []string   `json:"shared,omitempty"` // who else sees it
		Groups []mcpGroup `json:"groups"`
		// PhoneVersion: the page's phone version (same apps, own arrangement)
		PhoneVersion string `json:"phoneVersion,omitempty"`
		// PhoneOf: this page is the phone version of that page; its groups
		// and apps are that page's, listed in the phone's order
		PhoneOf string `json:"phoneOf,omitempty"`
		Note    string `json:"note,omitempty"`
	}
	names := map[int64]string{}
	phones := map[int64]string{}
	for _, p := range pages {
		names[p.ID] = p.Name
		if p.PhoneOf != 0 {
			phones[p.PhoneOf] = p.Name
		}
	}
	out := []mcpPage{}
	for _, p := range pages {
		if want != "" && !strings.EqualFold(p.Name, want) && strconv.FormatInt(p.ID, 10) != want {
			continue
		}
		mp := mcpPage{ID: p.ID, Name: p.Name, Public: p.Public, Owner: s.userLabel(ctx, p.Owner), Shared: s.shareLabels(ctx, p.Shared), Groups: []mcpGroup{}, PhoneVersion: phones[p.ID]}
		if p.PhoneOf != 0 {
			mp.PhoneOf = names[p.PhoneOf]
			mp.Note = "Phones open this page instead of " + strconv.Quote(mp.PhoneOf) + ". It shows that page's groups and apps (the same ones: change them there), in its own order; apps marked hiddenOnPhone are left out on phones. The arrangement is changed in the dashboard's edit mode."
			for _, g := range store.Arrange(groups, p.PhoneOf, p.Arrange) {
				mg := mcpGroup{ID: g.ID, Name: g.Name, Layout: layoutWord(g.Layout), Apps: []mcpApp{}, HiddenOnPhone: g.Hidden}
				for _, t := range g.Tiles {
					if t.Widget == "" {
						mg.Apps = append(mg.Apps, mcpApp{ID: t.ID, Name: t.Name, URL: t.URL, Description: t.Description, Private: t.Private, HealthCheck: t.Ping, HideWhenDown: t.HideDown && t.Ping, HiddenOnPhone: slices.Contains(g.HiddenTiles, t.ID)})
					}
				}
				mp.Groups = append(mp.Groups, mg)
			}
			out = append(out, mp)
			continue
		}
		for _, g := range groups {
			if g.PageID != p.ID {
				continue
			}
			mg := mcpGroup{ID: g.ID, Name: g.Name, Layout: layoutWord(g.Layout), Apps: []mcpApp{}}
			for _, t := range g.Tiles {
				if t.Widget == "" {
					mg.Apps = append(mg.Apps, mcpApp{ID: t.ID, Name: t.Name, URL: t.URL, Description: t.Description, Private: t.Private, HealthCheck: t.Ping, HealthCheckURL: t.StatusURL, HideWhenDown: t.HideDown && t.Ping})
				}
			}
			mp.Groups = append(mp.Groups, mg)
		}
		out = append(out, mp)
	}
	if want != "" && len(out) == 0 {
		return nil, fmt.Errorf("no page called %q", want)
	}
	return map[string]any{"pages": out}, nil
}

// userLabel: a user's name for MCP answers ("" for 0, the shared dashboard).
func (s *Server) userLabel(ctx context.Context, id int64) string {
	if id == 0 {
		return ""
	}
	u, err := s.store.UserByID(ctx, id)
	if err != nil {
		return "a removed user"
	}
	return u.Name
}

// shareLabels: a page's sharing list in words.
func (s *Server) shareLabels(ctx context.Context, shared []string) []string {
	out := []string{}
	for _, e := range shared {
		switch {
		case e == "all":
			out = append(out, "everyone signed in")
		case strings.HasPrefix(e, "u:"):
			id, _ := strconv.ParseInt(e[2:], 10, 64)
			out = append(out, "user "+s.userLabel(ctx, id))
		case strings.HasPrefix(e, "g:"):
			out = append(out, "group "+s.groupName(ctx, e[2:]))
		}
	}
	return out
}

func (s *Server) mcpAppStatus(ctx context.Context, args map[string]any) (map[string]any, error) {
	pages, groups, err := s.layout(ctx)
	if err != nil {
		return nil, err
	}
	pageName := map[int64]string{}
	for _, p := range pages {
		pageName[p.ID] = p.Name
	}
	res := s.pinger.Results()
	want := strings.ToLower(argString(args, "app"))
	type status struct {
		ID        int64      `json:"id"`
		Name      string     `json:"name"`
		URL       string     `json:"url,omitempty"`
		Page      string     `json:"page"`
		Group     string     `json:"group"`
		Status    string     `json:"status"` // up, down, not checked, waiting
		Code      int        `json:"httpCode,omitempty"`
		LatencyMs int64      `json:"latencyMs,omitempty"`
		Error     string     `json:"error,omitempty"`
		Checked   *time.Time `json:"checked,omitempty"`
	}
	out := []status{}
	up, down := 0, 0
	for _, g := range groups {
		for _, t := range g.Tiles {
			if t.Widget != "" {
				continue
			}
			if want != "" && !strings.Contains(strings.ToLower(t.Name), want) && strconv.FormatInt(t.ID, 10) != want {
				continue
			}
			st := status{ID: t.ID, Name: t.Name, URL: t.URL, Page: pageName[g.PageID], Group: g.Name, Status: "not checked"}
			if t.Ping {
				st.Status = "waiting for the first check"
				if r, ok := res[t.ID]; ok {
					st.Code, st.LatencyMs, st.Error = r.Code, r.LatencyMs, r.Error
					checked := r.Checked
					st.Checked = &checked
					if r.Up {
						st.Status = "up"
						up++
					} else {
						st.Status = "down"
						down++
					}
				}
			}
			out = append(out, st)
		}
	}
	if want != "" && len(out) == 0 {
		return nil, fmt.Errorf("no app matches %q", want)
	}
	return map[string]any{"apps": out, "up": up, "down": down}, nil
}

func (s *Server) mcpDocker(ctx context.Context, args map[string]any) (map[string]any, error) {
	want := argString(args, "host")
	type ctr struct {
		Name   string   `json:"name"`
		Image  string   `json:"image"`
		State  string   `json:"state"`
		Status string   `json:"status"`
		Stack  string   `json:"stack,omitempty"`
		Ports  []string `json:"ports,omitempty"`
	}
	type host struct {
		Host       string `json:"host"`
		Error      string `json:"error,omitempty"`
		Containers []ctr  `json:"containers"`
	}
	out := []host{}
	for _, ep := range s.listAll(ctx) {
		if want != "" && !strings.EqualFold(ep.Name, want) {
			continue
		}
		h := host{Host: ep.Name, Error: ep.Error, Containers: []ctr{}}
		for _, c := range ep.Containers {
			mc := ctr{Name: c.Name, Image: c.Image, State: c.State, Status: c.Status, Stack: c.Project}
			for _, p := range c.Ports {
				if p.Public > 0 {
					mc.Ports = append(mc.Ports, fmt.Sprintf("%d->%d/%s", p.Public, p.Private, p.Type))
				} else {
					mc.Ports = append(mc.Ports, fmt.Sprintf("%d/%s", p.Private, p.Type))
				}
			}
			h.Containers = append(h.Containers, mc)
		}
		out = append(out, h)
	}
	if want != "" && len(out) == 0 {
		return nil, fmt.Errorf("no Docker host called %q", want)
	}
	res := map[string]any{"hosts": out}
	if len(out) == 0 {
		res["note"] = "No Docker hosts are set up in CasaDash (Settings → Docker)."
	}
	return res, nil
}

func (s *Server) mcpListWidgets(ctx context.Context, _ map[string]any) (map[string]any, error) {
	pages, groups, err := s.layout(ctx)
	if err != nil {
		return nil, err
	}
	pageName := map[int64]string{}
	for _, p := range pages {
		pageName[p.ID] = p.Name
	}
	placedIn := map[string]string{}
	for _, g := range groups {
		for _, t := range g.Tiles {
			if t.Widget != "" {
				placedIn[t.Widget] = fmt.Sprintf("group %q on page %q", g.Name, pageName[g.PageID])
			}
		}
	}
	ps := s.loadPlugins(ctx)
	type widget struct {
		ID      string `json:"id"`
		Plugin  string `json:"plugin"`
		Title   string `json:"title,omitempty"`
		Type    string `json:"type,omitempty"`
		Shown   bool   `json:"shown"`
		Private bool   `json:"private,omitempty"`
		Owner   string `json:"owner,omitempty"`   // a user's own widget: whose
		Preview string `json:"preview,omitempty"` // untitled notes: how they start
		Placed  string `json:"placed"`
		// Connection: the name of the connection it uses
		Connection string `json:"connection,omitempty"`
	}
	out := []widget{}
	for _, wd := range ps.Widgets {
		w := widget{ID: wd.ID, Plugin: wd.Plugin, Title: wd.Title, Shown: wd.Enabled, Private: wd.Private, Owner: s.userLabel(ctx, wd.Owner), Placed: "side column"}
		if text, _ := wd.Settings["text"].(string); wd.Plugin == "notes" && wd.Title == "" {
			first, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
			w.Preview = clip(first, 40)
		}
		if m := s.manifestFor(ps, wd.Plugin); m != nil {
			w.Plugin = m.Name
			if m.Widget != nil {
				w.Type = m.Widget.Type
			}
		}
		if p, ok := placedIn["plugin:"+wd.ID]; ok {
			w.Placed = p
		}
		if c, ok := ps.conn(wd.Connection); ok {
			w.Connection = c.Name
		}
		out = append(out, w)
	}
	return map[string]any{"widgets": out}, nil
}

func (s *Server) mcpWidgetData(ctx context.Context, args map[string]any) (map[string]any, error) {
	want := argString(args, "widget")
	if want == "" {
		return nil, errors.New("say which widget (its id or title; see list_widgets)")
	}
	ps := s.loadPlugins(ctx)
	for _, wd := range ps.Widgets {
		if wd.ID != want && !strings.EqualFold(wd.Title, want) {
			continue
		}
		p := s.pluginPkg(ps, wd.Plugin)
		if p == nil || p.Manifest == nil || p.Manifest.Widget == nil {
			return nil, fmt.Errorf("the plugin of widget %q is not installed", want)
		}
		var res *plugins.Result
		if wd.Plugin == releasesID {
			res = s.releasesResult(ctx, wd, nil, false) // the latest of each project; the releases tool says what is new
		} else {
			res = s.plugEng.Get(plugins.WithRun(ctx, s.runOpts(ps, wd)), wd.ID, p.Manifest, s.effective(ps, wd))
			s.keepState(ctx, wd, res.State)
		}
		r := *res
		r.Found = nil // for the widget editor only
		r.Suggestions = s.openSuggestions(ctx, wd, res.Suggestions)
		b, err := json.Marshal(&r)
		if err != nil {
			return nil, err
		}
		var out map[string]any
		if err := json.Unmarshal(b, &out); err != nil {
			return nil, err
		}
		out["widget"] = wd.ID
		if !wd.Enabled {
			out["note"] = "This widget is hidden on the dashboard."
		}
		return out, nil
	}
	return nil, fmt.Errorf("no widget %q (see list_widgets)", want)
}

func (s *Server) mcpDetected(ctx context.Context, _ map[string]any) (map[string]any, error) {
	items, hidden := s.detectedApps(ctx)
	return map[string]any{"apps": items, "dismissed": hidden}, nil
}

func (s *Server) mcpHostStats(ctx context.Context, _ map[string]any) (map[string]any, error) {
	if !s.loadSettings(ctx).Widgets.Host || s.host == nil {
		return nil, errors.New("the host stats widget is turned off (Settings → Widgets)")
	}
	b, err := json.Marshal(s.host.Read())
	if err != nil {
		return nil, err
	}
	var out map[string]any
	return out, json.Unmarshal(b, &out)
}

// tokenUser: the user a token belongs to, if they still may use tokens.
// Tokens need the Tokens switch, which needs System: their user sees the
// whole dashboard, so read tools need no filtering; change tools are
// checked against the user's switches (mcpToolPerm), here and again when
// the request is approved.
func (s *Server) tokenUser(ctx context.Context, tok store.APIToken) (identity, bool) {
	u, err := s.store.UserByID(ctx, tok.UserID)
	if err != nil {
		return identity{}, false
	}
	id := s.identityOf(ctx, u, "token")
	return id, id.can(PermTokens) && id.can(PermSystem)
}

// mcpToolPerm: the switch a tool needs ("" = reading, which Tokens implies).
func mcpToolPerm(name string) string {
	switch name {
	case "container_action":
		return PermContainers
	case "scan_network", "network_scan_status", "undo_change":
		return PermSystem
	case "list_connections", "install_plugin", "uninstall_plugin", "add_widget", "update_widget", "remove_widget", "reorder_widgets", "plugin_catalog":
		return PermPlugins
	case "add_app", "update_app", "remove_app", "add_detected_app", "dismiss_detected_app", "create_group", "update_group",
		"delete_group", "reorder_groups", "reorder_apps", "create_page", "update_page", "delete_page", "reorder_pages",
		"set_appearance", "upload_image", "propose_setup":
		return PermEdit
	}
	return ""
}
