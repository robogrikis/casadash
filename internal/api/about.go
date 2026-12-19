package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The About page: versions, links, and a check for a newer CasaDash release.
// The check runs only when an admin opens the page, at most twice a day, and
// asks GitHub for the latest release of CasaDash; nothing about this
// dashboard is sent.

const (
	repoURL          = "https://github.com/robogrikis/casadash"
	pluginsRepoURL   = "https://github.com/robogrikis/casadash-plugins"
	latestReleaseAPI = "https://api.github.com/repos/robogrikis/casadash/releases/latest"
	releaseCheckTTL  = 12 * time.Hour
)

type releaseInfo struct {
	Version   string    `json:"version"`
	URL       string    `json:"url"`
	Published time.Time `json:"published"`
	Notes     string    `json:"notes,omitempty"` // the release notes, as plain text
}

type releaseCache struct {
	mu     sync.Mutex
	latest *releaseInfo
	err    string
	at     time.Time
}

type aboutPlugin struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Kind    string `json:"kind"`
}

func (s *Server) handleAbout(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	latest, checked, errText := s.latestRelease(ctx, r.URL.Query().Get("check") == "1")
	out := map[string]any{
		"version":     s.version,
		"go":          runtime.Version(),
		"os":          runtime.GOOS + "/" + runtime.GOARCH,
		"started":     s.started.UTC(),
		"latest":      latest,
		"checked":     checked,
		"checkError":  errText,
		"newer":       latest != nil && newerVersion(latest.Version, s.version),
		"repo":        repoURL,
		"releases":    repoURL + "/releases",
		"pluginsRepo": pluginsRepoURL,
		"issues":      repoURL + "/issues",
		"docs":        repoURL + "/blob/main/docs/plugins.md",
		"review":      repoURL + "/blob/main/docs/plugin-review.md",
		"credits":     repoURL + "/blob/main/CREDITS.md",
		"license":     "AGPL-3.0-or-later",
		"update":      s.updateInfo(),
	}
	ps := s.loadPlugins(ctx)
	plugs := []aboutPlugin{}
	for _, p := range ps.Installed {
		if m := s.manifestFor(ps, p.ID); m != nil {
			plugs = append(plugs, aboutPlugin{ID: m.ID, Name: m.Name, Version: m.Version, Kind: pluginKind(m)})
		}
	}
	out["plugins"] = plugs
	writeJSON(w, http.StatusOK, out)
}

// latestRelease returns the cached latest release, asking GitHub when the
// cache is older than releaseCheckTTL (or force, after a minute).
func (s *Server) latestRelease(ctx context.Context, force bool) (*releaseInfo, time.Time, string) {
	c := &s.releases
	c.mu.Lock()
	defer c.mu.Unlock()
	age := time.Since(c.at)
	if !c.at.IsZero() && (age < releaseCheckTTL && !force || age < time.Minute) {
		return c.latest, c.at, c.err
	}
	rel, err := fetchLatestRelease(ctx, s.releaseURL)
	c.at = time.Now()
	if err != nil {
		c.err = err.Error() // keep the last good answer
	} else {
		c.latest, c.err = rel, ""
	}
	return c.latest, c.at, c.err
}

func fetchLatestRelease(ctx context.Context, api string) (*releaseInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, api, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "CasaDash")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("couldn't reach GitHub: %w", unwrapErr(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	var doc struct {
		Tag       string    `json:"tag_name"`
		URL       string    `json:"html_url"`
		Published time.Time `json:"published_at"`
		Body      string    `json:"body"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc); err != nil || doc.Tag == "" {
		return nil, fmt.Errorf("unexpected answer from GitHub")
	}
	if !strings.HasPrefix(doc.URL, repoURL+"/") {
		doc.URL = repoURL + "/releases"
	}
	return &releaseInfo{Version: doc.Tag, URL: doc.URL, Published: doc.Published, Notes: clip(doc.Body, 20000)}, nil
}

// newerVersion reports whether release a (e.g. "v0.7.0") is newer than the
// running version b. Development builds ("dev") never ask to update.
func newerVersion(a, b string) bool {
	pa, okA := parseVersion(a)
	pb, okB := parseVersion(b)
	if !okA || !okB {
		return false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

// meetsVersion reports whether CasaDash version have (e.g. "v0.20.1") can
// run something that needs at least min (e.g. "0.20.0"). No minimum always
// fits; development builds ("dev") count as new enough for anything; a
// minimum that isn't a version never fits.
func meetsVersion(have, min string) bool {
	if min == "" {
		return true
	}
	if _, ok := parseVersion(min); !ok {
		return false
	}
	if _, ok := parseVersion(have); !ok {
		return true
	}
	return !newerVersion(min, have)
}

func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	v, _, _ = strings.Cut(v, "-") // pre-release / build suffix
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
