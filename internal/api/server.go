// Package api is the CasaDash HTTP API and static file server.
package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/robogrikis/casadash/internal/plugins"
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
	"golang.org/x/crypto/bcrypt"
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
	store     *store.Store
	pinger    *health.Pinger
	host      *hoststats.Collector
	uploadDir string
	web       fs.FS
	secure    bool // set Secure on cookies

	mu     sync.Mutex
	docker map[string]*docker.Client

	// widgetMu serialises saves of plugin state and dismissed suggestions
	widgetMu sync.Mutex

	icons      iconCache
	iconFiles  iconFiles
	iconClient *http.Client // fetches icon files (tests replace it)

	natives     []plugins.Package // compiled into CasaDash
	legacy      []plugins.Package // Light plugins that shipped inside CasaDash up to 0.7
	starter     bool              // fresh install: add the release notes feed
	plugEng     *plugins.Engine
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
		plugEng: plugins.NewEngine("CasaDash/" + o.Version + " (+https://github.com/robogrikis/casadash)"),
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
	m.HandleFunc("GET /api/widgets/host", s.handleHost)
	m.HandleFunc("GET /api/weather", s.handleWeather)
	m.HandleFunc("GET /api/widgets/plugin/{id}", s.handleWidgetData)
	m.HandleFunc("GET /api/widgets/plugin/{id}/ui", s.handleWidgetUI)
	m.HandleFunc("GET /api/icons", s.handleIcons)
	m.HandleFunc("GET /uploads/", s.handleUploads)

	// MCP clients, with an API token (see mcp.go)
	m.HandleFunc("/mcp", s.handleMCP)
	// nothing lives here; without this, OAuth discovery by MCP clients
	// would get the web app's index page
	m.HandleFunc("/.well-known/", func(w http.ResponseWriter, r *http.Request) { httpErr(w, http.StatusNotFound, "not found") })

	// admin
	a := func(p string, h http.HandlerFunc) { m.Handle(p, s.requireAuth(h)) }
	a("GET /api/settings", s.handleGetSettings)
	// changes to the dashboard are recorded in the history (history.go);
	// risky ones take a restore point first
	rec := func(p string, h http.HandlerFunc) { a(p, s.recorded(h, "")) }
	risky := func(p, reason string, h http.HandlerFunc) { a(p, s.recorded(h, reason)) }
	rec("PUT /api/settings", s.handlePutSettings)
	a("GET /api/theme", s.handleThemeExport)
	a("POST /api/theme/check", s.handleThemeCheck)
	rec("POST /api/theme", s.handleThemeApply)
	a("POST /api/auth/password", s.handlePassword)
	rec("POST /api/groups", s.handleCreateGroup)
	rec("PUT /api/groups/{id}", s.handleRenameGroup)
	rec("DELETE /api/groups/{id}", s.handleDeleteGroup)
	rec("POST /api/tiles", s.handleCreateTile)
	rec("PUT /api/tiles/{id}", s.handleUpdateTile)
	rec("DELETE /api/tiles/{id}", s.handleDeleteTile)
	rec("PUT /api/tiles/{id}/size", s.handleTileSize)
	a("POST /api/widgets/plugin/{id}/action", s.handleWidgetAction)
	a("GET /api/plugins/catalog", s.handlePluginCatalog)
	a("PUT /api/plugins/repos", s.handlePluginRepos)
	rec("PUT /api/order", s.handleOrder)
	a("POST /api/upload", s.handleUpload)
	a("GET /api/uploads", s.handleUploadList)
	a("DELETE /api/uploads/{name}", s.handleUploadDelete)
	a("POST /api/uploads/{name}/mute", s.handleUploadMute)
	a("GET /api/weather/places", s.handleWeatherPlaces)
	risky("POST /api/import/homepage", "Before importing a homepage config", s.handleImportHomepage)
	rec("POST /api/pages", s.handleCreatePage)
	rec("PUT /api/pages/order", s.handlePageOrder)
	rec("PUT /api/pages/{id}", s.handleUpdatePage)
	risky("DELETE /api/pages/{id}", "Before deleting a page", s.handleDeletePage)
	rec("POST /api/pages/{id}/duplicate", s.handleDuplicatePage)
	a("GET /api/export", s.handleExport)
	a("GET /api/diagnostics", s.handleDiagnostics)
	a("GET /api/about", s.handleAbout)
	risky("POST /api/import/backup", "Before restoring a backup", s.handleImportBackup)
	a("GET /api/docker", s.handleDockerList)
	a("POST /api/docker/{ep}/{id}/{action}", s.handleDockerAction)
	a("GET /api/docker/suggestions", s.handleDockerSuggest)
	a("GET /api/suggestions", s.handleSuggestions)
	a("POST /api/suggestions/dismiss", s.handleDismiss)
	a("DELETE /api/suggestions/dismissed", s.handleRestoreAll)
	a("POST /api/plugins/widgets/{id}/dismiss", s.handleSuggestionDismiss)
	a("DELETE /api/plugins/widgets/{id}/dismissed", s.handleSuggestionRestore)
	a("GET /api/plugins", s.handlePluginsList)
	a("POST /api/plugins", s.handlePluginInstall)
	rec("DELETE /api/plugins/{id}", s.handlePluginUninstall)
	rec("POST /api/plugins/widgets", s.handleWidgetCreate)
	rec("PUT /api/plugins/widgets/order", s.handleWidgetOrder)
	rec("PUT /api/plugins/widgets/{id}", s.handleWidgetUpdate)
	rec("DELETE /api/plugins/widgets/{id}", s.handleWidgetDelete)
	a("POST /api/plugins/test", s.handleWidgetTest)
	a("POST /api/test/docker", s.handleTestDocker)
	a("GET /api/tokens", s.handleTokenList)
	a("POST /api/tokens", s.handleTokenCreate)
	a("PUT /api/tokens/{id}", s.handleTokenUpdate)
	a("DELETE /api/tokens/{id}", s.handleTokenDelete)
	a("GET /api/scan", s.handleScanStatus)
	a("POST /api/scan", s.handleScanStart)
	a("GET /api/actions", s.handleActionList)
	a("POST /api/actions/{id}/{decision}", s.handleActionDecide)
	a("GET /api/update", s.handleUpdateStatus)
	a("POST /api/update", s.handleUpdate)
	a("GET /api/notifications", s.handleNotifications)
	a("POST /api/notifications/read", s.handleNotificationsRead)
	a("DELETE /api/notifications", s.handleNotificationsClear)
	a("POST /api/notifications/test", s.handleNotifyTest)
	a("GET /api/history", s.handleHistory)
	a("POST /api/history/{id}/undo", s.handleUndo)
	a("POST /api/history/points", s.handleSaveRestorePoint)
	a("POST /api/history/points/{id}/restore", s.handleRestorePoint)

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

// ---------- auth ----------

type authData struct {
	Hash string `json:"hash"`
}

func (s *Server) authConfigured(ctx context.Context) bool {
	var a authData
	ok, _ := s.store.GetJSON(ctx, "auth", &a)
	return ok && a.Hash != ""
}

func (s *Server) isAuthed(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	return s.store.ValidSession(r.Context(), c.Value)
}

// requireAuth checks the session and, for writes, a custom header. Browsers can't send custom
// headers cross-site without a CORS preflight (which we never allow), so this blocks CSRF.
func (s *Server) requireAuth(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.isAuthed(r) {
			httpErr(w, http.StatusUnauthorized, "login required")
			return
		}
		if r.Method != http.MethodGet && r.Header.Get("X-CasaDash") != "1" {
			httpErr(w, http.StatusForbidden, "missing X-CasaDash header")
			return
		}
		h(w, r)
	})
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request) error {
	tok, err := s.store.NewSession(r.Context(), sessionTTL)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: tok, Path: "/", HttpOnly: true, Secure: s.secure || r.TLS != nil,
		SameSite: http.SameSiteLaxMode, MaxAge: int(sessionTTL.Seconds()),
	})
	return nil
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-CasaDash") != "1" {
		httpErr(w, http.StatusForbidden, "missing X-CasaDash header")
		return
	}
	if s.authConfigured(r.Context()) {
		httpErr(w, http.StatusConflict, "already set up")
		return
	}
	var body struct{ Password string }
	if err := readJSON(r, &body); err != nil || len(body.Password) < 8 {
		httpErr(w, http.StatusBadRequest, "password must be at least 8 characters")
		return
	}
	if err := s.setPassword(r.Context(), body.Password); err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.startSession(w, r); err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) setPassword(ctx context.Context, pw string) error {
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return s.store.SetJSON(ctx, "auth", authData{Hash: string(h)})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-CasaDash") != "1" {
		httpErr(w, http.StatusForbidden, "missing X-CasaDash header")
		return
	}
	var body struct{ Password string }
	if err := readJSON(r, &body); err != nil {
		httpErr(w, http.StatusBadRequest, "bad request")
		return
	}
	var a authData
	if ok, _ := s.store.GetJSON(r.Context(), "auth", &a); !ok {
		httpErr(w, http.StatusConflict, "not set up")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(a.Hash), []byte(body.Password)) != nil {
		time.Sleep(700 * time.Millisecond) // slow down guessing
		httpErr(w, http.StatusUnauthorized, "wrong password")
		return
	}
	if err := s.startSession(w, r); err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		s.store.DeleteSession(r.Context(), c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handlePassword(w http.ResponseWriter, r *http.Request) {
	var body struct{ Current, New string }
	if err := readJSON(r, &body); err != nil || len(body.New) < 8 {
		httpErr(w, http.StatusBadRequest, "new password must be at least 8 characters")
		return
	}
	var a authData
	_, _ = s.store.GetJSON(r.Context(), "auth", &a)
	if bcrypt.CompareHashAndPassword([]byte(a.Hash), []byte(body.Current)) != nil {
		httpErr(w, http.StatusUnauthorized, "current password is wrong")
		return
	}
	if err := s.setPassword(r.Context(), body.New); err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.store.DeleteAllSessions(r.Context())
	_ = s.startSession(w, r)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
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
	authed := s.isAuthed(r)
	ps := s.loadPlugins(ctx)
	v := s.viewFor(ctx, authed, st, ps, pages, groups)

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
		tiles := []store.Tile{}
		for _, t := range g.Tiles {
			if v.tile(t.ID) {
				tiles = append(tiles, t)
			}
		}
		g.Tiles = tiles
		visGroups = append(visGroups, g)
	}
	widgets := s.visibleWidgets(ps, v, authed)
	placed := []string{}
	for ref := range v.placed {
		if v.widget(ref) {
			placed = append(placed, ref)
		}
	}
	sort.Strings(placed)
	writeJSON(w, http.StatusOK, map[string]any{
		"pages":       visPages,
		"groups":      visGroups,
		"settings":    st.public(),
		"widgets":     widgets,
		"placed":      placed, // widgets in a group, so not in the side column
		"hostVisible": st.Widgets.Host && v.widget("host"),
		"authed":      authed,
		"suggests":    authed && s.pluginSuggests(r.Context(), ps),
		"needsSetup":  !s.authConfigured(r.Context()),
		"dockerEndpoints": func() []map[string]string {
			out := []map[string]string{}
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
	out := make(map[string]health.Result, len(res))
	for id, v := range res {
		if vis.tile(id) {
			out[strconv.FormatInt(id, 10)] = v
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.loadSettings(r.Context()).admin())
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
	st.normalize(prev)
	if err := s.store.SetJSON(r.Context(), "settings", st); err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.mu.Lock()
	s.docker = map[string]*docker.Client{}
	s.mu.Unlock()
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
	if !ok {
		httpErr(w, http.StatusBadRequest, "page not found")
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
	s.storeResult(w, s.store.SetOrder(r.Context(), o))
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
	writeJSON(w, http.StatusOK, backup{Version: 1, Exported: time.Now(), Pages: pages, Groups: groups, Settings: st, Plugins: &ps})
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
			prev[wd.ID] = wd.Settings
		}
		for i, wd := range b.Plugins.Widgets {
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
