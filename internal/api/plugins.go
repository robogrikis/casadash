package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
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
}

type installedPlugin struct {
	ID     string `json:"id"`
	Source string `json:"source"` // "bundled" or the manifest URL
	// For URL installs the package is stored; bundled ones always use the
	// version shipped with this CasaDash.
	Manifest    *plugins.Manifest `json:"manifest,omitempty"`
	Readme      string            `json:"readme,omitempty"`
	UI          string            `json:"ui,omitempty"`
	InstalledAt time.Time         `json:"installedAt"`
}

type pluginWidget struct {
	ID       string         `json:"id"`
	Plugin   string         `json:"plugin"`
	Title    string         `json:"title"`
	Enabled  bool           `json:"enabled"`
	Private  bool           `json:"private,omitempty"` // shown only to the logged-in admin
	Settings map[string]any `json:"settings"`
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
	// native plugins are always installed; one installed earlier from a URL
	// (as WebAssembly) is replaced by the built-in one, widgets kept
	for _, p := range s.catalog {
		if !p.Native {
			continue
		}
		found := false
		for i := range ps.Installed {
			if ps.Installed[i].ID == p.Manifest.ID {
				found = true
				if ps.Installed[i].Source != "bundled" {
					ps.Installed[i] = installedPlugin{ID: p.Manifest.ID, Source: "bundled", InstalledAt: ps.Installed[i].InstalledAt}
				}
			}
		}
		if !found {
			ps.Installed = append(ps.Installed, installedPlugin{ID: p.Manifest.ID, Source: "bundled"})
		}
	}
	return ps
}

func (s *Server) savePlugins(ctx context.Context, ps pluginState) error {
	return s.store.SetJSON(ctx, "plugins", ps)
}

func (s *Server) bundled(id string) *plugins.Package {
	for i := range s.catalog {
		if s.catalog[i].Manifest.ID == id {
			return &s.catalog[i]
		}
	}
	return nil
}

// pkg resolves an installed plugin to its package.
func (s *Server) pkg(ip installedPlugin) *plugins.Package {
	if ip.Source == "bundled" {
		return s.bundled(ip.ID)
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
	if ip, ok := ps.find(id); ok {
		return s.pkg(ip)
	}
	return nil
}

func (s *Server) manifestFor(ps pluginState, id string) *plugins.Manifest {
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
	Native   bool              `json:"native,omitempty"`  // built into CasaDash: always installed
	Missing  bool              `json:"missing,omitempty"` // bundled plugin no longer shipped
}

func (s *Server) handlePluginsList(w http.ResponseWriter, r *http.Request) {
	ps := s.loadPlugins(r.Context())
	installed := []pluginView{}
	have := map[string]bool{}
	for _, ip := range ps.Installed {
		have[ip.ID] = true
		if p := s.pkg(ip); p != nil {
			installed = append(installed, pluginView{Manifest: p.Manifest, Readme: p.Readme, Source: ip.Source, Native: p.Native})
		} else {
			installed = append(installed, pluginView{Manifest: &plugins.Manifest{ID: ip.ID, Name: ip.ID}, Source: ip.Source, Missing: true})
		}
	}
	available := []pluginView{}
	for _, p := range s.catalog {
		if !have[p.Manifest.ID] {
			available = append(available, pluginView{Manifest: p.Manifest, Readme: p.Readme, Source: "bundled"})
		}
	}
	widgets := make([]pluginWidget, 0, len(ps.Widgets))
	for _, wd := range ps.Widgets {
		wd.Settings = masked(s.manifestFor(ps, wd.Plugin), wd.Settings)
		widgets = append(widgets, wd)
	}
	writeJSON(w, http.StatusOK, map[string]any{"installed": installed, "available": available, "widgets": widgets})
}

func (s *Server) handlePluginInstall(w http.ResponseWriter, r *http.Request) {
	var body struct{ ID, URL string }
	if err := readJSON(r, &body); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var ip installedPlugin
	switch {
	case body.ID != "" && body.URL == "":
		if s.bundled(body.ID) == nil {
			httpErr(w, http.StatusNotFound, "no bundled plugin "+body.ID)
			return
		}
		ip = installedPlugin{ID: body.ID, Source: "bundled"}
	case body.URL != "":
		m, readme, ui, code, err := fetchPluginPackage(r.Context(), body.URL)
		if err != nil {
			httpErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if b := s.bundled(m.ID); b != nil && b.Native {
			httpErr(w, http.StatusConflict, fmt.Sprintf("%s is built into this CasaDash; no need to install it", b.Manifest.Name))
			return
		} else if b != nil {
			httpErr(w, http.StatusConflict, fmt.Sprintf("%q is the id of a bundled plugin; choose another id", m.ID))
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
		httpErr(w, http.StatusBadRequest, "give a bundled plugin id or a manifest URL")
		return
	}
	ip.InstalledAt = time.Now().UTC()
	ps := s.loadPlugins(r.Context())
	replaced := false
	for i := range ps.Installed {
		if ps.Installed[i].ID == ip.ID { // reinstall = update, widgets kept
			ps.Installed[i] = ip
			replaced = true
		}
	}
	if !replaced {
		ps.Installed = append(ps.Installed, ip)
	}
	if err := s.savePlugins(r.Context(), ps); err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.plugEng.Forget("")
	s.pruneCode(ps)
	writeJSON(w, http.StatusOK, map[string]any{"id": ip.ID, "updated": replaced})
}

// fetchPluginPackage downloads manifest.json from a URL, README.md next to
// it, and for code plugins the .wasm file named in the manifest, checked
// against the manifest's SHA-256.
func fetchPluginPackage(ctx context.Context, raw string) (m *plugins.Manifest, readme, ui string, code []byte, err error) {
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
		return nil, "", "", nil, err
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
	id := r.PathValue("id")
	if b := s.bundled(id); b != nil && b.Native {
		httpErr(w, http.StatusBadRequest, b.Manifest.Name+" is built into CasaDash and can't be removed; delete its widgets instead")
		return
	}
	ps := s.loadPlugins(r.Context())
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
		httpErr(w, http.StatusNotFound, "not installed")
		return
	}
	ps.Installed = keep
	widgets := ps.Widgets[:0]
	for _, wd := range ps.Widgets {
		if wd.Plugin == id {
			s.plugEng.Forget(wd.ID)
			_ = s.store.DeleteWidgetTiles(r.Context(), "plugin:"+wd.ID)
			continue
		}
		widgets = append(widgets, wd)
	}
	ps.Widgets = widgets
	if err := s.savePlugins(r.Context(), ps); err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.pruneCode(ps)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type widgetBody struct {
	Plugin   string         `json:"plugin"`
	Title    string         `json:"title"`
	Enabled  *bool          `json:"enabled"`
	Private  *bool          `json:"private"`
	Settings map[string]any `json:"settings"`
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
	m := s.manifestFor(ps, body.Plugin)
	if m == nil {
		httpErr(w, http.StatusBadRequest, "plugin not installed")
		return
	}
	clean, err := m.CleanSettings(body.Settings)
	if err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	wd := pluginWidget{ID: newWidgetID(), Plugin: m.ID, Title: clip(body.Title, 60), Enabled: true, Settings: clean}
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
		m := s.manifestFor(ps, wd.Plugin)
		if m == nil {
			httpErr(w, http.StatusBadRequest, "plugin not installed")
			return
		}
		if body.Settings != nil {
			clean, err := m.CleanSettings(restoreSecrets(m, body.Settings, wd.Settings))
			if err != nil {
				httpErr(w, http.StatusBadRequest, err.Error())
				return
			}
			wd.Settings = clean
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
	pos := map[string]int{}
	for i, id := range ids {
		pos[id] = i
	}
	ordered := make([]pluginWidget, 0, len(ps.Widgets))
	rest := []pluginWidget{}
	for _, id := range ids {
		for _, wd := range ps.Widgets {
			if wd.ID == id {
				ordered = append(ordered, wd)
			}
		}
	}
	for _, wd := range ps.Widgets {
		if _, ok := pos[wd.ID]; !ok {
			rest = append(rest, wd)
		}
	}
	ps.Widgets = append(ordered, rest...)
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
	m := s.manifestFor(ps, body.Plugin)
	if m == nil {
		httpErr(w, http.StatusBadRequest, "plugin not installed")
		return
	}
	prev := map[string]any{}
	for _, wd := range ps.Widgets {
		if wd.ID == body.ID && body.ID != "" {
			prev = wd.Settings
		}
	}
	clean, err := m.CleanSettings(restoreSecrets(m, body.Settings, prev))
	if err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := s.plugEng.Run(r.Context(), m, clean)
	if err != nil {
		httpErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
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
}

func (s *Server) visibleWidgets(ps pluginState, v view, authed bool) []widgetSummary {
	out := []widgetSummary{}
	for _, wd := range ps.Widgets {
		if !wd.Enabled || !v.widget("plugin:"+wd.ID) {
			continue
		}
		m := s.manifestFor(ps, wd.Plugin)
		if m == nil || m.Widget == nil {
			continue
		}
		ws := widgetSummary{ID: wd.ID, Plugin: m.ID, Name: m.Name, Title: wd.Title, Icon: m.Icon, Type: m.Widget.Type, Private: wd.Private}
		if p := s.pluginPkg(ps, wd.Plugin); p != nil && p.UI != "" {
			ws.UI = true
		}
		if authed {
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
		res, err := s.plugEng.RunAction(r.Context(), m, wd.Settings, body.Action)
		s.plugEng.Forget(wd.ID) // show the new state on the next refresh
		if err != nil {
			httpErr(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, res)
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
	writeJSON(w, http.StatusOK, s.plugEng.Get(r.Context(), wd.ID, p.Manifest, wd.Settings))
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// stripSecrets removes secret settings (for backups).
func (s *Server) stripSecrets(ps pluginState) pluginState {
	out := pluginState{Installed: ps.Installed, Widgets: make([]pluginWidget, len(ps.Widgets)), PrivacySet: ps.PrivacySet}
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
