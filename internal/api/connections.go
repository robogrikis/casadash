package api

// Connections: the address and secrets of a service (a Pi-hole, a Sonarr,
// a GitHub token), kept once and shared by the widgets that talk to it.
//
//   - A connection has a name, a kind (which plugins can use it), an
//     internal URL (what CasaDash calls), an external URL (what browsers
//     open: links the plugin renders that start with the internal URL are
//     rewritten to it), write-only secrets, other options of the service
//     (e.g. "accept a self-signed certificate") and optionally a linked app
//     tile.
//   - Which settings of a plugin belong to its connection comes from the
//     plugin (plugins.Manifest.ConnSpec). A widget with a connection stores
//     only the rest; at run time the two are merged (effective), so the
//     engine, its host rules and the secret scrubbing see exactly what they
//     saw when the widget held everything itself. A connection's URL counts
//     as typed by the user.
//   - Widgets may keep their own settings ("own settings"), as before.
//   - Connections live in the "plugins" key next to the widgets, so they are
//     saved together. Secrets are masked in the admin API (tokenMask; the
//     mask sent back keeps the stored value), never in /api/state, backups,
//     history, MCP or the diagnostics report (registered with its redactor).
//   - migrateConnections turns existing widget settings into connections
//     once (equal kind, address, secrets and options share one).

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/robogrikis/casadash/internal/plugins"
	"github.com/robogrikis/casadash/internal/store"
)

// tileURL is the address of an app tile ("" if it is gone).
func (s *Server) tileURL(id int64) string {
	tiles, _ := s.store.Tiles(context.Background())
	for _, t := range tiles {
		if t.ID == id {
			return t.URL
		}
	}
	return ""
}

type connection struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	// URL is the address CasaDash calls; ExternalURL the one browsers open
	// (empty: the linked app's address, else URL).
	URL         string         `json:"url,omitempty"`
	ExternalURL string         `json:"externalUrl,omitempty"`
	Values      map[string]any `json:"values,omitempty"`
	// Secrets by setting key. Write-only: masked or left out everywhere.
	Secrets map[string]string `json:"secrets,omitempty"`
	// Tile is a linked app tile (0: none).
	Tile int64 `json:"tile,omitempty"`
}

func newConnID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "c" + hex.EncodeToString(b)
}

func (ps pluginState) conn(id string) (connection, bool) {
	for _, c := range ps.Connections {
		if c.ID == id && id != "" {
			return c, true
		}
	}
	return connection{}, false
}

// connSpec: how a plugin's widgets use connections (nil: they don't).
func (s *Server) connSpec(ps pluginState, plugin string) *plugins.Conn {
	if m := s.manifestFor(ps, plugin); m != nil {
		return m.ConnSpec()
	}
	return nil
}

// connValues are a connection's settings under a plugin's keys.
func connValues(c connection, spec *plugins.Conn) map[string]any {
	out := map[string]any{}
	if spec == nil {
		return out
	}
	if spec.URL != "" && c.URL != "" {
		out[spec.URL] = c.URL
	}
	for _, k := range spec.Secrets {
		if v := c.Secrets[k]; v != "" {
			out[k] = v
		}
	}
	// one secret each side under different names (an API key is an API key)
	if len(spec.Secrets) == 1 && len(c.Secrets) == 1 && out[spec.Secrets[0]] == nil {
		for _, v := range c.Secrets {
			if v != "" {
				out[spec.Secrets[0]] = v
			}
		}
	}
	for _, k := range spec.Values {
		if v, ok := c.Values[k]; ok {
			out[k] = v
		}
	}
	return out
}

// connFrom takes the connection's part out of (cleaned) widget settings.
func connFrom(kind string, spec *plugins.Conn, settings map[string]any) connection {
	c := connection{Kind: kind, Values: map[string]any{}, Secrets: map[string]string{}}
	if spec.URL != "" {
		c.URL, _ = settings[spec.URL].(string)
	}
	for _, k := range spec.Secrets {
		if v, _ := settings[k].(string); v != "" {
			c.Secrets[k] = v
		}
	}
	for _, k := range spec.Values {
		if v, ok := settings[k]; ok {
			c.Values[k] = v
		}
	}
	return c
}

// without returns settings minus the connection's keys.
func without(settings map[string]any, spec *plugins.Conn) map[string]any {
	out := map[string]any{}
	for k, v := range settings {
		if !spec.Has(k) {
			out[k] = v
		}
	}
	return out
}

// sameService: the key migration and "new connection" merge on: kind,
// address (without a trailing slash), secrets and options.
func (c connection) sameService() string {
	if len(c.Values) == 0 { // stored empty maps come back as nil
		c.Values = nil
	}
	if len(c.Secrets) == 0 {
		c.Secrets = nil
	}
	b, _ := json.Marshal(struct {
		K, U string
		V    map[string]any
		S    map[string]string
	}{c.Kind, strings.TrimRight(strings.TrimSpace(c.URL), "/"), c.Values, c.Secrets})
	return string(b)
}

// effective returns the settings a widget runs with: its own, plus its
// connection's. Never send the result to a browser: it holds secrets.
func (s *Server) effective(ps pluginState, wd pluginWidget) map[string]any {
	if wd.Connection == "" {
		return wd.Settings
	}
	spec := s.connSpec(ps, wd.Plugin)
	c, ok := ps.conn(wd.Connection)
	if spec == nil || !ok {
		return wd.Settings
	}
	out := without(wd.Settings, spec)
	for k, v := range connValues(c, spec) {
		out[k] = v
	}
	return out
}

// effectiveWidget is wd with its effective settings.
func (s *Server) effectiveWidget(ps pluginState, wd pluginWidget) pluginWidget {
	wd.Settings = s.effective(ps, wd)
	return wd
}

const connNew = "new"

// widgetSettings checks settings sent for a widget and splits them for
// saving. conn: "" for own settings, "new" to make a connection from them
// (or reuse an equal one), else a connection id. prev: the widget's
// effective settings so far (masked secrets sent back keep them). It may add
// a connection to ps.
func (s *Server) widgetSettings(ps *pluginState, m *plugins.Manifest, in, prev map[string]any, conn, title string) (map[string]any, string, error) {
	in = restoreSecrets(m, in, prev)
	spec := m.ConnSpec()
	if conn == "" {
		clean, err := m.CleanSettings(in)
		return clean, "", err
	}
	if spec == nil {
		return nil, "", fmt.Errorf("%s widgets don't use connections", m.Name)
	}
	if conn == connNew {
		clean, err := m.CleanSettings(in)
		if err != nil {
			return nil, "", err
		}
		c := connFrom(spec.Kind, spec, clean)
		for _, have := range ps.Connections {
			if have.sameService() == c.sameService() {
				return without(clean, spec), have.ID, nil
			}
		}
		c.ID = newConnID()
		c.Name = uniqueConnName(*ps, autoConnName(m, c, title))
		ps.Connections = append(ps.Connections, c)
		return without(clean, spec), c.ID, nil
	}
	c, ok := ps.conn(conn)
	if !ok {
		return nil, "", errors.New("that connection doesn't exist any more")
	}
	if c.Kind != spec.Kind {
		return nil, "", fmt.Errorf("connection %q is for %s, not %s", c.Name, c.Kind, m.Name)
	}
	merged := without(in, spec)
	for k, v := range connValues(c, spec) {
		merged[k] = v
	}
	clean, err := m.CleanSettings(merged)
	if err != nil {
		return nil, "", fmt.Errorf("with connection %q: %w", c.Name, err)
	}
	return without(clean, spec), c.ID, nil
}

// autoConnName: "Pi-hole (192.168.1.2)", or the widget's title.
func autoConnName(m *plugins.Manifest, c connection, title string) string {
	name := m.Name
	if kn := kindNames[c.Kind]; kn != "" {
		name = kn
	}
	if u, err := url.Parse(c.URL); err == nil && u.Host != "" {
		return clip(name+" ("+u.Host+")", 60)
	}
	if t := strings.TrimSpace(title); t != "" {
		return clip(t, 60)
	}
	return clip(name, 60)
}

func uniqueConnName(ps pluginState, name string) string {
	taken := map[string]bool{}
	for _, c := range ps.Connections {
		taken[strings.ToLower(c.Name)] = true
	}
	if !taken[strings.ToLower(name)] {
		return name
	}
	for i := 2; ; i++ {
		n := fmt.Sprintf("%s %d", clip(name, 56), i)
		if !taken[strings.ToLower(n)] {
			return n
		}
	}
}

// kindNames: display names of kinds several plugins share.
var kindNames = map[string]string{"github": "GitHub"}

// connKind is a kind of connection the dashboard can make: which plugins
// use it and the settings it holds.
type connKind struct {
	Kind    string            `json:"kind"`
	Name    string            `json:"name"`
	Icon    string            `json:"icon,omitempty"`
	Plugins []string          `json:"plugins"`
	Fields  []plugins.Field   `json:"fields"`
	URLKey  string            `json:"urlKey,omitempty"`
	spec    *plugins.Conn     `json:"-"`
	m       *plugins.Manifest `json:"-"`
}

// connKinds lists the kinds of the installed plugins and CasaDash's own
// widgets, in a stable order.
func (s *Server) connKinds(ps pluginState) []connKind {
	var out []connKind
	idx := map[string]int{}
	add := func(m *plugins.Manifest) {
		if m == nil {
			return
		}
		spec := m.ConnSpec()
		if spec == nil {
			return
		}
		if i, ok := idx[spec.Kind]; ok {
			out[i].Plugins = append(out[i].Plugins, m.ID)
			return
		}
		name := m.Name
		if kn := kindNames[spec.Kind]; kn != "" {
			name = kn
		}
		idx[spec.Kind] = len(out)
		out = append(out, connKind{Kind: spec.Kind, Name: name, Icon: m.Icon, Plugins: []string{m.ID}, Fields: m.ConnFields(), URLKey: spec.URL, spec: spec, m: m})
	}
	for _, m := range builtinManifests {
		add(m)
	}
	for _, ip := range ps.Installed {
		if p := s.pkg(ip); p != nil {
			add(p.Manifest)
		}
	}
	return out
}

func findKind(kinds []connKind, kind string) (connKind, bool) {
	for _, k := range kinds {
		if k.Kind == kind {
			return k, true
		}
	}
	return connKind{}, false
}

// connView is a connection as the admin API shows it: secrets masked.
type connView struct {
	connection
	Widgets []string `json:"widgets"` // ids of the widgets using it
}

func maskConn(c connection) connection {
	out := c
	out.Secrets = map[string]string{}
	for k, v := range c.Secrets {
		if v != "" {
			out.Secrets[k] = tokenMask
		}
	}
	return out
}

// publicConn is a connection without secrets (backups, history): only
// which secrets were set is lost too, on purpose.
func publicConn(c connection) connection {
	out := c
	out.Secrets = nil
	return out
}

func (s *Server) handleConnections(w http.ResponseWriter, r *http.Request) {
	ps := s.loadPlugins(r.Context())
	conns := []connView{}
	for _, c := range ps.Connections {
		v := connView{connection: maskConn(c), Widgets: []string{}}
		for _, wd := range ps.Widgets {
			if wd.Connection == c.ID {
				v.Widgets = append(v.Widgets, wd.ID)
			}
		}
		conns = append(conns, v)
	}
	kinds := s.connKinds(ps)
	if kinds == nil {
		kinds = []connKind{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"connections": conns, "kinds": kinds})
}

type connBody struct {
	Name        string            `json:"name"`
	Kind        string            `json:"kind"`
	URL         string            `json:"url"`
	ExternalURL string            `json:"externalUrl"`
	Values      map[string]any    `json:"values"`
	Secrets     map[string]string `json:"secrets"`
	Tile        int64             `json:"tile"`
}

// cleanConn checks a connection sent by the admin against its kind's
// settings. prev: the stored one (masked secrets keep its values).
func (s *Server) cleanConn(ctx context.Context, ps pluginState, b connBody, prev *connection) (connection, error) {
	c := connection{Name: clip(b.Name, 60), Kind: strings.TrimSpace(b.Kind), Tile: b.Tile}
	if prev != nil {
		c.ID = prev.ID
		if c.Kind != prev.Kind {
			return c, errors.New("a connection's kind can't change: make a new one")
		}
	}
	if ext := strings.TrimSpace(b.ExternalURL); ext != "" {
		if u, err := url.Parse(ext); err != nil || !isHTTP(ext) || u.Host == "" || u.User != nil || len(ext) > 2000 {
			return c, errors.New("the external address must be an http(s) URL without a user name or password")
		}
		c.ExternalURL = ext
	}
	if c.Tile != 0 {
		tiles, err := s.store.Tiles(ctx)
		if err != nil {
			return c, err
		}
		if !slices.ContainsFunc(tiles, func(t store.Tile) bool { return t.ID == c.Tile && t.Widget == "" }) {
			return c, errors.New("the linked app doesn't exist")
		}
	}
	k, ok := findKind(s.connKinds(ps), c.Kind)
	if !ok {
		if prev == nil {
			return c, fmt.Errorf("no installed plugin uses %q connections", c.Kind)
		}
		// its plugin is gone: only name, external address and app change
		c.URL, c.Values, c.Secrets = prev.URL, prev.Values, prev.Secrets
		if c.Name == "" {
			c.Name = prev.Name
		}
		return c, nil
	}
	in := map[string]any{}
	if k.spec.URL != "" {
		in[k.spec.URL] = strings.TrimSpace(b.URL)
	}
	for _, key := range k.spec.Secrets {
		v := b.Secrets[key]
		if v == tokenMask && prev != nil {
			v = prev.Secrets[key]
			if v == "" && len(prev.Secrets) == 1 && len(k.spec.Secrets) == 1 {
				for _, pv := range prev.Secrets {
					v = pv
				}
			}
		}
		if v != "" {
			in[key] = v
		}
	}
	for _, key := range k.spec.Values {
		if v, ok := b.Values[key]; ok {
			in[key] = v
		}
	}
	clean, err := (&plugins.Manifest{Settings: k.Fields}).CleanSettings(in)
	if err != nil {
		return c, err
	}
	if k.spec.URL != "" {
		if u, _ := url.Parse(fmt.Sprint(clean[k.spec.URL])); u != nil && u.User != nil {
			return c, errors.New("put the user name and password in their own boxes, not in the address")
		}
	}
	got := connFrom(c.Kind, k.spec, clean)
	c.URL, c.Values, c.Secrets = got.URL, got.Values, got.Secrets
	if c.Name == "" {
		c.Name = autoConnName(k.m, c, "")
	}
	return c, nil
}

func (s *Server) handleConnectionCreate(w http.ResponseWriter, r *http.Request) {
	var b connBody
	if err := readJSON(r, &b); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.widgetMu.Lock()
	defer s.widgetMu.Unlock()
	ps := s.loadPlugins(r.Context())
	c, err := s.cleanConn(r.Context(), ps, b, nil)
	if err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	c.ID = newConnID()
	c.Name = uniqueConnName(ps, c.Name)
	ps.Connections = append(ps.Connections, c)
	if err := s.savePlugins(r.Context(), ps); err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, connView{connection: maskConn(c), Widgets: []string{}})
}

func (s *Server) handleConnectionUpdate(w http.ResponseWriter, r *http.Request) {
	var b connBody
	if err := readJSON(r, &b); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.widgetMu.Lock()
	defer s.widgetMu.Unlock()
	ps := s.loadPlugins(r.Context())
	i := slices.IndexFunc(ps.Connections, func(c connection) bool { return c.ID == r.PathValue("id") })
	if i < 0 {
		httpErr(w, http.StatusNotFound, "no such connection")
		return
	}
	prev := ps.Connections[i]
	c, err := s.cleanConn(r.Context(), ps, b, &prev)
	if err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if !strings.EqualFold(c.Name, prev.Name) {
		others := ps
		others.Connections = slices.Delete(slices.Clone(ps.Connections), i, i+1)
		c.Name = uniqueConnName(others, c.Name)
	}
	// every widget using it must still be valid with the new settings
	v := connView{connection: maskConn(c), Widgets: []string{}}
	ps.Connections[i] = c
	for _, wd := range ps.Widgets {
		if wd.Connection != c.ID {
			continue
		}
		v.Widgets = append(v.Widgets, wd.ID)
		if m := s.manifestFor(ps, wd.Plugin); m != nil {
			if _, err := m.CleanSettings(s.effective(ps, wd)); err != nil {
				httpErr(w, http.StatusBadRequest, fmt.Sprintf("widget %q: %v", widgetName(wd, m), err))
				return
			}
		}
	}
	if err := s.savePlugins(r.Context(), ps); err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, id := range v.Widgets {
		s.plugEng.Forget(id)
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleConnectionDelete(w http.ResponseWriter, r *http.Request) {
	s.widgetMu.Lock()
	defer s.widgetMu.Unlock()
	ps := s.loadPlugins(r.Context())
	id := r.PathValue("id")
	c, ok := ps.conn(id)
	if !ok {
		httpErr(w, http.StatusNotFound, "no such connection")
		return
	}
	var users []string
	for _, wd := range ps.Widgets {
		if wd.Connection == id {
			users = append(users, fmt.Sprintf("%q", widgetName(wd, s.manifestFor(ps, wd.Plugin))))
		}
	}
	if len(users) > 0 {
		httpErr(w, http.StatusConflict, fmt.Sprintf("%s is used by %s: give %s another connection or their own settings first",
			c.Name, strings.Join(users, ", "), map[bool]string{true: "it", false: "them"}[len(users) == 1]))
		return
	}
	ps.Connections = slices.DeleteFunc(ps.Connections, func(c connection) bool { return c.ID == id })
	if err := s.savePlugins(r.Context(), ps); err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleConnectionTest tries a connection (saved or not) with one of the
// plugins of its kind, using that plugin's defaults for everything else.
func (s *Server) handleConnectionTest(w http.ResponseWriter, r *http.Request) {
	var b struct {
		connBody
		ID string `json:"id"`
	}
	if err := readJSON(r, &b); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ps := s.loadPlugins(r.Context())
	var prev *connection
	if b.ID != "" {
		c, ok := ps.conn(b.ID)
		if !ok {
			httpErr(w, http.StatusNotFound, "no such connection")
			return
		}
		prev = &c
		b.Kind = c.Kind
	}
	c, err := s.cleanConn(r.Context(), ps, b.connBody, prev)
	if err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	k, ok := findKind(s.connKinds(ps), c.Kind)
	if !ok {
		httpErr(w, http.StatusBadRequest, "no installed plugin uses this connection, so it can't be tested")
		return
	}
	if c.Kind == "github" {
		writeJSON(w, http.StatusOK, s.testGitHub(r.Context(), c.Secrets["token"]))
		return
	}
	// the first plugin of the kind that runs with its defaults
	var lastErr error
	for _, id := range k.Plugins {
		m := s.manifestFor(ps, id)
		if m == nil || m.Widget == nil || plugins.BuiltinType(m.Widget.Type) {
			continue
		}
		clean, err := m.CleanSettings(connValues(c, m.ConnSpec()))
		if err != nil {
			lastErr = err
			continue
		}
		ip, _ := ps.find(id)
		res, err := s.plugEng.Run(plugins.WithRun(r.Context(), plugins.RunOpts{LAN: ip.granted("lan")}), m, clean)
		switch {
		case err != nil:
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": err.Error()})
		case res.Error != "":
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": res.Error})
		default:
			msg := "Works: " + m.Name + " answered"
			if n := len(res.Items) + len(res.Stats) + len(res.Meters); n > 0 {
				msg += fmt.Sprintf(" (%d values)", n)
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msg})
		}
		return
	}
	msg := "can't test this connection on its own: add a widget that uses it and press Test there"
	if lastErr != nil {
		msg += " (" + lastErr.Error() + ")"
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": msg})
}

// githubAPI is where the GitHub token test asks (a test may point it at a
// fake server).
var githubAPI = "https://api.github.com"

// testGitHub checks a GitHub token by reading its rate limit, which GitHub
// doesn't count against it.
func (s *Server) testGitHub(ctx context.Context, token string) map[string]any {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, githubAPI+"/rate_limit", nil)
	req.Header.Set("User-Agent", "CasaDash")
	req.Header.Set("Accept", "application/vnd.github+json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return map[string]any{"ok": false, "message": "GitHub didn't answer: " + scrub(err.Error(), token)}
	}
	defer resp.Body.Close()
	var body struct {
		Rate struct{ Limit, Remaining int } `json:"rate"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body)
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return map[string]any{"ok": false, "message": "GitHub refused the token: check it, or make a new one"}
	case resp.StatusCode != http.StatusOK:
		return map[string]any{"ok": false, "message": "GitHub answered " + resp.Status}
	case token == "":
		return map[string]any{"ok": true, "message": fmt.Sprintf("Works without a token: %d of %d requests an hour left", body.Rate.Remaining, body.Rate.Limit)}
	}
	return map[string]any{"ok": true, "message": fmt.Sprintf("The token works: %d of %d requests an hour left", body.Rate.Remaining, body.Rate.Limit)}
}

func scrub(s, secret string) string {
	if secret == "" {
		return s
	}
	return strings.ReplaceAll(s, secret, tokenMask)
}

// externalLinks points links a widget renders at the connection's external
// address: a link starting with the internal URL gets the external one in
// its place (the address the browser can reach).
func (s *Server) externalLinks(ps pluginState, wd pluginWidget, res plugins.Result) plugins.Result {
	c, ok := ps.conn(wd.Connection)
	if !ok || c.URL == "" {
		return res
	}
	ext := c.ExternalURL
	if ext == "" && c.Tile != 0 {
		ext = s.tileURL(c.Tile)
	}
	in := strings.TrimRight(c.URL, "/")
	ext = strings.TrimRight(ext, "/")
	if ext == "" || ext == in {
		return res
	}
	swap := func(l string) string {
		if l == in || strings.HasPrefix(l, in+"/") || strings.HasPrefix(l, in+"?") || strings.HasPrefix(l, in+"#") {
			return ext + l[len(in):]
		}
		return l
	}
	res.Link = swap(res.Link)
	if len(res.Items) > 0 {
		res.Items = slices.Clone(res.Items)
		for i := range res.Items {
			res.Items[i].Link = swap(res.Items[i].Link)
		}
	}
	return res
}

// ---------- migration ----------

// linkConnections gives every widget that holds its own connection settings
// a connection: an equal existing one (same kind, address, secrets and
// options) or a new one. Widgets without an address or secret, user-owned
// widgets and widgets of plugins that are gone keep their settings.
func (s *Server) linkConnections(ps *pluginState) (made, linked int) {
	byKey := map[string]string{}
	for _, c := range ps.Connections {
		if _, ok := byKey[c.sameService()]; !ok {
			byKey[c.sameService()] = c.ID
		}
	}
	for i := range ps.Widgets {
		wd := &ps.Widgets[i]
		if wd.Connection != "" || wd.Owner != 0 {
			continue
		}
		m := s.manifestFor(*ps, wd.Plugin)
		if m == nil {
			continue
		}
		spec := m.ConnSpec()
		if spec == nil {
			continue
		}
		c := connFrom(spec.Kind, spec, wd.Settings)
		if c.URL == "" && len(c.Secrets) == 0 {
			continue
		}
		id, ok := byKey[c.sameService()]
		if !ok {
			c.ID = newConnID()
			c.Name = uniqueConnName(*ps, autoConnName(m, c, wd.Title))
			ps.Connections = append(ps.Connections, c)
			byKey[c.sameService()] = c.ID
			id = c.ID
			made++
		}
		wd.Settings = without(wd.Settings, spec)
		wd.Connection = id
		linked++
	}
	return made, linked
}

// preConnectionsKey keeps the plugin state as it was before the migration
// (with its secrets, like the state itself; never in backups), in case the
// admin needs to go back to an older CasaDash.
const preConnectionsKey = "plugins-before-connections"

// migrateConnections turns widget settings into connections, once (0.20).
// Restoring an older backup clears ConnectionsSet, so its widgets are linked
// again, to the connections that already exist where they match.
func (s *Server) migrateConnections(ctx context.Context) error {
	s.widgetMu.Lock()
	defer s.widgetMu.Unlock()
	ps := s.loadPlugins(ctx)
	if ps.ConnectionsSet {
		return nil
	}
	var none json.RawMessage
	if ok, _ := s.store.GetJSON(ctx, preConnectionsKey, &none); !ok && len(ps.Widgets) > 0 {
		if err := s.store.SetJSON(ctx, preConnectionsKey, ps); err != nil {
			return fmt.Errorf("keeping the widgets as they were: %w", err)
		}
	}
	made, linked := s.linkConnections(&ps)
	ps.ConnectionsSet = true
	if err := s.savePlugins(ctx, ps); err != nil {
		return err
	}
	if linked > 0 {
		log.Printf("connections: %d widget(s) now share %d new connection(s)", linked, made)
	}
	s.plugEng.Forget("")
	return nil
}

// ---------- undo ----------

// undoConnection settles which connection a widget put back by undo uses.
// wd is the widget as history kept it (no secrets), cur the widget now,
// settings wd's settings with cur's own secrets.
func (s *Server) undoConnection(ps pluginState, m *plugins.Manifest, cur, wd pluginWidget, settings map[string]any, warnings *[]string) (map[string]any, string) {
	spec := m.ConnSpec()
	if spec == nil {
		return settings, ""
	}
	if wd.Connection != "" {
		if _, ok := ps.conn(wd.Connection); ok {
			return without(settings, spec), wd.Connection
		}
		*warnings = append(*warnings, fmt.Sprintf("widget %q used a connection that is gone: it keeps its own settings", widgetName(wd, m)))
	}
	c, ok := ps.conn(cur.Connection)
	if !ok {
		return settings, ""
	}
	// History from before the widget used a connection (or from before the
	// connections migration): if it names the same service, keep the
	// connection; otherwise the widget gets its own settings back, with the
	// secrets it uses now (as undo always keeps secrets as they are).
	snap := connFrom(spec.Kind, spec, settings)
	if strings.TrimRight(snap.URL, "/") == strings.TrimRight(c.URL, "/") && (len(snap.Values) == 0 && len(c.Values) == 0 || string(mustRaw(snap.Values)) == string(mustRaw(c.Values))) {
		return without(settings, spec), c.ID
	}
	eff := s.effective(ps, cur)
	for _, k := range spec.Secrets {
		if settings[k] == nil && eff[k] != nil {
			settings[k] = eff[k]
		}
	}
	return settings, ""
}

// ---------- backups ----------

// restoreConnections prepares the connections of a backup being restored
// (backups hold them without secrets). Connections that still exist keep
// their secrets. A backup from before connections has none: the ones here
// stay, and the migration links the backup's widgets to them again where
// address, secrets and options match (the widgets get their secrets from
// the widgets here first).
func (s *Server) restoreConnections(b *pluginState, cur pluginState) {
	if b.Connections == nil && !b.ConnectionsSet {
		b.Connections = slices.Clone(cur.Connections)
		return
	}
	for i, c := range b.Connections {
		if have, ok := cur.conn(c.ID); ok && have.Kind == c.Kind {
			b.Connections[i].Secrets = have.Secrets
		} else {
			b.Connections[i].Secrets = nil
		}
		if b.Connections[i].Name = clip(c.Name, 60); b.Connections[i].Name == "" {
			b.Connections[i].Name = c.Kind
		}
		if c.URL != "" && !isHTTP(c.URL) {
			b.Connections[i].URL = ""
		}
		if c.ExternalURL != "" && !isHTTP(c.ExternalURL) {
			b.Connections[i].ExternalURL = ""
		}
	}
	// widgets may name only connections the backup has
	for i, wd := range b.Widgets {
		if _, ok := b.conn(wd.Connection); wd.Connection != "" && !ok {
			b.Widgets[i].Connection = ""
		}
	}
}

// ---------- MCP ----------

// mcpListConnections lists connections for an assistant: never secrets,
// only which ones are set.
func (s *Server) mcpListConnections(ctx context.Context, _ map[string]any) (map[string]any, error) {
	ps := s.loadPlugins(ctx)
	kinds := s.connKinds(ps)
	tiles, _ := s.store.Tiles(ctx)
	type conn struct {
		ID          string   `json:"id"`
		Name        string   `json:"name"`
		Kind        string   `json:"kind"`
		URL         string   `json:"url,omitempty"`
		ExternalURL string   `json:"externalUrl,omitempty"`
		App         string   `json:"app,omitempty"`
		SecretsSet  []string `json:"secretsSet"`
		Plugins     []string `json:"plugins"`
		Widgets     []string `json:"widgets"`
	}
	out := []conn{}
	for _, c := range ps.Connections {
		e := conn{ID: c.ID, Name: c.Name, Kind: c.Kind, URL: c.URL, ExternalURL: c.ExternalURL, SecretsSet: []string{}, Plugins: []string{}, Widgets: []string{}}
		for _, t := range tiles {
			if t.ID == c.Tile && c.Tile != 0 {
				e.App = t.Name
			}
		}
		k, ok := findKind(kinds, c.Kind)
		for key, v := range c.Secrets {
			if v == "" {
				continue
			}
			label := key
			if ok {
				for _, f := range k.Fields {
					if f.Key == key {
						label = f.Label
					}
				}
			}
			e.SecretsSet = append(e.SecretsSet, label)
		}
		slices.Sort(e.SecretsSet)
		if ok {
			for _, id := range k.Plugins {
				if m := s.manifestFor(ps, id); m != nil {
					e.Plugins = append(e.Plugins, m.Name)
				}
			}
		}
		for _, wd := range ps.Widgets {
			if wd.Connection == c.ID {
				e.Widgets = append(e.Widgets, widgetName(wd, s.manifestFor(ps, wd.Plugin)))
			}
		}
		out = append(out, e)
	}
	res := map[string]any{"connections": out}
	if len(out) == 0 {
		res["note"] = "No connections yet. The user adds them in CasaDash (Settings → Plugins and connections → Connections), or by adding a widget of a plugin that needs an address or API key."
	}
	return res, nil
}
