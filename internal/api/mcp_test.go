package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/robogrikis/casadash/internal/health"
	"github.com/robogrikis/casadash/internal/store"
)

// mcpClient talks to /mcp like Claude Code does: one JSON-RPC message per POST.
type mcpClient struct {
	t     *testing.T
	url   string
	token string
	id    int
}

func (c *mcpClient) post(body string, hdr ...string) (int, []byte) {
	c.t.Helper()
	req, _ := http.NewRequest("POST", c.url+"/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

// rpc calls a method and returns its result (failing on a JSON-RPC error).
func (c *mcpClient) rpc(method string, params any) map[string]any {
	c.t.Helper()
	c.id++
	msg, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params})
	code, b := c.post(string(msg))
	var resp struct {
		ID     int            `json:"id"`
		Result map[string]any `json:"result"`
		Error  *rpcError      `json:"error"`
	}
	if code != 200 || json.Unmarshal(b, &resp) != nil || resp.ID != c.id || resp.Error != nil {
		c.t.Fatalf("%s: %d %s", method, code, b)
	}
	return resp.Result
}

// tool calls a tool and returns its structured result and whether it failed.
func (c *mcpClient) tool(name string, args map[string]any) (map[string]any, bool) {
	c.t.Helper()
	res := c.rpc("tools/call", map[string]any{"name": name, "arguments": args})
	text := res["content"].([]any)[0].(map[string]any)["text"].(string)
	var fromText map[string]any
	if err := json.Unmarshal([]byte(text), &fromText); err != nil {
		c.t.Fatalf("%s: text content is not JSON: %s", name, text)
	}
	isErr, _ := res["isError"].(bool)
	return res["structuredContent"].(map[string]any), isErr
}

// admin does a logged-in request through the full handler.
func admin(t *testing.T, url, cookie, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req, _ := http.NewRequest(method, url+path, &buf)
	req.Header.Set("X-CasaDash", "1")
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	b, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(b, &out)
	if out == nil && len(b) > 0 && b[0] == '[' {
		var list []any
		_ = json.Unmarshal(b, &list)
		out = map[string]any{"list": list}
	}
	if c := resp.Header.Get("Set-Cookie"); c != "" {
		out["_cookie"] = strings.Split(c, ";")[0]
	}
	return resp.StatusCode, out
}

func TestMCPEndToEnd(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()

	// a healthy app with a health check, a private one without
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer up.Close()
	g, _ := s.store.CreateGroup(ctx, 1, "Media")
	jelly, _ := s.store.CreateTile(ctx, store.Tile{GroupID: g.ID, Name: "Jellyfin", URL: up.URL, Ping: true})
	if _, err := s.store.CreateTile(ctx, store.Tile{GroupID: g.ID, Name: "Router", URL: "http://192.168.1.1", Private: true}); err != nil {
		t.Fatal(err)
	}
	s.pinger = health.New(func(ctx context.Context) ([]health.Target, error) {
		return []health.Target{{ID: jelly.ID, URL: up.URL}}, nil
	}, time.Hour)
	pctx, stop := context.WithCancel(ctx)
	defer stop()
	go s.pinger.Run(pctx)
	for i := 0; len(s.pinger.Results()) == 0; i++ {
		if i > 200 {
			t.Fatal("no health result")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// a Docker host (fake agent) with the agent token, and Docker suggestions on
	const agentToken = "agent-0123456789abcdef-test"
	dock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+agentToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`[{"Id":"abc","Names":["/sonarr"],"Image":"linuxserver/sonarr","State":"running","Status":"Up 2 hours",
			"Labels":{"com.docker.compose.project":"arr"},"Ports":[{"PrivatePort":8989,"PublicPort":8989,"Type":"tcp"}]}]`))
	}))
	defer dock.Close()
	st := s.loadSettings(ctx)
	st.Docker = []DockerEndpoint{{ID: "d1", Name: "nas", URL: dock.URL, Token: agentToken, HostAddr: "192.168.1.50"}}
	st.Widgets.Docker = true
	st.Widgets.Host = false
	if err := s.store.SetJSON(ctx, "settings", st); err != nil {
		t.Fatal(err)
	}

	// plugin widgets: an RSS feed, and one with a secret setting
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(feedXML)) }))
	defer feed.Close()
	installLight(t, s, "rss", "github-releases")
	_, rssW := call(t, s.handleWidgetCreate, "POST", "/", map[string]any{"plugin": "rss", "title": "News", "settings": map[string]any{"url": feed.URL}})
	call(t, s.handleWidgetCreate, "POST", "/", map[string]any{"plugin": "github-releases", "settings": map[string]any{"repo": "a/b", "token": "ghp_secret"}})

	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	c := &mcpClient{t: t, url: srv.URL}

	// closed until a token exists
	if code, _ := c.post(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`); code != 401 {
		t.Fatalf("no token: %d", code)
	}

	// the admin makes a token in Settings
	code, out := admin(t, srv.URL, "", "POST", "/api/auth/setup", map[string]string{"password": "correct horse"})
	cookie, _ := out["_cookie"].(string)
	if code != 200 || cookie == "" {
		t.Fatalf("setup: %d %v", code, out)
	}
	if code, _ := admin(t, srv.URL, "", "POST", "/api/tokens", map[string]any{"name": "x"}); code != 401 {
		t.Fatalf("token made without login: %d", code)
	}
	if code, _ := admin(t, srv.URL, cookie, "POST", "/api/tokens", map[string]any{"name": " "}); code != 400 {
		t.Fatalf("nameless token: %d", code)
	}
	code, out = admin(t, srv.URL, cookie, "POST", "/api/tokens", map[string]any{"name": "Claude Code", "days": 30})
	if code != 201 {
		t.Fatalf("create token: %d %v", code, out)
	}
	c.token = out["token"].(string)
	info := out["info"].(map[string]any)
	if info["expires"] == nil || info["scopes"].([]any)[0] != "read" {
		t.Fatalf("token info: %v", info)
	}
	// the list never shows the token again
	_, list := admin(t, srv.URL, cookie, "GET", "/api/tokens", nil)
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), c.token) || len(list["list"].([]any)) != 1 {
		t.Fatalf("token list: %s", raw)
	}

	// MCP handshake
	hello := c.rpc("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test", "version": "1"}})
	if hello["protocolVersion"] != "2025-06-18" || hello["serverInfo"].(map[string]any)["name"] != "casadash" {
		t.Fatalf("initialize: %v", hello)
	}
	if code, b := c.post(`{"jsonrpc":"2.0","method":"notifications/initialized"}`); code != 202 || len(b) != 0 {
		t.Fatalf("notification: %d %s", code, b)
	}
	tools := c.rpc("tools/list", nil)["tools"].([]any)
	if len(tools) != len(mcpTools)+len(mcpActionTools) {
		t.Fatalf("tools: %v", tools)
	}
	for _, tl := range tools {
		tool := findTool(tl.(map[string]any)["name"].(string))
		if tool.Scope == "" && tl.(map[string]any)["annotations"].(map[string]any)["readOnlyHint"] != true {
			t.Errorf("read tool not marked read-only: %v", tl)
		}
	}

	// every tool, and nothing secret in any answer
	var all bytes.Buffer
	check := func(name string, args map[string]any, wantErr bool) map[string]any {
		t.Helper()
		res, isErr := c.tool(name, args)
		if isErr != wantErr {
			t.Fatalf("%s(%v): isError=%v %v", name, args, isErr, res)
		}
		b, _ := json.Marshal(res)
		all.Write(b)
		return res
	}
	apps := check("list_apps", nil, false)
	pages := apps["pages"].([]any)
	groups := pages[0].(map[string]any)["groups"].([]any)
	if len(pages) != 1 || len(groups) != 1 || len(groups[0].(map[string]any)["apps"].([]any)) != 2 {
		t.Errorf("list_apps: %v", apps)
	}
	check("list_apps", map[string]any{"page": "home"}, false)
	check("list_apps", map[string]any{"page": "nope"}, true)

	status := check("app_status", nil, false)
	if status["up"] != float64(1) || len(status["apps"].([]any)) != 2 {
		t.Errorf("app_status: %v", status)
	}
	one := check("app_status", map[string]any{"app": "jelly"}, false)["apps"].([]any)
	if len(one) != 1 || one[0].(map[string]any)["status"] != "up" {
		t.Errorf("app_status jelly: %v", one)
	}
	if a := check("app_status", map[string]any{"app": "router"}, false)["apps"].([]any); a[0].(map[string]any)["status"] != "not checked" {
		t.Errorf("app_status router: %v", a)
	}

	dk := check("docker_containers", nil, false)["hosts"].([]any)
	ctr := dk[0].(map[string]any)["containers"].([]any)[0].(map[string]any)
	if ctr["name"] != "sonarr" || ctr["stack"] != "arr" || ctr["ports"].([]any)[0] != "8989->8989/tcp" {
		t.Errorf("docker: %v", dk)
	}
	check("docker_containers", map[string]any{"host": "other"}, true)

	ws := check("list_widgets", nil, false)["widgets"].([]any)
	if len(ws) != 2 || ws[0].(map[string]any)["title"] != "News" {
		t.Errorf("list_widgets: %v", ws)
	}
	wd := check("widget_data", map[string]any{"widget": "news"}, false)
	if wd["title"] != "Test feed" || wd["widget"] != rssW["id"] || len(wd["items"].([]any)) != 1 {
		t.Errorf("widget_data: %v", wd)
	}
	check("widget_data", map[string]any{}, true)
	check("widget_data", map[string]any{"widget": "nope"}, true)

	det := check("detected_apps", nil, false)["apps"].([]any)
	if len(det) != 1 || det[0].(map[string]any)["source"] != "docker" || !strings.Contains(det[0].(map[string]any)["url"].(string), ":8989") {
		t.Errorf("detected_apps: %v", det)
	}
	check("host_stats", nil, true) // the host widget is off

	for _, leak := range []string{agentToken, "ghp_secret", c.token, dock.URL} {
		if strings.Contains(all.String(), leak) {
			t.Errorf("MCP answer contains %q", leak)
		}
	}

	// protocol errors
	if code, b := c.post(`{"jsonrpc":"2.0","id":99,"method":"tools/call","params":{"name":"format_disk"}}`); code != 200 || !strings.Contains(string(b), `"code":-32602`) {
		t.Errorf("unknown tool: %d %s", code, b)
	}
	if code, b := c.post(`{"jsonrpc":"2.0","id":100,"method":"resources/list"}`); !strings.Contains(string(b), `"code":-32601`) {
		t.Errorf("unknown method: %d %s", code, b)
	}
	if code, _ := c.post(`{}`, "Origin", "http://evil.example.com"); code != 403 {
		t.Errorf("cross-origin request: %d", code)
	}
	req, _ := http.NewRequest("GET", srv.URL+"/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+c.token)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 405 {
		t.Errorf("GET /mcp: %v %v", resp, err)
	}
	if resp, err := http.Get(srv.URL + "/.well-known/oauth-protected-resource"); err != nil || resp.StatusCode != 404 {
		t.Errorf("well-known: %v %v", resp, err)
	}

	// wrong tokens are refused
	good := c.token
	for _, bad := range []string{"cdt_wrong", strings.ToUpper(good), "Basic " + good} {
		c.token = bad
		if code, _ := c.post(`{"jsonrpc":"2.0","id":1,"method":"ping"}`); code != 401 {
			t.Errorf("token %q: %d", bad, code)
		}
	}

	// the token is not in backups or the diagnostics report
	for _, p := range []string{"/api/export", "/api/diagnostics"} {
		req, _ := http.NewRequest("GET", srv.URL+p, nil)
		req.Header.Set("Cookie", cookie)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || strings.Contains(string(b), good) || strings.Contains(string(b), info["prefix"].(string)) {
			t.Errorf("%s: %d, contains the token", p, resp.StatusCode)
		}
	}

	// revoked: refused at once
	id := info["id"].(float64)
	if code, _ := admin(t, srv.URL, cookie, "DELETE", "/api/tokens/"+strconv.FormatInt(int64(id), 10), nil); code != 200 {
		t.Fatalf("revoke: %d", code)
	}
	c.token = good
	if code, _ := c.post(`{"jsonrpc":"2.0","id":1,"method":"ping"}`); code != 401 {
		t.Errorf("revoked token still works: %d", code)
	}
}
