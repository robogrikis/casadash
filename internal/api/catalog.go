package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// The catalog of code plugins published by the casadash-plugins repository.
// CasaDash only reads it when an admin opens the plugin list.
const pluginCatalogURL = "https://raw.githubusercontent.com/robogrikis/casadash-plugins/dist/catalog.json"

type catalogEntry struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	Icon        string `json:"icon,omitempty"`
	Homepage    string `json:"homepage,omitempty"`
	Manifest    string `json:"manifest"` // absolute URL after loading
}

type catalogCache struct {
	mu      sync.Mutex
	entries []catalogEntry
	err     error
	at      time.Time
}

func (s *Server) remoteCatalog(ctx context.Context) ([]catalogEntry, error) {
	c := &s.pluginCatalog
	c.mu.Lock()
	defer c.mu.Unlock()
	ttl := 10 * time.Minute
	if c.err != nil {
		ttl = time.Minute
	}
	if !c.at.IsZero() && time.Since(c.at) < ttl {
		return c.entries, c.err
	}
	c.entries, c.err = fetchCatalog(ctx, s.catalogURL)
	c.at = time.Now()
	return c.entries, c.err
}

func fetchCatalog(ctx context.Context, raw string) ([]catalogEntry, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	base, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	req.Header.Set("User-Agent", "CasaDash")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("plugin catalog: %w", unwrapErr(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("plugin catalog: %s", resp.Status)
	}
	var doc struct {
		API     int            `json:"api"`
		Plugins []catalogEntry `json:"plugins"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc); err != nil {
		return nil, errors.New("plugin catalog is not valid JSON")
	}
	out := []catalogEntry{}
	for _, e := range doc.Plugins {
		ref, err := url.Parse(e.Manifest)
		if err != nil || e.ID == "" {
			continue
		}
		e.Manifest = base.ResolveReference(ref).String()
		e.Name, e.Description = clip(e.Name, 60), clip(e.Description, 300)
		if e.Homepage != "" {
			if u, err := url.Parse(e.Homepage); err != nil || (u.Scheme != "https" && u.Scheme != "http") {
				e.Homepage = ""
			}
		}
		out = append(out, e)
	}
	return out, nil
}

func unwrapErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func (s *Server) handlePluginCatalog(w http.ResponseWriter, r *http.Request) {
	entries, err := s.remoteCatalog(r.Context())
	if err != nil {
		httpErr(w, http.StatusBadGateway, err.Error())
		return
	}
	// plugins shipped with CasaDash (bundled or native) aren't installed from the repository
	shown := []catalogEntry{}
	for _, e := range entries {
		if s.bundled(e.ID) == nil {
			shown = append(shown, e)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugins": shown, "source": s.catalogURL})
}
