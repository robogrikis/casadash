package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/robogrikis/casadash/internal/plugins"
)

// pluginState is stored under the "plugins" key.
type pluginState struct {
	Installed []installedPlugin `json:"installed"`
	Widgets   []pluginWidget    `json:"widgets"`
	// PrivacySet: widgets have their own Private flag (CasaDash 0.7); before,
	// one switch (settings.widgets.public) hid all widgets from visitors.
	PrivacySet bool `json:"privacySet,omitempty"`
	// Repos are plugin repositories the admin added (catalog URLs), next
	// to the official one. Their plugins are not verified.
	Repos []string `json:"repos,omitempty"`
	// Connections are services widgets share (connections.go).
	// ConnectionsSet: widget settings were turned into connections (0.20).
	Connections    []connection `json:"connections,omitempty"`
	ConnectionsSet bool         `json:"connectionsSet,omitempty"`
}

// sourceNative marks an installed plugin that is compiled into CasaDash.
const sourceNative = "native"

type installedPlugin struct {
	ID string `json:"id"`
	// Source is "native", or the manifest URL the plugin was installed from.
	// ("bundled" in CasaDash 0.7 and older: see upgradePlugins.)
	Source string `json:"source"`
	// For URL installs the package is stored; native ones always use the
	// version compiled into this CasaDash.
	Manifest    *plugins.Manifest `json:"manifest,omitempty"`
	Readme      string            `json:"readme,omitempty"`
	UI          string            `json:"ui,omitempty"`
	InstalledAt time.Time         `json:"installedAt"`
	// Grants are permissions the admin allowed at install ("lan").
	Grants []string `json:"grants,omitempty"`
}

func (ip installedPlugin) granted(perm string) bool {
	for _, g := range ip.Grants {
		if g == perm {
			return true
		}
	}
	return false
}

type pluginWidget struct {
	ID      string `json:"id"`
	Plugin  string `json:"plugin"`
	Title   string `json:"title"`
	Enabled bool   `json:"enabled"`
	Private bool   `json:"private,omitempty"` // hidden from visitors and from users without Edit or Plugins (viewFor)
	// Owner: the user whose own widget it is (0: the shared dashboard's).
	// Only CasaDash's own widgets (Links, Notes, Embed) can belong to a user.
	Owner    int64          `json:"owner,omitempty"`
	Settings map[string]any `json:"settings"`
	// Connection: the connection the widget takes its address and secrets
	// from ("": it holds them in Settings).
	Connection string `json:"connection,omitempty"`
	// State is what the plugin asked to get back on its next run.
	State json.RawMessage `json:"state,omitempty"`
	// Dismissed are keys of suggestions the admin turned down.
	Dismissed []string `json:"dismissed,omitempty"`
}

func (s *Server) loadPlugins(ctx context.Context) pluginState {
	var ps pluginState
	_, _ = s.store.GetJSON(ctx, "plugins", &ps)
	if ps.Installed == nil {
		ps.Installed = []installedPlugin{}
	}
	if ps.Widgets == nil {
		ps.Widgets = []pluginWidget{}
	}
	s.upgradePlugins(&ps)
	return ps
}

// upgradePlugins brings plugin state saved by older CasaDash versions up to
// date (migrate saves it):
//   - Light plugins that shipped inside CasaDash up to 0.7 ("bundled") moved
//     to the plugin repository in 0.8. They keep working with the copy that
//     shipped, stored as if installed from the repository (no download).
//   - A plugin compiled into this CasaDash replaces the same plugin
//     installed from the repository as WebAssembly; widgets are kept.
//   - Up to 0.7, native plugins were always installed. One that has widgets
//     stays installed.
func (s *Server) upgradePlugins(ps *pluginState) {
	for i := range ps.Installed {
		ip := &ps.Installed[i]
		if s.native(ip.ID) != nil {
			if ip.Source != sourceNative {
				*ip = installedPlugin{ID: ip.ID, Source: sourceNative, InstalledAt: ip.InstalledAt}
			}
			continue
		}
		if ip.Source == "bundled" {
			if l := s.legacyPkg(ip.ID); l != nil {
				*ip = installedPlugin{ID: ip.ID, Source: s.officialManifest(ip.ID), Manifest: l.Manifest, Readme: l.Readme, InstalledAt: ip.InstalledAt}
			}
		}
	}
	for _, wd := range ps.Widgets {
		if _, ok := ps.find(wd.Plugin); !ok && s.native(wd.Plugin) != nil {
			ps.Installed = append(ps.Installed, installedPlugin{ID: wd.Plugin, Source: sourceNative})
		}
	}
}

func (s *Server) savePlugins(ctx context.Context, ps pluginState) error {
	return s.store.SetJSON(ctx, "plugins", ps)
}

// native returns the plugin compiled into CasaDash with that id, if any.
func (s *Server) native(id string) *plugins.Package {
	for i := range s.natives {
		if s.natives[i].Manifest.ID == id {
			return &s.natives[i]
		}
	}
	return nil
}

// legacyPkg returns the copy of a Light plugin that shipped inside CasaDash
// up to 0.7 (see plugins/), used to upgrade old installs and for the starter.
func (s *Server) legacyPkg(id string) *plugins.Package {
	for i := range s.legacy {
		if s.legacy[i].Manifest.ID == id {
			return &s.legacy[i]
		}
	}
	return nil
}

// pkg resolves an installed plugin to its package.
func (s *Server) pkg(ip installedPlugin) *plugins.Package {
	if ip.Source == sourceNative {
		return s.native(ip.ID)
	}
	if ip.Manifest == nil {
		return nil
	}
	return &plugins.Package{Manifest: ip.Manifest, Readme: ip.Readme, UI: ip.UI}
}

func (ps pluginState) find(id string) (installedPlugin, bool) {
	for _, p := range ps.Installed {
		if p.ID == id {
			return p, true
		}
	}
	return installedPlugin{}, false
}

func (s *Server) pluginPkg(ps pluginState, id string) *plugins.Package {
	if p := builtinPkgs[id]; p != nil {
		return p
	}
	if ip, ok := ps.find(id); ok {
		return s.pkg(ip)
	}
	return nil
}

func (s *Server) manifestFor(ps pluginState, id string) *plugins.Manifest {
	if p := builtinPkgs[id]; p != nil {
		return p.Manifest
	}
	ip, ok := ps.find(id)
	if !ok {
		return nil
	}
	if p := s.pkg(ip); p != nil {
		return p.Manifest
	}
	return nil
}

// masked returns widget settings with secrets replaced by tokenMask.
func masked(m *plugins.Manifest, in map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range in {
		if m != nil && m.Secret(k) {
			if v != nil && v != "" {
				out[k] = tokenMask
			}
			continue
		}
		out[k] = v
	}
	return out
}

// restoreSecrets keeps stored secrets where the client sent back the mask.
func restoreSecrets(m *plugins.Manifest, in, prev map[string]any) map[string]any {
	if in == nil {
		in = map[string]any{}
	}
	for k, v := range in {
		if v == tokenMask && m.Secret(k) {
			in[k] = prev[k]
		}
	}
	return in
}

// ---------- admin API ----------

type pluginView struct {
	Manifest *plugins.Manifest `json:"manifest"`
	Readme   string            `json:"readme"`
	Source   string            `json:"source"`
	Kind     string            `json:"kind"`              // light, sandboxed or native
	Verified bool              `json:"verified"`          // native or from the official repository
	Native   bool              `json:"native,omitempty"`  // compiled into CasaDash
	Missing  bool              `json:"missing,omitempty"` // its package is gone
	Grants   []string          `json:"grants,omitempty"`  // permissions the admin allowed
}

func (s *Server) handlePluginsList(w http.ResponseWriter, r *http.Request) {
	ps := s.loadPlugins(r.Context())
	if !canCtx(r.Context(), PermPlugins) {
		// without Plugins: the widgets of CasaDash's own kinds this user may change
		widgets := []pluginWidget{}
		for _, wd := range ps.Widgets {
			if builtinPkgs[wd.Plugin] != nil && mayChangeWidget(r.Context(), wd) {
				widgets = append(widgets, wd)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"installed": []pluginView{}, "available": []pluginView{}, "widgets": widgets,
			"repos": []string{}, "builtin": builtinManifests})
		return
	}
	installed := []pluginView{}
	have := map[string]bool{}
	for _, ip := range ps.Installed {
		have[ip.ID] = true
		if p := s.pkg(ip); p != nil {
			installed = append(installed, pluginView{Manifest: p.Manifest, Readme: p.Readme, Source: ip.Source,
				Kind: pluginKind(p.Manifest), Verified: s.verified(ip.Source), Native: p.Native, Grants: ip.Grants})
		} else {
			installed = append(installed, pluginView{Manifest: &plugins.Manifest{ID: ip.ID, Name: ip.ID}, Source: ip.Source, Missing: true})
		}
	}
	// native plugins install without a download
	available := []pluginView{}
	for _, p := range s.natives {
		if !have[p.Manifest.ID] {
			available = append(available, pluginView{Manifest: p.Manifest, Readme: p.Readme, Source: sourceNative, Kind: "native", Verified: true, Native: true})
		}
	}
	widgets := make([]pluginWidget, 0, len(ps.Widgets))
	for _, wd := range ps.Widgets {
		wd.Settings = masked(s.manifestFor(ps, wd.Plugin), wd.Settings)
		widgets = append(widgets, wd)
	}
	repos := ps.Repos
	if repos == nil {
		repos = []string{}
	}
	// how each widget last ran, for the status badges in Settings → Plugins and connections
	type runView struct {
		LastRun    *time.Time `json:"lastRun,omitempty"`
		LastError  string     `json:"lastError,omitempty"`
		FailsInRow int        `json:"failsInRow,omitempty"`
	}
	runs := map[string]runView{}
	for id, rs := range s.plugEng.Stats() {
		runs[id] = runView{LastRun: timePtr(rs.LastRun), LastError: rs.LastError, FailsInRow: rs.FailsInRow}
	}
	writeJSON(w, http.StatusOK, map[string]any{"installed": installed, "available": available, "widgets": widgets, "repos": repos,
		"builtin": builtinManifests, "runs": runs})
}

func (s *Server) handlePluginInstall(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID, URL string
		// Grants: permissions the admin confirmed in the install dialog
		Grants []string
	}
	if err := readJSON(r, &body); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var ip installedPlugin
	switch {
	case body.ID != "" && body.URL == "":
		if s.native(body.ID) == nil {
			httpErr(w, http.StatusNotFound, "no plugin "+body.ID+" is built into this CasaDash")
			return
		}
		ip = installedPlugin{ID: body.ID, Source: sourceNative}
		if s.native(body.ID).Manifest.Permissions.LAN {
			if !slices.Contains(body.Grants, "lan") {
				httpErr(w, http.StatusBadRequest, "this plugin searches your local network: confirm that in the install dialog")
				return
			}
			ip.Grants = []string{"lan"}
		}
	case body.URL != "":
		m, readme, ui, code, err := fetchPluginPackage(r.Context(), body.URL, s.version)
		if err != nil {
			httpErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if b := s.native(m.ID); b != nil {
			httpErr(w, http.StatusConflict, fmt.Sprintf("%s is built into this CasaDash: install it from the list, no download needed", b.Manifest.Name))
			return
		}
		if code != nil {
			if err := s.saveCode(m, code); err != nil {
				httpErr(w, http.StatusInternalServerError, err.Error())
				return
			}
		}
		ip = installedPlugin{ID: m.ID, Source: body.URL, Manifest: m, Readme: readme, UI: ui}
	default:
		httpErr(w, http.StatusBadRequest, "give a built-in plugin id or a manifest URL")
		return
	}
	replaced, err := s.addInstalled(r.Context(), ip)
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": ip.ID, "updated": replaced, "verified": s.verified(ip.Source)})
}

// addInstalled stores an installed plugin; installing one again updates it
// and keeps its widgets.
func (s *Server) addInstalled(ctx context.Context, ip installedPlugin) (replaced bool, err error) {
	ip.InstalledAt = time.Now().UTC()
	ps := s.loadPlugins(ctx)
	for i := range ps.Installed {
		if ps.Installed[i].ID == ip.ID {
			ps.Installed[i] = ip
			replaced = true
		}
	}
	if !replaced {
		ps.Installed = append(ps.Installed, ip)
	}
	if err := s.savePlugins(ctx, ps); err != nil {
		return false, err
	}
	s.plugEng.Forget("")
	s.pruneCode(ps)
	return replaced, nil
}

// fetchPluginPackage downloads manifest.json from a URL, README.md next to
// it, and for code plugins the .wasm file named in the manifest, checked
// against the manifest's SHA-256. A plugin that needs a newer CasaDash than
// have (minCasaDash) is refused before anything else is downloaded.
func fetchPluginPackage(ctx context.Context, raw, have string) (m *plugins.Manifest, readme, ui string, code []byte, err error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return nil, "", "", nil, errors.New("give the http(s) URL of a plugin's manifest.json")
	}
	get := func(u string, limit int64) ([]byte, error) {
		ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		req.Header.Set("User-Agent", "CasaDash")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("%s: %s", u, resp.Status)
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if err == nil && int64(len(b)) > limit {
			err = fmt.Errorf("%s is too large", u)
		}
		return b, err
	}
	b, err := get(u.String(), 256<<10)
	if err != nil {
		return nil, "", "", nil, err
	}
	if m, err = plugins.Parse(b); err != nil {
		// a manifest for a newer CasaDash may hold fields this one doesn't
		// know: say what it needs instead of naming the field
		if min := plugins.MinCasaDash(b); !meetsVersion(have, min) {
			return nil, "", "", nil, needsNewer(min, have)
		}
		return nil, "", "", nil, err
	}
	if !meetsVersion(have, m.MinCasaDash) {
		return nil, "", "", nil, needsNewer(m.MinCasaDash, have)
	}
	sibling := func(name string) string {
		su := *u
		su.Path = path.Join(path.Dir(u.Path), name)
		su.RawQuery = ""
		return su.String()
	}
	rb, _ := get(sibling("README.md"), 256<<10) // optional
	if m.UI != "" {
		ub, err := get(sibling(m.UI), 512<<10)
		if err != nil {
			return nil, "", "", nil, fmt.Errorf("plugin UI: %w", err)
		}
		ui = string(ub)
	}
	if m.Code != nil {
		if code, err = get(sibling(m.Code.Wasm), 32<<20); err != nil {
			return nil, "", "", nil, fmt.Errorf("plugin code: %w", err)
		}
		if err := plugins.CheckCode(m, code); err != nil {
			return nil, "", "", nil, err
		}
	}
	return m, string(rb), ui, code, nil
}

func needsNewer(min, have string) error {
	return fmt.Errorf("this version of the plugin needs CasaDash %s or newer (this is %s): update CasaDash first", min, have)
}

// Code plugins are stored as <data>/plugins/<sha256>.wasm. The name is the
// checksum, so a file can't be swapped without the manifest noticing.
func (s *Server) codePath(m *plugins.Manifest) string {
	return filepath.Join(s.codeDir, m.Code.SHA256+".wasm")
}

func (s *Server) saveCode(m *plugins.Manifest, b []byte) error {
	tmp, err := os.CreateTemp(s.codeDir, "upload-*.tmp")
	if err != nil {
		return fmt.Errorf("saving plugin code: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return fmt.Errorf("saving plugin code: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("saving plugin code: %w", err)
	}
	return os.Rename(tmp.Name(), s.codePath(m))
}

func (s *Server) loadCode(m *plugins.Manifest) ([]byte, error) {
	b, err := os.ReadFile(s.codePath(m))
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("the plugin's code is missing; install the plugin again from its URL")
	}
	return b, err
}

// pruneCode removes .wasm files no installed plugin uses any more.
func (s *Server) pruneCode(ps pluginState) {
	used := map[string]bool{}
	for _, ip := range ps.Installed {
		if ip.Manifest != nil && ip.Manifest.Code != nil {
			used[ip.Manifest.Code.SHA256+".wasm"] = true
		}
	}
	ents, _ := os.ReadDir(s.codeDir)
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".wasm") && !used[e.Name()] {
			_ = os.Remove(filepath.Join(s.codeDir, e.Name()))
		}
	}
}

func (s *Server) handlePluginUninstall(w http.ResponseWriter, r *http.Request) {
	err := s.uninstallPlugin(r.Context(), r.PathValue("id"))
	switch {
	case errors.Is(err, errNotInstalled):
		httpErr(w, http.StatusNotFound, "not installed")
	case err != nil:
		httpErr(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

var errNotInstalled = errors.New("not installed")

// uninstallPlugin removes a plugin with its widgets.
func (s *Server) uninstallPlugin(ctx context.Context, id string) error {
	ps := s.loadPlugins(ctx)
	keep := ps.Installed[:0]
	found := false
	for _, ip := range ps.Installed {
		if ip.ID == id {
			found = true
			continue
		}
		keep = append(keep, ip)
	}
	if !found {
		return errNotInstalled
	}
	ps.Installed = keep
	widgets := ps.Widgets[:0]
	for _, wd := range ps.Widgets {
		if wd.Plugin == id {
			s.plugEng.Forget(wd.ID)
			_ = s.store.DeleteWidgetTiles(ctx, "plugin:"+wd.ID)
			continue
		}
		widgets = append(widgets, wd)
	}
	ps.Widgets = widgets
	if err := s.savePlugins(ctx, ps); err != nil {
		return err
	}
	s.pruneCode(ps)
	return nil
}

type widgetBody struct {
	Plugin   string         `json:"plugin"`
	Title    string         `json:"title"`
	Enabled  *bool          `json:"enabled"`
	Private  *bool          `json:"private"`
	Settings map[string]any `json:"settings"`
	// Connection: "" own settings, "new" make one from the settings, or a
	// connection id. Left out on update: keep it as it is.
	Connection *string `json:"connection"`
	// Own: a widget of the caller's own (always so without Edit or Plugins)
	Own bool `json:"own"`
}

func newWidgetID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "w" + hex.EncodeToString(b)
}

func (s *Server) handleWidgetCreate(w http.ResponseWriter, r *http.Request) {
	var body widgetBody
	if err := readJSON(r, &body); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ps := s.loadPlugins(r.Context())
	owner, ok := newWidgetOwner(r.Context(), body.Plugin, body.Own)
	if !ok {
		httpErr(w, http.StatusForbidden, "you can't add this kind of widget")
		return
	}
	m := s.manifestFor(ps, body.Plugin)
	if m == nil {
		httpErr(w, http.StatusBadRequest, "plugin not installed")
		return
	}
	conn := ""
	if body.Connection != nil {
		conn = *body.Connection
	}
	if conn != "" && !canCtx(r.Context(), PermPlugins) {
		httpErr(w, http.StatusForbidden, "only people who manage plugins use connections")
		return
	}
	clean, connID, err := s.widgetSettings(&ps, m, body.Settings, nil, conn, body.Title)
	if err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	wd := pluginWidget{ID: newWidgetID(), Plugin: m.ID, Title: clip(body.Title, 60), Enabled: true, Settings: clean, Owner: owner, Connection: connID}
	if body.Private != nil {
		wd.Private = *body.Private
	}
	ps.Widgets = append(ps.Widgets, wd)
	if err := s.savePlugins(r.Context(), ps); err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	wd.Settings = masked(m, wd.Settings)
	writeJSON(w, http.StatusCreated, wd)
}

func (s *Server) handleWidgetUpdate(w http.ResponseWriter, r *http.Request) {
	var body widgetBody
	if err := readJSON(r, &body); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ps := s.loadPlugins(r.Context())
	id := r.PathValue("id")
	for i := range ps.Widgets {
		wd := &ps.Widgets[i]
		if wd.ID != id {
			continue
		}
		if !mayChangeWidget(r.Context(), *wd) {
			httpErr(w, http.StatusForbidden, errWidgetRights)
			return
		}
		m := s.manifestFor(ps, wd.Plugin)
		if m == nil {
			httpErr(w, http.StatusBadRequest, "plugin not installed")
			return
		}
		conn := wd.Connection
		if body.Connection != nil {
			conn = *body.Connection
		}
		if conn != wd.Connection && !canCtx(r.Context(), PermPlugins) {
			httpErr(w, http.StatusForbidden, "only people who manage plugins use connections")
			return
		}
		if body.Settings != nil || conn != wd.Connection {
			in := body.Settings
			if in == nil {
				in = masked(m, s.effective(ps, *wd))
			}
			clean, connID, err := s.widgetSettings(&ps, m, in, s.effective(ps, *wd), conn, body.Title)
			if err != nil {
				httpErr(w, http.StatusBadRequest, err.Error())
				return
			}
			wd = &ps.Widgets[i] // widgetSettings may have added a connection, not a widget
			wd.Settings, wd.Connection = clean, connID
		}
		wd.Title = clip(body.Title, 60)
		if body.Enabled != nil {
			wd.Enabled = *body.Enabled
		}
		if body.Private != nil {
			wd.Private = *body.Private
		}
		if err := s.savePlugins(r.Context(), ps); err != nil {
			httpErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.plugEng.Forget(id)
		out := *wd
		out.Settings = masked(m, out.Settings)
		writeJSON(w, http.StatusOK, out)
		return
	}
	httpErr(w, http.StatusNotFound, "no such widget")
}

func (s *Server) handleWidgetDelete(w http.ResponseWriter, r *http.Request) {
	ps := s.loadPlugins(r.Context())
	id := r.PathValue("id")
	for _, wd := range ps.Widgets {
		if wd.ID == id && !mayRemoveWidget(r.Context(), wd) {
			httpErr(w, http.StatusForbidden, errWidgetRights)
			return
		}
	}
	out := ps.Widgets[:0]
	for _, wd := range ps.Widgets {
		if wd.ID != id {
			out = append(out, wd)
		}
	}
	if len(out) == len(ps.Widgets) {
		httpErr(w, http.StatusNotFound, "no such widget")
		return
	}
	ps.Widgets = out
	if err := s.savePlugins(r.Context(), ps); err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.plugEng.Forget(id)
	_ = s.store.DeleteWidgetTiles(r.Context(), "plugin:"+id)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleWidgetOrder(w http.ResponseWriter, r *http.Request) {
	var ids []string
	if err := readJSON(r, &ids); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ps := s.loadPlugins(r.Context())
	// Each widget once. Only widgets the caller may change move, among the
	// places they already hold; every other widget keeps its place.
	byID := map[string]pluginWidget{}
	for _, wd := range ps.Widgets {
		byID[wd.ID] = wd
	}
	seen := map[string]bool{}
	moving := []string{}
	for _, id := range ids {
		wd, ok := byID[id]
		if !ok || seen[id] {
			httpErr(w, http.StatusBadRequest, "unknown or repeated widget")
			return
		}
		seen[id] = true
		if mayChangeWidget(r.Context(), wd) {
			moving = append(moving, id)
		}
	}
	next := 0
	for i, wd := range ps.Widgets {
		if seen[wd.ID] && mayChangeWidget(r.Context(), wd) {
			ps.Widgets[i] = byID[moving[next]]
			next++
		}
	}
	if err := s.savePlugins(r.Context(), ps); err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleWidgetTest runs a plugin once with unsaved settings (masked secrets
// are taken from the saved widget given by id).
func (s *Server) handleWidgetTest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		widgetBody
		ID string `json:"id"`
	}
	if err := readJSON(r, &body); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ps := s.loadPlugins(r.Context())
	if _, ok := newWidgetOwner(r.Context(), body.Plugin, true); !ok {
		httpErr(w, http.StatusForbidden, "you can't add this kind of widget")
		return
	}
	// testing changes to a saved widget: only one you may change (its
	// secret settings are used for the test)
	for _, wd := range ps.Widgets {
		if body.ID != "" && wd.ID == body.ID && (!mayChangeWidget(r.Context(), wd) || wd.Plugin != body.Plugin) {
			httpErr(w, http.StatusForbidden, errWidgetRights)
			return
		}
	}
	m := s.manifestFor(ps, body.Plugin)
	if m == nil {
		httpErr(w, http.StatusBadRequest, "plugin not installed")
		return
	}
	prev := map[string]any{}
	opts := s.runOpts(ps, pluginWidget{Plugin: body.Plugin})
	for _, wd := range ps.Widgets {
		if wd.ID == body.ID && body.ID != "" {
			prev = s.effective(ps, wd)
			opts = s.runOpts(ps, wd)
		}
	}
	conn := ""
	if body.Connection != nil && *body.Connection != connNew {
		conn = *body.Connection
	}
	if conn != "" && !canCtx(r.Context(), PermPlugins) {
		httpErr(w, http.StatusForbidden, "only people who manage plugins use connections")
		return
	}
	clean, connID, err := s.widgetSettings(&ps, m, body.Settings, prev, conn, "")
	if err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	clean = s.effective(ps, pluginWidget{Plugin: m.ID, Settings: clean, Connection: connID})
	if m.ID == releasesID {
		who, _ := userFrom(r.Context())
		writeJSON(w, http.StatusOK, s.releasesResult(r.Context(), pluginWidget{Plugin: releasesID, Settings: clean}, &who, false))
		return
	}
	res, err := s.plugEng.Run(plugins.WithRun(r.Context(), opts), m, clean)
	if err != nil {
		httpErr(w, http.StatusBadGateway, err.Error())
		return
	}
	// a test run isn't cached, so its pictures can't be served through
	// CasaDash; leave them out rather than let the browser load them
	out := *res
	if len(out.Items) > 0 {
		out.Items = append([]plugins.Item(nil), out.Items...)
		for i := range out.Items {
			out.Items[i].Image = ""
		}
	}
	writeJSON(w, http.StatusOK, &out)
}

// ---------- public ----------

// widgetSummary is what /api/state lists for the sidebar.
type widgetSummary struct {
	ID     string `json:"id"`
	Plugin string `json:"plugin"`
	Name   string `json:"name"` // the plugin's name, for menus
	Title  string `json:"title"`
	Icon   string `json:"icon,omitempty"`
	Type   string `json:"type"`
	// UI: the plugin draws its own widget (sandboxed iframe).
	UI      bool             `json:"ui,omitempty"`
	Actions []plugins.Action `json:"actions,omitempty"`
	Private bool             `json:"private,omitempty"`
	Owner   int64            `json:"owner,omitempty"` // a user's own widget
}

func (s *Server) visibleWidgets(ps pluginState, v view, owner bool) []widgetSummary {
	out := []widgetSummary{}
	for _, wd := range ps.Widgets {
		if !wd.Enabled || !v.widget("plugin:"+wd.ID) {
			continue
		}
		m := s.manifestFor(ps, wd.Plugin)
		if m == nil || m.Widget == nil {
			continue
		}
		ws := widgetSummary{ID: wd.ID, Plugin: m.ID, Name: m.Name, Title: wd.Title, Icon: m.Icon, Type: m.Widget.Type, Private: wd.Private, Owner: wd.Owner}
		if p := s.pluginPkg(ps, wd.Plugin); p != nil && p.UI != "" {
			ws.UI = true
		}
		if owner { // actions are the owner's
			ws.Actions = m.Actions
		}
		out = append(out, ws)
	}
	return out
}

// visibleWidget finds an enabled widget the caller may see.
func (s *Server) visibleWidget(r *http.Request) (pluginWidget, *plugins.Package, bool) {
	id := r.PathValue("id")
	if !s.visitorView(r).widget("plugin:" + id) {
		return pluginWidget{}, nil, false
	}
	ps := s.loadPlugins(r.Context())
	for _, wd := range ps.Widgets {
		if wd.ID == id && wd.Enabled {
			if p := s.pluginPkg(ps, wd.Plugin); p != nil {
				return wd, p, true
			}
		}
	}
	return pluginWidget{}, nil, false
}

// uiCSP locks a plugin's UI down: it runs scripts in an opaque origin (no
// cookies, no access to CasaDash), can't load or send anything, can't
// navigate the page or submit forms. It talks to CasaDash only through
// postMessage, and CasaDash only accepts a few message types from it.
const uiCSP = "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; font-src data:; " +
	"connect-src 'none'; form-action 'none'; base-uri 'none'; frame-ancestors 'self'; sandbox allow-scripts"

func (s *Server) handleWidgetUI(w http.ResponseWriter, r *http.Request) {
	_, p, ok := s.visibleWidget(r)
	if !ok || p.UI == "" {
		httpErr(w, http.StatusNotFound, "widget not found")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", uiCSP)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-cache")
	_, _ = io.WriteString(w, p.UI)
}

// handleWidgetAction runs one of a plugin's declared actions (admin only;
// the UI asks for confirmation first).
func (s *Server) handleWidgetAction(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Action string `json:"action"`
	}
	if err := readJSON(r, &body); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ps := s.loadPlugins(r.Context())
	for _, wd := range ps.Widgets {
		if wd.ID != r.PathValue("id") {
			continue
		}
		m := s.manifestFor(ps, wd.Plugin)
		if m == nil {
			break
		}
		if !s.actionLimit.allow(wd.ID, time.Now()) {
			httpErr(w, http.StatusTooManyRequests, fmt.Sprintf("at most %d actions a minute per widget; try again shortly", actionsPerMinute))
			return
		}
		eff := s.effective(ps, wd)
		res, err := s.plugEng.RunAction(plugins.WithRun(r.Context(), s.runOpts(ps, wd)), m, eff, body.Action)
		if err == nil && res.Error == "" && m.Code != nil {
			// a code plugin's action returns the whole widget: keep it as
			// the latest result (also for hidden widgets and Detected apps)
			s.keepState(r.Context(), wd, res.State)
			s.plugEng.Put(wd.ID, m, eff, res)
		} else {
			if err == nil {
				s.keepState(r.Context(), wd, res.State)
			}
			s.plugEng.Forget(wd.ID) // show the new state on the next refresh
		}
		if err != nil {
			httpErr(w, http.StatusBadGateway, err.Error())
			return
		}
		out := s.externalLinks(ps, wd, *res)
		out.Suggestions = s.openSuggestions(r.Context(), wd, res.Suggestions)
		writeJSON(w, http.StatusOK, &out)
		return
	}
	httpErr(w, http.StatusNotFound, "widget not found")
}

func (s *Server) handleWidgetData(w http.ResponseWriter, r *http.Request) {
	wd, p, ok := s.visibleWidget(r)
	if !ok || p.Manifest == nil {
		httpErr(w, http.StatusNotFound, "widget not found")
		return
	}
	if wd.Plugin == releasesID {
		var who *identity
		if id, ok := s.identify(r); ok {
			who = &id
		}
		writeJSON(w, http.StatusOK, s.releasesResult(r.Context(), wd, who, false))
		return
	}
	ps := s.loadPlugins(r.Context())
	res := s.plugEng.Get(plugins.WithRun(r.Context(), s.runOpts(ps, wd)), wd.ID, p.Manifest, s.effective(ps, wd))
	s.keepState(r.Context(), wd, res.State)
	out := withImageLinks(s.externalLinks(ps, wd, *res), wd.ID)
	if id, ok := s.identify(r); ok && id.can(PermPlugins) {
		out.Suggestions = s.openSuggestions(r.Context(), wd, res.Suggestions)
	} else {
		// Suggestions are for the admin. Errors and warnings name the
		// addresses behind the widget; visitors don't need them.
		out.Suggestions = nil
		out.Found = nil
		out.Warning = ""
		if out.Error != "" {
			out.Error = visitorWidgetError
		}
	}
	writeJSON(w, http.StatusOK, &out)
}

const visitorWidgetError = "unavailable"

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// stripSecrets removes secret settings (for backups).
func (s *Server) stripSecrets(ps pluginState) pluginState {
	out := pluginState{Installed: ps.Installed, Widgets: make([]pluginWidget, len(ps.Widgets)), PrivacySet: ps.PrivacySet, Repos: ps.Repos,
		ConnectionsSet: ps.ConnectionsSet}
	for _, c := range ps.Connections {
		out.Connections = append(out.Connections, publicConn(c))
	}
	for i, wd := range ps.Widgets {
		m := s.manifestFor(ps, wd.Plugin)
		clean := map[string]any{}
		for k, v := range wd.Settings {
			if m == nil || !m.Secret(k) {
				clean[k] = v
			}
		}
		wd.Settings = clean
		out.Widgets[i] = wd
	}
	return out
}

// actionsPerMinute caps how often one widget's actions run, so a stuck
// button or a script can't hammer the service behind it.
const actionsPerMinute = 10

type rateLimit struct {
	mu   sync.Mutex
	runs map[string][]time.Time
}

// allow records a run for key and reports whether it is within the limit.
func (l *rateLimit) allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.runs == nil {
		l.runs = map[string][]time.Time{}
	}
	recent := l.runs[key][:0]
	for _, t := range l.runs[key] {
		if now.Sub(t) < time.Minute {
			recent = append(recent, t)
		}
	}
	if len(recent) >= actionsPerMinute {
		l.runs[key] = recent
		return false
	}
	l.runs[key] = append(recent, now)
	return true
}
