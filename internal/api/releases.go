package api

// The Releases widget (one of CasaDash's own widgets): many projects in one
// widget, "N new of M tracked", release notes, and per-user "mark as
// viewed". Releases come from one shared, cached fetch per repository
// (internal/releases); the widget only reads that cache, so a dashboard full
// of visitors never makes more requests.
//
// What each user sees:
//   - visitors: the latest version of each project, nothing else (no
//     installed versions, no New / Up to date, no error details);
//   - signed-in users: New and Up to date, from what they marked as viewed
//     (store.ReleaseViews, per user) and the installed version.
// The optional GitHub token is a secret setting: masked, stripped from
// backups and history, registered with the diagnostics redactor.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/robogrikis/casadash/internal/plugins"
	"github.com/robogrikis/casadash/internal/releases"
	"github.com/robogrikis/casadash/internal/store"
)

const (
	releasesID = "releases"
	// the single-repository plugin that Releases replaces
	oldReleasesPlugin = "github-releases"
	// background checks (only with the notification switched on)
	projectsEvery = 30 * time.Minute
)

var releasesManifest = &plugins.Manifest{
	ID: releasesID, Name: "Releases", Version: "built-in", Icon: "mdi-package-up",
	Description: "New versions of the apps you run, many projects in one widget: GitHub, Forgejo / Gitea / Codeberg, Docker Hub and GHCR.",
	Widget:      &plugins.Widget{Type: "releases"},
	Settings: []plugins.Field{
		{Key: "projects", Label: "Projects", Type: "projects",
			Help: "A list of {\"provider\" (github, forgejo, dockerhub or ghcr), \"repo\" (owner/name; Docker Hub: name or namespace/name), \"base\" (Forgejo / Gitea server, default https://codeberg.org), \"name\", \"icon\", \"filter\" (regular expression for versions), \"pre\" (include pre-releases), \"installed\" (the version that runs here), \"container\" (a Docker container whose image tag is that version)}."},
		{Key: "token", Label: "GitHub token (optional)", Type: "secret",
			Help: "Only needed for many GitHub projects: GitHub allows 60 requests an hour without one. A fine-grained token with no permissions is enough. Stays on the server."},
	},
	Permissions: plugins.Permissions{Hosts: []string{"api.github.com", "codeberg.org", "hub.docker.com", "ghcr.io"}},
}

// relRow is one project as the widget shows it.
type relRow struct {
	I         int       `json:"i"` // its place in the widget's settings
	Key       string    `json:"key"`
	Name      string    `json:"name"`
	Icon      string    `json:"icon"`
	Link      string    `json:"link"` // the project's page
	Provider  string    `json:"provider"`
	Version   string    `json:"version,omitempty"`
	Title     string    `json:"title,omitempty"`
	URL       string    `json:"url,omitempty"` // the release's page
	Published time.Time `json:"published,omitzero"`
	Pre       bool      `json:"pre,omitempty"`
	Notes     bool      `json:"notes,omitempty"` // has release notes (GET .../notes)
	// signed-in users only
	Installed string `json:"installed,omitempty"`
	From      string `json:"from,omitempty"`   // typed | container
	Status    string `json:"status,omitempty"` // new | current
	Error     string `json:"error,omitempty"`
}

type relData struct {
	Tracked  int      `json:"tracked"`
	New      int      `json:"new"`
	Personal bool     `json:"personal"` // New / Up to date and mark as viewed (signed in)
	Projects []relRow `json:"projects"`
}

func widgetProjects(wd pluginWidget) []releases.Project {
	return releases.Projects(wd.Settings["projects"])
}

func widgetToken(wd pluginWidget) string {
	t, _ := wd.Settings["token"].(string)
	return t
}

// fetchProjects reads every project, a few at a time; projects never
// fetched before are waited for (up to ctx), the rest come from the cache.
func (s *Server) fetchProjects(ctx context.Context, ps []releases.Project, token string, force bool) []releases.Status {
	out := make([]releases.Status, len(ps))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, p := range ps {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out[i] = s.rel.Get(ctx, p, token, force)
		}()
	}
	wg.Wait()
	return out
}

// releasesResult is what a Releases widget shows to who (nil: a visitor).
func (s *Server) releasesResult(ctx context.Context, wd pluginWidget, who *identity, force bool) *plugins.Result {
	ps := widgetProjects(wd)
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	sts := s.fetchProjects(ctx, ps, widgetToken(s.effectiveWidget(s.loadPlugins(ctx), wd)), force)
	var views map[string]string
	var tags map[string]string
	if who != nil {
		views, _ = s.store.ReleaseViews(ctx, who.ID)
		for _, p := range ps {
			if p.Container != "" {
				tags = s.containerTags(ctx)
				break
			}
		}
	}
	d := relData{Tracked: len(ps), Personal: who != nil, Projects: make([]relRow, 0, len(ps))}
	for i, p := range ps {
		st := sts[i]
		row := relRow{I: i, Key: p.Key(), Name: p.Title(), Icon: p.IconName(), Link: p.Page(), Provider: p.Provider}
		if r := st.Latest; r != nil {
			row.Version, row.Title, row.URL, row.Published, row.Pre, row.Notes = r.Version, r.Title, r.URL, r.Published, r.Pre, r.Notes != ""
		}
		if who == nil {
			if row.Version == "" && st.Error != "" {
				row.Error = visitorWidgetError
			}
			d.Projects = append(d.Projects, row)
			continue
		}
		row.Error = st.Error
		if st.Latest != nil {
			row.Error = "" // an old list still shows; the error says only that a refresh failed
		}
		row.Installed, row.From = p.Install, "typed"
		if p.Container != "" {
			if t, ok := tags[p.Container]; ok && (p.Install == "" || versionTag(t)) {
				row.Installed, row.From = t, "container"
			}
		}
		if row.Installed == "" {
			row.From = ""
		}
		row.Status = releaseStatus(row.Version, row.Installed, views[row.Key])
		if row.Status == "new" {
			d.New++
		}
		d.Projects = append(d.Projects, row)
	}
	b, _ := json.Marshal(d)
	res := &plugins.Result{Type: "releases", Data: b, Fetched: time.Now()}
	return res
}

// releaseStatus: "new" unless the user marked this version as viewed, or
// the version that runs here is the same or newer; "" without a release.
func releaseStatus(latest, installed, viewed string) string {
	if latest == "" {
		return ""
	}
	if viewed == latest {
		return "current"
	}
	if installed != "" {
		if newer, ok := releases.Newer(latest, installed); ok && !newer {
			return "current"
		} else if !ok && strings.EqualFold(strings.TrimPrefix(latest, "v"), strings.TrimPrefix(installed, "v")) {
			return "current"
		}
	}
	return "new"
}

func versionTag(t string) bool {
	_, ok := releases.ParseVersion(t)
	return ok
}

// containerTags: each container's image tag, by container name, from the
// Docker hosts set up in CasaDash (kept two minutes).
func (s *Server) containerTags(ctx context.Context) map[string]string {
	s.relMu.Lock()
	defer s.relMu.Unlock()
	if s.relTags != nil && time.Since(s.relTagsAt) < 2*time.Minute {
		return s.relTags
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out := map[string]string{}
	for _, ep := range s.listAll(ctx) {
		for _, c := range ep.Containers {
			if _, ok := out[c.Name]; !ok {
				out[c.Name] = imageTag(c.Image)
			}
		}
	}
	s.relTags, s.relTagsAt = out, time.Now()
	return out
}

// imageTag: "lscr.io/linuxserver/jellyfin:10.10.3@sha256:..." → "10.10.3";
// no tag means "latest".
func imageTag(image string) string {
	if i := strings.IndexByte(image, '@'); i >= 0 {
		image = image[:i]
	}
	if i := strings.LastIndexByte(image, ':'); i > strings.LastIndexByte(image, '/') {
		return image[i+1:]
	}
	if strings.HasPrefix(image, "sha256") {
		return ""
	}
	return "latest"
}

// releasesWidget finds a Releases widget the caller may see.
func (s *Server) releasesWidget(r *http.Request) (pluginWidget, bool) {
	wd, _, ok := s.visibleWidget(r)
	return wd, ok && wd.Plugin == releasesID
}

// handleReleaseNotes: one project's release notes (Markdown; the browser
// renders it through the Notes widget's escaping renderer).
func (s *Server) handleReleaseNotes(w http.ResponseWriter, r *http.Request) {
	wd, ok := s.releasesWidget(r)
	if !ok {
		httpErr(w, http.StatusNotFound, "widget not found")
		return
	}
	ps := widgetProjects(wd)
	i, err := strconv.Atoi(r.URL.Query().Get("i"))
	if err != nil || i < 0 || i >= len(ps) {
		httpErr(w, http.StatusNotFound, "no such project")
		return
	}
	st := s.rel.Peek(ps[i])
	if st.Latest == nil {
		httpErr(w, http.StatusNotFound, "no release yet")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": ps[i].Title(), "link": ps[i].Page(), "version": st.Latest.Version,
		"title": st.Latest.Title, "url": st.Latest.URL, "published": st.Latest.Published, "pre": st.Latest.Pre, "notes": st.Latest.Notes})
}

// handleReleasesViewed marks projects of a widget as viewed by the signed-in
// user, at the version the widget shows now. An empty list marks them all.
func (s *Server) handleReleasesViewed(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Keys []string `json:"keys"`
	}
	if err := readJSON(r, &body); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	who, _ := userFrom(r.Context())
	wd, ok := s.releasesWidget(r)
	if !ok {
		httpErr(w, http.StatusNotFound, "widget not found")
		return
	}
	want := map[string]bool{}
	for _, k := range body.Keys {
		want[k] = true
	}
	seen := map[string]string{}
	for _, p := range widgetProjects(wd) {
		if len(want) > 0 && !want[p.Key()] {
			continue
		}
		if st := s.rel.Peek(p); st.Latest != nil {
			seen[p.Key()] = st.Latest.Version
		}
	}
	if err := s.store.MarkReleasesViewed(r.Context(), who.ID, seen); err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.releasesResult(r.Context(), wd, &who, false))
}

// handleReleasesRefresh asks again now (at most once a minute per repository).
func (s *Server) handleReleasesRefresh(w http.ResponseWriter, r *http.Request) {
	wd, ok := s.releasesWidget(r)
	if !ok || !mayChangeWidget(r.Context(), wd) {
		httpErr(w, http.StatusNotFound, "widget not found")
		return
	}
	who, _ := userFrom(r.Context())
	writeJSON(w, http.StatusOK, s.releasesResult(r.Context(), wd, &who, true))
}

// handleReleasesMerge replaces the single-repository "GitHub releases"
// widgets of the shared dashboard with one Releases widget, in the place of
// the first; their token carries over.
func (s *Server) handleReleasesMerge(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ps := s.loadPlugins(ctx)
	first := -1
	var projects []any
	var token, conn string
	enabled, private := false, true
	drop := map[string]bool{}
	for i, wd := range ps.Widgets {
		if wd.Plugin != oldReleasesPlugin || wd.Owner != 0 {
			continue
		}
		repo, _ := wd.Settings["repo"].(string)
		if repo == "" {
			continue
		}
		if first < 0 {
			first = i
		}
		drop[wd.ID] = true
		p := map[string]any{"provider": releases.GitHub, "repo": repo}
		// "jellyfin releases" → "jellyfin": the widget says releases already
		t := strings.TrimSpace(wd.Title)
		if low := strings.ToLower(t); strings.HasSuffix(low, " releases") {
			t = strings.TrimSpace(t[:len(t)-len(" releases")])
		}
		if t != "" && !strings.EqualFold(t, repo) {
			p["name"] = clip(t, 60)
		}
		projects = append(projects, p)
		// the token carries over: the first widget's connection, or its own token
		if conn == "" && token == "" && wd.Connection != "" {
			if _, ok := ps.conn(wd.Connection); ok {
				conn = wd.Connection
			}
		}
		if t, _ := wd.Settings["token"].(string); conn == "" && token == "" && t != "" {
			token = t
		}
		enabled = enabled || wd.Enabled
		private = private && wd.Private
	}
	if first < 0 {
		httpErr(w, http.StatusNotFound, "there are no GitHub releases widgets to merge")
		return
	}
	settings := map[string]any{"projects": projects}
	if token != "" {
		settings["token"] = token
	}
	clean, err := releasesManifest.CleanSettings(settings)
	if err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	old := ps.Widgets[first]
	nw := pluginWidget{ID: newWidgetID(), Plugin: releasesID, Title: "Releases", Enabled: enabled, Private: private, Settings: clean, Connection: conn}
	out := make([]pluginWidget, 0, len(ps.Widgets))
	for i, wd := range ps.Widgets {
		switch {
		case i == first:
			out = append(out, nw)
		case drop[wd.ID]:
		default:
			out = append(out, wd)
		}
	}
	ps.Widgets = out
	if err := s.savePlugins(ctx, ps); err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	// the new widget takes the first one's place in a group; the others' places go
	if err := s.store.RenameWidgetTiles(ctx, "plugin:"+old.ID, "plugin:"+nw.ID); err != nil {
		log.Printf("releases merge: %v", err)
	}
	// one widget for many projects: at least two cells wide and three high
	if tiles, err := s.store.Tiles(ctx); err == nil {
		for _, t := range tiles {
			if t.Widget != "plugin:"+nw.ID {
				continue
			}
			w, h := 1, 1
			if m := sizeRe.FindStringSubmatch(t.Size); m != nil {
				w, h = int(m[1][0]-'0'), int(m[2][0]-'0')
			}
			_ = s.store.SetTileSize(ctx, t.ID, fmt.Sprintf("%dx%d", max(w, 2), max(h, 3)))
		}
	}
	for id := range drop {
		s.plugEng.Forget(id)
		if id != old.ID {
			_ = s.store.DeleteWidgetTiles(ctx, "plugin:"+id)
		}
	}
	nw.Settings = masked(releasesManifest, nw.Settings)
	writeJSON(w, http.StatusOK, map[string]any{"widget": nw, "merged": len(drop)})
}

// ---------- notifications ----------

// checkProjects looks at every Releases widget's projects (the cache asks
// a service at most every 6 hours) and notifies versions newer than the
// ones seen before. The first time a project is seen, it is only noted.
// Runs only while the "projects" notification source is on.
func (s *Server) checkProjects(ctx context.Context) {
	var known map[string]string
	_, _ = s.store.GetJSON(ctx, "releases-known", &known)
	if known == nil {
		known = map[string]string{}
	}
	ps := s.loadPlugins(ctx)
	keep := map[string]bool{}
	changed := false
	for _, wd := range ps.Widgets {
		if wd.Plugin != releasesID {
			continue
		}
		projects := widgetProjects(wd)
		sts := s.fetchProjects(ctx, projects, widgetToken(s.effectiveWidget(ps, wd)), false)
		for i, p := range projects {
			keep[p.Key()] = true
			r := sts[i].Latest
			if r == nil {
				continue
			}
			k := p.Key() + "\x00" + p.Filter + fmt.Sprint(p.Pre)
			prev, seen := known[k]
			if prev == r.Version {
				continue
			}
			known[k], changed = r.Version, true
			if newer, ok := releases.Newer(r.Version, prev); !seen || ok && !newer {
				continue
			}
			body := "Released " + r.Published.Format("2 Jan 2006") + "."
			if r.Published.IsZero() {
				body = "A new tag on " + p.Host() + "."
			}
			if prev != "" {
				body += " Before: " + prev + "."
			}
			// the widget and project index let the bell show the notes and mark it seen
			data, _ := json.Marshal(map[string]any{"widget": wd.ID, "i": i, "key": p.Key(), "notes": r.Notes != ""})
			s.notify(ctx, store.Notification{Source: "projects", Severity: store.SevNotice, Subject: "project:" + p.Key(), Kind: "release",
				Title: p.Title() + " " + r.Version + " is out", Body: body, Data: data,
				Link: r.URL, Key: "rel:" + p.Key() + ":" + r.Version})
		}
	}
	for k := range known {
		if !keep[strings.SplitN(k, "\x00", 2)[0]] {
			delete(known, k)
			changed = true
		}
	}
	if changed {
		if err := s.store.SetJSON(ctx, "releases-known", known); err != nil {
			log.Printf("releases: %v", err)
		}
	}
}

// ---------- MCP ----------

func (s *Server) mcpReleases(ctx context.Context, args map[string]any) (map[string]any, error) {
	onlyNew, _ := args["new_only"].(bool)
	who, signed := userFrom(ctx)
	if !signed {
		return nil, errors.New("no user")
	}
	ps := s.loadPlugins(ctx)
	type proj struct {
		Name      string `json:"name"`
		Source    string `json:"source"`
		Latest    string `json:"latest,omitempty"`
		Published string `json:"published,omitempty"`
		Pre       bool   `json:"pre_release,omitempty"`
		Installed string `json:"installed,omitempty"`
		Status    string `json:"status,omitempty"` // new | up to date
		URL       string `json:"url,omitempty"`
		Widget    string `json:"widget"`
		Error     string `json:"error,omitempty"`
	}
	out := []proj{}
	seen := map[string]bool{}
	newCount, widgets := 0, 0
	for _, wd := range ps.Widgets {
		if wd.Plugin != releasesID || wd.Owner != 0 && wd.Owner != who.ID {
			continue
		}
		widgets++
		var d relData
		_ = json.Unmarshal(s.releasesResult(ctx, wd, &who, false).Data, &d)
		for _, row := range d.Projects {
			if seen[row.Key] {
				continue
			}
			seen[row.Key] = true
			status := map[string]string{"new": "new", "current": "up to date"}[row.Status]
			if status == "new" {
				newCount++
			} else if onlyNew {
				continue
			}
			p := proj{Name: row.Name, Source: row.Link, Latest: row.Version, Pre: row.Pre, Installed: row.Installed,
				Status: status, URL: row.URL, Widget: cmpOr(wd.Title, wd.ID), Error: row.Error}
			if !row.Published.IsZero() {
				p.Published = row.Published.Format("2006-01-02")
			}
			out = append(out, p)
		}
	}
	res := map[string]any{"projects": out, "new": newCount, "tracked": len(seen)}
	if widgets == 0 {
		res["note"] = "There is no Releases widget yet: add one in CasaDash (Settings → Widgets → Add a widget → Releases) to track projects."
	} else {
		res["note"] = "\"new\" means newer than what the token's user marked as viewed in the widget, or than the installed version when one is set."
	}
	return res, nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
