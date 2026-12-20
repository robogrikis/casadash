package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/robogrikis/casadash/internal/plugins"
)

// Background tasks and logs for Settings → Background tasks and Logs (admin with System only).
// Everything here was already collected for the diagnostics report; this
// shows it in the dashboard, with a "Run now" for each task.

type taskView struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Kind      string     `json:"kind"`  // system | widget
	Every     string     `json:"every"` // in plain words
	On        bool       `json:"on"`
	LastRun   *time.Time `json:"lastRun,omitempty"`
	NextRun   *time.Time `json:"nextRun,omitempty"`
	LastError string     `json:"lastError,omitempty"`
	Detail    string     `json:"detail,omitempty"`
	CanRun    bool       `json:"canRun"`
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	t = t.UTC()
	return &t
}

func everyWords(d time.Duration) string {
	switch {
	case d <= 0:
		return ""
	case d < time.Minute:
		return "every " + d.Round(time.Second).String()
	case d == time.Minute:
		return "every minute"
	case d < time.Hour:
		return "every " + strings.TrimSuffix(d.Round(time.Minute).String(), "0s")
	case d == time.Hour:
		return "every hour"
	}
	return "every " + strings.TrimSuffix(strings.TrimSuffix(d.Round(time.Hour).String(), "0s"), "0m")
}

// tasks lists what CasaDash does in the background.
func (s *Server) tasks(ctx context.Context) []taskView {
	st := s.loadSettings(ctx)
	out := []taskView{}

	// health checks
	if s.pinger != nil {
		t := taskView{ID: "health", Name: "Health checks", Kind: "system", Every: everyWords(s.pinger.Interval()), On: true, CanRun: true}
		var last time.Time
		down := 0
		res := s.pinger.Results()
		for _, r := range res {
			if r.Checked.After(last) {
				last = r.Checked
			}
			if !r.Up {
				down++
			}
		}
		t.LastRun = timePtr(last)
		if !last.IsZero() {
			t.NextRun = timePtr(last.Add(s.pinger.Interval()))
		}
		t.Detail = plural(len(res), "app") + " checked"
		if down > 0 {
			t.Detail += ", " + plural(down, "app") + " down"
		}
		out = append(out, t)
	}

	// the notification checks (notify.go)
	nt := s.notifier
	nt.mu.Lock()
	round, tok, det, rel, proj := nt.lastRound, nt.lastTok, nt.lastDet, nt.lastRel, nt.lastProj
	nt.mu.Unlock()
	sub := func(id, name string, on bool, every time.Duration, last time.Time, detail string) taskView {
		t := taskView{ID: id, Name: name, Kind: "system", Every: everyWords(every), On: on, LastRun: timePtr(last), Detail: detail, CanRun: on}
		if !on {
			t.Detail = "Off: turn it on under Notifications"
		} else if !last.IsZero() {
			t.NextRun = timePtr(last.Add(every))
		}
		return t
	}
	out = append(out,
		sub("notify", "Apps down and back up (notifications)", st.Notify.Health.On, notifyEvery, round, "Notifies when an app has been down for a few minutes"),
		sub("tokens", "API tokens about to expire", st.Notify.Tokens.On, time.Hour, tok, "Notifies a week before a token expires"),
		sub("detected", "New detected apps", st.Notify.Detected.On, detectedEvery, det, "Looks at Docker and plugins for apps not on the dashboard"),
		sub("releases", "New CasaDash and plugin versions", st.Notify.Releases.On, releasesEvery, rel, "Asks GitHub for the latest release and reads the official plugin catalog"),
		sub("projects", "New versions in Releases widgets", st.Notify.Projects.On, projectsEvery, proj, "Notifies when a project in a Releases widget has a new version"),
	)

	// the release check of the About page
	c := &s.releases
	c.mu.Lock()
	at, errText := c.at, c.err
	c.mu.Unlock()
	out = append(out, taskView{ID: "update", Name: "Update check (About page)", Kind: "system", Every: "when About is opened, at most every 12 hours",
		On: true, LastRun: timePtr(at), LastError: errText, CanRun: true, Detail: "Asks GitHub for the latest CasaDash release"})

	// restore points
	rp := taskView{ID: "restore", Name: "Restore points", Kind: "system", Every: "before the first change of each day and before risky changes", On: true, CanRun: true}
	if pts, err := s.store.RestorePoints(ctx); err == nil {
		rp.Detail = plural(len(pts), "restore point") + " kept (30 days)"
		if len(pts) > 0 {
			rp.LastRun = timePtr(pts[0].At)
		}
	}
	out = append(out, rp)

	// plugin widgets: each refreshes when someone looks at it, at most as
	// often as its plugin says
	ps := s.loadPlugins(ctx)
	stats := s.plugEng.Stats()
	for _, wd := range ps.Widgets {
		if builtinPkgs[wd.Plugin] != nil {
			continue // CasaDash's own widgets fetch nothing (Releases has its own shared cache)
		}
		m := s.manifestFor(ps, wd.Plugin)
		if m == nil || m.Widget == nil {
			continue
		}
		name := wd.Title
		if name == "" {
			name = m.Name
		} else if !strings.EqualFold(name, m.Name) {
			name += " (" + m.Name + ")"
		}
		t := taskView{ID: "widget:" + wd.ID, Name: name, Kind: "widget", On: wd.Enabled, CanRun: true}
		if d, err := m.Every(); err == nil {
			t.Every = everyWords(d) + " while someone looks at it"
		}
		if rs, ok := stats[wd.ID]; ok {
			t.LastRun, t.NextRun, t.LastError = timePtr(rs.LastRun), timePtr(rs.NextRun), rs.LastError
			t.Detail = plural(rs.Runs, "run") + ", " + plural(rs.Errors, "error")
			if rs.AvgMs > 0 {
				t.Detail += ", about " + (time.Duration(rs.AvgMs) * time.Millisecond).String() + " each"
			}
		} else {
			t.Detail = "Not run since CasaDash started"
		}
		if !wd.Enabled {
			t.Detail = "Hidden from the dashboard, so it doesn't run"
		}
		out = append(out, t)
	}
	return out
}

func (s *Server) handleTasks(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"tasks": s.tasks(r.Context())})
}

// handleTaskRun runs one task now. Checks that contact something run only
// when their switch is on, as they would on their own.
func (s *Server) handleTaskRun(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ctx := r.Context()
	st := s.loadSettings(ctx)
	now := time.Now()
	off := func() { httpErr(w, http.StatusConflict, "this task is off: turn it on under Notifications first") }
	nt := s.notifier
	switch id {
	case "health":
		if s.pinger == nil {
			httpErr(w, http.StatusNotFound, "no such task")
			return
		}
		s.pinger.Kick()
	case "notify":
		if !st.Notify.Health.On {
			off()
			return
		}
		nt.mu.Lock()
		nt.lastRound = now
		nt.mu.Unlock()
		s.checkHealth(ctx, st, now)
	case "tokens":
		if !st.Notify.Tokens.On {
			off()
			return
		}
		nt.mu.Lock()
		nt.lastTok = now
		nt.mu.Unlock()
		s.checkTokens(ctx, now)
	case "detected":
		if !st.Notify.Detected.On {
			off()
			return
		}
		nt.mu.Lock()
		nt.lastDet = now
		nt.mu.Unlock()
		items, _ := s.detectedApps(ctx)
		s.noticeDetected(ctx, items)
	case "releases":
		if !st.Notify.Releases.On {
			off()
			return
		}
		nt.mu.Lock()
		nt.lastRel = now
		nt.mu.Unlock()
		s.checkReleases(ctx)
	case "projects":
		if !st.Notify.Projects.On {
			off()
			return
		}
		nt.mu.Lock()
		nt.lastProj = now
		nt.mu.Unlock()
		s.checkProjects(ctx)
	case "update":
		s.latestRelease(ctx, true)
	case "restore":
		s.histMu.Lock()
		sn, err := s.snapshot(ctx)
		if err == nil {
			_, err = s.store.AddRestorePoint(ctx, "Saved by you", mustRaw(sn))
		}
		s.histMu.Unlock()
		if err != nil {
			httpErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	default:
		wid, ok := strings.CutPrefix(id, "widget:")
		if !ok || !s.runWidgetNow(ctx, wid) {
			httpErr(w, http.StatusNotFound, "no such task")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": s.tasks(ctx)})
}

// runWidgetNow drops a plugin widget's cached result and runs it again.
func (s *Server) runWidgetNow(ctx context.Context, id string) bool {
	ps := s.loadPlugins(ctx)
	for _, wd := range ps.Widgets {
		if wd.ID != id || builtinPkgs[wd.Plugin] != nil {
			continue
		}
		p := s.pluginPkg(ps, wd.Plugin)
		if p == nil || p.Manifest == nil || p.Manifest.Widget == nil {
			return false
		}
		s.plugEng.Forget(wd.ID)
		res := s.plugEng.Get(plugins.WithRun(ctx, s.runOpts(ps, wd)), wd.ID, p.Manifest, s.effective(ps, wd))
		s.keepState(ctx, wd, res.State)
		return true
	}
	return false
}

// handleLogs returns the recent log lines with secrets hidden. Addresses
// stay: the admin set them up, and they help to find the problem.
func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	lines := []string{}
	if s.logs != nil {
		red := s.redactor(r)
		for _, l := range s.logs.Lines() {
			lines = append(lines, red.Hide(l))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": lines})
}
