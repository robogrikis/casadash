package api

// Notification center: a bell in the header (admin only, never shown to
// visitors) that collects what needs attention, and optionally pushes it to
// Discord or a webhook. Sources, each switched on or off on its own:
//   - apps down for 5 minutes, and back up (from health checks);
//   - AI requests waiting for approval, and changes an AI made without one;
//   - new detected apps (Docker, the network scan, plugins when they run);
//   - API tokens about to expire;
//   - new CasaDash releases and plugin updates: off by default, because it
//     makes CasaDash ask GitHub on its own every 12 hours;
//   - new releases of the projects in Releases widgets: off by default,
//     because it makes CasaDash ask their services in the background
//     (each at most every 6 hours).
// Push destinations hold their URLs and tokens as secrets: masked for the
// admin, stripped for visitors, backups and diagnostics.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/robogrikis/casadash/internal/health"
	"github.com/robogrikis/casadash/internal/store"
)

const (
	downAfter       = 5 * time.Minute
	tokenWarnBefore = 7 * 24 * time.Hour
	notifyEvery     = time.Minute
	detectedEvery   = 10 * time.Minute
	releasesEvery   = 12 * time.Hour
)

// NotifySource is one source's switches: shown in the bell, and pushed.
type NotifySource struct {
	On   bool `json:"on"`
	Push bool `json:"push"`
}

// NotifyDest is a push destination. URL and Token are secrets.
type NotifyDest struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"` // discord | webhook
	Name     string `json:"name"`
	URL      string `json:"url"`
	Token    string `json:"token,omitempty"` // webhook: sent as Authorization: Bearer
	Enabled  bool   `json:"enabled"`
	HasURL   bool   `json:"hasUrl,omitempty"`
	HasToken bool   `json:"hasToken,omitempty"`
}

type NotifySettings struct {
	Health   NotifySource `json:"health"`
	Actions  NotifySource `json:"actions"`  // AI requests waiting
	AI       NotifySource `json:"ai"`       // changes an AI made without approval
	Detected NotifySource `json:"detected"` // new detected apps
	Tokens   NotifySource `json:"tokens"`   // API tokens about to expire
	Releases NotifySource `json:"releases"` // off by default: asks GitHub
	Reports  NotifySource `json:"reports"`  // problems users report from the dashboard
	Projects NotifySource `json:"projects"` // new releases in Releases widgets; off by default: asks in the background
	// HealthSkip: groups whose apps don't notify
	HealthSkip []int64 `json:"healthSkip"`
	// Quiet hours: nothing is pushed between From and To (the bell still
	// collects), in the dashboard's time zone.
	Quiet struct {
		On   bool   `json:"on"`
		From string `json:"from"` // "22:00"
		To   string `json:"to"`   // "07:00"
	} `json:"quiet"`
	Dests []NotifyDest `json:"dests"`
}

func defaultNotify() NotifySettings {
	n := NotifySettings{
		Health: NotifySource{On: true}, Actions: NotifySource{On: true}, AI: NotifySource{On: true},
		Detected: NotifySource{On: true}, Tokens: NotifySource{On: true}, Reports: NotifySource{On: true},
		HealthSkip: []int64{}, Dests: []NotifyDest{},
	}
	n.Quiet.From, n.Quiet.To = "22:00", "07:00"
	return n
}

func (n NotifySettings) source(name string) NotifySource {
	switch name {
	case "health":
		return n.Health
	case "actions":
		return n.Actions
	case "ai":
		return n.AI
	case "detected":
		return n.Detected
	case "tokens":
		return n.Tokens
	case "releases":
		return n.Releases
	case "reports":
		return n.Reports
	case "projects":
		return n.Projects
	}
	return NotifySource{}
}

var clockRe = func(v string) bool {
	t, err := time.Parse("15:04", v)
	return err == nil && t.Format("15:04") == v
}

// normalize checks the notification settings and keeps stored secrets
// where the mask came back.
func (n *NotifySettings) normalize(prev NotifySettings) {
	if n.HealthSkip == nil {
		n.HealthSkip = []int64{}
	}
	if !clockRe(n.Quiet.From) {
		n.Quiet.From = "22:00"
	}
	if !clockRe(n.Quiet.To) {
		n.Quiet.To = "07:00"
	}
	old := map[string]NotifyDest{}
	for _, d := range prev.Dests {
		old[d.ID] = d
	}
	out := []NotifyDest{}
	for i, d := range n.Dests {
		if i >= 10 {
			break
		}
		if d.Kind != "discord" && d.Kind != "webhook" {
			continue
		}
		d.Name = clip(d.Name, 40)
		if d.Name == "" {
			d.Name = map[string]string{"discord": "Discord", "webhook": "Webhook"}[d.Kind]
		}
		if d.ID == "" {
			d.ID = newWidgetID()[1:]
		}
		d.URL, d.Token = strings.TrimSpace(d.URL), strings.TrimSpace(d.Token)
		if d.URL == tokenMask {
			d.URL = old[d.ID].URL
		}
		if d.Token == tokenMask {
			d.Token = old[d.ID].Token
		}
		if d.Kind == "discord" {
			d.Token = ""
		}
		if checkDestURL(d.Kind, d.URL) != nil {
			d.URL, d.Enabled = "", false
		}
		d.HasURL, d.HasToken = false, false
		out = append(out, d)
	}
	n.Dests = out
}

func checkDestURL(kind, raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
		return errors.New("give the full http(s) address")
	}
	if kind == "discord" {
		h := strings.ToLower(u.Hostname())
		if u.Scheme != "https" || (h != "discord.com" && h != "discordapp.com" && !strings.HasSuffix(h, ".discord.com")) || !strings.HasPrefix(u.Path, "/api/webhooks/") {
			return errors.New("a Discord webhook address starts with https://discord.com/api/webhooks/")
		}
	}
	return nil
}

// masked shows the admin which secrets are set without the values.
func (n NotifySettings) masked() NotifySettings {
	out := n
	out.Dests = make([]NotifyDest, len(n.Dests))
	for i, d := range n.Dests {
		d.HasURL, d.HasToken = d.URL != "", d.Token != ""
		if d.URL != "" {
			d.URL = tokenMask
		}
		if d.Token != "" {
			d.Token = tokenMask
		}
		out.Dests[i] = d
	}
	return out
}

// stripped leaves the secrets out (backups).
func (n NotifySettings) stripped() NotifySettings {
	out := n
	out.Dests = make([]NotifyDest, len(n.Dests))
	for i, d := range n.Dests {
		d.URL, d.Token = "", ""
		out.Dests[i] = d
	}
	return out
}

// ---------- sending ----------

type notifier struct {
	mu        sync.Mutex
	downSince map[int64]time.Time
	notified  map[int64]bool // down notification sent
	lastDet   time.Time
	lastRel   time.Time
	lastProj  time.Time
	lastTok   time.Time
	lastRound time.Time // the last round of checks (Settings → Background tasks)
	client    *http.Client
	// sent counts pushes; results replaces the health checks (tests)
	sent    int
	results func() map[int64]health.Result
}

func newNotifier() *notifier {
	return &notifier{downSince: map[int64]time.Time{}, notified: map[int64]bool{}, client: &http.Client{Timeout: 10 * time.Second}}
}

// notify stores a notification if its source is on, and pushes it if the
// source should and it isn't quiet time.
func (s *Server) notify(ctx context.Context, n store.Notification) {
	ns := s.loadSettings(ctx)
	src := ns.Notify.source(n.Source)
	if n.Source == "update" { // an update the admin started: always in the bell
		src = NotifySource{On: true, Push: ns.Notify.Releases.Push}
	}
	if !src.On {
		return
	}
	limit := 1000
	if n.Source == "reports" { // the message, then the log lines
		limit = 4000
	}
	n.Title, n.Body = clip(n.Title, 200), clip(n.Body, limit)
	if n.Level == "" {
		n.Level = "info"
	}
	saved, ok, err := s.store.AddNotification(ctx, n)
	if err != nil {
		log.Printf("notify: %v", err)
		return
	}
	if !ok || !src.Push || quietNow(ns, time.Now()) {
		return
	}
	for _, d := range ns.Notify.Dests {
		if d.Enabled && d.URL != "" {
			go func(d NotifyDest) {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				if err := s.push(ctx, d, saved); err != nil {
					log.Printf("notify: pushing to %q: %v", d.Name, err)
				}
			}(d)
		}
	}
}

// quietNow: inside the quiet hours, in the dashboard's time zone.
func quietNow(st Settings, now time.Time) bool {
	q := st.Notify.Quiet
	if !q.On {
		return false
	}
	if loc, err := time.LoadLocation(st.Appearance.TimeZone); err == nil && st.Appearance.TimeZone != "" {
		now = now.In(loc)
	}
	from, _ := time.Parse("15:04", q.From)
	to, _ := time.Parse("15:04", q.To)
	m := now.Hour()*60 + now.Minute()
	f, t := from.Hour()*60+from.Minute(), to.Hour()*60+to.Minute()
	if f <= t {
		return m >= f && m < t
	}
	return m >= f || m < t // over midnight
}

// push sends one notification to a destination.
func (s *Server) push(ctx context.Context, d NotifyDest, n store.Notification) error {
	if err := checkDestURL(d.Kind, d.URL); err != nil {
		return err
	}
	var body []byte
	switch d.Kind {
	case "discord":
		text := "**" + n.Title + "**"
		if n.Body != "" {
			text += "\n" + n.Body
		}
		body, _ = json.Marshal(map[string]any{"content": clip(text, 1900), "username": "CasaDash",
			"allowed_mentions": map[string]any{"parse": []string{}}})
	default:
		body, _ = json.Marshal(map[string]any{"source": "casadash", "kind": n.Source, "level": n.Level, "title": n.Title,
			"body": n.Body, "at": n.At, "link": n.Link})
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "CasaDash")
	if d.Token != "" {
		req.Header.Set("Authorization", "Bearer "+d.Token)
	}
	resp, err := s.notifier.client.Do(req)
	if err != nil {
		return unwrapErr(err) // no URL in the message: it may hold a token
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	s.notifier.mu.Lock()
	s.notifier.sent++
	s.notifier.mu.Unlock()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("answered %s", resp.Status)
	}
	return nil
}

// ---------- sources ----------

// RunNotifier watches health checks, tokens, detected apps and (if on)
// releases. main starts it; tests call notifyRound.
func (s *Server) RunNotifier(ctx context.Context) {
	s.noticeUpdate(ctx) // the result of an update that restarted CasaDash
	t := time.NewTicker(notifyEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.notifyRound(ctx, time.Now())
		}
	}
}

func (s *Server) notifyRound(ctx context.Context, now time.Time) {
	st := s.loadSettings(ctx)
	if st.Notify.Health.On {
		s.checkHealth(ctx, st, now)
	}
	nt := s.notifier
	nt.mu.Lock()
	nt.lastRound = now
	tok := st.Notify.Tokens.On && now.Sub(nt.lastTok) >= time.Hour
	det := st.Notify.Detected.On && now.Sub(nt.lastDet) >= detectedEvery
	rel := st.Notify.Releases.On && now.Sub(nt.lastRel) >= releasesEvery
	proj := st.Notify.Projects.On && now.Sub(nt.lastProj) >= projectsEvery
	if proj {
		nt.lastProj = now
	}
	if tok {
		nt.lastTok = now
	}
	if det {
		nt.lastDet = now
	}
	if rel {
		nt.lastRel = now
	}
	nt.mu.Unlock()
	if tok {
		s.checkTokens(ctx, now)
	}
	if det {
		items, _ := s.detectedApps(ctx)
		s.noticeDetected(ctx, items)
	}
	if rel {
		s.checkReleases(ctx)
	}
	if proj {
		s.checkProjects(ctx)
	}
}

// checkHealth: an app down for downAfter is notified once; when it comes
// back, that is notified too.
func (s *Server) checkHealth(ctx context.Context, st Settings, now time.Time) {
	groups, err := s.store.Layout(ctx)
	if err != nil {
		return
	}
	nt := s.notifier
	results := s.pinger.Results()
	if nt.results != nil {
		results = nt.results()
	}
	type event struct {
		t    store.Tile
		g    string
		up   bool
		took time.Duration
	}
	var events []event
	seen := map[int64]bool{}
	nt.mu.Lock()
	for _, g := range groups {
		if slices.Contains(st.Notify.HealthSkip, g.ID) {
			continue
		}
		for _, t := range g.Tiles {
			r, ok := results[t.ID]
			if !ok || !t.Ping || t.Widget != "" {
				continue
			}
			seen[t.ID] = true
			if !r.Up {
				since, was := nt.downSince[t.ID]
				if !was {
					nt.downSince[t.ID] = now
					continue
				}
				if !nt.notified[t.ID] && now.Sub(since) >= downAfter {
					nt.notified[t.ID] = true
					events = append(events, event{t: t, g: g.Name, took: now.Sub(since)})
				}
				continue
			}
			if since, was := nt.downSince[t.ID]; was {
				if nt.notified[t.ID] {
					events = append(events, event{t: t, g: g.Name, up: true, took: now.Sub(since)})
				}
				delete(nt.downSince, t.ID)
				delete(nt.notified, t.ID)
			}
		}
	}
	for id := range nt.downSince { // removed apps
		if !seen[id] {
			delete(nt.downSince, id)
			delete(nt.notified, id)
		}
	}
	nt.mu.Unlock()
	for _, e := range events {
		id := strconv.FormatInt(e.t.ID, 10)
		if e.up {
			s.notify(ctx, store.Notification{Source: "health", Level: "ok", Title: e.t.Name + " is back up",
				Body: fmt.Sprintf("Down for about %s (group %s).", roughly(e.took), e.g), Link: "app:" + id})
			continue
		}
		body := fmt.Sprintf("No answer for %s (group %s).", roughly(e.took), e.g)
		if r := results[e.t.ID]; r.Error != "" {
			body = fmt.Sprintf("No answer for %s (group %s): %s", roughly(e.took), e.g, reason(r.Error))
		} else if r.Code != 0 {
			body = fmt.Sprintf("Answering %d for %s (group %s).", r.Code, roughly(e.took), e.g)
		}
		s.notify(ctx, store.Notification{Source: "health", Level: "warn", Title: e.t.Name + " is down", Body: body, Link: "app:" + id})
	}
}

// reason keeps the last part of a health check error ("connection
// refused"): the rest holds the app's address, which shouldn't go to
// Discord or a webhook.
func reason(err string) string {
	if i := strings.LastIndex(err, ": "); i >= 0 {
		err = err[i+2:]
	}
	if strings.Contains(err, "://") || strings.Contains(err, "Client.Timeout") || strings.Contains(err, "deadline exceeded") {
		return "no answer in time"
	}
	return clip(err, 120)
}

func roughly(d time.Duration) string {
	switch {
	case d < 2*time.Minute:
		return "a minute"
	case d < time.Hour:
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	case d < 2*time.Hour:
		return "an hour"
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	}
	return fmt.Sprintf("%d days", int(d.Hours()/24))
}

func (s *Server) checkTokens(ctx context.Context, now time.Time) {
	toks, err := s.store.Tokens(ctx)
	if err != nil {
		return
	}
	for _, t := range toks {
		if t.Expires == nil || t.Expired(now) || t.Expires.Sub(now) > tokenWarnBefore {
			continue
		}
		s.notify(ctx, store.Notification{Source: "tokens", Level: "warn",
			Title: fmt.Sprintf("API token %q expires %s", t.Name, dayWord(*t.Expires, now)),
			Body:  "Extend it in Settings → API tokens → Edit; the AI app keeps working without reconnecting.",
			Link:  "settings:tokens", Key: fmt.Sprintf("token-expiry:%d:%s", t.ID, t.Expires.Format("2006-01-02"))})
	}
}

func dayWord(t, now time.Time) string {
	d := int(math.Ceil(t.Sub(now).Hours()/24 - 0.01)) // 3-day token, just made: "in 3 days"
	if t.Sub(now) < 24*time.Hour {
		return "within a day"
	}
	if d == 1 {
		return "in 1 day"
	}
	return fmt.Sprintf("in %d days", d)
}

// noticeDetected notifies detected apps not seen before. The first time,
// everything already there is only remembered.
func (s *Server) noticeDetected(ctx context.Context, items []suggestion) {
	if !s.loadSettings(ctx).Notify.Detected.On {
		return
	}
	s.notifier.mu.Lock()
	n, ok := s.freshDetected(ctx, items)
	s.notifier.mu.Unlock()
	if ok {
		s.notify(ctx, n)
	}
}

// freshDetected remembers the detected apps and describes the new ones.
func (s *Server) freshDetected(ctx context.Context, items []suggestion) (store.Notification, bool) {
	var seen []string
	first, _ := s.store.GetJSON(ctx, "notify-detected-seen", &seen)
	have := map[string]bool{}
	for _, k := range seen {
		have[k] = true
	}
	var fresh []suggestion
	for _, it := range items {
		if !have[it.Key] {
			have[it.Key] = true
			seen = append(seen, it.Key)
			fresh = append(fresh, it)
		}
	}
	if len(fresh) == 0 && first {
		return store.Notification{}, false
	}
	if len(seen) > 1000 {
		seen = seen[len(seen)-1000:]
	}
	if err := s.store.SetJSON(ctx, "notify-detected-seen", seen); err != nil {
		log.Printf("notify: %v", err)
	}
	if !first || len(fresh) == 0 {
		return store.Notification{}, false
	}
	var names []string
	for _, f := range fresh {
		names = append(names, f.Name)
	}
	title := fmt.Sprintf("New app found: %s", names[0])
	if len(names) > 1 {
		title = fmt.Sprintf("%d new apps found", len(names))
	}
	return store.Notification{Source: "detected", Title: title,
		Body: clip(strings.Join(names, ", "), 300) + ". Add them from Detected apps.", Link: "detected"}, true
}

func (s *Server) checkReleases(ctx context.Context) {
	if rel, _, _ := s.latestRelease(ctx, false); rel != nil && newerVersion(rel.Version, s.version) {
		s.notify(ctx, store.Notification{Source: "releases", Title: "CasaDash " + rel.Version + " is out",
			Body: "You have " + s.version + ". See what's new and how to update on the About page.", Link: "settings:about", Key: "release:" + rel.Version})
	}
	doc, err := s.catalogFor(ctx, s.catalogURL)
	if err != nil {
		return
	}
	ps := s.loadPlugins(ctx)
	for _, e := range doc.Entries {
		ip, ok := ps.find(e.ID)
		if !ok || ip.Manifest == nil || !s.verified(ip.Source) || e.Needs != "" || e.Version == "" || !newerVersion("v"+e.Version, "v"+ip.Manifest.Version) {
			continue
		}
		s.notify(ctx, store.Notification{Source: "releases", Title: fmt.Sprintf("Plugin %s %s is out", e.Name, e.Version),
			Body: "You have " + ip.Manifest.Version + ". Update it in Settings → Plugins and connections.", Link: "settings:plugins", Key: "plugin:" + e.ID + ":" + e.Version})
	}
}

// ---------- admin API ----------

func (s *Server) handleNotifications(w http.ResponseWriter, r *http.Request) {
	list, unread, err := s.store.Notifications(r.Context(), 100)
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"list": list, "unread": unread})
}

func (s *Server) handleNotificationsRead(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []int64 `json:"ids"`
	}
	_ = readJSON(r, &body)
	s.storeResult(w, s.store.MarkNotificationsRead(r.Context(), body.IDs))
}

func (s *Server) handleNotificationsClear(w http.ResponseWriter, r *http.Request) {
	s.storeResult(w, s.store.ClearNotifications(r.Context()))
}

// handleNotifyTest sends a test message to a destination as typed in the
// settings (a masked URL or token means the stored one).
func (s *Server) handleNotifyTest(w http.ResponseWriter, r *http.Request) {
	var d NotifyDest
	if err := readJSON(r, &d); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	prev := s.loadSettings(r.Context()).Notify
	n := NotifySettings{Dests: []NotifyDest{d}}
	d.Enabled = true
	n.Dests[0].Enabled = true
	n.normalize(prev)
	if len(n.Dests) == 0 || n.Dests[0].URL == "" {
		msg := "give the full http(s) address"
		if d.Kind == "discord" {
			msg = "a Discord webhook address starts with https://discord.com/api/webhooks/"
		}
		httpErr(w, http.StatusBadRequest, msg)
		return
	}
	err := s.push(r.Context(), n.Dests[0], store.Notification{Source: "test", Level: "info", Title: "Test from CasaDash",
		Body: "Notifications reach this place.", At: time.Now().UTC()})
	if err != nil {
		httpErr(w, http.StatusBadGateway, "sending failed: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
