package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Plugin repositories. The official one is casadash-plugins: its plugins
// are reviewed by the CasaDash project ("verified"). The admin can add more
// repositories; their plugins are marked "not verified". CasaDash reads a
// repository's catalog only when an admin opens the plugin list.
const (
	officialBase     = "https://raw.githubusercontent.com/robogrikis/casadash-plugins/dist/"
	pluginCatalogURL = officialBase + "catalog.json"
	maxRepos         = 10
)

type catalogEntry struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	Icon        string `json:"icon,omitempty"`
	Homepage    string `json:"homepage,omitempty"`
	Kind        string `json:"kind,omitempty"` // light, sandboxed or native (as the repository says)
	Manifest    string `json:"manifest"`       // absolute URL after loading
}

type catalogDoc struct {
	Name    string
	Entries []catalogEntry
}

type catalogCache struct {
	mu  sync.Mutex
	doc catalogDoc
	err error
	at  time.Time
}

// repoCatalog is one repository as the plugin list shows it.
type repoCatalog struct {
	URL      string         `json:"url"`
	Name     string         `json:"name"`
	Verified bool           `json:"verified"`
	Error    string         `json:"error,omitempty"`
	Plugins  []catalogEntry `json:"plugins"`
}

// officialRoot is the folder the official catalog is published in; every
// plugin installed from below it is verified.
func (s *Server) officialRoot() string {
	return s.catalogURL[:strings.LastIndex(s.catalogURL, "/")+1]
}

func (s *Server) officialManifest(id string) string { return s.officialRoot() + id + "/manifest.json" }

// verified: native plugins and plugins from the official repository were
// reviewed by the CasaDash project; anything else was not.
func (s *Server) verified(src string) bool {
	return src == sourceNative || strings.HasPrefix(src, s.officialRoot())
}

func (s *Server) catalogFor(ctx context.Context, raw string) (catalogDoc, error) {
	s.catalogMu.Lock()
	c := s.catalogs[raw]
	if c == nil {
		c = &catalogCache{}
		s.catalogs[raw] = c
	}
	s.catalogMu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	ttl := 10 * time.Minute
	if c.err != nil {
		ttl = time.Minute
	}
	if !c.at.IsZero() && time.Since(c.at) < ttl {
		return c.doc, c.err
	}
	c.doc, c.err = fetchCatalog(ctx, raw)
	c.at = time.Now()
	return c.doc, c.err
}

func fetchCatalog(ctx context.Context, raw string) (catalogDoc, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	base, err := url.Parse(raw)
	if err != nil {
		return catalogDoc{}, err
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	req.Header.Set("User-Agent", "CasaDash")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return catalogDoc{}, fmt.Errorf("plugin catalog: %w", unwrapErr(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return catalogDoc{}, fmt.Errorf("plugin catalog: %s", resp.Status)
	}
	var doc struct {
		API     int            `json:"api"`
		Name    string         `json:"name"`
		Plugins []catalogEntry `json:"plugins"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc); err != nil {
		return catalogDoc{}, errors.New("plugin catalog is not valid JSON")
	}
	out := catalogDoc{Name: clip(doc.Name, 60), Entries: []catalogEntry{}}
	for _, e := range doc.Plugins {
		ref, err := url.Parse(e.Manifest)
		if err != nil || e.ID == "" {
			continue
		}
		mu := base.ResolveReference(ref)
		if mu.Scheme != "https" && mu.Scheme != "http" {
			continue
		}
		e.Manifest = mu.String()
		e.Name, e.Description, e.Version = clip(e.Name, 60), clip(e.Description, 300), clip(e.Version, 30)
		switch e.Kind {
		case "light", "sandboxed", "native":
		default:
			e.Kind = ""
		}
		if e.Homepage != "" {
			if u, err := url.Parse(e.Homepage); err != nil || (u.Scheme != "https" && u.Scheme != "http") {
				e.Homepage = ""
			}
		}
		out.Entries = append(out.Entries, e)
		if len(out.Entries) == 200 {
			break
		}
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

// repoName is a short name for a repository without one: host and path.
func repoName(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return clip(u.Host+strings.TrimSuffix(u.Path, "/catalog.json"), 60)
}

func hostOf(raw string) string {
	if u, err := url.Parse(raw); err == nil {
		return u.Host
	}
	return ""
}

func (s *Server) handlePluginCatalog(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ps := s.loadPlugins(ctx)
	urls := append([]string{s.catalogURL}, ps.Repos...)
	out := make([]repoCatalog, len(urls))
	var wg sync.WaitGroup
	for i, u := range urls {
		wg.Go(func() {
			rc := repoCatalog{URL: u, Verified: i == 0, Plugins: []catalogEntry{}}
			doc, err := s.catalogFor(ctx, u)
			if err != nil {
				rc.Error = err.Error()
			}
			// another repository's own name always comes with its address,
			// so it can't pass for the official one
			rc.Name = repoName(u)
			if doc.Name != "" {
				rc.Name = doc.Name + " (" + hostOf(u) + ")"
			}
			if i == 0 {
				rc.Name = "casadash-plugins"
			}
			for _, e := range doc.Entries {
				// plugins compiled into CasaDash install from the list, without
				// a download; another repository can't offer native code at all
				if s.native(e.ID) != nil || i > 0 && e.Kind == "native" {
					continue
				}
				rc.Plugins = append(rc.Plugins, e)
			}
			out[i] = rc
		})
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, map[string]any{"repos": out})
}

// handlePluginRepos replaces the list of extra plugin repositories.
func (s *Server) handlePluginRepos(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Repos []string `json:"repos"`
	}
	if err := readJSON(r, &body); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	repos, err := s.cleanRepos(body.Repos)
	if err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ps := s.loadPlugins(r.Context())
	ps.Repos = repos
	if err := s.savePlugins(r.Context(), ps); err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"repos": repos})
}

func (s *Server) cleanRepos(in []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{s.catalogURL: true}
	for _, raw := range in {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || len(raw) > 300 {
			return nil, fmt.Errorf("%q is not a catalog link (http or https, e.g. https://example.com/plugins/catalog.json)", clip(raw, 80))
		}
		if seen[raw] {
			continue
		}
		seen[raw] = true
		out = append(out, raw)
	}
	if len(out) > maxRepos {
		return nil, fmt.Errorf("at most %d extra repositories", maxRepos)
	}
	return out, nil
}
