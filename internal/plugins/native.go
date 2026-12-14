package plugins

// Native plugins: plugins written with the casadash-plugins SDK and compiled
// into the CasaDash binary, so they run at full speed without the
// WebAssembly sandbox. They are trusted because they ship with CasaDash
// itself: nothing downloaded ever runs natively.
//
// They get the same input and produce the same output as code plugins, and
// go through the same checks: fetches only reach allowed hosts (with the
// same limits), secrets are scrubbed from output and logs, links must be
// http(s), sizes are capped.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
)

// NativeFunc runs a native plugin: input JSON in, output JSON out. fetch
// takes a request JSON and returns a response JSON, as in the WebAssembly
// ABI; lan does the same for LAN operations (lan.go). It matches
// sdk.NativeFunc in casadash-plugins.
type NativeFunc = func(ctx context.Context, input []byte, fetch func(req []byte) []byte, lan func(req []byte) []byte, log func(string)) []byte

// ParseNative reads the manifest of a native plugin. Its code section only
// gives the refresh time; there is no .wasm to check.
func ParseNative(b []byte) (*Manifest, error) {
	var m Manifest
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("manifest: %w", err)
	}
	if m.Code == nil {
		return nil, errors.New("manifest: a native plugin needs a code section")
	}
	m.Native = true
	m.Code.Wasm, m.Code.SHA256 = "", ""
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

func (e *Engine) runNative(ctx context.Context, m *Manifest, settings map[string]any, action string) (*Result, error) {
	fn := e.Natives[m.ID]
	if fn == nil {
		return nil, fmt.Errorf("native plugin %q is not part of this CasaDash", m.ID)
	}
	ctx, cancel := context.WithTimeout(ctx, codeTimeout)
	defer cancel()
	sc := newScrubber(m, settings)
	call := &wasmCall{e: e, m: m, allowed: allowedHosts(m, settings), scrub: sc}
	fetch := func(req []byte) []byte {
		b, _ := json.Marshal(call.fetch(ctx, req))
		return b
	}
	lc := &lanCall{e: e, widget: runOpts(ctx).Widget, settings: settings, m: m}
	lan := func(req []byte) []byte {
		b, _ := json.Marshal(lc.do(ctx, req))
		return b
	}
	logf := func(line string) {
		call.mu.Lock()
		defer call.mu.Unlock()
		if call.logLines < logLinesPerRun {
			call.logLines++
			log.Printf("plugin %s: %s", m.ID, sc.clip(line, logLineLimit))
		}
	}
	now := e.Now()
	in := e.input(settings, action, now, runOpts(ctx).State)
	done := make(chan []byte, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				b, _ := json.Marshal(map[string]string{"error": fmt.Sprintf("plugin crashed: %v", r)})
				done <- b
			}
		}()
		done <- fn(ctx, in, fetch, lan, logf)
	}()
	select {
	case out := <-done:
		if len(out) > maxOutput {
			return nil, errors.New("plugin output is larger than 4 MB")
		}
		return result(m, sc, now, out)
	case <-ctx.Done():
		// the run's fetches use ctx, so it ends soon after
		return nil, fmt.Errorf("plugin: %w", ErrTooSlow)
	}
}
