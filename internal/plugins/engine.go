package plugins

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxBody      = 2 << 20
	fetchTimeout = 10 * time.Second
	maxItems     = 50
)

// Result is what the browser receives for a widget: plain data, no secrets.
type Result struct {
	Type   string  `json:"type"`
	Title  string  `json:"title,omitempty"`
	Link   string  `json:"link,omitempty"`
	Items  []Item  `json:"items,omitempty"`
	Stats  []Stat  `json:"stats,omitempty"`
	Meters []Meter `json:"meters,omitempty"` // code plugins only
	// List widgets: layout (list, cards or compact; empty means list), lines
	// of item text to show, and whether links open in this tab.
	Layout  string `json:"layout,omitempty"`
	Lines   int    `json:"lines,omitempty"`
	SameTab bool   `json:"sameTab,omitempty"`
	// Warning is a problem that didn't stop the widget, e.g. one of several
	// feeds failed (admin only).
	Warning string `json:"warning,omitempty"`
	// Data is free-form JSON for a plugin's own UI (code plugins only).
	Data json.RawMessage `json:"data,omitempty"`
	// Suggestions are links a code plugin proposes as app tiles (admin only).
	Suggestions []Suggestion `json:"suggestions,omitempty"`
	// Found are values a code plugin found for its own text or url
	// settings, e.g. a device's address (admin only, for the widget editor).
	Found map[string]string `json:"found,omitempty"`
	// State is what a code plugin wants back on its next run (kept per widget
	// by the server; never sent to browsers).
	State json.RawMessage `json:"-"`

	Fetched time.Time `json:"fetched"`
	Error   string    `json:"error,omitempty"`
}

// Suggestion is a link a plugin proposes as an app tile. Key stays the same
// across runs, so the admin can dismiss it for good.
type Suggestion struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Icon        string `json:"icon,omitempty"`
	Description string `json:"description,omitempty"`
}

type Item struct {
	Title string `json:"title"`
	Link  string `json:"link,omitempty"`
	Meta  string `json:"meta,omitempty"`
	Icon  string `json:"icon,omitempty"` // built-in Links widget only
	// Image is an http(s) picture address. The server swaps it for its own
	// cached copy before sending the result to browsers (see the API).
	Image  string `json:"image,omitempty"`
	Text   string `json:"text,omitempty"`
	Source string `json:"source,omitempty"`
}

type Stat struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// Meter is a labelled bar, e.g. CPU 42%.
type Meter struct {
	Label   string  `json:"label"`
	Value   string  `json:"value,omitempty"`
	Percent float64 `json:"percent"`
}

// Engine runs no-code plugins and caches their results.
type Engine struct {
	UserAgent string
	Now       func() time.Time
	client    *http.Client
	// LoadCode returns the .wasm bytes of a code plugin (set by the server).
	LoadCode func(m *Manifest) ([]byte, error)
	// Natives are the plugins compiled into CasaDash, by id.
	Natives map[string]NativeFunc

	mu       sync.Mutex
	cache    map[string]cached
	inflight map[string]*flight
	stats    map[string]*RunStats
	wasm     wasmRuntime
	// LAN access (lan.go): addresses that answered DDP, by widget
	ddp map[string]map[netip.Addr]bool
	// tests only: address rule and DDP port
	lanAddrOK func(netip.Addr) bool
	ddpPort   int
}

// RunStats describes the runs of one widget since CasaDash started, for
// the diagnostics report.
type RunStats struct {
	Runs        int       `json:"runs"`
	Errors      int       `json:"errors"`
	FailsInRow  int       `json:"failsInRow"`
	LastRun     time.Time `json:"lastRun"`
	LastMs      int64     `json:"lastMs"`
	AvgMs       int64     `json:"avgMs"`
	MaxMs       int64     `json:"maxMs"`
	LastError   string    `json:"lastError,omitempty"`
	OutputBytes int       `json:"outputBytes"` // size of the last result
	NextRun     time.Time `json:"nextRun"`

	totalMs int64
}

// Stats returns a copy of the run statistics, by widget (cache key).
func (e *Engine) Stats() map[string]RunStats {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make(map[string]RunStats, len(e.stats))
	for k, v := range e.stats {
		out[k] = *v
	}
	return out
}

type cached struct {
	res   *Result
	at    time.Time
	ttl   time.Duration
	fails int // failed runs in a row
}

// flight is a run in progress; others asking for the same widget wait for it.
type flight struct {
	done chan struct{}
	res  *Result
}

// Retry delays after errors: 30 s, doubling up to 5 minutes. A code plugin
// that ran out of time waits the longest straight away, so a plugin that is
// too slow for the machine doesn't keep the CPU busy.
const (
	errRetry    = 30 * time.Second
	errRetryMax = 5 * time.Minute
)

func NewEngine(userAgent string) *Engine {
	return &Engine{UserAgent: userAgent, Now: time.Now, client: &http.Client{Timeout: fetchTimeout},
		cache: map[string]cached{}, inflight: map[string]*flight{}, stats: map[string]*RunStats{}}
}

// Get returns the widget result, from cache while it is fresh. Only one run
// per widget happens at a time: while it runs, others get the previous
// result, or wait for it if there is none.
func (e *Engine) Get(ctx context.Context, cacheKey string, m *Manifest, settings map[string]any) *Result {
	if m.Widget != nil && BuiltinType(m.Widget.Type) { // CasaDash's own widgets: nothing to fetch
		res := BuiltinResult(m.Widget.Type, settings)
		res.Fetched = e.Now()
		return res
	}
	key := cacheKey + "|" + settingsHash(m, settings)
	e.mu.Lock()
	c, ok := e.cache[key]
	if ok && e.Now().Sub(c.at) < c.ttl {
		e.mu.Unlock()
		return c.res
	}
	if f := e.inflight[key]; f != nil {
		e.mu.Unlock()
		if ok {
			return c.res
		}
		select {
		case <-f.done:
			return f.res
		case <-ctx.Done():
			return &Result{Type: m.Widget.Type, Error: "still loading", Fetched: e.Now()}
		}
	}
	f := &flight{done: make(chan struct{})}
	e.inflight[key] = f
	e.mu.Unlock()

	// finish the run even if this caller goes away: others wait for it
	start := time.Now()
	res, err := e.Run(context.WithoutCancel(ctx), m, settings)
	took := time.Since(start)
	ttl, _ := m.Every()
	fails := 0
	if err != nil {
		res = &Result{Type: m.Widget.Type, Error: err.Error(), Fetched: e.Now()}
		if ok && c.fails > 0 {
			fails = c.fails
		}
		fails++
		ttl = min(errRetryMax, errRetry<<min(fails-1, 10))
		if errors.Is(err, ErrTooSlow) {
			ttl = errRetryMax
		}
	}
	size := 0
	if b, err := json.Marshal(res); err == nil {
		size = len(b)
	}
	e.mu.Lock()
	e.cache[key] = cached{res: res, at: e.Now(), ttl: ttl, fails: fails}
	e.record(cacheKey, took, res.Error, size, fails, e.Now().Add(ttl))
	delete(e.inflight, key)
	e.mu.Unlock()
	f.res = res
	close(f.done)
	return res
}

func (e *Engine) record(widget string, took time.Duration, errText string, size, fails int, next time.Time) {
	st := e.stats[widget]
	if st == nil {
		st = &RunStats{}
		e.stats[widget] = st
	}
	ms := took.Milliseconds()
	st.Runs++
	st.totalMs += ms
	st.AvgMs = st.totalMs / int64(st.Runs)
	st.MaxMs = max(st.MaxMs, ms)
	st.LastMs = ms
	st.LastRun = e.Now()
	st.OutputBytes = size
	st.FailsInRow = fails
	st.NextRun = next
	if errText != "" {
		st.Errors++
		st.LastError = errText
	}
}

// Put makes res the widget's latest result, e.g. after an action that
// returns the whole widget, so the next refresh doesn't run it again.
func (e *Engine) Put(cacheKey string, m *Manifest, settings map[string]any, res *Result) {
	ttl, _ := m.Every()
	e.mu.Lock()
	defer e.mu.Unlock()
	for k := range e.cache {
		if strings.HasPrefix(k, cacheKey+"|") {
			delete(e.cache, k)
		}
	}
	e.cache[cacheKey+"|"+settingsHash(m, settings)] = cached{res: res, at: e.Now(), ttl: ttl}
}

// Peek returns the latest cached result of a widget without running it
// (nil if it hasn't run yet).
func (e *Engine) Peek(widgetID string) *Result {
	e.mu.Lock()
	defer e.mu.Unlock()
	for k, c := range e.cache {
		if strings.HasPrefix(k, widgetID+"|") {
			return c.res
		}
	}
	return nil
}

// Forget drops the cached results of one widget, or all with "".
func (e *Engine) Forget(widgetID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for k := range e.cache {
		if widgetID == "" || strings.HasPrefix(k, widgetID+"|") {
			delete(e.cache, k)
		}
	}
}

func settingsHash(m *Manifest, s map[string]any) string {
	b, _ := json.Marshal(struct {
		ID, V string
		S     map[string]any
	}{m.ID, m.Version, s})
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:8])
}

// Run fetches and renders once, without caching.
func (e *Engine) Run(ctx context.Context, m *Manifest, settings map[string]any) (*Result, error) {
	if m.Widget != nil && BuiltinType(m.Widget.Type) {
		res := BuiltinResult(m.Widget.Type, settings)
		res.Fetched = e.Now()
		return res, nil
	}
	if m.Native {
		return e.runNative(ctx, m, settings, "")
	}
	if m.Code != nil {
		return e.runCode(ctx, m, settings, "")
	}
	if m.Fetch == nil || m.Widget == nil {
		return nil, errors.New("plugin has no fetch/widget")
	}
	now := e.Now()
	target, err := e.target(m, settings, now)
	if err != nil {
		return nil, err
	}
	allowed := allowedHosts(m, settings)
	if m.Fetch.Format == "feed" && m.Fetch.More != "" {
		if more := strings.Fields(render(m.Fetch.More, m.publicSettings(settings), now, nil)); len(more) > 0 {
			return e.runFeeds(ctx, m, settings, target, more, allowed, now)
		}
	}
	body, final, err := e.fetchOne(ctx, m, settings, target, allowed, now)
	if err != nil {
		return nil, err
	}
	var data any
	if m.Fetch.Format == "feed" {
		f, err := parseFeed(body)
		if err != nil {
			return nil, err
		}
		data = f
	} else if err := json.Unmarshal(body, &data); err != nil {
		return nil, errors.New("response is not JSON")
	}
	res := renderWidget(m, settings, data, final, now)
	if m.UI != "" {
		if res.Data, err = uiData(m, settings, data); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// fetchOne GETs one address the plugin may contact and returns the body
// and the address it finally came from (after redirects).
func (e *Engine) fetchOne(ctx context.Context, m *Manifest, settings map[string]any, target *url.URL, allowed map[string]bool, now time.Time) ([]byte, *url.URL, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, nil, err
	}
	for k, v := range m.Fetch.Headers {
		if hv, ok := headerValue(v, settings, now); ok {
			req.Header.Set(k, hv)
		}
	}
	req.Header.Set("User-Agent", e.UserAgent)
	if m.Fetch.Format == "feed" {
		req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/xml;q=0.9, */*;q=0.5")
	} else if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "application/json")
	}
	resp, err := e.restricted(allowed).Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("fetch failed: %w", unwrapURLErr(err))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, nil, fmt.Errorf("reading response: %w", err)
	}
	if len(body) > maxBody {
		return nil, nil, errors.New("response is larger than 2 MB")
	}
	if resp.StatusCode >= 300 {
		return nil, nil, fmt.Errorf("%s answered %s", target.Host, resp.Status)
	}
	return body, resp.Request.URL, nil
}

// restricted is the HTTP client for one plugin run: redirects may only go
// to hosts the plugin may contact.
func (e *Engine) restricted(allowed map[string]bool) *http.Client {
	client := *e.client
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if !allowed[strings.ToLower(r.URL.Host)] && !allowed[strings.ToLower(r.URL.Hostname())] {
			return fmt.Errorf("redirect to %s is not allowed for this plugin", r.URL.Host)
		}
		return nil
	}
	return &client
}

// uiData is the fetched response for a Light plugin's own UI, with secret
// setting values scrubbed out.
func uiData(m *Manifest, settings map[string]any, data any) (json.RawMessage, error) {
	b, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	b, err = json.Marshal(newScrubber(m, settings).walk(v))
	if err != nil || len(b) > maxData {
		return nil, errors.New("data for the plugin's UI is larger than 1 MB")
	}
	return b, nil
}

// headerValue renders a header template; a header whose placeholders are all
// empty (e.g. an optional token left blank) is skipped.
func headerValue(tmpl string, settings map[string]any, now time.Time) (string, bool) {
	filled := false
	has := false
	out := tmplRe.ReplaceAllStringFunc(tmpl, func(match string) string {
		has = true
		sm := tmplRe.FindStringSubmatch(match)
		v := filter(lookup(settings, sm[1]), sm[2], now)
		if v != "" {
			filled = true
		}
		return v
	})
	return out, filled || !has
}

// target renders and checks the fetch URL.
func (e *Engine) target(m *Manifest, settings map[string]any, now time.Time) (*url.URL, error) {
	return checkTarget(render(m.Fetch.URL, settings, now, nil), allowedHosts(m, settings))
}

// AllowedHosts: the manifest's permissions plus hosts the user typed into
// url and urls settings.
func AllowedHosts(m *Manifest, settings map[string]any) map[string]bool {
	return allowedHosts(m, settings)
}

func allowedHosts(m *Manifest, settings map[string]any) map[string]bool {
	out := map[string]bool{}
	for _, h := range m.Permissions.Hosts {
		out[strings.ToLower(h)] = true
	}
	for _, f := range m.Settings {
		if f.Type != "url" && f.Type != "urls" {
			continue
		}
		s, _ := settings[f.Key].(string)
		for _, line := range strings.Fields(s) {
			if u, err := url.Parse(line); err == nil && u.Host != "" {
				out[strings.ToLower(u.Host)] = true
			}
		}
	}
	return out
}

// scope resolves "settings.x" to non-secret settings, everything else to data.
type scope struct {
	data     any
	settings map[string]any
}

func (m *Manifest) publicSettings(s map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range s {
		if !m.Secret(k) {
			out[k] = v
		}
	}
	return out
}

func (sc scope) render(tmpl string, now time.Time) string {
	return tmplRe.ReplaceAllStringFunc(tmpl, func(match string) string {
		sm := tmplRe.FindStringSubmatch(match)
		path := strings.TrimSpace(sm[1])
		var v any
		if rest, ok := strings.CutPrefix(path, "settings."); ok {
			v = lookup(sc.settings, rest)
		} else {
			v = lookup(sc.data, path)
		}
		return filter(v, sm[2], now)
	})
}

func renderWidget(m *Manifest, settings map[string]any, data any, base *url.URL, now time.Time) *Result {
	pub := m.publicSettings(settings)
	root := scope{data, pub}
	w := m.Widget
	res := &Result{Type: w.Type, Fetched: now}
	res.Title = clip(root.render(w.Title, now), 80)
	switch w.Type {
	case "list":
		arr, _ := lookup(data, w.Items).([]any)
		limit := 10
		if w.Limit != "" {
			// limit may use settings directly ({{count}}) or settings.count
			l := scope{pub, pub}.render(w.Limit, now)
			if n, err := strconv.Atoi(strings.TrimSpace(l)); err == nil {
				limit = n
			} else if f, err := strconv.ParseFloat(strings.TrimSpace(l), 64); err == nil {
				limit = int(f)
			}
		}
		limit = max(1, min(limit, maxItems))
		res.Items = []Item{}
		for _, it := range arr {
			if len(res.Items) >= limit {
				break
			}
			sc := scope{it, pub}
			title := clip(sc.render(w.Item.Title, now), 200)
			if title == "" {
				title = "(untitled)"
			}
			it := Item{
				Title: title,
				Link:  safeLink(sc.render(w.Item.Link, now), base),
				Meta:  clip(sc.render(w.Item.Meta, now), 120),
			}
			if w.Item.Image != "" {
				it.Image = safeImage(sc.render(w.Item.Image, now), base)
			}
			if w.Item.Text != "" {
				it.Text = clip(sc.render(w.Item.Text, now), 300)
			}
			if w.Item.Source != "" {
				it.Source = clip(sc.render(w.Item.Source, now), 60)
			}
			res.Items = append(res.Items, it)
		}
		set := scope{pub, pub} // like limit: {{layout}} or {{settings.layout}}
		if l := strings.TrimSpace(set.render(w.Layout, now)); validLayout(l) && l != "list" {
			res.Layout = l
		}
		if n, err := strconv.ParseFloat(strings.TrimSpace(set.render(w.Lines, now)), 64); err == nil {
			res.Lines = max(0, min(int(n), 3))
		}
		if v := strings.TrimSpace(set.render(w.NewTab, now)); v == "false" || v == "0" || v == "no" {
			res.SameTab = true
		}
	case "stats":
		for _, st := range w.Stats {
			res.Stats = append(res.Stats, Stat{Label: clip(st.Label, 40), Value: clip(root.render(st.Value, now), 60)})
		}
	}
	if feed, ok := lookup(data, "feed.link").(string); ok {
		res.Link = safeLink(feed, base)
	}
	return res
}

// safeLink keeps only http(s) links, resolving relative ones against base.
func safeLink(s string, base *url.URL) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	if base != nil && !u.IsAbs() {
		u = base.ResolveReference(u)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	return u.String()
}

// MaxImageURL is the longest picture address kept.
const MaxImageURL = 2000

// safeImage keeps only http(s) picture addresses without credentials,
// resolving relative ones against base.
func safeImage(s string, base *url.URL) string {
	l := safeLink(s, base)
	if l == "" || len(l) > MaxImageURL {
		return ""
	}
	if u, err := url.Parse(l); err != nil || u.User != nil || u.Host == "" {
		return ""
	}
	return l
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func unwrapURLErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}
