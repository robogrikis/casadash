// Package api is the CasaDash HTTP API and static file server.
package api

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/robogrikis/casadash/internal/plugins"
	"github.com/robogrikis/casadash/internal/releases"
	bundled "github.com/robogrikis/casadash/plugins"
	"io"
	"io/fs"
	"mime"
	"mime/multipart"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/robogrikis/casadash/internal/builtin"
	"github.com/robogrikis/casadash/internal/docker"
	"github.com/robogrikis/casadash/internal/health"
	"github.com/robogrikis/casadash/internal/hoststats"
	"github.com/robogrikis/casadash/internal/importer"
	"github.com/robogrikis/casadash/internal/store"
)

const (
	cookieName = "casadash_session"
	sessionTTL = 30 * 24 * time.Hour
	maxUpload  = 10 << 20
	// Video wallpapers. A 30 s 4K HEVC aerial is ~150 MB; re-encode to 1080p H.264 to keep it small.
	maxVideoUpload = 300 << 20
)

type Server struct {
	// histMu runs recorded changes one at a time, so each set holds only
	// its own changes (history.go)
	histMu    sync.Mutex
	reports   reportLimiter // bug reports per user and hour (report.go), in memory
	store     *store.Store
	pinger    *health.Pinger
	host      *hoststats.Collector
	uploadDir string
	web       fs.FS
	secure    bool // set Secure on cookies
	oidc      *oidcClient

	mu     sync.Mutex
	docker map[string]*docker.Client

	// widgetMu serialises saves of plugin state and dismissed suggestions
	widgetMu sync.Mutex

	icons      iconCache
	iconFiles  iconFiles
	iconClient *http.Client // fetches icon files (tests replace it)
	feedImgs   feedImages   // pictures in list widgets (feedimages.go)

	natives []plugins.Package // compiled into CasaDash
	legacy  []plugins.Package // Light plugins that shipped inside CasaDash up to 0.7
	starter bool              // fresh install: add the release notes feed
	plugEng *plugins.Engine
	// the Releases widget's shared cache (releases.go) and container tags
	rel         *releases.Fetcher
	relMu       sync.Mutex
	relTags     map[string]string
	relTagsAt   time.Time
	actionLimit rateLimit // widget actions per minute
	codeDir     string    // .wasm files of installed code plugins, by checksum

	catalogURL string
	catalogMu  sync.Mutex
	catalogs   map[string]*catalogCache // by catalog URL

	// for the diagnostics report
	version string
	dataDir string
	started time.Time
	logs    LogSource

	releaseURL string // GitHub API for the latest release (About page)
	releases   releaseCache
	notifier   *notifier
	updaterDir string

	weatherURL, geoURL string // Open-Meteo (tests point them elsewhere)
	weather            weatherCache

	actions actionQueue // MCP requests waiting for the admin's approval

	lan      lanScan               // the admin's network scan
	scanDial dialFunc              // tests replace these two
	scanNets func() []netip.Prefix // networks to scan when none is given
}

// LogSource gives the most recent log lines (see diag.Ring).
type LogSource interface{ Lines() []string }

type Options struct {
	Store        *store.Store
	Pinger       *health.Pinger
	Host         *hoststats.Collector
	DataDir      string
	Web          fs.FS
	SecureCookie bool
	Version      string
	Logs         LogSource // optional
	// Starter: on a fresh install, add one RSS widget with CasaDash's
	// release notes (the command sets it; tests leave it off).
	Starter bool
	// UpdaterDir: where the root updater keeps its status (internal/updater)
	UpdaterDir string
}

func New(o Options) (*Server, error) {
	up := filepath.Join(o.DataDir, "uploads")
	if err := os.MkdirAll(up, 0o755); err != nil {
		return nil, err
	}
	code := filepath.Join(o.DataDir, "plugins")
	if err := os.MkdirAll(code, 0o755); err != nil {
		return nil, err
	}
	legacy, err := plugins.LoadCatalog(bundled.FS)
	if err != nil {
		return nil, fmt.Errorf("bundled plugins: %w", err)
	}
	natives, runs, err := builtin.Load()
	if err != nil {
		return nil, err
	}
	s := &Server{
		store: o.Store, pinger: o.Pinger, host: o.Host, uploadDir: up, web: o.Web,
		secure: o.SecureCookie, docker: map[string]*docker.Client{}, catalogs: map[string]*catalogCache{},
		natives: natives, legacy: legacy, starter: o.Starter, codeDir: code, catalogURL: pluginCatalogURL,
		version: o.Version, dataDir: o.DataDir, started: time.Now(), logs: o.Logs, releaseURL: latestReleaseAPI, weatherURL: weatherAPI, geoURL: geoAPI, iconClient: http.DefaultClient,
		scanDial: tcpOpen, scanNets: ownNetworks, notifier: newNotifier(), updaterDir: o.UpdaterDir,
		oidc:    newOIDC(),
		plugEng: plugins.NewEngine("CasaDash/" + o.Version + " (+https://github.com/robogrikis/casadash)"),
		rel:     releases.New("CasaDash/" + o.Version + " (+https://github.com/robogrikis/casadash)"),
	}
	s.plugEng.LoadCode = s.loadCode
	s.plugEng.Natives = runs
	if err := s.migrate(context.Background()); err != nil {
		return nil, fmt.Errorf("upgrading saved data: %w", err)
	}
	return s, nil
}

func (s *Server) Handler() http.Handler {
	m := http.NewServeMux()

	// public
	m.HandleFunc("GET /api/state", s.handleState)
	m.HandleFunc("GET /api/health", s.handleHealth)
	m.HandleFunc("GET /api/icon/{name}", s.handleIconFile)
	m.HandleFunc("POST /api/auth/setup", s.handleSetup)
	m.HandleFunc("POST /api/auth/login", s.handleLogin)
	m.HandleFunc("POST /api/auth/logout", s.handleLogout)
	m.HandleFunc("GET /api/auth/oidc/start", s.handleOIDCStart)
	m.HandleFunc("GET "+oidcCallbackPath, s.handleOIDCCallback)
	m.HandleFunc("GET /api/widgets/host", s.handleHost)
	m.HandleFunc("GET /api/weather", s.handleWeather)
	m.HandleFunc("GET /api/widgets/plugin/{id}", s.handleWidgetData)
	m.HandleFunc("GET /api/widgets/plugin/{id}/ui", s.handleWidgetUI)
	m.HandleFunc("GET /api/widgets/plugin/{id}/notes", s.handleReleaseNotes)
	m.HandleFunc("GET /api/widgets/plugin/{id}/img/{hash}", s.handleWidgetImage)
	m.HandleFunc("GET /api/icons", s.handleIcons)
	m.HandleFunc("GET /uploads/", s.handleUploads)

	// MCP clients, with an API token (see mcp.go)
	m.HandleFunc("/mcp", s.handleMCP)
	// nothing lives here; without this, OAuth discovery by MCP clients
	// would get the web app's index page
	m.HandleFunc("/.well-known/", func(w http.ResponseWriter, r *http.Request) { httpErr(w, http.StatusNotFound, "not found") })

	// signed in: each route needs a permission switch (perms.go); handlers
	// also check the page, group, app or widget itself (access.go)
	need := func(perm, p string, h http.HandlerFunc) { m.Handle(p, s.requirePerm(perm, h)) }
	a := func(p string, h http.HandlerFunc) { need(store.GroupOwner, p, h) } // the owner's alone
	// changes to the dashboard are recorded in the history (history.go);
	// risky ones take a restore point first
	rec := func(perm, p string, h http.HandlerFunc) { need(perm, p, s.recorded(h, "")) }
	risky := func(perm, p, reason string, h http.HandlerFunc) { need(perm, p, s.recorded(h, reason)) }
	dash := anyOf(PermEdit, PermOwnPages) // the shared dashboard, or one's own pages
	widgets := anyOf(PermEdit, PermOwnPages, PermPlugins)
	media := anyOf(PermEdit, PermOwnPages, PermSystem)

	// everyone signed in
	need("", "POST /api/auth/password", s.handlePassword)
	need("", "PUT /api/profile", s.handleProfile)
	need("", "POST /api/report", s.handleReport)
	need("", "POST /api/widgets/plugin/{id}/viewed", s.handleReleasesViewed) // per user, not a dashboard change
	need(anyOf(PermOwnPages, PermEdit), "GET /api/share", s.handleShareTargets)

	// the shared look
	need(anyOf(PermEdit, PermSystem), "GET /api/settings", s.handleGetSettings)
	rec(anyOf(PermEdit, PermSystem), "PUT /api/settings", s.handlePutSettings)
	need(PermEdit, "GET /api/theme", s.handleThemeExport)
	need(PermEdit, "POST /api/theme/check", s.handleThemeCheck)
	rec(PermEdit, "POST /api/theme", s.handleThemeApply)

	// pages, groups and apps (the handlers check which page)
	rec(dash, "POST /api/pages", s.handleCreatePage)
	rec(dash, "PUT /api/pages/order", s.handlePageOrder)
	rec(dash, "PUT /api/pages/{id}", s.pageGate("page", s.handleUpdatePage))
	risky(anyOf(PermEdit, PermOwnPages, PermSystem), "DELETE /api/pages/{id}", "Before deleting a page", s.handleDeletePage)
	rec(dash, "POST /api/pages/{id}/duplicate", s.handleDuplicatePage)
	rec(dash, "POST /api/pages/{id}/phone", s.pageGate("page", s.handleCreatePhone))
	rec(dash, "PUT /api/pages/{id}/arrange", s.pageGate("page", s.handleArrange))
	rec(dash, "POST /api/groups", s.handleCreateGroup)
	rec(dash, "PUT /api/groups/{id}", s.pageGate("group", s.handleRenameGroup))
	rec(dash, "DELETE /api/groups/{id}", s.pageGate("group", s.handleDeleteGroup))
	rec(dash, "POST /api/tiles", s.handleCreateTile)
	rec(dash, "PUT /api/tiles/{id}", s.pageGate("tile", s.handleUpdateTile))
	rec(dash, "DELETE /api/tiles/{id}", s.pageGate("tile", s.handleDeleteTile))
	rec(dash, "PUT /api/tiles/{id}/size", s.pageGate("tile", s.handleTileSize))
	rec(dash, "PUT /api/order", s.handleOrder)

	// widgets (the handlers check which one)
	need(widgets, "GET /api/plugins", s.handlePluginsList)
	rec(widgets, "POST /api/plugins/widgets", s.handleWidgetCreate)
	rec(widgets, "PUT /api/plugins/widgets/order", s.handleWidgetOrder)
	rec(widgets, "PUT /api/plugins/widgets/{id}", s.handleWidgetUpdate)
	rec(anyOf(PermEdit, PermOwnPages, PermPlugins, PermSystem), "DELETE /api/plugins/widgets/{id}", s.handleWidgetDelete)
	need(widgets, "POST /api/plugins/test", s.handleWidgetTest)
	need(anyOf(PermEdit, PermPlugins), "POST /api/widgets/plugin/{id}/refresh", s.handleReleasesRefresh)
	rec(PermPlugins, "POST /api/releases/merge", s.handleReleasesMerge)

	// pictures: wallpapers, icons, avatars
	need(media, "POST /api/upload", s.handleUpload)
	need(media, "GET /api/uploads", s.handleUploadList)
	need(anyOf(PermEdit, PermSystem), "DELETE /api/uploads/{name}", s.handleUploadDelete)
	need(anyOf(PermEdit, PermSystem), "POST /api/uploads/{name}/mute", s.handleUploadMute)

	// history: everyone with pages sees their own changes; System sees all
	need(anyOf(PermEdit, PermOwnPages, PermSystem), "GET /api/history", s.handleHistory)
	need(anyOf(PermEdit, PermOwnPages, PermSystem), "POST /api/history/{id}/undo", s.handleUndo)
	need(PermSystem, "POST /api/history/points", s.handleSaveRestorePoint)
	need(PermSystem, "POST /api/history/points/{id}/restore", s.handleRestorePoint)

	// plugins
	need(PermPlugins, "POST /api/widgets/plugin/{id}/action", s.handleWidgetAction)
	need(PermPlugins, "GET /api/plugins/catalog", s.handlePluginCatalog)
	need(PermPlugins, "PUT /api/plugins/repos", s.handlePluginRepos)
	need(PermPlugins, "POST /api/plugins", s.handlePluginInstall)
	rec(PermPlugins, "DELETE /api/plugins/{id}", s.handlePluginUninstall)
	need(PermPlugins, "GET /api/suggestions", s.handleSuggestions)
	need(PermPlugins, "POST /api/suggestions/dismiss", s.handleDismiss)
	need(PermPlugins, "DELETE /api/suggestions/dismissed", s.handleRestoreAll)
	need(PermPlugins, "POST /api/plugins/widgets/{id}/dismiss", s.handleSuggestionDismiss)
	need(PermPlugins, "DELETE /api/plugins/widgets/{id}/dismissed", s.handleSuggestionRestore)

	// connections: services widgets share (connections.go)
	need(PermPlugins, "GET /api/connections", s.handleConnections)
	rec(PermPlugins, "POST /api/connections", s.handleConnectionCreate)
	rec(PermPlugins, "PUT /api/connections/{id}", s.handleConnectionUpdate)
	rec(PermPlugins, "DELETE /api/connections/{id}", s.handleConnectionDelete)
	need(PermPlugins, "POST /api/connections/test", s.handleConnectionTest)

	// containers
	need(anyOf(PermContainers, PermSystem), "GET /api/docker", s.handleDockerList)
	need(PermContainers, "POST /api/docker/{ep}/{id}/{action}", s.handleDockerAction)
	need(PermSystem, "GET /api/docker/suggestions", s.handleDockerSuggest)
	need(PermSystem, "POST /api/test/docker", s.handleTestDocker)

	// users and groups (owner protection and no escalation: users.go, perms.go)
	need(PermUsers, "GET /api/users", s.handleUsers)
	need(PermUsers, "POST /api/users", s.handleUserCreate)
	need(PermUsers, "PUT /api/users/{id}", s.handleUserUpdate)
	need(PermUsers, "DELETE /api/users/{id}", s.handleUserDelete)
	a("POST /api/users/{id}/owner", s.handleOwnerTransfer)
	need(PermUsers, "GET /api/usergroups", s.handleGroups)
	need(PermUsers, "POST /api/usergroups", s.handleGroupSave)
	need(PermUsers, "PUT /api/usergroups/{id}", s.handleGroupSave)
	need(PermUsers, "DELETE /api/usergroups/{id}", s.handleGroupDelete)
	// sign-in settings decide who becomes whom: the owner's alone
	a("GET /api/signin", s.handleSignInGet)
	a("PUT /api/signin", s.handleSignInPut)

	// API tokens: a user's own (tokens.go), never more than that user may do
	need(PermTokens, "GET /api/tokens", s.handleTokenList)
	need(PermTokens, "POST /api/tokens", s.handleTokenCreate)
	need(PermTokens, "PUT /api/tokens/{id}", s.handleTokenUpdate)
	need(PermTokens, "DELETE /api/tokens/{id}", s.handleTokenDelete)
	need(PermSystem, "GET /api/actions", s.handleActionList)
	need(PermSystem, "POST /api/actions/{id}/{decision}", s.handleActionDecide)

	// the system
	need(PermSystem, "GET /api/weather/places", s.handleWeatherPlaces)
	risky(PermSystem, "POST /api/import/homepage", "Before importing a homepage config", s.handleImportHomepage)
	need(PermSystem, "GET /api/export", s.handleExport)
	need(PermSystem, "GET /api/diagnostics", s.handleDiagnostics)
	need(PermSystem, "GET /api/tasks", s.handleTasks)
	need(PermSystem, "POST /api/tasks/{id}/run", s.handleTaskRun)
	need(PermSystem, "GET /api/logs", s.handleLogs)
	need(PermSystem, "GET /api/about", s.handleAbout)
	risky(PermSystem, "POST /api/import/backup", "Before restoring a backup", s.handleImportBackup)
	need(PermSystem, "GET /api/scan", s.handleScanStatus)
	need(PermSystem, "POST /api/scan", s.handleScanStart)
	need(PermSystem, "GET /api/update", s.handleUpdateStatus)
	need(PermSystem, "POST /api/update", s.handleUpdate)
	need(PermSystem, "GET /api/notifications", s.handleNotifications)
	need(PermSystem, "GET /api/notifications/log", s.handleNotificationLog)
	need(PermSystem, "POST /api/notifications/read", s.handleNotificationsRead)
	need(PermSystem, "POST /api/notifications/{id}/done", s.handleNotificationDone)
	need(PermSystem, "DELETE /api/notifications", s.handleNotificationsClear)
	need(PermSystem, "POST /api/notifications/test", s.handleNotifyTest)

	m.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { httpErr(w, http.StatusNotFound, "not found") })
	m.HandleFunc("GET /manifest.webmanifest", s.handleManifest)
	m.HandleFunc("/", s.handleStatic)
	return securityHeaders(m)
}

// ---------- helpers ----------

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func httpErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func readJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	return dec.Decode(v)
}

func pathID(r *http.Request) (int64, error) {
	return strconv.ParseInt(r.PathValue("id"), 10, 64)
}

func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		h.ServeHTTP(w, r)
	})
}

// ---------- state & settings ----------

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	groups, err := s.store.Layout(ctx)
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	pages, err := s.store.Pages(ctx)
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	st := s.loadSettings(ctx)
	me, authed := s.identify(r)
	var who *identity
	if authed {
		who = &me
	}
	pluginAdmin := authed && me.can(PermPlugins)
	ps := s.loadPlugins(ctx)
	v := s.viewFor(ctx, who, st, ps, pages, groups)

	// visitors get only what they may see
	visPages := []store.Page{}
	for _, p := range pages {
		if v.page(p.ID) {
			visPages = append(visPages, p)
		}
	}
	visGroups := []store.Group{}
	for _, g := range groups {
		if !v.page(g.PageID) {
			continue
		}
		// the health check address often names a LAN host: only for those
		// who may change the app
		hideCheck := !s.editsPageOf(pages, who, g.PageID)
		tiles := []store.Tile{}
		for _, t := range g.Tiles {
			if v.tile(t.ID) {
				if hideCheck {
					t.StatusURL = ""
				}
				tiles = append(tiles, t)
			}
		}
		g.Tiles = tiles
		visGroups = append(visGroups, g)
	}
	// phone versions name only the items the caller sees
	if !v.all {
		for i, p := range visPages {
			if p.Arrange != nil {
				a := store.CleanArrangement(visGroups, p.PhoneOf, *p.Arrange)
				visPages[i].Arrange = &a
			}
		}
	}
	// names of the users whose own pages the caller sees (their display
	// name if they set one), so the page bar can say whose page it is
	owners := map[int64]string{}
	for _, p := range visPages {
		if p.Owner != 0 && authed && p.Owner != me.ID {
			if u, err := s.store.UserByID(ctx, p.Owner); err == nil {
				owners[p.Owner] = cmp.Or(u.DisplayName, u.Name)
			}
		}
	}
	widgets := s.visibleWidgets(ps, v, pluginAdmin)
	placed := []string{}
	for ref := range v.placed {
		if v.widget(ref) {
			placed = append(placed, ref)
		}
	}
	sort.Strings(placed)
	writeJSON(w, http.StatusOK, map[string]any{
		"pages":       visPages,
		"owners":      owners,
		"groups":      visGroups,
		"settings":    st.public(),
		"widgets":     widgets,
		"placed":      placed, // widgets in a group, so not in the side column
		"hostVisible": st.Widgets.Host && v.widget("host"),
		"authed":      authed,
		"user":        stateUser(me, authed, s.loadSignIn(ctx)),
		"suggests":    pluginAdmin && s.pluginSuggests(r.Context(), ps),
		"sso":         ssoButton(s.loadSignIn(ctx)),
		"needsSetup":  !s.authConfigured(r.Context()),
		"dockerEndpoints": func() []map[string]string {
			out := []map[string]string{}
			if !authed {
				return out // visitors have no Docker panel
			}
			for _, d := range st.Docker {
				out = append(out, map[string]string{"id": d.ID, "name": d.Name})
			}
			return out
		}(),
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	res := s.pinger.Results()
	vis := s.visitorView(r)
	// An error names the address that was checked ("dial tcp 192.168.1.x:
	// 8080: ..."). For apps with their own health check address, only those
	// who may change the app see it; the others get up/down without it.
	hidden := s.hiddenCheckAddrs(r)
	out := make(map[string]health.Result, len(res))
	for id, v := range res {
		if vis.tile(id) {
			if hidden[id] && v.Error != "" {
				v.Error = "no answer"
			}
			out[strconv.FormatInt(id, 10)] = v
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// editsPageOf: who (nil: a visitor) may change the apps on the page.
func (s *Server) editsPageOf(pages []store.Page, who *identity, pageID int64) bool {
	if who == nil {
		return false
	}
	if who.seesAll() {
		return true
	}
	for _, p := range pages {
		if p.ID == pageID {
			return who.editsPage(p)
		}
	}
	return false
}

// hiddenCheckAddrs: apps whose health check address the caller may not see.
func (s *Server) hiddenCheckAddrs(r *http.Request) map[int64]bool {
	ctx := r.Context()
	var who *identity
	if id, ok := s.identify(r); ok {
		if id.seesAll() {
			return nil
		}
		who = &id
	}
	pages, err := s.store.Pages(ctx)
	if err != nil {
		return nil
	}
	groups, err := s.store.Layout(ctx)
	if err != nil {
		return nil
	}
	out := map[int64]bool{}
	for _, g := range groups {
		if s.editsPageOf(pages, who, g.PageID) {
			continue
		}
		for _, t := range g.Tiles {
			if t.StatusURL != "" {
				out[t.ID] = true
			}
		}
	}
	return out
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	st := s.loadSettings(r.Context())
	if !canCtx(r.Context(), PermSystem) {
		writeJSON(w, http.StatusOK, editorSettings(st))
		return
	}
	writeJSON(w, http.StatusOK, st.admin())
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var st Settings
	if err := readJSON(r, &st); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := cleanTileCSS(st.Appearance.TileCSS); err != nil {
		httpErr(w, http.StatusBadRequest, "tile style: "+err.Error())
		return
	}
	prev := s.loadSettings(r.Context())
	if !canCtx(r.Context(), PermSystem) {
		// without System: the title and the appearance only
		title, look := st.Title, st.Appearance
		st = prev
		st.Title, st.Appearance = title, look
	}
	st.normalize(prev)
	if err := s.store.SetJSON(r.Context(), "settings", st); err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.mu.Lock()
	s.docker = map[string]*docker.Client{}
	s.mu.Unlock()
	if !canCtx(r.Context(), PermSystem) {
		writeJSON(w, http.StatusOK, editorSettings(st))
		return
	}
	writeJSON(w, http.StatusOK, st.admin())
}

// ---------- groups & tiles ----------

func (s *Server) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name   string `json:"name"`
		PageID int64  `json:"pageId"`
	}
	if err := readJSON(r, &body); err != nil || strings.TrimSpace(body.Name) == "" {
		httpErr(w, http.StatusBadRequest, "name required")
		return
	}
	pageID, ok := s.pageOrHome(r.Context(), body.PageID)
	if !ok || !s.mayEditPage(r.Context(), pageID) {
		httpErr(w, http.StatusNotFound, errNoPage)
		return
	}
	g, err := s.store.CreateGroup(r.Context(), pageID, strings.TrimSpace(body.Name))
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, g)
}

func (s *Server) handleRenameGroup(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	var body struct {
		Name   string
		Layout *string `json:"layout"`
	}
	if err != nil || readJSON(r, &body) != nil || strings.TrimSpace(body.Name) == "" && body.Layout == nil {
		httpErr(w, http.StatusBadRequest, "name required")
		return
	}
	if body.Layout != nil {
		if !store.GroupLayout(*body.Layout) {
			httpErr(w, http.StatusBadRequest, "layout is tiles (\"\"), list or compact")
			return
		}
		if err := s.store.SetGroupLayout(r.Context(), id, *body.Layout); err != nil || strings.TrimSpace(body.Name) == "" {
			s.storeResult(w, err)
			return
		}
	}
	s.storeResult(w, s.store.RenameGroup(r.Context(), id, strings.TrimSpace(body.Name)))
}

func (s *Server) handleDeleteGroup(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpErr(w, http.StatusBadRequest, "bad id")
		return
	}
	s.storeResult(w, s.store.DeleteGroup(r.Context(), id))
	s.pinger.Kick()
}

var (
	sizeRe   = regexp.MustCompile(`^([1-4])x([1-4])$`)
	widgetRe = regexp.MustCompile(`^(host|pulse|plugin:[a-z0-9-]{1,40})$`)
)

// validSize normalizes a grid size: "" or "WxH" with 1-4 cells each way.
func validSize(size string) (string, error) {
	size = strings.TrimSpace(size)
	if size == "" || size == "1x1" {
		return "", nil
	}
	if !sizeRe.MatchString(size) {
		return "", fmt.Errorf("size must look like 2x1 (1 to 4 cells each way): %q", size)
	}
	return size, nil
}

func validTile(t *store.Tile) error {
	t.Name = strings.TrimSpace(t.Name)
	t.URL = strings.TrimSpace(t.URL)
	t.StatusURL = strings.TrimSpace(t.StatusURL)
	t.Widget = strings.TrimSpace(t.Widget)
	var err error
	if t.Size, err = validSize(t.Size); err != nil {
		return err
	}
	if t.Widget != "" {
		// a widget placed in a group: it has no link of its own
		if !widgetRe.MatchString(t.Widget) {
			return fmt.Errorf("unknown widget %q", t.Widget)
		}
		t.URL, t.StatusURL, t.Ping, t.Icon, t.Description, t.HideDown, t.CSS = "", "", false, "", "", false, ""
		return nil
	}
	if t.CSS, err = cleanTileCSS(t.CSS); err != nil {
		return err
	}
	if !t.Ping {
		t.HideDown = false // nothing tells it's down
	}
	if t.Name == "" {
		return errors.New("name required")
	}
	for _, u := range []string{t.URL, t.StatusURL} {
		if u != "" && !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			return fmt.Errorf("URL must start with http:// or https://: %s", u)
		}
	}
	return nil
}

func (s *Server) handleCreateTile(w http.ResponseWriter, r *http.Request) {
	var t store.Tile
	if err := readJSON(r, &t); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := validTile(&t); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if code, msg := s.tileRights(r.Context(), t); code != 0 {
		httpErr(w, code, msg)
		return
	}
	t, err := s.store.CreateTile(r.Context(), t)
	if err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.pinger.Kick()
	writeJSON(w, http.StatusCreated, t)
}

func (s *Server) handleUpdateTile(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	var t store.Tile
	if err != nil || readJSON(r, &t) != nil {
		httpErr(w, http.StatusBadRequest, "bad request")
		return
	}
	t.ID = id
	if err := validTile(&t); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if code, msg := s.tileRights(r.Context(), t); code != 0 {
		httpErr(w, code, msg)
		return
	}
	s.storeResult(w, s.store.UpdateTile(r.Context(), t))
	s.pinger.Kick()
}

func (s *Server) handleTileSize(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	var body struct {
		Size string `json:"size"`
	}
	if err != nil || readJSON(r, &body) != nil {
		httpErr(w, http.StatusBadRequest, "bad request")
		return
	}
	size, err := validSize(body.Size)
	if err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.storeResult(w, s.store.SetTileSize(r.Context(), id, size))
}

func (s *Server) handleDeleteTile(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpErr(w, http.StatusBadRequest, "bad id")
		return
	}
	s.storeResult(w, s.store.DeleteTile(r.Context(), id))
}

func (s *Server) handleOrder(w http.ResponseWriter, r *http.Request) {
	var o store.LayoutOrder
	if err := readJSON(r, &o); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	// every group named, and every app moved, must be on a page this user may change
	for _, g := range o {
		if !s.mayEditGroup(r.Context(), g.GroupID) {
			httpErr(w, http.StatusNotFound, "group not found, or not yours to change")
			return
		}
		for _, id := range g.TileIDs {
			if !s.mayEditTile(r.Context(), id) {
				httpErr(w, http.StatusNotFound, "app not found, or not yours to change")
				return
			}
		}
	}
	s.storeResult(w, s.store.SetOrder(r.Context(), o))
}

// tileRights: the group the app goes into is on a page the user may
// change, and they may place the widget there. A status and message when not.
func (s *Server) tileRights(ctx context.Context, t store.Tile) (int, string) {
	pageID, ok := s.groupPage(ctx, t.GroupID)
	if !ok || !s.mayEditPage(ctx, pageID) {
		return http.StatusNotFound, "group not found, or not yours to change"
	}
	if !s.mayPlaceWidget(ctx, t.Widget, pageID) {
		return http.StatusForbidden, "you can't place that widget here"
	}
	return 0, ""
}

func (s *Server) storeResult(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		httpErr(w, http.StatusNotFound, "not found")
	case err != nil:
		httpErr(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

// ---------- uploads ----------

var allowedUpload = map[string]string{
	"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp", "image/gif": ".gif",
	"image/svg+xml": ".svg", "image/avif": ".avif",
}

// Video wallpapers only (POST /api/upload?kind=wallpaper).
var allowedVideo = map[string]string{
	"video/mp4": ".mp4", "video/webm": ".webm", "video/quicktime": ".mov",
}

// sniffUpload detects the real type from the first bytes (never trusting the client).
func sniffUpload(head []byte, filename string) string {
	ctype := http.DetectContentType(head)
	if strings.HasSuffix(strings.ToLower(filename), ".svg") && (ctype == "text/xml; charset=utf-8" || strings.HasPrefix(ctype, "text/plain")) {
		ctype = "image/svg+xml"
	}
	// ISO base media files: Go only recognises some mp4 brands.
	if len(head) >= 12 && string(head[4:8]) == "ftyp" {
		switch brand := string(head[8:12]); {
		case brand == "qt  ":
			ctype = "video/quicktime"
		case strings.HasPrefix(brand, "avif") || strings.HasPrefix(brand, "avis"):
			ctype = "image/avif"
		case strings.HasPrefix(brand, "mp4") || strings.HasPrefix(brand, "iso") || brand == "M4V " || brand == "avc1" || brand == "dash":
			ctype = "video/mp4"
		}
	}
	ctype, _, _ = mime.ParseMediaType(ctype)
	return ctype
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	wallpaper := r.URL.Query().Get("kind") == "wallpaper"
	limit := int64(maxUpload)
	if wallpaper {
		limit = maxVideoUpload
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit+1<<20) // + multipart overhead
	mr, err := r.MultipartReader()
	if err != nil {
		httpErr(w, http.StatusBadRequest, "multipart form with a file required")
		return
	}
	var part *multipart.Part
	for {
		p, err := mr.NextPart()
		if err != nil {
			httpErr(w, http.StatusBadRequest, "file required")
			return
		}
		if p.FormName() == "file" {
			part = p
			break
		}
		p.Close()
	}
	defer part.Close()

	head := make([]byte, 512)
	n, _ := io.ReadFull(part, head)
	head = head[:n]
	ctype := sniffUpload(head, part.FileName())
	ext, ok := allowedUpload[ctype]
	lim := int64(maxUpload)
	if !ok && wallpaper {
		if ext, ok = allowedVideo[ctype]; ok {
			lim = maxVideoUpload
		}
	}
	if !ok {
		msg := "only png, jpg, webp, gif, avif or svg images"
		if wallpaper {
			msg = "only images (png, jpg, webp, gif, avif, svg) or videos (mp4, webm, mov)"
		}
		httpErr(w, http.StatusBadRequest, msg)
		return
	}

	name := randomName() + ext
	path := filepath.Join(s.uploadDir, name)
	out, err := os.Create(path)
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	_, err = out.Write(head)
	var copied int64
	if err == nil {
		copied, err = io.Copy(out, io.LimitReader(part, lim-int64(len(head))+1))
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && int64(len(head))+copied > lim {
		err = fmt.Errorf("file too large (lim %d MB)", lim>>20)
	}
	if err != nil {
		os.Remove(path)
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			err = fmt.Errorf("file too large (lim %d MB)", lim>>20)
		}
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if ext == ".mp4" || ext == ".mov" {
		s.muteVideo(name) // so browsers don't list the wallpaper as playing media
	}
	writeJSON(w, http.StatusCreated, map[string]string{"url": "/uploads/" + name})
}

func randomName() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Server) handleUploads(w http.ResponseWriter, r *http.Request) {
	name := filepath.Base(r.URL.Path)
	if name == "." || name == "/" || strings.HasPrefix(name, ".") {
		http.NotFound(w, r)
		return
	}
	// SVGs can carry scripts; sandbox them when opened directly.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	// Not in Go's built-in table (and minimal images have no /etc/mime.types).
	for ct, ext := range allowedVideo {
		if strings.HasSuffix(name, ext) {
			w.Header().Set("Content-Type", ct)
		}
	}
	http.ServeFile(w, r, filepath.Join(s.uploadDir, name)) // supports Range, needed for video
}

// ---------- import / export ----------

func (s *Server) handleImportHomepage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Services  string `json:"services"`
		Bookmarks string `json:"bookmarks"`
		PageID    int64  `json:"pageId"`
	}
	if err := readJSON(r, &body); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var groups []store.Group
	if strings.TrimSpace(body.Services) != "" {
		g, err := importer.Services([]byte(body.Services))
		if err != nil {
			httpErr(w, http.StatusBadRequest, err.Error())
			return
		}
		groups = append(groups, g...)
	}
	if strings.TrimSpace(body.Bookmarks) != "" {
		g, err := importer.Bookmarks([]byte(body.Bookmarks))
		if err != nil {
			httpErr(w, http.StatusBadRequest, err.Error())
			return
		}
		groups = append(groups, g...)
	}
	pageID, ok := s.pageOrHome(r.Context(), body.PageID)
	if !ok {
		httpErr(w, http.StatusBadRequest, "page not found")
		return
	}
	added, err := s.store.AppendGroups(r.Context(), pageID, groups)
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.pinger.Kick()
	writeJSON(w, http.StatusOK, map[string]int{"groups": len(groups), "tiles": added})
}

type backup struct {
	Version  int           `json:"version"`
	Exported time.Time     `json:"exported"`
	Pages    []store.Page  `json:"pages,omitempty"` // CasaDash 0.7 and newer
	Groups   []store.Group `json:"groups"`
	Settings Settings      `json:"settings"`
	Plugins  *pluginState  `json:"plugins,omitempty"` // without secrets
	// Users and their groups (0.19 and newer): names, groups and profiles,
	// never password hashes, sessions or API tokens.
	Users      []backupUser        `json:"users,omitempty"`
	UserGroups []store.CustomGroup `json:"userGroups,omitempty"`
}

type backupUser struct {
	ID          int64  `json:"id"` // as pages and widgets refer to them in this file
	Name        string `json:"name"`
	Group       string `json:"group"`
	DisplayName string `json:"displayName,omitempty"`
	Avatar      string `json:"avatar,omitempty"`
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	groups, err := s.store.Layout(r.Context())
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	st := s.loadSettings(r.Context())
	st.Pulse = nil // migrated to the Pulse plugin; never export its token
	for i := range st.Docker {
		st.Docker[i].Token = ""
	}
	st.Notify = st.Notify.stripped()
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="casadash-%s.json"`, time.Now().Format("2006-01-02")))
	ps := s.stripSecrets(s.loadPlugins(r.Context()))
	pages, err := s.store.Pages(r.Context())
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	b := backup{Version: 1, Exported: time.Now(), Pages: pages, Groups: groups, Settings: st, Plugins: &ps}
	us, _ := s.store.Users(r.Context())
	for _, u := range us {
		b.Users = append(b.Users, backupUser{ID: u.ID, Name: u.Name, Group: u.Group, DisplayName: u.DisplayName, Avatar: u.Avatar})
	}
	b.UserGroups, _ = s.store.CustomGroups(r.Context())
	writeJSON(w, http.StatusOK, b)
}

func (s *Server) handleImportBackup(w http.ResponseWriter, r *http.Request) {
	var b backup
	r.Body = http.MaxBytesReader(w, r.Body, 5<<20)
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Version != 1 {
		httpErr(w, http.StatusBadRequest, "not a CasaDash backup file")
		return
	}
	for gi := range b.Groups {
		for ti := range b.Groups[gi].Tiles {
			if err := validTile(&b.Groups[gi].Tiles[ti]); err != nil {
				httpErr(w, http.StatusBadRequest, err.Error())
				return
			}
		}
	}
	for i := range b.Pages {
		b.Pages[i].Look = cleanLook(b.Pages[i].Look)
		if b.Pages[i].Name = clip(b.Pages[i].Name, 40); b.Pages[i].Name == "" {
			b.Pages[i].Name = "Page"
		}
		// phone versions: only sizes a grid item can have
		if a := b.Pages[i].Arrange; a != nil {
			for k, v := range a.Sizes {
				if size, err := validSize(v); err != nil {
					delete(a.Sizes, k)
				} else if size == "" {
					a.Sizes[k] = "1x1"
				}
			}
		}
	}
	// users first: pages and widgets refer to them
	ids, err := s.importUsers(r, b)
	if err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	for i := range b.Pages {
		b.Pages[i].Owner = ids[b.Pages[i].Owner] // unknown users: the shared dashboard
		b.Pages[i].Shared, _ = s.cleanShared(r.Context(), remapShares(b.Pages[i].Shared, ids))
	}
	if b.Plugins != nil {
		for i := range b.Plugins.Widgets {
			b.Plugins.Widgets[i].Owner = ids[b.Plugins.Widgets[i].Owner]
		}
	}
	if err := s.store.ReplaceLayout(r.Context(), b.Pages, b.Groups); err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	prev := s.loadSettings(r.Context())
	// a backup from before the Pulse plugin: its widget is moved below
	legacyPulse, legacyPulseOn := b.Settings.Pulse, b.Settings.Widgets.Pulse
	for i := range b.Settings.Docker {
		b.Settings.Docker[i].Token = tokenMask
	}
	for i := range b.Settings.Notify.Dests { // backups have no addresses: keep the stored ones
		b.Settings.Notify.Dests[i].URL, b.Settings.Notify.Dests[i].Token = tokenMask, tokenMask
	}
	b.Settings.normalize(prev)
	b.Settings.Pulse, b.Settings.Widgets.Pulse = legacyPulse, legacyPulseOn
	if b.Settings.Pulse != nil {
		b.Settings.Pulse.Token = "" // backups have none
	}
	_ = s.store.SetJSON(r.Context(), "settings", b.Settings)
	if b.Plugins != nil {
		// keep the secrets of widgets that still exist (backups have none)
		cur := s.loadPlugins(r.Context())
		prev := map[string]map[string]any{}
		for _, wd := range cur.Widgets {
			prev[wd.ID] = s.effective(cur, wd) // with its connection's secrets
		}
		s.restoreConnections(b.Plugins, cur)
		for i, wd := range b.Plugins.Widgets {
			if wd.Connection != "" {
				continue // its secrets are in the connection
			}
			if m := s.manifestFor(*b.Plugins, wd.Plugin); m != nil {
				for _, f := range m.Settings {
					if f.Type == "secret" && prev[wd.ID][f.Key] != nil {
						if b.Plugins.Widgets[i].Settings == nil {
							b.Plugins.Widgets[i].Settings = map[string]any{}
						}
						b.Plugins.Widgets[i].Settings[f.Key] = prev[wd.ID][f.Key]
					}
				}
			}
		}
		if b.Plugins.Installed == nil {
			b.Plugins.Installed = []installedPlugin{}
		}
		if b.Plugins.Widgets == nil {
			b.Plugins.Widgets = []pluginWidget{}
		}
		_ = s.savePlugins(r.Context(), *b.Plugins)
		s.plugEng.Forget("")
	}
	if err := s.migrate(r.Context()); err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.mu.Lock()
	s.docker = map[string]*docker.Client{}
	s.mu.Unlock()
	s.pinger.Kick()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- static SPA ----------

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/")
	if p == "" {
		p = "index.html"
	}
	if _, err := fs.Stat(s.web, p); err != nil {
		p = "index.html" // SPA fallback
		if _, err := fs.Stat(s.web, p); err != nil {
			http.Error(w, "CasaDash frontend is not built: run `npm run build` in web/ and rebuild.", http.StatusServiceUnavailable)
			return
		}
	}
	if strings.HasPrefix(p, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	http.ServeFileFS(w, r, s.web, p)
}

// importUsers brings back a backup's custom groups and users, and maps the
// backup's user ids to this install's. It never changes who the owner is or
// their password: the backup's owner is this install's owner. Users that
// don't exist here are made without a password (the admin gives them one,
// or they sign in with single sign-on); existing ones keep theirs. Nobody
// gets a group the importing admin couldn't give.
func (s *Server) importUsers(r *http.Request, b backup) (map[int64]int64, error) {
	ctx := r.Context()
	me, signed := userFrom(ctx)
	ids := map[int64]int64{0: 0}
	for _, g := range b.UserGroups {
		perms, err := cleanPerms(g.Perms)
		if err != nil || isPreset(g.ID) || !strings.HasPrefix(g.ID, "g") || len(g.ID) > 20 {
			continue
		}
		if signed && !me.isOwner() && !subset(perms, me.Perms) {
			continue
		}
		g.Perms, g.Name = perms, clip(strings.TrimSpace(g.Name), 40)
		if g.Name == "" {
			continue
		}
		if _, err := s.store.SaveCustomGroup(ctx, g); errors.Is(err, store.ErrNotFound) {
			_ = s.store.InsertCustomGroup(ctx, g)
		}
	}
	owner, err := s.store.Owner(ctx)
	if err != nil {
		return nil, errors.New("set up CasaDash before restoring a backup")
	}
	for _, bu := range b.Users {
		if bu.Group == store.GroupOwner {
			ids[bu.ID] = owner.ID
			continue
		}
		name, err := cleanUserName(bu.Name)
		if err != nil {
			continue
		}
		group := bu.Group
		if !s.groupExists(ctx, group) || signed && !s.mayAssign(ctx, me, group) {
			group = store.GroupUser
		}
		avatar := bu.Avatar
		if avatar != "" && !(strings.HasPrefix(avatar, "/uploads/") && uploadName.MatchString(strings.TrimPrefix(avatar, "/uploads/")) && !videoExt(avatar)) {
			avatar = ""
		}
		u, err := s.store.UserByName(ctx, name)
		switch {
		case err == nil && u.Group == store.GroupOwner:
			// the owner here has the name of a user in the backup: keep the owner
		case err == nil:
			if !signed || s.mayManage(ctx, me, u) {
				u.Group, u.DisplayName, u.Avatar = group, clip(bu.DisplayName, 40), avatar
				_ = s.store.UpdateUser(ctx, u)
			}
		default:
			u, err = s.store.CreateUser(ctx, store.User{Name: name, Group: group, DisplayName: clip(bu.DisplayName, 40), Avatar: avatar})
			if err != nil {
				continue
			}
		}
		ids[bu.ID] = u.ID
	}
	return ids, nil
}

// remapShares rewrites "u:<backup id>" to this install's ids.
func remapShares(sh []string, ids map[int64]int64) []string {
	out := []string{}
	for _, x := range sh {
		if strings.HasPrefix(x, "u:") {
			old, err := strconv.ParseInt(strings.TrimPrefix(x, "u:"), 10, 64)
			if err != nil || ids[old] == 0 {
				continue
			}
			x = "u:" + strconv.FormatInt(ids[old], 10)
		}
		out = append(out, x)
	}
	return out
}
