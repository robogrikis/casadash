package plugins

// Code plugins: WebAssembly modules run by wazero (pure Go, no CGO).
//
// The sandbox: no file system, no environment, no network of its own. The
// only way out is the host's fetch, which follows the same rules as no-code
// plugins (only allowed hosts, also after redirects; size and time limits).
// Memory and run time are capped, and secrets are scrubbed from the output.
//
// ABI (version 1), all numbers are i32 unless noted:
//
//	guest exports  memory
//	               casadash_alloc(size) -> ptr        buffer the host can write into
//	               casadash_run(ptr, len) -> i64      input JSON in, (ptr<<32 | len) of output JSON
//	               _initialize()                      optional, called once (reactor modules)
//	host imports   casadash.fetch(ptr, len) -> len    request JSON in; response length, or -1
//	               casadash.fetch_read(ptr)           copy the last response into the guest
//	               casadash.log(ptr, len)             a line for the server log
//
// Input:  {"settings": {...}, "now": "RFC 3339", "action": "id, when an action runs",
//          "state": what the last run returned as state, "dismissed": [suggestion keys]}
// Output: {"title", "link", "stats": [{label, value}], "meters": [{label, value, percent}],
//          "items": [{title, link, meta}], "data": any (for the plugin UI),
//          "suggestions": [{key, name, url, icon, description}], "state": any (max 64 KB), "error"}
// Fetch request:  {"method", "url", "headers": {}, "body", "insecure"}
// Fetch response: {"status", "headers": {}, "body", "error"}

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

const (
	codeTimeout    = 30 * time.Second // one whole run, fetches included
	codeMemPages   = 4096             // 256 MB
	maxFetches     = 16
	maxCodeBody    = 16 << 20 // per response; Pulse's state can be a few MB
	maxReqBody     = 256 << 10
	maxOutput      = 4 << 20
	maxData        = 1 << 20
	maxState       = 64 << 10
	maxSuggestions = 32
	maxCodeSize    = 32 << 20
	logLineLimit   = 500
	logLinesPerRun = 20
)

type wasmRuntime struct {
	// slots limits how many code plugins run at the same time, so a slow
	// plugin can't take every CPU core of a small LXC.
	slots    chan struct{}
	once     sync.Once
	err      error
	rt       wazero.Runtime
	mu       sync.Mutex
	compiled map[string]wazero.CompiledModule // by sha256
}

type callKey struct{}

// wasmCall is the state of one run, reachable from host functions via ctx.
type wasmCall struct {
	mu       sync.Mutex // native plugins may fetch from several goroutines
	e        *Engine
	m        *Manifest
	allowed  map[string]bool
	fetches  int
	pending  []byte
	logLines int
	scrub    scrubber
}

func (e *Engine) wasmInit() error {
	w := &e.wasm
	w.once.Do(func() {
		ctx := context.Background()
		w.slots = make(chan struct{}, max(1, min(4, runtime.NumCPU()/2)))
		cfg := wazero.NewRuntimeConfig().WithMemoryLimitPages(codeMemPages).WithCloseOnContextDone(true)
		w.rt = wazero.NewRuntimeWithConfig(ctx, cfg)
		w.compiled = map[string]wazero.CompiledModule{}
		if _, err := wasi_snapshot_preview1.Instantiate(ctx, w.rt); err != nil {
			w.err = fmt.Errorf("wasi: %w", err)
			return
		}
		_, w.err = w.rt.NewHostModuleBuilder("casadash").
			NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(hostFetch), []api.ValueType{api.ValueTypeI32, api.ValueTypeI32}, []api.ValueType{api.ValueTypeI32}).Export("fetch").
			NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(hostFetchRead), []api.ValueType{api.ValueTypeI32}, nil).Export("fetch_read").
			NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(hostLog), []api.ValueType{api.ValueTypeI32, api.ValueTypeI32}, nil).Export("log").
			Instantiate(ctx)
	})
	return w.err
}

func (e *Engine) compile(ctx context.Context, m *Manifest) (wazero.CompiledModule, error) {
	if err := e.wasmInit(); err != nil {
		return nil, err
	}
	w := &e.wasm
	w.mu.Lock()
	defer w.mu.Unlock()
	if c, ok := w.compiled[m.Code.SHA256]; ok {
		return c, nil
	}
	if e.LoadCode == nil {
		return nil, errors.New("code plugins are not available")
	}
	b, err := e.LoadCode(m)
	if err != nil {
		return nil, fmt.Errorf("plugin code: %w", err)
	}
	if err := CheckCode(m, b); err != nil {
		return nil, err
	}
	c, err := w.rt.CompileModule(ctx, b)
	if err != nil {
		return nil, fmt.Errorf("plugin code does not load: %w", err)
	}
	for _, name := range []string{"casadash_alloc", "casadash_run"} {
		if _, ok := c.ExportedFunctions()[name]; !ok {
			c.Close(ctx)
			return nil, fmt.Errorf("plugin code does not export %s", name)
		}
	}
	w.compiled[m.Code.SHA256] = c
	return c, nil
}

// CheckCode verifies a module against the manifest's checksum.
func CheckCode(m *Manifest, b []byte) error {
	if len(b) > maxCodeSize {
		return errors.New("plugin code is larger than 32 MB")
	}
	sum := sha256.Sum256(b)
	if hex.EncodeToString(sum[:]) != m.Code.SHA256 {
		return errors.New("plugin code does not match the checksum in its manifest")
	}
	return nil
}

// RunAction runs one of the plugin's declared actions (never cached).
func (e *Engine) RunAction(ctx context.Context, m *Manifest, settings map[string]any, action string) (*Result, error) {
	a, ok := m.Action(action)
	if !ok {
		return nil, fmt.Errorf("unknown action %q", action)
	}
	if m.Code == nil {
		if a.Request == nil {
			return nil, errors.New("this plugin has no actions")
		}
		return e.runRequest(ctx, m, settings, a.Request)
	}
	if m.Native {
		return e.runNative(ctx, m, settings, action)
	}
	return e.runCode(ctx, m, settings, action)
}

func (e *Engine) runCode(ctx context.Context, m *Manifest, settings map[string]any, action string) (*Result, error) {
	if err := e.wasmInit(); err != nil {
		return nil, err
	}
	select { // wait for a free slot; the time limit starts after that
	case e.wasm.slots <- struct{}{}:
		defer func() {
			<-e.wasm.slots
			// A run's memory (up to 256 MB) is garbage now. Hand it back to
			// the system right away: CasaDash often runs in a small LXC.
			debug.FreeOSMemory()
		}()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, codeTimeout)
	defer cancel()
	compiled, err := e.compile(ctx, m)
	if err != nil {
		return nil, err
	}
	sc := newScrubber(m, settings)
	call := &wasmCall{e: e, m: m, allowed: allowedHosts(m, settings), scrub: sc}
	ctx = context.WithValue(ctx, callKey{}, call)

	logw := &logWriter{id: m.ID, scrub: sc}
	cfg := wazero.NewModuleConfig().WithName("").WithStartFunctions().
		WithSysWalltime().WithSysNanotime().WithRandSource(rand.Reader).
		WithStdout(logw).WithStderr(logw)
	mod, err := e.wasm.rt.InstantiateModule(ctx, compiled, cfg)
	if err != nil {
		return nil, codeErr(ctx, "starting plugin", err)
	}
	defer mod.Close(context.Background())
	if f := mod.ExportedFunction("_initialize"); f != nil {
		if _, err := f.Call(ctx); err != nil {
			return nil, codeErr(ctx, "starting plugin", err)
		}
	}

	now := e.Now()
	in := e.input(settings, action, now, runOpts(ctx))
	ptr, err := writeGuest(ctx, mod, in)
	if err != nil {
		return nil, codeErr(ctx, "plugin", err)
	}
	ret, err := mod.ExportedFunction("casadash_run").Call(ctx, uint64(ptr), uint64(len(in)))
	if err != nil {
		return nil, codeErr(ctx, "plugin", err)
	}
	optr, olen := uint32(ret[0]>>32), uint32(ret[0])
	if olen > maxOutput {
		return nil, errors.New("plugin output is larger than 4 MB")
	}
	out, ok := mod.Memory().Read(optr, olen)
	if !ok {
		return nil, errors.New("plugin returned an invalid output pointer")
	}
	return result(m, sc, now, out)
}

// input is the JSON a run gets.
func (e *Engine) input(settings map[string]any, action string, now time.Time, opts RunOpts) []byte {
	input := map[string]any{"settings": settings, "now": now.Format(time.RFC3339)}
	if action != "" {
		input["action"] = action
	}
	if len(opts.State) > 0 && json.Valid(opts.State) {
		input["state"] = opts.State
	}
	if len(opts.Dismissed) > 0 {
		input["dismissed"] = opts.Dismissed
	}
	in, _ := json.Marshal(input)
	return in
}

// result checks a code or native plugin's output: secrets scrubbed, texts
// clipped, links http(s) only, sizes limited.
func result(m *Manifest, sc scrubber, now time.Time, out []byte) (*Result, error) {
	// values may be numbers or strings; str() formats both
	var raw struct {
		Title string `json:"title"`
		Link  string `json:"link"`
		Stats []struct {
			Label string `json:"label"`
			Value any    `json:"value"`
		} `json:"stats"`
		Meters []struct {
			Label   string  `json:"label"`
			Value   any     `json:"value"`
			Percent float64 `json:"percent"`
		} `json:"meters"`
		Items       []Item            `json:"items"`
		Data        any               `json:"data"`
		Suggestions []Suggestion      `json:"suggestions"`
		Found       map[string]string `json:"found"`
		State       json.RawMessage   `json:"state"`
		Error       string            `json:"error"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, errors.New("plugin output is not valid JSON")
	}
	if raw.Error != "" {
		return nil, errors.New(sc.clip(raw.Error, 300))
	}
	res := &Result{Type: "auto", Fetched: now, Title: sc.clip(raw.Title, 80), Link: safeLink(raw.Link, nil)}
	for i, s := range raw.Stats {
		if i == 12 {
			break
		}
		res.Stats = append(res.Stats, Stat{Label: sc.clip(s.Label, 40), Value: sc.clip(str(s.Value), 60)})
	}
	for i, mt := range raw.Meters {
		if i == 24 {
			break
		}
		res.Meters = append(res.Meters, Meter{Label: sc.clip(mt.Label, 60), Value: sc.clip(str(mt.Value), 60), Percent: max(0, min(100, mt.Percent))})
	}
	for i, it := range raw.Items {
		if i == maxItems {
			break
		}
		res.Items = append(res.Items, Item{Title: sc.clip(it.Title, 200), Link: safeLink(it.Link, nil), Meta: sc.clip(it.Meta, 120)})
	}
	seen := map[string]bool{}
	for _, sg := range raw.Suggestions {
		if len(res.Suggestions) == maxSuggestions {
			break
		}
		sg = Suggestion{Key: clip(sg.Key, 80), Name: sc.clip(sg.Name, 60), URL: safeLink(sg.URL, nil),
			Icon: clip(sg.Icon, 80), Description: sc.clip(sg.Description, 120)}
		if sg.Key == "" || sg.URL == "" || seen[sg.Key] {
			continue
		}
		seen[sg.Key] = true
		if sg.Name == "" {
			sg.Name = sg.URL
		}
		res.Suggestions = append(res.Suggestions, sg)
	}
	// only for the plugin's own text and url settings (never secrets)
	for _, f := range m.Settings {
		v, ok := raw.Found[f.Key]
		if !ok || (f.Type != "text" && f.Type != "url") || len(res.Found) == 8 {
			continue
		}
		if v = sc.clip(v, 200); v != "" {
			if res.Found == nil {
				res.Found = map[string]string{}
			}
			res.Found[f.Key] = v
		}
	}
	if len(raw.State) > 0 && string(raw.State) != "null" {
		if len(raw.State) > maxState {
			return nil, errors.New("plugin state is larger than 64 KB")
		}
		res.State = raw.State
	}
	if raw.Data != nil && m.UI != "" {
		b, err := json.Marshal(sc.walk(raw.Data))
		if err != nil || len(b) > maxData {
			return nil, errors.New("plugin data for its UI is larger than 1 MB")
		}
		res.Data = b
	}
	return res, nil
}

// codeErr explains a run that was stopped by the time limit.
// ErrTooSlow is returned when a code plugin ran out of time.
var ErrTooSlow = fmt.Errorf("took longer than %s and was stopped; CasaDash tries again in 5 minutes", codeTimeout)

func codeErr(ctx context.Context, what string, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("%s: %w", what, ErrTooSlow)
	}
	return fmt.Errorf("%s: %w", what, err)
}

func writeGuest(ctx context.Context, mod api.Module, b []byte) (uint32, error) {
	ret, err := mod.ExportedFunction("casadash_alloc").Call(ctx, uint64(len(b)))
	if err != nil {
		return 0, err
	}
	ptr := uint32(ret[0])
	if !mod.Memory().Write(ptr, b) {
		return 0, errors.New("casadash_alloc returned an invalid pointer")
	}
	return ptr, nil
}

// ---- host functions ----

type fetchReq struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
	// Insecure skips TLS certificate checks (self-signed homelab certificates).
	// Plugins should only set it when the user ticked a setting for it.
	Insecure bool `json:"insecure"`
}

type fetchResp struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    string            `json:"body"`
	Error   string            `json:"error,omitempty"`
}

func hostFetch(ctx context.Context, mod api.Module, stack []uint64) {
	call, _ := ctx.Value(callKey{}).(*wasmCall)
	b, ok := mod.Memory().Read(api.DecodeU32(stack[0]), api.DecodeU32(stack[1]))
	if call == nil || !ok {
		stack[0] = api.EncodeI32(-1)
		return
	}
	resp := call.fetch(ctx, b)
	call.pending, _ = json.Marshal(resp)
	stack[0] = api.EncodeI32(int32(len(call.pending)))
}

func hostFetchRead(ctx context.Context, mod api.Module, stack []uint64) {
	call, _ := ctx.Value(callKey{}).(*wasmCall)
	if call == nil {
		return
	}
	mod.Memory().Write(api.DecodeU32(stack[0]), call.pending)
	call.pending = nil
}

func hostLog(ctx context.Context, mod api.Module, stack []uint64) {
	call, _ := ctx.Value(callKey{}).(*wasmCall)
	b, ok := mod.Memory().Read(api.DecodeU32(stack[0]), api.DecodeU32(stack[1]))
	if call == nil || !ok || call.logLines >= logLinesPerRun {
		return
	}
	call.logLines++
	log.Printf("plugin %s: %s", call.m.ID, call.scrub.clip(string(b), logLineLimit))
}

func (c *wasmCall) fetch(ctx context.Context, raw []byte) fetchResp {
	var r fetchReq
	if err := json.Unmarshal(raw, &r); err != nil {
		return fetchResp{Error: "request is not valid JSON"}
	}
	c.mu.Lock()
	c.fetches++
	n := c.fetches
	c.mu.Unlock()
	if n > maxFetches {
		return fetchResp{Error: fmt.Sprintf("more than %d requests in one run", maxFetches)}
	}
	method := strings.ToUpper(r.Method)
	switch method {
	case "":
		method = http.MethodGet
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		return fetchResp{Error: "method not allowed"}
	}
	if len(r.Body) > maxReqBody {
		return fetchResp{Error: "request body is larger than 256 KB"}
	}
	u, err := checkTarget(r.URL, c.allowed)
	if err != nil {
		return fetchResp{Error: err.Error()}
	}
	var body io.Reader
	if r.Body != "" {
		body = strings.NewReader(r.Body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return fetchResp{Error: err.Error()}
	}
	for k, v := range r.Headers {
		if strings.EqualFold(k, "host") || strings.ContainsAny(k, " :\r\n") || strings.ContainsAny(v, "\r\n") {
			continue
		}
		req.Header.Set(k, v)
	}
	req.Header.Set("User-Agent", c.e.UserAgent)
	client := *c.e.client
	if r.Insecure {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // the user asked for it
		client.Transport = tr
	}
	client.CheckRedirect = func(rr *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if !c.allowed[strings.ToLower(rr.URL.Host)] && !c.allowed[strings.ToLower(rr.URL.Hostname())] {
			return fmt.Errorf("redirect to %s is not allowed for this plugin", rr.URL.Host)
		}
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return fetchResp{Error: "fetch failed: " + unwrapURLErr(err).Error()}
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxCodeBody+1))
	if err != nil {
		return fetchResp{Status: resp.StatusCode, Error: "reading response: " + err.Error()}
	}
	if len(b) > maxCodeBody {
		return fetchResp{Status: resp.StatusCode, Error: "response is larger than 16 MB"}
	}
	hdr := map[string]string{}
	for k := range resp.Header {
		hdr[k] = resp.Header.Get(k)
	}
	return fetchResp{Status: resp.StatusCode, Headers: hdr, Body: string(b)}
}

// checkTarget applies the URL rules shared by both kinds of plugins.
func checkTarget(raw string, allowed map[string]bool) (*url.URL, error) {
	if strings.ContainsAny(raw, " \t\r\n") {
		return nil, errors.New("URL contains spaces (check the settings)")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("URL must be http(s) (check the settings)")
	}
	if u.User != nil {
		return nil, errors.New("credentials in URLs are not allowed; use a secret setting")
	}
	if !allowed[strings.ToLower(u.Host)] && !allowed[strings.ToLower(u.Hostname())] {
		return nil, fmt.Errorf("this plugin may not contact %s", u.Host)
	}
	return u, nil
}

// ---- output safety ----

// scrubber removes secret setting values from text that leaves the server.
type scrubber struct{ secrets []string }

func newScrubber(m *Manifest, settings map[string]any) scrubber {
	var sc scrubber
	for _, f := range m.Settings {
		if f.Type != "secret" {
			continue
		}
		if s, ok := settings[f.Key].(string); ok && len(s) >= 4 {
			sc.secrets = append(sc.secrets, s)
		}
	}
	sort.Slice(sc.secrets, func(i, j int) bool { return len(sc.secrets[i]) > len(sc.secrets[j]) })
	return sc
}

// walk scrubs secrets from every string in decoded JSON.
func (sc scrubber) walk(v any) any {
	switch t := v.(type) {
	case string:
		for _, sec := range sc.secrets {
			t = strings.ReplaceAll(t, sec, "••••")
		}
		return t
	case []any:
		for i := range t {
			t[i] = sc.walk(t[i])
		}
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[sc.walk(k).(string)] = sc.walk(val)
		}
		return out
	}
	return v
}

func (sc scrubber) clip(s string, n int) string {
	for _, sec := range sc.secrets {
		s = strings.ReplaceAll(s, sec, "••••")
	}
	return clip(s, n)
}

// logWriter sends a plugin's stdout/stderr to the server log, a little of it.
type logWriter struct {
	id    string
	scrub scrubber
	lines int
	buf   bytes.Buffer
}

func (w *logWriter) Write(p []byte) (int, error) {
	if w.lines >= logLinesPerRun {
		return len(p), nil
	}
	w.buf.Write(p)
	for {
		line, err := w.buf.ReadString('\n')
		if err != nil {
			w.buf.Reset()
			w.buf.WriteString(line)
			if w.buf.Len() > logLineLimit {
				w.buf.Reset()
			}
			break
		}
		if w.lines < logLinesPerRun {
			w.lines++
			log.Printf("plugin %s: %s", w.id, w.scrub.clip(line, logLineLimit))
		}
	}
	return len(p), nil
}
