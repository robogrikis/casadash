package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robogrikis/casadash/internal/health"
	"github.com/robogrikis/casadash/internal/store"
)

// hookRecorder is a webhook that keeps what it gets.
type hookRecorder struct {
	srv *httptest.Server
	mu  sync.Mutex
	got []map[string]any
	raw []string
}

func newHook(t *testing.T) *hookRecorder {
	h := &hookRecorder{}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		h.mu.Lock()
		h.got, h.raw = append(h.got, m), append(h.raw, string(b))
		h.mu.Unlock()
	}))
	t.Cleanup(h.srv.Close)
	return h
}

// wait returns the pushes once there are n (and fails if more or fewer).
func (h *hookRecorder) wait(t *testing.T, n int) []map[string]any {
	t.Helper()
	for i := 0; i < 100; i++ {
		h.mu.Lock()
		l := len(h.got)
		h.mu.Unlock()
		if l >= n {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(30 * time.Millisecond) // nothing more on its way
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.got) != n {
		t.Fatalf("pushed %d, want %d: %v", len(h.got), n, h.got)
	}
	return append([]map[string]any(nil), h.got...)
}

// pushTo sends every source's pushes to the hook.
func pushTo(t *testing.T, s *Server, h *hookRecorder) {
	t.Helper()
	ctx := context.Background()
	st := s.loadSettings(ctx)
	for _, src := range []*NotifySource{&st.Notify.Health, &st.Notify.Actions, &st.Notify.AI, &st.Notify.Detected, &st.Notify.Tokens} {
		src.On, src.Push = true, true
	}
	st.Notify.Dests = []NotifyDest{{ID: "d1", Kind: "webhook", Name: "Test", URL: h.srv.URL + "/hook", Enabled: true}}
	if err := s.store.SetJSON(ctx, "settings", st); err != nil {
		t.Fatal(err)
	}
}

func entries(t *testing.T, s *Server) []store.Notification {
	t.Helper()
	l, _, err := s.store.Notifications(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func entryOf(l []store.Notification, subject, kind string) (store.Notification, bool) {
	for _, n := range l {
		if n.Subject == subject && n.Kind == kind {
			return n, true
		}
	}
	return store.Notification{}, false
}

// TestNotifyFlapping: an app that keeps dropping is one "flapping" entry,
// pushed once, counting quietly, resolved (and pushed) once it is stable
// for 30 minutes; a real outage after that is an ordinary "down" entry that
// opens again with a counter; flapping that ends in staying down becomes
// "down". Open entries survive a restart without a second message, and a
// removed app's entry is closed.
func TestNotifyFlapping(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	url, cookie, _ := setupMCP(t, s)
	hook := newHook(t)
	pushTo(t, s, hook)
	_, g := admin(t, url, cookie, "POST", "/api/groups", map[string]any{"name": "Media"})
	gid := int64(g["id"].(float64))
	_, tl := admin(t, url, cookie, "POST", "/api/tiles", map[string]any{"groupId": gid, "name": "Sonarr", "url": "http://192.168.1.11:8989", "ping": true})
	tid := int64(tl["id"].(float64))
	_, tl2 := admin(t, url, cookie, "POST", "/api/tiles", map[string]any{"groupId": gid, "name": "Radarr", "url": "http://192.168.1.12:7878", "ping": true})
	tid2 := int64(tl2["id"].(float64))
	up, up2 := true, true
	results := func() map[int64]health.Result {
		return map[int64]health.Result{tid: {Up: up, Error: "connection refused"}, tid2: {Up: up2, Error: "connection refused"}}
	}
	s.notifier.results = results
	subj := "app:" + itoa(tid)
	t0 := time.Now()
	at := func(min int, isUp bool) {
		up = isUp
		s.notifyRound(ctx, t0.Add(time.Duration(min)*time.Minute))
	}

	at(0, false)
	at(1, true)
	at(2, false)
	at(3, true)
	if l := entries(t, s); len(l) != 0 {
		t.Fatalf("two drops notified: %v", l)
	}
	at(4, false) // the third drop within an hour
	l := entries(t, s)
	f, ok := entryOf(l, subj, "flapping")
	if len(l) != 1 || !ok || f.State != "open" || f.Count != 3 || f.Title != "Sonarr keeps dropping" || f.Severity != "problem" {
		t.Fatalf("flapping: %+v", l)
	}
	if p := hook.wait(t, 1); p[0]["event"] != "flapping" || p[0]["state"] != "open" {
		t.Fatalf("flapping push: %v", p)
	}
	at(5, true)
	at(6, false) // a fourth drop: counted, not pushed
	at(8, false)
	at(12, false) // down 6 minutes while flapping: no "down" entry
	if f, _ = entryOf(entries(t, s), subj, "flapping"); f.Count != 4 || !strings.Contains(f.Body, "4 times") {
		t.Fatalf("flapping count: %+v", f)
	}
	if _, ok := entryOf(entries(t, s), subj, "down"); ok {
		t.Fatal("a down entry while flapping")
	}
	hook.wait(t, 1)
	at(16, true)
	at(40, true) // up 24 minutes: still flapping
	if f, _ = entryOf(entries(t, s), subj, "flapping"); f.State != "open" {
		t.Fatalf("stable too early: %+v", f)
	}
	at(46, true) // up 30 minutes
	if f, _ = entryOf(entries(t, s), subj, "flapping"); f.State != "resolved" || f.Title != "Sonarr is stable again" {
		t.Fatalf("stable: %+v", f)
	}
	if p := hook.wait(t, 2); p[1]["state"] != "resolved" || p[1]["id"] != p[0]["id"] {
		t.Fatalf("stable push: %v", p[1])
	}

	// an ordinary outage, then another: one entry, counting
	at(50, false)
	at(55, false)
	d, ok := entryOf(entries(t, s), subj, "down")
	if !ok || d.State != "open" || d.Count != 1 {
		t.Fatalf("down: %+v", d)
	}
	hook.wait(t, 3)
	at(56, true)
	if d, _ = entryOf(entries(t, s), subj, "down"); d.State != "resolved" {
		t.Fatalf("back up: %+v", d)
	}
	hook.wait(t, 4)
	_ = s.store.MarkNotificationsRead(ctx, nil)
	at(57, false)
	at(62, false)
	l = entries(t, s)
	if d, _ = entryOf(l, subj, "down"); len(l) != 2 || d.State != "open" || d.Count != 2 || d.Read || d.Title != "Sonarr is down" {
		t.Fatalf("down again: %+v", l)
	}
	if p := hook.wait(t, 5); p[4]["id"] != p[2]["id"] || p[4]["count"] != float64(2) {
		t.Fatalf("reopen push: %v", p[4])
	}
	at(63, true)
	hook.wait(t, 6)

	// a third drop within the hour flaps again; staying down 30 minutes
	// turns it into an ordinary "down"
	at(70, false)
	if f, _ = entryOf(entries(t, s), subj, "flapping"); f.State != "open" {
		t.Fatalf("flapping again: %+v", f)
	}
	hook.wait(t, 7)
	at(80, false)
	at(100, false)
	l = entries(t, s)
	f, _ = entryOf(l, subj, "flapping")
	d, _ = entryOf(l, subj, "down")
	if f.State != "done" || d.State != "open" || d.Count != 3 {
		t.Fatalf("stays down: %+v", l)
	}
	if p := hook.wait(t, 8); p[7]["event"] != "down" {
		t.Fatalf("stays down push: %v", p[7])
	}

	// a restart: the open entry is picked up, nothing is said twice
	s.notifier = newNotifier()
	s.notifier.results = results
	at(101, false)
	at(110, false)
	if d, _ = entryOf(entries(t, s), subj, "down"); d.State != "open" || d.Count != 3 {
		t.Fatalf("after restart: %+v", d)
	}
	hook.wait(t, 8)
	// another restart, and it came back meanwhile: resolved without a push
	s.notifier = newNotifier()
	s.notifier.results = results
	at(111, true)
	if d, _ = entryOf(entries(t, s), subj, "down"); d.State != "resolved" {
		t.Fatalf("back while restarting: %+v", d)
	}
	hook.wait(t, 8)

	// a removed app's open entry is closed
	up2 = false
	s.notifyRound(ctx, t0.Add(120*time.Minute))
	s.notifyRound(ctx, t0.Add(126*time.Minute))
	if d, ok = entryOf(entries(t, s), "app:"+itoa(tid2), "down"); !ok || d.State != "open" {
		t.Fatalf("Radarr down: %+v", d)
	}
	hook.wait(t, 9)
	if code, out := admin(t, url, cookie, "DELETE", "/api/tiles/"+itoa(tid2), nil); code != 200 {
		t.Fatalf("delete tile: %d %v", code, out)
	}
	s.notifyRound(ctx, t0.Add(127*time.Minute))
	if d, _ = entryOf(entries(t, s), "app:"+itoa(tid2), "down"); d.State != "done" || d.Body != "No longer checked." {
		t.Fatalf("removed app: %+v", d)
	}
	hook.wait(t, 9)
	for _, r := range hook.raw {
		if strings.Contains(r, "192.168.1.1") {
			t.Fatalf("a push holds an app address: %s", r)
		}
	}
}

// rawDo sends a request with or without the CSRF header.
func rawDo(t *testing.T, url, cookie, method, path string, body any, csrf bool) int {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req, _ := http.NewRequest(method, url+path, &buf)
	if csrf {
		req.Header.Set("X-CasaDash", "1")
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// TestNotifyBellActions: the bell's buttons go through the existing
// endpoints with their login, CSRF and permission checks; the entries
// follow what happened (approved, rejected, extended, done). Visitors and
// signed-in users without System get nothing, and nothing from the bell's
// data reaches a push, the state or a backup.
func TestNotifyBellActions(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	url, cookie, newToken := setupMCP(t, s)
	hook := newHook(t)
	pushTo(t, s, hook)
	call := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		return admin(t, url, cookie, method, path, body)
	}
	bell := func() []map[string]any {
		t.Helper()
		code, out := call("GET", "/api/notifications", nil)
		if code != 200 {
			t.Fatalf("bell: %d %v", code, out)
		}
		var l []map[string]any
		for _, x := range out["list"].([]any) {
			l = append(l, x.(map[string]any))
		}
		return l
	}
	find := func(kind string) map[string]any {
		t.Helper()
		for _, x := range bell() {
			if x["kind"] == kind {
				return x
			}
		}
		t.Fatalf("no %s entry: %v", kind, bell())
		return nil
	}

	// a member without System, and a visitor
	if code, out := call("POST", "/api/users", map[string]any{"name": "kid", "group": "user", "password": "member-password-test"}); code != 201 {
		t.Fatalf("add user: %d %v", code, out)
	}
	_, lo := admin(t, url, "", "POST", "/api/auth/login", map[string]string{"name": "kid", "password": "member-password-test"})
	kid := lo["_cookie"].(string)

	// two AI requests waiting
	c, tokID := newToken(map[string]any{"name": "Claude Code", "actions": true, "days": 3})
	if _, isErr := c.tool("create_group", map[string]any{"name": "Games"}); isErr {
		t.Fatal("ask failed")
	}
	req := find("request")
	actionID := req["data"].(map[string]any)["action"].(string)
	if req["state"] != "open" || req["subject"] != "action:"+actionID {
		t.Fatalf("request entry: %v", req)
	}
	nid := itoa(int64(req["id"].(float64)))

	// every button's endpoint refuses visitors, members without the right
	// switch, and requests without the CSRF header
	for _, a := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/api/notifications", nil},
		{"GET", "/api/notifications/log", nil},
		{"POST", "/api/notifications/" + nid + "/done", nil},
		{"POST", "/api/notifications/read", map[string]any{}},
		{"DELETE", "/api/notifications", nil},
		{"POST", "/api/actions/" + actionID + "/approve", nil},
		{"POST", "/api/actions/" + actionID + "/reject", nil},
		{"PUT", "/api/tokens/" + itoa(tokID), map[string]any{"name": "Claude Code", "actions": true, "days": 30}},
		{"POST", "/api/tasks/health/run", nil},
		{"POST", "/api/tasks/notify/run", nil},
		{"POST", "/api/suggestions/dismiss", map[string]any{"key": "docker:x"}},
	} {
		if code := rawDo(t, url, "", a.method, a.path, a.body, true); code != 401 {
			t.Errorf("visitor %s %s: %d", a.method, a.path, code)
		}
		if code := rawDo(t, url, kid, a.method, a.path, a.body, true); code != 403 && code != 404 {
			t.Errorf("member %s %s: %d", a.method, a.path, code)
		}
		if a.method != "GET" {
			if code := rawDo(t, url, cookie, a.method, a.path, a.body, false); code != 403 {
				t.Errorf("no CSRF header %s %s: %d", a.method, a.path, code)
			}
		}
	}
	if x := find("request"); x["state"] != "open" {
		t.Fatalf("a refused request changed the entry: %v", x)
	}

	// approve from the bell: the request runs, the entry is done
	if code, out := call("POST", "/api/actions/"+actionID+"/approve", nil); code != 200 || out["status"] != "done" {
		t.Fatalf("approve: %d %v", code, out)
	}
	if x := find("request"); x["state"] != "done" || x["body"] != "Approved." {
		t.Fatalf("approved entry: %v", x)
	}
	// reject another
	if _, isErr := c.tool("create_group", map[string]any{"name": "Books"}); isErr {
		t.Fatal("ask failed")
	}
	var second string
	for _, x := range bell() {
		if x["kind"] == "request" && x["state"] == "open" {
			second = x["data"].(map[string]any)["action"].(string)
		}
	}
	if code, _ := call("POST", "/api/actions/"+second+"/reject", nil); code != 200 {
		t.Fatalf("reject: %d", code)
	}
	for _, x := range bell() {
		if x["subject"] == "action:"+second && (x["state"] != "done" || x["body"] != "Rejected.") {
			t.Fatalf("rejected entry: %v", x)
		}
	}
	// a request gone with a restart is closed
	if _, isErr := c.tool("create_group", map[string]any{"name": "Comics"}); isErr {
		t.Fatal("ask failed")
	}
	s.actions = actionQueue{}
	for _, x := range bell() {
		if x["kind"] == "request" && x["state"] == "open" {
			t.Fatalf("a request gone with a restart is still open: %v", x)
		}
	}

	// a change made without approval can be undone from the bell
	d, _ := newToken(map[string]any{"name": "Robot", "actions": true, "direct": true})
	if _, isErr := d.tool("create_group", map[string]any{"name": "Direct"}); isErr {
		t.Fatal("direct change failed")
	}
	ai := find("ai-change")
	hid, _ := ai["data"].(map[string]any)["history"].(float64)
	if hid == 0 {
		t.Fatalf("no history id for Undo: %v", ai)
	}
	if code := rawDo(t, url, "", "POST", "/api/history/"+itoa(int64(hid))+"/undo", nil, true); code != 401 {
		t.Errorf("visitor undo: %d", code)
	}
	if code, out := call("POST", "/api/history/"+itoa(int64(hid))+"/undo", map[string]any{}); code != 200 {
		t.Fatalf("undo: %d %v", code, out)
	}

	// a token about to expire: extended from the bell, the entry resolves
	s.checkTokens(ctx, time.Now())
	tk := find("expiry")
	if tk["state"] != "open" || tk["data"].(map[string]any)["token"] != float64(tokID) {
		t.Fatalf("token entry: %v", tk)
	}
	if code, out := call("PUT", "/api/tokens/"+itoa(tokID), map[string]any{"name": "Claude Code", "actions": true, "days": 30}); code != 200 {
		t.Fatalf("extend: %d %v", code, out)
	}
	s.checkTokens(ctx, time.Now())
	if tk = find("expiry"); tk["state"] != "resolved" {
		t.Fatalf("extended token entry: %v", tk)
	}

	// detected apps: the bell has what Add and Dismiss need; the push
	// has only names
	s.noticeDetected(ctx, nil) // the first look only remembers
	s.noticeDetected(ctx, []suggestion{{Source: "docker", Name: "Prowlarr", URL: "http://192.168.1.77:9696", Key: "docker:prowlarr"}})
	det := find("detected")
	apps := det["data"].(map[string]any)["apps"].([]any)
	if len(apps) != 1 || apps[0].(map[string]any)["key"] != "docker:prowlarr" || apps[0].(map[string]any)["url"] != "http://192.168.1.77:9696" {
		t.Fatalf("detected data: %v", det)
	}
	if code, out := call("POST", "/api/suggestions/dismiss", map[string]any{"key": "docker:prowlarr"}); code != 200 {
		t.Fatalf("dismiss: %d %v", code, out)
	}

	// a report: open until marked done
	s.notify(ctx, store.Notification{Source: "reports", Severity: store.SevProblem, State: store.StateOpen, Kind: "report", Title: "Problem reported by kid", Body: "The clock is wrong"})
	rep := find("report")
	if rep["state"] != "open" {
		t.Fatalf("report: %v", rep)
	}
	rid := itoa(int64(rep["id"].(float64)))
	if code := rawDo(t, url, kid, "POST", "/api/notifications/"+rid+"/done", nil, true); code != 403 {
		t.Fatalf("member marks done: %d", code)
	}
	if code, _ := call("POST", "/api/notifications/"+rid+"/done", nil); code != 200 {
		t.Fatalf("done: %d", code)
	}
	if rep = find("report"); rep["state"] != "done" || rep["read"] != true {
		t.Fatalf("report done: %v", rep)
	}
	if code, _ := call("POST", "/api/notifications/999999/done", nil); code != 404 {
		t.Fatalf("unknown done: %d", code)
	}

	// the log in Settings: everything, newest first, filtered and paged
	for i := 0; i < 55; i++ {
		s.notify(ctx, store.Notification{Source: "detected", Title: "news " + itoa(int64(i))})
	}
	s.notify(ctx, store.Notification{Source: "reports", Severity: store.SevProblem, State: store.StateOpen, Kind: "report", Title: "Still open"})
	_, lg := call("GET", "/api/notifications/log", nil)
	page := lg["list"].([]any)
	if len(page) != 50 || lg["more"] != true || page[0].(map[string]any)["title"] != "Still open" {
		t.Fatalf("log page: %d %v", len(page), lg["more"])
	}
	_, lg2 := call("GET", "/api/notifications/log?offset=50", nil)
	if p2 := lg2["list"].([]any); len(p2) == 0 || p2[0].(map[string]any)["id"] == page[49].(map[string]any)["id"] {
		t.Fatalf("log page 2: %v", lg2)
	}
	_, open := call("GET", "/api/notifications/log?filter=open", nil)
	for _, x := range open["list"].([]any) {
		if x.(map[string]any)["state"] != "open" {
			t.Fatalf("open filter: %v", x)
		}
	}
	_, probs := call("GET", "/api/notifications/log?filter=problems", nil)
	for _, x := range probs["list"].([]any) {
		if sev := x.(map[string]any)["severity"]; sev != "problem" && sev != "critical" && x.(map[string]any)["kind"] != "down" {
			t.Fatalf("problems filter: %v", x)
		}
	}

	// nothing of the bell outside it
	hook.mu.Lock()
	raws := append([]string(nil), hook.raw...)
	hook.mu.Unlock()
	if len(raws) == 0 {
		t.Fatal("nothing was pushed, so this checked nothing")
	}
	for _, r := range raws {
		if strings.Contains(r, "192.168.1.77") || strings.Contains(r, `"data"`) || strings.Contains(r, actionID) && !strings.Contains(r, `"subject":"action:`+actionID) {
			t.Fatalf("a push holds the bell's data: %s", r)
		}
	}
	for _, who := range []string{"", kid, cookie} {
		for _, path := range []string{"/api/state", "/api/export"} {
			if who != cookie && path == "/api/export" {
				continue
			}
			req, _ := http.NewRequest("GET", url+path, nil)
			if who != "" {
				req.Header.Set("Cookie", who)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if strings.Contains(string(b), "asks for your approval") || strings.Contains(string(b), "192.168.1.77") || strings.Contains(string(b), "The clock is wrong") {
				t.Fatalf("%s (%q) holds notifications", path, who)
			}
		}
	}
}
