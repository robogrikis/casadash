package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robogrikis/casadash/internal/store"
)

// TestMCPActions walks through the change tools: hidden from read-only
// tokens, waiting for the admin's approval (approve, reject, expire),
// and run at once for a "direct" token.
func TestMCPActions(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	defer func(d time.Duration) { statusWait = d }(statusWait)
	statusWait = 5 * time.Second

	g, _ := s.store.CreateGroup(ctx, 1, "Media")
	if _, err := s.store.CreateTile(ctx, store.Tile{GroupID: g.ID, Name: "Jellyfin", URL: "http://192.168.1.20:8096"}); err != nil {
		t.Fatal(err)
	}

	// a fake Docker agent that records what reached it
	const agentToken = "agent-0123456789abcdef-test"
	var mu sync.Mutex
	var posts []string
	dock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+agentToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodPost {
			mu.Lock()
			posts = append(posts, r.URL.Path)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = w.Write([]byte(`[{"Id":"abc123","Names":["/sonarr"],"Image":"linuxserver/sonarr","State":"running","Status":"Up 2 hours","Ports":[{"PrivatePort":8989,"PublicPort":8989,"Type":"tcp"}]},
			{"Id":"def456","Names":["/radarr"],"Image":"linuxserver/radarr","State":"running","Status":"Up 2 hours","Ports":[{"PrivatePort":7878,"PublicPort":7878,"Type":"tcp"}]}]`))
	}))
	defer dock.Close()
	posted := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), posts...)
	}
	st := s.loadSettings(ctx)
	st.Docker = []DockerEndpoint{{ID: "d1", Name: "nas", URL: dock.URL, Token: agentToken, HostAddr: "192.168.1.50"}}
	st.Widgets.Docker = true
	if err := s.store.SetJSON(ctx, "settings", st); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	_, out := admin(t, srv.URL, "", "POST", "/api/auth/setup", map[string]string{"password": "correct horse"})
	cookie := out["_cookie"].(string)
	newToken := func(body map[string]any) *mcpClient {
		t.Helper()
		code, out := admin(t, srv.URL, cookie, "POST", "/api/tokens", body)
		if code != 201 {
			t.Fatalf("token %v: %d %v", body, code, out)
		}
		return &mcpClient{t: t, url: srv.URL, token: out["token"].(string)}
	}
	if code, _ := admin(t, srv.URL, cookie, "POST", "/api/tokens", map[string]any{"name": "x", "direct": true}); code != 400 {
		t.Fatalf("direct without actions: %d", code)
	}
	reader := newToken(map[string]any{"name": "reader"})
	asker := newToken(map[string]any{"name": "Claude Code", "actions": true})
	direct := newToken(map[string]any{"name": "trusted", "actions": true, "direct": true})

	toolNames := func(c *mcpClient) map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, x := range c.rpc("tools/list", nil)["tools"].([]any) {
			m := x.(map[string]any)
			out[m["name"].(string)] = m["annotations"].(map[string]any)
		}
		return out
	}

	// a read-only token sees the change tools (clients cache the list and
	// the admin can change the permission later) but can't use them
	if _, ok := toolNames(reader)["add_app"]; !ok {
		t.Fatal("read-only token doesn't list add_app")
	}
	if res, isErr := reader.tool("add_app", map[string]any{"group": "Media", "name": "X", "url": "http://x"}); !isErr || !strings.Contains(res["error"].(string), "Settings → API tokens") {
		t.Fatalf("read-only add_app: %v", res)
	}
	if len(s.actions.pending()) != 0 {
		t.Fatal("read-only token filed a request")
	}
	if hello := reader.rpc("initialize", map[string]any{}); !strings.Contains(hello["instructions"].(string), "setup_dashboard") {
		t.Fatalf("instructions: %v", hello["instructions"])
	}

	tools := toolNames(asker)
	if tools["add_app"]["readOnlyHint"] != false || tools["remove_app"]["destructiveHint"] != true || tools["list_apps"]["readOnlyHint"] != true {
		t.Fatalf("annotations: %v", tools)
	}

	// mistakes are answered at once, without a request
	for _, bad := range []struct {
		tool string
		args map[string]any
	}{
		{"add_app", map[string]any{"group": "Nope", "name": "X", "url": "http://x"}},
		{"add_app", map[string]any{"group": "Media", "name": "X", "url": "ftp://x"}},
		{"update_app", map[string]any{"app": "Jellyfin"}},
		{"remove_app", map[string]any{"app": "Nope"}},
		{"container_action", map[string]any{"container": "sonarr", "action": "delete"}},
		{"container_action", map[string]any{"container": "nope", "action": "stop"}},
		{"add_detected_app", map[string]any{"key": "nope", "group": "Media"}},
	} {
		if res, isErr := asker.tool(bad.tool, bad.args); !isErr {
			t.Fatalf("%s %v: no error: %v", bad.tool, bad.args, res)
		}
	}
	if p := s.actions.pending(); len(p) != 0 {
		t.Fatalf("requests filed for mistakes: %v", p)
	}

	// pending requests are for the logged-in admin only
	pendingList := func() []any {
		t.Helper()
		code, out := admin(t, srv.URL, cookie, "GET", "/api/actions", nil)
		if code != 200 {
			t.Fatalf("list actions: %d", code)
		}
		l, _ := out["list"].([]any)
		return l
	}
	if code, _ := admin(t, srv.URL, "", "GET", "/api/actions", nil); code != 401 {
		t.Fatalf("visitor sees requests: %d", code)
	}

	// ask files a request: the answer comes at once (clients may give up
	// after 15 s), with the request id
	ask := func(c *mcpClient, tool string, args map[string]any) string {
		t.Helper()
		start := time.Now()
		res, isErr := c.tool(tool, args)
		if isErr || res["status"] != "pending" || time.Since(start) > 2*time.Second {
			t.Fatalf("%s: %v after %v", tool, res, time.Since(start))
		}
		return res["request"].(string)
	}
	// status asks action_status, approving in the meantime if approve is set
	status := func(id string, approve bool) map[string]any {
		t.Helper()
		if approve {
			go func() {
				time.Sleep(100 * time.Millisecond)
				admin(t, srv.URL, cookie, "POST", "/api/actions/"+id+"/approve", nil)
			}()
		}
		res, _ := asker.tool("action_status", map[string]any{"request": id})
		return res
	}

	// 1. add_app: pending at once; approved while action_status waits
	id := ask(asker, "add_app", map[string]any{"group": "Media", "name": "Plex", "url": "http://192.168.1.21:32400", "healthCheck": true})
	card := pendingList()[0].(map[string]any)
	if card["token"] != "Claude Code" || !strings.Contains(card["summary"].(string), `Add app "Plex"`) {
		t.Fatalf("card: %v", card)
	}
	// the token itself can't approve: /api needs a login and the CSRF header
	req, _ := http.NewRequest("POST", srv.URL+"/api/actions/"+id+"/approve", nil)
	req.Header.Set("Authorization", "Bearer "+asker.token)
	req.Header.Set("X-CasaDash", "1")
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 401 {
		t.Fatalf("token approved its own request: %v %v", resp, err)
	}
	req, _ = http.NewRequest("POST", srv.URL+"/api/actions/"+id+"/approve", nil)
	req.Header.Set("Cookie", cookie)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 403 {
		t.Fatalf("approved without the CSRF header: %v %v", resp, err)
	}
	if tiles, _ := s.store.Tiles(ctx); len(tiles) != 1 {
		t.Fatalf("added before approval: %v", tiles)
	}
	if res := status(id, true); res["status"] != "done" || res["result"].(map[string]any)["app"].(map[string]any)["name"] != "Plex" {
		t.Fatalf("add_app outcome: %v", res)
	}
	tiles, _ := s.store.Tiles(ctx)
	if len(tiles) != 2 || tiles[1].Name != "Plex" || !tiles[1].Ping {
		t.Fatalf("tiles: %+v", tiles)
	}
	if code, _ := admin(t, srv.URL, cookie, "POST", "/api/actions/"+id+"/approve", nil); code != 409 {
		t.Fatalf("approved twice: %d", code)
	}

	// 2. container_action: nothing reaches Docker until approved
	id = ask(asker, "container_action", map[string]any{"container": "sonarr", "action": "restart"})
	if len(posted()) != 0 {
		t.Fatalf("docker called before approval: %v", posted())
	}
	if code, out := admin(t, srv.URL, cookie, "POST", "/api/actions/"+id+"/approve", nil); code != 200 || out["status"] != "done" {
		t.Fatalf("approve restart: %d %v", code, out)
	}
	if res := status(id, false); res["status"] != "done" {
		t.Fatalf("restart outcome: %v", res)
	}
	if p := posted(); len(p) != 1 || p[0] != "/containers/abc123/restart" {
		t.Fatalf("docker calls: %v", p)
	}

	// 3. the user rejects; action_status tells
	statusWait = 50 * time.Millisecond
	res, isErr := asker.tool("remove_app", map[string]any{"app": "Jellyfin"})
	if isErr || res["status"] != "pending" || !strings.Contains(res["note"].(string), "action_status") {
		t.Fatalf("pending answer: %v", res)
	}
	id = res["request"].(string)
	if code, out := admin(t, srv.URL, cookie, "POST", "/api/actions/"+id+"/reject", nil); code != 200 || out["status"] != "rejected" {
		t.Fatalf("reject: %d %v", code, out)
	}
	if res, _ := asker.tool("action_status", map[string]any{"request": id}); res["status"] != "rejected" {
		t.Fatalf("status after reject: %v", res)
	}
	if tiles, _ := s.store.Tiles(ctx); len(tiles) != 2 {
		t.Fatalf("removed although rejected: %v", tiles)
	}

	// 4. a request nobody decides expires
	res, _ = asker.tool("update_app", map[string]any{"app": "Plex", "private": true})
	id = res["request"].(string)
	s.actions.mu.Lock()
	for _, a := range s.actions.items {
		if a.ID == id {
			a.Expires = time.Now().Add(-time.Second)
		}
	}
	s.actions.mu.Unlock()
	if l := pendingList(); len(l) != 0 {
		t.Fatalf("expired request still pending: %v", l)
	}
	if res, isErr := asker.tool("action_status", map[string]any{"request": id}); !isErr || res["status"] != "expired" {
		t.Fatalf("expired status: %v", res)
	}
	if code, _ := admin(t, srv.URL, cookie, "POST", "/api/actions/"+id+"/approve", nil); code != 409 {
		t.Fatalf("approved an expired request: %d", code)
	}
	if res, isErr := asker.tool("action_status", map[string]any{"request": "nope"}); !isErr {
		t.Fatalf("unknown request: %v", res)
	}

	// 5. a direct token: changes run at once, no request filed
	res, isErr = direct.tool("update_app", map[string]any{"app": "Plex", "name": "Plex Media", "private": true})
	if isErr || res["status"] != "done" {
		t.Fatalf("direct update: %v", res)
	}
	tiles, _ = s.store.Tiles(ctx)
	if tiles[1].Name != "Plex Media" || !tiles[1].Private || tiles[1].URL != "http://192.168.1.21:32400" {
		t.Fatalf("after update: %+v", tiles[1])
	}
	det, _ := direct.tool("detected_apps", nil)
	keys := map[string]string{}
	for _, x := range det["apps"].([]any) {
		m := x.(map[string]any)
		keys[m["name"].(string)] = m["key"].(string)
	}
	if len(keys) != 2 {
		t.Fatalf("detected: %v", det)
	}
	var sonarr, radarr string
	for n, k := range keys {
		if strings.Contains(strings.ToLower(n), "sonarr") {
			sonarr = k
		} else {
			radarr = k
		}
	}
	if res, isErr := direct.tool("add_detected_app", map[string]any{"key": sonarr, "group": "Media"}); isErr || res["status"] != "done" {
		t.Fatalf("add detected: %v", res)
	}
	if res, isErr := direct.tool("dismiss_detected_app", map[string]any{"key": radarr}); isErr || res["status"] != "done" {
		t.Fatalf("dismiss detected: %v", res)
	}
	det, _ = direct.tool("detected_apps", nil)
	if len(det["apps"].([]any)) != 0 || det["dismissed"].(float64) != 1 {
		t.Fatalf("detected after: %v", det)
	}
	tiles, _ = s.store.Tiles(ctx)
	if len(tiles) != 3 || tiles[2].URL != "http://192.168.1.50:8989" || !tiles[2].Ping {
		t.Fatalf("detected tile: %+v", tiles)
	}
	if len(s.actions.pending()) != 0 {
		t.Fatal("direct token filed requests")
	}

	// nothing the AI or the admin's list gets carries the agent token
	all, _ := json.Marshal(map[string]any{"res": res, "det": det, "list": pendingList(), "items": s.actions.items})
	if strings.Contains(string(all), agentToken) || strings.Contains(string(all), dock.URL) {
		t.Fatalf("leak: %s", all)
	}
}
