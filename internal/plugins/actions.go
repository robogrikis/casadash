package plugins

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// runRequest sends a Light plugin's action request. Its URL, headers and
// body are filled from the widget's settings only, and the URL must be a
// host the plugin may contact, like its fetch. The answer is not shown;
// only whether it worked.
func (e *Engine) runRequest(ctx context.Context, m *Manifest, settings map[string]any, r *ActionRequest) (*Result, error) {
	now := e.Now()
	allowed := allowedHosts(m, settings)
	target, err := checkTarget(render(r.URL, settings, now, nil), allowed)
	if err != nil {
		return nil, err
	}
	var body io.Reader
	if r.Body != "" {
		body = strings.NewReader(render(r.Body, settings, now, nil))
	}
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, r.Method, target.String(), body)
	if err != nil {
		return nil, err
	}
	for k, v := range r.Headers {
		if hv, ok := headerValue(v, settings, now); ok {
			req.Header.Set(k, hv)
		}
	}
	if body != nil && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("User-Agent", e.UserAgent)
	resp, err := e.restricted(allowed).Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", unwrapURLErr(err))
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s answered %s", target.Host, resp.Status)
	}
	if m.Widget == nil {
		return nil, errors.New("plugin has no widget")
	}
	return &Result{Type: m.Widget.Type, Fetched: now}, nil
}
