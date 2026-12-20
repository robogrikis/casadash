package api

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robogrikis/casadash/internal/diag"
	"github.com/robogrikis/casadash/internal/health"
	"github.com/robogrikis/casadash/internal/store"
)

// TestNotify: apps down for 5 minutes and back up, AI requests, expiring
// tokens and new detected apps land in the bell; pushes reach a webhook;
// webhook addresses and tokens stay masked and out of state and backups.
func TestNotify(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	url, cookie, newToken := setupMCP(t, s)
	call := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		return admin(t, url, cookie, method, path, body)
	}
	list := func() ([]map[string]any, int) {
		t.Helper()
		code, out := call("GET", "/api/notifications", nil)
		if code != 200 {
			t.Fatalf("notifications: %d %v", code, out)
		}
		var l []map[string]any
		for _, n := range out["list"].([]any) {
			l = append(l, n.(map[string]any))
		}
		return l, int(out["unread"].(float64))
	}

	// visitors get nothing
	resp, _ := http.Get(url + "/api/notifications")
	if resp.StatusCode != 401 {
		t.Fatalf("visitor got notifications: %d", resp.StatusCode)
	}
	resp.Body.Close()

	// a webhook that records what it gets
	var mu sync.Mutex
	var got []map[string]any
	var auth []string
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		mu.Lock()
		got, auth = append(got, m), append(auth, r.Header.Get("Authorization"))
		mu.Unlock()
	}))
	defer hook.Close()
	pushed := func(n int) []map[string]any {
		t.Helper()
		for i := 0; i < 100; i++ {
			mu.Lock()
			l := len(got)
			mu.Unlock()
			if l >= n {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(got) != n {
			t.Fatalf("pushed %d, want %d: %v", len(got), n, got)
		}
		return append([]map[string]any(nil), got...)
	}

	// settings: destinations are validated and masked
	_, st := call("GET", "/api/settings", nil)
	nset := st["notify"].(map[string]any)
	if !nset["health"].(map[string]any)["on"].(bool) || nset["releases"].(map[string]any)["on"].(bool) {
		t.Fatalf("defaults: %v", nset)
	}
	nset["health"] = map[string]any{"on": true, "push": true}
	nset["dests"] = []any{
		map[string]any{"kind": "webhook", "name": "Home Assistant", "url": hook.URL + "/hook", "token": "0123456789abcdef-test", "enabled": true},
		map[string]any{"kind": "discord", "name": "bad", "url": "https://example.com/api/webhooks/1", "enabled": true},
	}
	code, out := call("PUT", "/api/settings", st)
	if code != 200 {
		t.Fatalf("save: %d %v", code, out)
	}
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), hook.URL) || strings.Contains(string(raw), "0123456789abcdef-test") {
		t.Fatalf("settings answer shows the webhook: %s", raw)
	}
	dests := out["notify"].(map[string]any)["dests"].([]any)
	if len(dests) != 2 || !dests[0].(map[string]any)["hasUrl"].(bool) || dests[1].(map[string]any)["enabled"].(bool) {
		t.Fatalf("dests: %v", dests)
	}
	// saving the masked values back keeps them
	if code, out = call("PUT", "/api/settings", out); code != 200 {
		t.Fatalf("resave: %d %v", code, out)
	}
	if d := s.loadSettings(ctx).Notify.Dests[0]; d.URL != hook.URL+"/hook" || d.Token != "0123456789abcdef-test" {
		t.Fatalf("mask didn't keep the stored values: %+v", d)
	}
	// visitors' state and backups don't have them
	ring := diag.NewRing(20)
	s.logs = ring
	log.New(ring, "", 0).Printf("notify: test line with %s and 0123456789abcdef-test", hook.URL+"/hook") // the diagnostics log must hide it
	for _, path := range []string{"/api/state", "/api/export", "/api/diagnostics"} {
		ck := cookie
		if path == "/api/state" {
			ck = ""
		}
		req, _ := http.NewRequest("GET", url+path, nil)
		if ck != "" {
			req.Header.Set("Cookie", ck)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if strings.Contains(string(b), hook.URL) || strings.Contains(string(b), "0123456789abcdef-test") {
			t.Fatalf("%s holds the webhook", path)
		}
		if path == "/api/diagnostics" && !strings.Contains(string(b), "notify: test line") {
			t.Fatalf("the log line isn't in the report, so this checked nothing")
		}
	}
	// the test button
	if code, out = call("POST", "/api/notifications/test", map[string]any{"id": s.loadSettings(ctx).Notify.Dests[0].ID, "kind": "webhook", "url": tokenMask, "token": tokenMask}); code != 200 {
		t.Fatalf("test: %d %v", code, out)
	}
	if p := pushed(1); p[0]["title"] != "Test from CasaDash" {
		t.Fatalf("test push: %v", p)
	}
	if auth[0] != "Bearer 0123456789abcdef-test" {
		t.Fatalf("auth header: %q", auth[0])
	}
	if code, _ = call("POST", "/api/notifications/test", map[string]any{"kind": "discord", "url": "https://example.com/x"}); code != 400 {
		t.Fatalf("a non-Discord address was accepted: %d", code)
	}

	// an app down: nothing for 5 minutes, then once; back up: once
	_, g := call("POST", "/api/groups", map[string]any{"name": "Media"})
	gid := int64(g["id"].(float64))
	_, tl := call("POST", "/api/tiles", map[string]any{"groupId": gid, "name": "Jellyfin", "url": "http://192.168.1.10:8096", "ping": true})
	tid := int64(tl["id"].(float64))
	up := false
	s.notifier.results = func() map[int64]health.Result {
		return map[int64]health.Result{tid: {Up: up, Error: `Head "http://192.168.1.10:8096": dial tcp 192.168.1.10:8096: connect: connection refused`}}
	}
	t0 := time.Now()
	s.notifyRound(ctx, t0)
	s.notifyRound(ctx, t0.Add(4*time.Minute))
	if l, _ := list(); len(l) != 0 {
		t.Fatalf("notified before 5 minutes: %v", l)
	}
	s.notifyRound(ctx, t0.Add(5*time.Minute))
	s.notifyRound(ctx, t0.Add(6*time.Minute))
	l, unread := list()
	if len(l) != 1 || unread != 1 || l[0]["title"] != "Jellyfin is down" || !strings.HasSuffix(l[0]["body"].(string), "(group Media): connection refused") {
		t.Fatalf("down: %v", l)
	}
	if l[0]["state"] != "open" || l[0]["severity"] != "problem" || l[0]["subject"] != "app:"+itoa(tid) {
		t.Fatalf("down entry: %v", l[0])
	}
	if p := pushed(2); p[1]["title"] != "Jellyfin is down" || p[1]["kind"] != "health" || p[1]["state"] != "open" || p[1]["data"] != nil {
		t.Fatalf("down push: %v", p[1])
	}
	// back up resolves the same entry, and pushes that, short, about it
	up = true
	s.notifyRound(ctx, t0.Add(9*time.Minute))
	if l, _ = list(); len(l) != 1 || l[0]["title"] != "Jellyfin is back up" || !strings.Contains(l[0]["body"].(string), "9 minutes") ||
		l[0]["state"] != "resolved" || l[0]["severity"] != "ok" || l[0]["resolvedAt"] == nil {
		t.Fatalf("up: %v", l)
	}
	if p := pushed(3); p[2]["state"] != "resolved" || p[2]["id"] != p[1]["id"] || p[2]["level"] != "ok" || p[2]["title"] != "Jellyfin is back up" {
		t.Fatalf("resolved push: %v", p[2])
	}
	// a short blip says nothing
	up = false
	s.notifyRound(ctx, t0.Add(10*time.Minute))
	up = true
	s.notifyRound(ctx, t0.Add(11*time.Minute))
	if l, _ = list(); len(l) != 1 {
		t.Fatalf("blip notified: %v", l)
	}
	// a skipped group says nothing
	st2 := s.loadSettings(ctx)
	st2.Notify.HealthSkip = []int64{gid}
	_ = s.store.SetJSON(ctx, "settings", st2)
	up = false
	s.notifyRound(ctx, t0.Add(20*time.Minute))
	s.notifyRound(ctx, t0.Add(30*time.Minute))
	if l, _ = list(); len(l) != 1 {
		t.Fatalf("skipped group notified: %v", l)
	}

	// quiet hours: stored, not pushed
	st2 = s.loadSettings(ctx)
	st2.Notify.Quiet.On, st2.Notify.Quiet.From, st2.Notify.Quiet.To = true, "00:00", "23:59"
	st2.Notify.Actions.Push = true
	_ = s.store.SetJSON(ctx, "settings", st2)

	// an AI request waiting for approval
	c, _ := newToken(map[string]any{"name": "Claude Code", "actions": true, "days": 3})
	if res, isErr := c.tool("create_group", map[string]any{"name": "Games"}); isErr {
		t.Fatalf("ask: %v", res)
	}
	if l, _ = list(); l[0]["title"] != "Claude Code asks for your approval" || l[0]["link"] != "actions" || l[0]["state"] != "open" ||
		l[0]["data"].(map[string]any)["action"] == "" {
		t.Fatalf("action: %v", l[0])
	}
	time.Sleep(100 * time.Millisecond)
	pushed(3) // quiet hours

	// a token about to expire, once
	s.notifyRound(ctx, t0.Add(2*time.Hour))
	s.notifyRound(ctx, t0.Add(4*time.Hour))
	n := 0
	l, _ = list()
	for _, x := range l {
		if strings.HasPrefix(x["title"].(string), `API token "Claude Code" expires`) {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("token expiry notified %d times: %v", n, l)
	}

	// detected apps: the first look (made by the rounds above, when nothing
	// was found) only remembers; a fresh server's first look too
	s2 := testServer(t)
	s2.noticeDetected(ctx, []suggestion{{Name: "Prowlarr", Key: "p"}})
	time.Sleep(50 * time.Millisecond)
	if l, _, _ := s2.store.Notifications(ctx, 10); len(l) != 0 {
		t.Fatalf("first look notified: %v", l)
	}
	s.noticeDetected(ctx, []suggestion{{Name: "Sonarr", Key: "a"}})
	s.noticeDetected(ctx, []suggestion{{Name: "Sonarr", Key: "a"}, {Name: "Radarr", Key: "b"}})
	var found bool
	for i := 0; i < 50 && !found; i++ {
		time.Sleep(20 * time.Millisecond)
		l, _ = list()
		var news []map[string]any // open entries come first
		for _, x := range l {
			if x["state"] == "info" {
				news = append(news, x)
			}
		}
		found = len(news) >= 2 && news[0]["title"] == "New app found: Radarr" && news[1]["title"] == "New app found: Sonarr"
	}
	if !found {
		t.Fatalf("detected: %v", l)
	}

	// read and clear
	if code, _ = call("POST", "/api/notifications/read", map[string]any{"ids": []int64{int64(l[0]["id"].(float64))}}); code != 200 {
		t.Fatal(code)
	}
	_, before := list()
	call("POST", "/api/notifications/read", map[string]any{})
	if _, u := list(); u != 0 || before != len(l)-1 {
		t.Fatalf("unread %d (before %d of %d)", u, before, len(l))
	}
	// clearing keeps what is still open (the AI request, the token)
	call("DELETE", "/api/notifications", nil)
	if l, _ = list(); len(l) != 2 {
		t.Fatalf("not cleared: %v", l)
	}
	for _, x := range l {
		if x["state"] != "open" {
			t.Fatalf("cleared but not open: %v", x)
		}
	}

	// a source switched off records nothing
	st2 = s.loadSettings(ctx)
	st2.Notify.Actions.On = false
	_ = s.store.SetJSON(ctx, "settings", st2)
	s.notify(ctx, store.Notification{Source: "actions", Title: "x"})
	if l, _ = list(); len(l) != 2 {
		t.Fatalf("off source notified: %v", l)
	}
}

func TestQuietHours(t *testing.T) {
	st := defaultSettings()
	st.Notify.Quiet.On, st.Notify.Quiet.From, st.Notify.Quiet.To = true, "22:00", "07:00"
	at := func(h, m int) time.Time { return time.Date(2026, 1, 1, h, m, 0, 0, time.Local) }
	for _, c := range []struct {
		t    time.Time
		want bool
	}{{at(21, 59), false}, {at(22, 0), true}, {at(3, 0), true}, {at(6, 59), true}, {at(7, 0), false}, {at(12, 0), false}} {
		if got := quietNow(st, c.t); got != c.want {
			t.Errorf("%s: %v", c.t.Format("15:04"), got)
		}
	}
}
