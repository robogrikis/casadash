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
	Manifest    string `json:"manifest"`       // absolute URL after loading; "" if Needs is set
	// As read from the catalog (see docs/plugins.md, "Minimum CasaDash
	// version"): the CasaDash that version/manifest needs, and every
	// release with its own minimum. Both are resolved and emptied when the
	// catalog is loaded: Version, Manifest and Kind then name the newest
	// release this CasaDash can run.
	MinCasaDash string           `json:"minCasaDash,omitempty"`
	Releases    []catalogRelease `json:"releases,omitempty"`
	// Needs: no release runs on this CasaDash; this version is the oldest
	// that runs one. Later: a newer release than Version exists but needs a
	// newer CasaDash.
	Needs string        `json:"needs,omitempty"`
	Later *catalogLater `json:"later,omitempty"`
	// Update (plugin list only): newer than the version installed from
	// this repository, and runs on this CasaDash.
	Update bool `json:"update,omitempty"`
}

// catalogRelease is one version of a plugin in a catalog's "releases".
type catalogRelease struct {
	Version     string `json:"version"`
	Manifest    string `json:"manifest"`
	Kind        string `json:"kind,omitempty"`
	MinCasaDash string `json:"minCasaDash,omitempty"`
	Description string `json:"description,omitempty"` // if it differs from the entry's
}

type catalogLater struct {
	Version string `json:"version"`
	Needs   string `json:"needs"`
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
	c.doc, c.err = fetchCatalog(ctx, raw, s.version)
	c.at = time.Now()
	return c.doc, c.err
}

// fetchCatalog loads a repository's catalog.json and resolves each plugin
// to the newest release CasaDash version have can run.
func fetchCatalog(ctx context.Context, raw, have string) (catalogDoc, error) {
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
		// NewerPlugins: plugins no CasaDash before 0.20 can run. They are
		// kept out of "plugins" because 0.19 and older would offer them
		// and then fail to read their manifests.
		NewerPlugins []catalogEntry `json:"newerPlugins"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&doc); err != nil {
		return catalogDoc{}, errors.New("plugin catalog is not valid JSON")
	}
	out := catalogDoc{Name: clip(doc.Name, 60), Entries: []catalogEntry{}}
	seen := map[string]bool{}
	for _, e := range append(doc.Plugins, doc.NewerPlugins...) {
		if e.ID == "" || seen[e.ID] {
			continue
		}
		e, ok := resolveEntry(e, base, have)
		if !ok {
			continue
		}
		seen[e.ID] = true
		e.Name, e.Description = clip(e.Name, 60), clip(e.Description, 300)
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

// resolveEntry picks the newest release of a catalog entry that CasaDash
// version have can run. Without "releases" the entry's own version,
// manifest and minCasaDash are its only release. If none runs here, the
// entry comes back with Needs set and no manifest. ok is false if the entry
// has no usable release at all.
func resolveEntry(e catalogEntry, base *url.URL, have string) (catalogEntry, bool) {
	rels := e.Releases
	if len(rels) == 0 {
		rels = []catalogRelease{{Version: e.Version, Manifest: e.Manifest, Kind: e.Kind, MinCasaDash: e.MinCasaDash}}
	}
	if len(rels) > 50 {
		rels = rels[:50]
	}
	var best, newest *catalogRelease
	needs := ""
	for _, r := range rels {
		ref, err := url.Parse(r.Manifest)
		if err != nil || r.Manifest == "" {
			continue
		}
		mu := base.ResolveReference(ref)
		if mu.Scheme != "https" && mu.Scheme != "http" {
			continue
		}
		if _, ok := parseVersion(r.MinCasaDash); r.MinCasaDash != "" && !ok {
			continue // a requirement we can't read: never offer it
		}
		r.Manifest, r.Version = mu.String(), clip(r.Version, 30)
		switch r.Kind {
		case "light", "sandboxed", "native":
		case "":
			r.Kind = e.Kind
		default:
			r.Kind = ""
		}
		if newest == nil || newerVersion(r.Version, newest.Version) {
			newest = &r
		}
		if meetsVersion(have, r.MinCasaDash) {
			if best == nil || newerVersion(r.Version, best.Version) {
				best = &r
			}
		} else if needs == "" || newerVersion(needs, r.MinCasaDash) {
			needs = r.MinCasaDash
		}
	}
	if newest == nil {
		return e, false
	}
	e.MinCasaDash, e.Releases = "", nil
	switch e.Kind {
	case "light", "sandboxed", "native":
	default:
		e.Kind = ""
	}
	if best == nil {
		e.Version, e.Manifest, e.Kind, e.Needs = newest.Version, "", newest.Kind, needs
		return e, true
	}
	e.Version, e.Manifest, e.Kind = best.Version, best.Manifest, best.Kind
	if best.Description != "" {
		e.Description = best.Description
	}
	if newest != best && newerVersion(newest.Version, best.Version) {
		e.Later = &catalogLater{Version: newest.Version, Needs: newest.MinCasaDash}
	}
	return e, true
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
			root := u[:strings.LastIndex(u, "/")+1]
			for _, e := range doc.Entries {
				// plugins compiled into CasaDash install from the list, without
				// a download; another repository can't offer native code at all
				if s.native(e.ID) != nil || i > 0 && e.Kind == "native" {
					continue
				}
				if ip, ok := ps.find(e.ID); ok {
					e.Update = s.offersUpdate(ip, e, root)
				}
				rc.Plugins = append(rc.Plugins, e)
			}
			out[i] = rc
		})
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, map[string]any{"repos": out})
}

// offersUpdate: catalog entry e (from the repository published under root)
// is a newer version of installed plugin ip that this CasaDash can run.
// Only the repository the plugin came from offers its updates, and only
// newer versions (by semantic version, never a downgrade or a "different"
// version).
func (s *Server) offersUpdate(ip installedPlugin, e catalogEntry, root string) bool {
	if e.Needs != "" || e.Manifest == "" || ip.Source == sourceNative || !strings.HasPrefix(ip.Source, root) {
		return false
	}
	p := s.pkg(ip)
	if p == nil || p.Manifest == nil {
		return false
	}
	return newerVersion(e.Version, p.Manifest.Version)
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
