// Package plugins implements CasaDash plugins: manifests, settings
// validation, and the engine that runs no-code (declarative) plugins.
// See docs/plugins.md for the design.
package plugins

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/robogrikis/casadash/internal/releases"
)

// APIVersion is the manifest format this CasaDash understands.
const APIVersion = 1

type Manifest struct {
	API     int    `json:"api"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	// MinCasaDash is the oldest CasaDash release that can run this version
	// of the plugin, e.g. "0.20.0" (see docs/plugins.md, "Minimum CasaDash
	// version"). CasaDash 0.19 and older don't know the field and refuse the
	// manifest, so catalogs list such versions only under "releases".
	MinCasaDash string  `json:"minCasaDash,omitempty"`
	Description string  `json:"description,omitempty"`
	Author      string  `json:"author,omitempty"`
	License     string  `json:"license,omitempty"`
	Homepage    string  `json:"homepage,omitempty"`
	Icon        string  `json:"icon,omitempty"`
	Settings    []Field `json:"settings,omitempty"`
	Fetch       *Fetch  `json:"fetch,omitempty"`
	Code        *Code   `json:"code,omitempty"`
	// Native: compiled into CasaDash (see native.go). Never read from JSON,
	// so a downloaded manifest can't claim it.
	Native bool    `json:"-"`
	Widget *Widget `json:"widget,omitempty"`
	// UI is an HTML file next to manifest.json that draws the widget in a
	// sandboxed iframe. Light plugins get the fetched JSON as its data.
	UI string `json:"ui,omitempty"`
	// Actions are buttons the admin can press, e.g. "Pause blocking". Code
	// plugins run their code with Input.action set; Light plugins send the
	// action's request.
	Actions     []Action    `json:"actions,omitempty"`
	Permissions Permissions `json:"permissions,omitempty"`
	// Connection says which settings describe the service the plugin talks
	// to, so widgets can share them as a connection (see connection.go).
	// Optional: without it, a plugin with a secret setting gets one anyway.
	Connection *ConnectionSpec `json:"connection,omitempty"`
}

// Code makes a code plugin: a WebAssembly module run in a sandbox (see wasm.go).
type Code struct {
	Wasm   string `json:"wasm"`   // file name next to manifest.json
	SHA256 string `json:"sha256"` // hex checksum of the .wasm file
	Every  string `json:"every,omitempty"`
}

type Action struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Confirm string `json:"confirm,omitempty"` // question shown before it runs
	// Request is what a Light plugin's action sends (Light plugins only).
	Request *ActionRequest `json:"request,omitempty"`
}

// ActionRequest is one HTTP request built from the plugin's settings (never
// from fetched data), sent to a host the plugin may contact.
type ActionRequest struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    string            `json:"body,omitempty"`
}

type Field struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Type        string   `json:"type"` // text url urls number bool select secret; links, note, projects (built-in widgets only)
	Required    bool     `json:"required,omitempty"`
	Default     any      `json:"default,omitempty"`
	Help        string   `json:"help,omitempty"`
	Placeholder string   `json:"placeholder,omitempty"`
	Pattern     string   `json:"pattern,omitempty"`
	Min         *float64 `json:"min,omitempty"`
	Max         *float64 `json:"max,omitempty"`
	Options     []Option `json:"options,omitempty"`
}

type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type Fetch struct {
	URL string `json:"url"`
	// More (feeds only) renders to further feed addresses, one per line,
	// usually from a urls setting. Their items are merged with the main
	// feed's and sorted by date (see feeds.go).
	More    string            `json:"more,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Format  string            `json:"format"` // json | feed
	Every   string            `json:"every,omitempty"`
}

type Widget struct {
	Type  string `json:"type"` // list | stats
	Title string `json:"title,omitempty"`
	Items string `json:"items,omitempty"`
	Limit string `json:"limit,omitempty"`
	// List widgets: how items are drawn (list, cards or compact), how many
	// lines of item.text to show (0 to 3) and whether links open in a new
	// tab. Each is a template, usually filled from a setting.
	Layout string     `json:"layout,omitempty"`
	Lines  string     `json:"lines,omitempty"`
	NewTab string     `json:"newTab,omitempty"`
	Item   ItemTmpl   `json:"item,omitempty"`
	Stats  []StatTmpl `json:"stats,omitempty"`
}

type ItemTmpl struct {
	Title string `json:"title,omitempty"`
	Link  string `json:"link,omitempty"`
	Meta  string `json:"meta,omitempty"`
	// Image is a picture address; CasaDash fetches and caches it, browsers
	// load it from CasaDash. Text is a short summary, Source a short label
	// such as the feed an item came from.
	Image  string `json:"image,omitempty"`
	Text   string `json:"text,omitempty"`
	Source string `json:"source,omitempty"`
}

type StatTmpl struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type Permissions struct {
	Hosts []string `json:"hosts,omitempty"`
	// LAN: the plugin may ask CasaDash to search the local network (lan.go).
	// Native plugins only, and only once the admin granted it.
	LAN bool `json:"lan,omitempty"`
}

var (
	idRe      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	keyRe     = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]{0,39}$`)
	shaRe     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	uiRe      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,80}\.html$`)
	wasmRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,80}\.wasm$`)
	versionRe = regexp.MustCompile(`^\d+\.\d+\.\d+([-+][0-9A-Za-z.-]+)?$`)
	// minVersionRe: a CasaDash release, without the leading v
	minVersionRe = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
	hostRe       = regexp.MustCompile(`^[a-zA-Z0-9.-]+(:\d+)?$`)
)

// Parse decodes and validates a manifest.
func Parse(b []byte) (*Manifest, error) {
	var m Manifest
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("manifest: %w", err)
	}
	return &m, m.Validate()
}

// MinCasaDash reads only the minCasaDash field of a manifest, without
// checking the rest. CasaDash uses it when Parse fails, so a plugin made for
// a newer CasaDash (with fields this one doesn't know) is refused with
// "needs CasaDash X" instead of an unknown-field error. "" if there is none
// or it isn't a version.
func MinCasaDash(b []byte) string {
	var m struct {
		MinCasaDash string `json:"minCasaDash"`
	}
	if json.Unmarshal(b, &m) != nil || !minVersionRe.MatchString(m.MinCasaDash) {
		return ""
	}
	return m.MinCasaDash
}

func (m *Manifest) Validate() error {
	var errs []string
	bad := func(f string, a ...any) { errs = append(errs, fmt.Sprintf(f, a...)) }
	if m.API != APIVersion {
		bad("api must be %d (this CasaDash understands api %d)", APIVersion, APIVersion)
	}
	if !idRe.MatchString(m.ID) {
		bad("id must be lowercase letters, digits and '-' (max 40)")
	}
	if strings.TrimSpace(m.Name) == "" || len(m.Name) > 60 {
		bad("name is required (max 60 characters)")
	}
	if !versionRe.MatchString(m.Version) {
		bad("version must look like 1.2.3")
	}
	if m.MinCasaDash != "" && !minVersionRe.MatchString(m.MinCasaDash) {
		bad("minCasaDash must look like 0.20.0")
	}
	if m.ID == "links" || m.ID == "notes" || m.ID == "embed" || m.ID == "releases" {
		bad("id %s is taken by one of CasaDash's own widgets", m.ID)
	}
	if len(m.Description) > 300 {
		bad("description is too long (max 300)")
	}
	if m.Homepage != "" && !isWebURL(m.Homepage) {
		bad("homepage must be an http(s) URL")
	}
	seen := map[string]bool{}
	for i, f := range m.Settings {
		if !keyRe.MatchString(f.Key) || seen[f.Key] {
			bad("settings[%d]: key must be a unique identifier", i)
		}
		seen[f.Key] = true
		switch f.Type {
		case "text", "url", "urls", "number", "bool", "secret":
		case "select":
			if len(f.Options) == 0 {
				bad("settings[%d]: select needs options", i)
			}
		default:
			bad("settings[%d]: unknown type %q", i, f.Type)
		}
		if f.Pattern != "" {
			if _, err := regexp.Compile(f.Pattern); err != nil {
				bad("settings[%d]: bad pattern: %v", i, err)
			}
		}
	}
	for _, h := range m.Permissions.Hosts {
		if !hostRe.MatchString(h) {
			bad("permissions.hosts: %q is not a host name", h)
		}
	}
	if m.Permissions.LAN && !m.Native {
		bad("permissions.lan is only for native plugins (compiled into CasaDash)")
	}
	if c := m.Connection; c != nil {
		errs = append(errs, c.validate(m)...)
		// CasaDash 0.19 refuses the unknown field; saying so lets catalogs
		// keep offering older CasaDash the previous version
		if m.MinCasaDash == "" && !m.Native {
			bad("connection needs CasaDash 0.20: set minCasaDash to \"0.20.0\" or later")
		}
	}
	if m.UI != "" && !uiRe.MatchString(m.UI) {
		bad("ui must be an .html file name next to manifest.json")
	}
	if len(m.Actions) > 8 {
		bad("at most 8 actions")
	}
	actionSeen := map[string]bool{}
	for i, a := range m.Actions {
		if !keyRe.MatchString(a.ID) || actionSeen[a.ID] {
			bad("actions[%d]: id must be a unique identifier", i)
		}
		actionSeen[a.ID] = true
		if strings.TrimSpace(a.Label) == "" || len(a.Label) > 40 || len(a.Confirm) > 200 {
			bad("actions[%d]: label is required (max 40), confirm max 200", i)
		}
		switch {
		case m.Code != nil && a.Request != nil:
			bad("actions[%d]: request is for Light plugins; code plugins handle actions in their code", i)
		case m.Code == nil && a.Request == nil:
			bad("actions[%d]: a Light plugin's action needs a request", i)
		case a.Request != nil:
			switch a.Request.Method {
			case "GET", "POST", "PUT", "PATCH", "DELETE":
			default:
				bad("actions[%d]: request.method must be GET, POST, PUT, PATCH or DELETE", i)
			}
			if strings.TrimSpace(a.Request.URL) == "" {
				bad("actions[%d]: request.url is required", i)
			}
			if len(a.Request.Body) > 4096 {
				bad("actions[%d]: request.body is longer than 4 KB", i)
			}
			for k := range a.Request.Headers {
				if !headerOK(k) {
					bad("actions[%d]: request.headers: %q not allowed", i, k)
				}
			}
		}
	}
	switch {
	case m.Code != nil && m.Fetch != nil:
		bad("a plugin has either fetch (no-code) or code, not both")
	case m.Code != nil:
		if !m.Native && !wasmRe.MatchString(m.Code.Wasm) {
			bad("code.wasm must be a .wasm file name next to manifest.json")
		}
		if !m.Native && !shaRe.MatchString(m.Code.SHA256) {
			bad("code.sha256 must be the lowercase hex SHA-256 of the .wasm file")
		}
		if _, err := m.Every(); err != nil {
			bad("code.every: %v", err)
		}
		if m.Widget == nil {
			m.Widget = &Widget{Type: "auto"}
		}
		if m.Widget.Type != "auto" {
			bad("widget.type must be auto for code plugins (the code decides what to show)")
		}
	case m.Fetch == nil || m.Widget == nil:
		bad("fetch and widget are required for no-code plugins")
	default:
		switch m.Fetch.Format {
		case "json", "feed":
		default:
			bad("fetch.format must be json or feed")
		}
		if strings.TrimSpace(m.Fetch.URL) == "" {
			bad("fetch.url is required")
		}
		if _, err := m.Every(); err != nil {
			bad("fetch.every: %v", err)
		}
		for k := range m.Fetch.Headers {
			if !headerOK(k) {
				bad("fetch.headers: %q not allowed", k)
			}
		}
		if m.Fetch.More != "" && m.Fetch.Format != "feed" {
			bad("fetch.more is only for feeds")
		}
		switch m.Widget.Type {
		case "list":
			if m.Widget.Item.Title == "" {
				bad("list widget needs item.title (items \"\" means the whole response)")
			}
			if l := m.Widget.Layout; l != "" && !strings.Contains(l, "{{") && !validLayout(l) {
				bad("widget.layout must be list, cards or compact (or a template)")
			}
		case "stats":
			if len(m.Widget.Stats) == 0 || len(m.Widget.Stats) > 12 {
				bad("stats widget needs 1 to 12 stats")
			}
		default:
			bad("widget.type must be list or stats")
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func headerOK(k string) bool {
	return k != "" && !strings.EqualFold(k, "host") && !strings.ContainsAny(k, " :\r\n")
}

// Every is the cache time for fetched data (default 5m, minimum 30s).
func (m *Manifest) Every() (time.Duration, error) {
	every := ""
	if m.Fetch != nil {
		every = m.Fetch.Every
	} else if m.Code != nil {
		every = m.Code.Every
	}
	if every == "" {
		return 5 * time.Minute, nil
	}
	d, err := time.ParseDuration(every)
	if err != nil {
		return 0, err
	}
	if d < 30*time.Second {
		return 0, errors.New("must be at least 30s")
	}
	return d, nil
}

// Action returns the declared action with that id.
func (m *Manifest) Action(id string) (Action, bool) {
	for _, a := range m.Actions {
		if a.ID == id {
			return a, true
		}
	}
	return Action{}, false
}

// Secret reports whether a setting key is a secret.
func (m *Manifest) Secret(key string) bool {
	for _, f := range m.Settings {
		if f.Key == key {
			return f.Type == "secret"
		}
	}
	return false
}

// CleanSettings validates user input against the manifest, applies defaults
// and converts types. Unknown keys are dropped.
func (m *Manifest) CleanSettings(in map[string]any) (map[string]any, error) {
	out := map[string]any{}
	var errs []string
	for _, f := range m.Settings {
		v, ok := in[f.Key]
		if !ok || v == nil || v == "" {
			if f.Default != nil {
				v, ok = f.Default, true
			} else if f.Type == "bool" {
				v, ok = false, true
			} else {
				ok = false
			}
		}
		if !ok {
			if f.Required {
				errs = append(errs, f.Label+" is required")
			}
			continue
		}
		switch f.Type {
		case "number":
			n, err := toFloat(v)
			if err != nil {
				errs = append(errs, f.Label+" must be a number")
				continue
			}
			if (f.Min != nil && n < *f.Min) || (f.Max != nil && n > *f.Max) {
				errs = append(errs, fmt.Sprintf("%s must be between %v and %v", f.Label, deref(f.Min), deref(f.Max)))
				continue
			}
			out[f.Key] = n
		case "bool":
			b, isBool := v.(bool)
			if !isBool {
				errs = append(errs, f.Label+" must be true or false")
				continue
			}
			out[f.Key] = b
		case "urls":
			l, err := cleanURLs(v)
			if err != nil {
				errs = append(errs, f.Label+": "+err.Error())
				continue
			}
			if l != "" {
				out[f.Key] = l
			}
		case "links":
			l, err := cleanLinks(v)
			if err != nil {
				errs = append(errs, f.Label+": "+err.Error())
				continue
			}
			out[f.Key] = l
		case "projects": // the built-in Releases widget
			l, err := releases.Clean(v)
			if err != nil {
				errs = append(errs, f.Label+": "+err.Error())
				continue
			}
			out[f.Key] = l
		case "note": // the built-in Notes widget: plain text (Markdown)
			s, isText := v.(string)
			if !isText {
				errs = append(errs, f.Label+" must be text")
				continue
			}
			if len(s) > MaxNote {
				errs = append(errs, fmt.Sprintf("%s is too long (at most %d characters)", f.Label, MaxNote))
				continue
			}
			out[f.Key] = strings.ReplaceAll(s, "\r\n", "\n")
		default:
			s := strings.TrimSpace(fmt.Sprint(v))
			if len(s) > 2000 {
				errs = append(errs, f.Label+" is too long")
				continue
			}
			if f.Type == "url" && !isWebURL(s) {
				errs = append(errs, f.Label+" must be an http(s) URL")
				continue
			}
			if f.Type == "select" && !hasOption(f.Options, s) {
				errs = append(errs, f.Label+" has an unknown value")
				continue
			}
			if f.Pattern != "" && !regexp.MustCompile(f.Pattern).MatchString(s) {
				errs = append(errs, f.Label+" has the wrong format")
				continue
			}
			out[f.Key] = s
		}
	}
	if len(errs) > 0 {
		return out, errors.New(strings.Join(errs, "; "))
	}
	return out, nil
}

// MaxURLs is how many addresses a urls setting holds.
const MaxURLs = 9

// cleanURLs checks a urls setting: http(s) addresses, one per line (commas
// and spaces also separate them), no credentials, at most MaxURLs.
func cleanURLs(v any) (string, error) {
	var list []string
	switch t := v.(type) {
	case string:
		list = strings.FieldsFunc(t, func(r rune) bool { return r == '\n' || r == '\r' || r == ' ' || r == '\t' || r == ',' })
	case []any:
		for _, x := range t {
			s, ok := x.(string)
			if !ok {
				return "", errors.New("must be text")
			}
			list = append(list, strings.TrimSpace(s))
		}
	default:
		return "", errors.New("must be text")
	}
	var out []string
	seen := map[string]bool{}
	for _, s := range list {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		u, err := url.Parse(s)
		if err != nil || !isWebURL(s) || len(s) > 2000 {
			return "", fmt.Errorf("%q is not an http(s) URL", clipStr(s, 60))
		}
		if u.User != nil {
			return "", errors.New("addresses can't hold a user name or password")
		}
		out = append(out, s)
	}
	if len(out) > MaxURLs {
		return "", fmt.Errorf("at most %d addresses", MaxURLs)
	}
	return strings.Join(out, "\n"), nil
}

func clipStr(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func validLayout(s string) bool { return s == "list" || s == "cards" || s == "compact" }

func hasOption(opts []Option, v string) bool {
	for _, o := range opts {
		if o.Value == v {
			return true
		}
	}
	return false
}

func deref(f *float64) any {
	if f == nil {
		return "any"
	}
	return *f
}

func toFloat(v any) (float64, error) {
	switch n := v.(type) {
	case float64:
		return n, nil
	case int:
		return float64(n), nil
	case string:
		return strconv.ParseFloat(strings.TrimSpace(n), 64)
	case json.Number:
		return n.Float64()
	}
	return 0, errors.New("not a number")
}

func isWebURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}
