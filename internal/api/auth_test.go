package api

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/robogrikis/casadash/internal/store"
	"golang.org/x/crypto/bcrypt"
)

// client: a browser talking to the whole handler, keeping its cookies.
type client struct {
	t       *testing.T
	h       http.Handler
	cookies map[string]string
	remote  string            // the connection's address
	headers map[string]string // sent with every request
}

func newClient(t *testing.T, s *Server) *client {
	return &client{t: t, h: s.Handler(), cookies: map[string]string{}, remote: "192.0.2.50:40000", headers: map[string]string{}}
}

// do sends a request; csrf adds the X-CasaDash header.
func (c *client) do(method, path string, body any, csrf bool) (int, map[string]any, *http.Response) {
	c.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.RemoteAddr = c.remote
	if csrf {
		req.Header.Set("X-CasaDash", "1")
	}
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	for k, v := range c.cookies {
		req.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	resp := rec.Result()
	for _, ck := range resp.Cookies() {
		if ck.MaxAge < 0 {
			delete(c.cookies, ck.Name)
		} else {
			c.cookies[ck.Name] = ck.Value
		}
	}
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out, resp
}

func (c *client) state() map[string]any {
	c.t.Helper()
	code, out, _ := c.do("GET", "/api/state", nil, false)
	if code != 200 {
		c.t.Fatalf("state: %d", code)
	}
	return out
}

func roleOf(st map[string]any) string {
	u, _ := st["user"].(map[string]any)
	r, _ := u["role"].(string)
	return r
}

// An install from before users existed (one admin password, no sign-in
// settings) logs in exactly as before, with nothing new turned on.
func TestUpgradeLoginUnchanged(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(dir + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	pw := "old-password-0123456789abcdef-test"
	h, _ := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.MinCost)
	if err := st.SetJSON(ctx, "auth", authData{Hash: string(h)}); err != nil { // as 0.18 saved it
		t.Fatal(err)
	}
	s := testServerOn(t, st, dir)

	c := newClient(t, s)
	if got := c.state(); got["needsSetup"] != false || got["authed"] != false || got["sso"] != "" {
		t.Fatalf("before login: %v", got)
	}
	// a proxy header means nothing while proxy login is off, from anywhere
	c.headers["Remote-User"] = "admin"
	c.remote = "127.0.0.1:5555"
	if c.state()["authed"] != false {
		t.Fatal("proxy header believed while proxy login is off")
	}
	delete(c.headers, "Remote-User")
	if code, _, _ := c.do("POST", "/api/auth/login", map[string]string{"password": "wrong-password"}, true); code != 401 {
		t.Fatalf("wrong password: %d", code)
	}
	// the same request as 0.18's login form: just the password
	if code, out, _ := c.do("POST", "/api/auth/login", map[string]string{"password": pw}, true); code != 200 {
		t.Fatalf("login: %d %v", code, out)
	}
	got := c.state()
	if got["authed"] != true || roleOf(got) != store.RoleOwner {
		t.Fatalf("after login: %v", got)
	}
	if code, _, _ := c.do("GET", "/api/settings", nil, false); code != 200 {
		t.Fatalf("owner settings: %d", code)
	}
	if code, _, _ := c.do("POST", "/api/groups", map[string]string{"name": "x"}, false); code != 403 {
		t.Fatalf("CSRF guard: %d", code)
	}
	code, out, _ := c.do("GET", "/api/signin", nil, false)
	si, _ := out["signin"].(map[string]any)
	if code != 200 || si["proxy"].(map[string]any)["enabled"] != false || si["oidc"].(map[string]any)["enabled"] != false {
		t.Fatalf("sign-in defaults: %d %v", code, out)
	}
	// a new password still lands in the old place too (going back to 0.18 works)
	if code, _, _ := c.do("POST", "/api/auth/password", map[string]string{"current": pw, "new": "new-password-0123-test"}, true); code != 200 {
		t.Fatalf("password change: %d", code)
	}
	var a authData
	_, _ = st.GetJSON(ctx, "auth", &a)
	if bcrypt.CompareHashAndPassword([]byte(a.Hash), []byte("new-password-0123-test")) != nil {
		t.Fatal("old password key not updated")
	}
	if c.state()["authed"] != true {
		t.Fatal("signed out by own password change")
	}
}

func testServerOn(t *testing.T, st *store.Store, dir string) *Server {
	t.Helper()
	s, err := New(Options{Store: st, Pinger: testServer(t).pinger, DataDir: dir, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// setup makes the owner through the API and returns their client.
func setupOwner(t *testing.T, s *Server) *client {
	t.Helper()
	c := newClient(t, s)
	if code, out, _ := c.do("POST", "/api/auth/setup", map[string]string{"password": "owner-password-test"}, true); code != 200 {
		t.Fatalf("setup: %d %v", code, out)
	}
	return c
}

func addUser(t *testing.T, owner *client, name, role, pw string) int64 {
	t.Helper()
	code, out, _ := owner.do("POST", "/api/users", map[string]any{"name": name, "role": role, "password": pw}, true)
	if code != 201 {
		t.Fatalf("add %s: %d %v", name, code, out)
	}
	return int64(out["id"].(float64))
}

func login(t *testing.T, s *Server, name, pw string) *client {
	t.Helper()
	c := newClient(t, s)
	if code, out, _ := c.do("POST", "/api/auth/login", map[string]string{"name": name, "password": pw}, true); code != 200 {
		t.Fatalf("login %s: %d %v", name, code, out)
	}
	return c
}

func TestRoles(t *testing.T) {
	s := testServer(t)
	owner := setupOwner(t, s)
	if code, _, _ := owner.do("POST", "/api/auth/setup", map[string]string{"password": "another-password"}, true); code != 409 {
		t.Fatalf("second setup: %d", code)
	}
	vid := addUser(t, owner, "Kid", "viewer", "viewer-password-test")
	eid := addUser(t, owner, "editor@example.com", "editor", "editor-password-test")

	// refused user changes
	for _, b := range []map[string]any{
		{"name": "kid", "role": "viewer"},      // taken (names ignore case)
		{"name": "bad name", "role": "viewer"}, // characters
		{"name": "boss", "role": "owner"},      // only one owner
		{"name": "short", "role": "viewer", "password": "short"},
		{"name": "norole"},
	} {
		if code, _, _ := owner.do("POST", "/api/users", b, true); code != 400 && code != 409 {
			t.Errorf("user %v accepted: %d", b, code)
		}
	}
	ownerID := int64(1)
	if code, _, _ := owner.do("DELETE", "/api/users/1", nil, true); code != 400 {
		t.Errorf("owner removed: %d", code)
	}
	if code, _, _ := owner.do("PUT", "/api/users/1", map[string]any{"role": "viewer"}, true); code != 400 {
		t.Errorf("owner demoted: %d", code)
	}
	if code, _, _ := owner.do("PUT", "/api/users/1", map[string]any{"password": ""}, true); code != 400 {
		t.Errorf("owner's password removed: %d", code)
	}
	_ = ownerID

	// wrong name or password, and users without a password, can't log in
	c := newClient(t, s)
	for _, b := range []map[string]string{{"name": "kid", "password": "wrong-password"}, {"name": "nobody", "password": "viewer-password-test"}} {
		if code, _, _ := c.do("POST", "/api/auth/login", b, true); code != 401 {
			t.Errorf("login %v: %d", b, code)
		}
	}
	if code, _, _ := c.do("POST", "/api/auth/login", map[string]string{"name": "kid", "password": "viewer-password-test"}, false); code != 403 {
		t.Errorf("login without the header: %d", code)
	}
	addUser(t, owner, "ssoonly", "viewer", "")
	if code, _, _ := c.do("POST", "/api/auth/login", map[string]string{"name": "ssoonly", "password": ""}, true); code != 401 {
		t.Errorf("password-less user logged in: %d", code)
	}

	// a viewer sees private things and changes nothing
	viewer := login(t, s, "KID", "viewer-password-test")
	if st := viewer.state(); st["authed"] != true || roleOf(st) != "viewer" || st["suggests"] != false {
		t.Fatalf("viewer state: %v", st)
	}
	ownerOnly := [][2]string{
		{"GET", "/api/users"}, {"POST", "/api/users"}, {"GET", "/api/signin"}, {"PUT", "/api/signin"},
		{"GET", "/api/tokens"}, {"POST", "/api/tokens"}, {"GET", "/api/export"}, {"GET", "/api/diagnostics"},
		{"POST", "/api/import/backup"}, {"GET", "/api/notifications"}, {"GET", "/api/actions"}, {"POST", "/api/update"},
		{"GET", "/api/docker"}, {"POST", "/api/plugins"}, {"DELETE", "/api/plugins/rss"}, {"GET", "/api/plugins/catalog"},
		{"POST", "/api/history/points/1/restore"}, {"POST", "/api/scan"}, {"POST", "/api/widgets/plugin/x/action"},
		{"POST", "/api/import/homepage"}, {"GET", "/api/suggestions"},
	}
	editorToo := [][2]string{
		{"GET", "/api/settings"}, {"PUT", "/api/settings"}, {"POST", "/api/groups"}, {"POST", "/api/tiles"},
		{"POST", "/api/pages"}, {"PUT", "/api/order"}, {"POST", "/api/upload"}, {"GET", "/api/plugins"},
		{"POST", "/api/plugins/widgets"}, {"GET", "/api/history"}, {"POST", "/api/theme"},
	}
	for _, r := range append(append([][2]string{}, ownerOnly...), editorToo...) {
		if code, _, _ := viewer.do(r[0], r[1], map[string]any{}, true); code != 403 {
			t.Errorf("viewer %s %s: %d", r[0], r[1], code)
		}
	}
	if code, _, _ := viewer.do("POST", "/api/auth/password", map[string]string{"current": "viewer-password-test", "new": "viewer-password-2"}, true); code != 200 {
		t.Errorf("viewer's own password: %d", code)
	}

	// an editor changes the dashboard, not the owner's things
	editor := login(t, s, "editor@example.com", "editor-password-test")
	for _, r := range ownerOnly {
		if code, _, _ := editor.do(r[0], r[1], map[string]any{}, true); code != 403 {
			t.Errorf("editor %s %s: %d", r[0], r[1], code)
		}
	}
	if code, _, _ := editor.do("POST", "/api/groups", map[string]any{"name": "Kids"}, false); code != 403 {
		t.Errorf("editor without the CSRF header: %d", code)
	}
	code, g, _ := editor.do("POST", "/api/groups", map[string]any{"name": "Kids"}, true)
	if code != 201 {
		t.Fatalf("editor group: %d %v", code, g)
	}
	// settings: the appearance only; Docker hosts are neither shown nor changed
	ctx := context.Background()
	stt := s.loadSettings(ctx)
	stt.Docker = []DockerEndpoint{{ID: "d1", Name: "Docker", URL: "http://docker.example.invalid:9380", Token: "0123456789abcdef-test"}}
	_ = s.store.SetJSON(ctx, "settings", stt)
	_, gs, _ := editor.do("GET", "/api/settings", nil, false)
	if b, _ := json.Marshal(gs); strings.Contains(string(b), "docker.example.invalid") || strings.Contains(string(b), "0123456789abcdef-test") {
		t.Errorf("editor sees owner settings: %s", b)
	}
	gs["docker"] = []any{}
	gs["title"] = "Family"
	gs["appearance"].(map[string]any)["accent"] = "#ff0000"
	if code, out, _ := editor.do("PUT", "/api/settings", gs, true); code != 200 {
		t.Fatalf("editor settings: %d %v", code, out)
	}
	after := s.loadSettings(ctx)
	if len(after.Docker) != 1 || after.Docker[0].Token != "0123456789abcdef-test" || after.Title != "Family" || after.Appearance.Accent != "#ff0000" {
		t.Errorf("editor settings saved: %+v", after)
	}
	// widgets: CasaDash's own only
	if code, out, _ := editor.do("POST", "/api/plugins/widgets", map[string]any{"plugin": "notes", "title": "Chores", "settings": map[string]any{"text": "hi"}}, true); code != 201 {
		t.Errorf("editor notes widget: %d %v", code, out)
	}
	ps := s.loadPlugins(ctx)
	ps.Widgets = append(ps.Widgets, pluginWidget{ID: "w-owner", Plugin: "rss", Enabled: true})
	_ = s.savePlugins(ctx, ps)
	for _, r := range [][3]string{{"POST", "/api/plugins/widgets", `{"plugin":"rss"}`}, {"PUT", "/api/plugins/widgets/w-owner", `{"title":"x"}`},
		{"DELETE", "/api/plugins/widgets/w-owner", `{}`}, {"POST", "/api/plugins/test", `{"plugin":"rss"}`}} {
		var b any
		_ = json.Unmarshal([]byte(r[2]), &b)
		if code, _, _ := editor.do(r[0], r[1], b, true); code != 403 {
			t.Errorf("editor %s %s: %d", r[0], r[1], code)
		}
	}
	_, pl, _ := editor.do("GET", "/api/plugins", nil, false)
	if b, _ := json.Marshal(pl["widgets"]); strings.Contains(string(b), "w-owner") {
		t.Errorf("editor sees plugin widgets: %s", b)
	}

	// history names the editor; editors undo only their own changes
	code, hist, _ := owner.do("GET", "/api/history", nil, false)
	entries, _ := hist["entries"].([]any)
	if code != 200 || len(entries) == 0 {
		t.Fatalf("history: %d %v", code, hist)
	}
	var mine, theirs float64
	for _, e := range entries {
		m := e.(map[string]any)
		switch m["actor"] {
		case "editor@example.com":
			if mine == 0 {
				mine = m["id"].(float64)
			}
		case "you":
			theirs = m["id"].(float64)
		}
	}
	if mine == 0 {
		t.Fatalf("no entry by the editor: %v", entries)
	}
	if theirs == 0 {
		owner.do("POST", "/api/groups", map[string]any{"name": "Owner's"}, true)
		_, hist, _ = owner.do("GET", "/api/history", nil, false)
		theirs = hist["entries"].([]any)[0].(map[string]any)["id"].(float64)
	}
	if code, _, _ := editor.do("POST", "/api/history/"+itoa(int64(theirs))+"/undo", nil, true); code != 403 {
		t.Errorf("editor undid the owner's change: %d", code)
	}
	if code, _, _ := editor.do("POST", "/api/history/"+itoa(int64(mine))+"/undo", map[string]any{"withLater": true}, true); code != 403 {
		t.Errorf("editor undid with later changes: %d", code)
	}

	// removing a user, or a new password, signs them out
	if code, _, _ := owner.do("PUT", "/api/users/"+itoa(eid), map[string]any{"password": "editor-password-new"}, true); code != 200 {
		t.Fatal("new password")
	}
	if editor.state()["authed"] != false {
		t.Error("editor still signed in after a new password")
	}
	if code, _, _ := owner.do("DELETE", "/api/users/"+itoa(vid), nil, true); code != 200 {
		t.Fatal("delete viewer")
	}
	if viewer.state()["authed"] != false {
		t.Error("deleted viewer still signed in")
	}
	// the owner still logs in with just the password
	o2 := newClient(t, s)
	if code, _, _ := o2.do("POST", "/api/auth/login", map[string]string{"password": "owner-password-test"}, true); code != 200 {
		t.Error("owner password-only login")
	}
	// users never end up in a backup
	_, _, resp := owner.do("GET", "/api/export", nil, false)
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	for _, leak := range []string{"editor@example.com", "$2a$", "signin"} {
		if strings.Contains(buf.String(), leak) {
			t.Errorf("backup contains %q", leak)
		}
	}
}

func TestProxyAuth(t *testing.T) {
	s := testServer(t)
	owner := setupOwner(t, s)
	addUser(t, owner, "kid", "viewer", "")

	// refused settings
	for _, p := range []map[string]any{
		{"enabled": true, "trusted": []string{}},                                 // no proxy listed
		{"enabled": true, "trusted": []string{"0.0.0.0/0"}},                      // everyone
		{"enabled": true, "trusted": []string{"10.0.0.0/4"}},                     // too wide
		{"enabled": true, "trusted": []string{"proxy.example.com"}},              // not an address
		{"enabled": true, "trusted": []string{"192.0.2.10"}, "header": "Cookie"}, // reserved header
		{"enabled": true, "trusted": []string{"192.0.2.10"}, "header": "X-Forwarded-For"},
		{"enabled": true, "trusted": []string{"192.0.2.10"}, "header": "Bad Header"},
		{"enabled": true, "trusted": []string{"192.0.2.10"}, "autoCreate": "owner"}, // never owners
		{"enabled": true, "trusted": []string{"192.0.2.10"}, "logoutUrl": "javascript:alert(1)"},
	} {
		if code, _, _ := owner.do("PUT", "/api/signin", map[string]any{"proxy": p}, true); code != 400 {
			t.Errorf("proxy settings %v accepted: %d", p, code)
		}
	}
	if code, out, _ := owner.do("PUT", "/api/signin", map[string]any{"proxy": map[string]any{"enabled": true, "trusted": []string{"192.0.2.10", "198.51.100.0/24"}}}, true); code != 200 {
		t.Fatalf("proxy on: %d %v", code, out)
	}

	via := func(remote, name string) *client {
		c := newClient(t, s)
		c.remote = remote
		if name != "" {
			c.headers["Remote-User"] = name
		}
		return c
	}
	if st := via("192.0.2.10:3333", "kid").state(); st["authed"] != true || roleOf(st) != "viewer" {
		t.Fatalf("trusted proxy: %v", st)
	}
	if roleOf(via("198.51.100.7:3333", "KID").state()) != "viewer" {
		t.Error("trusted network")
	}
	if roleOf(via("[::ffff:192.0.2.10]:3333", "kid").state()) != "viewer" {
		t.Error("IPv4-mapped proxy address")
	}
	for _, c := range []*client{
		via("192.0.2.11:3333", "kid"),      // not the proxy
		via("192.0.2.10:3333", "nobody"),   // not a user, no auto-create
		via("192.0.2.10:3333", "bad name"), // not a name
		via("192.0.2.10:3333", ""),         // no header
	} {
		if c.state()["authed"] != false {
			t.Errorf("believed %s %v", c.remote, c.headers)
		}
	}
	// forwarded-for headers never make an address trusted
	c := via("203.0.113.9:3333", "admin")
	c.headers["X-Forwarded-For"] = "192.0.2.10"
	c.headers["X-Real-IP"] = "192.0.2.10"
	if c.state()["authed"] != false {
		t.Error("X-Forwarded-For was trusted")
	}
	// the proxy's users still need the CSRF header and their role
	k := via("192.0.2.10:3333", "kid")
	if code, _, _ := k.do("POST", "/api/groups", map[string]any{"name": "x"}, true); code != 403 {
		t.Errorf("proxy viewer wrote: %d", code)
	}
	if code, _, _ := owner.do("PUT", "/api/users/2", map[string]any{"role": "editor"}, true); code != 200 {
		t.Fatal("promote")
	}
	if code, _, _ := k.do("POST", "/api/groups", map[string]any{"name": "x"}, false); code != 403 {
		t.Errorf("proxy editor without the CSRF header: %d", code)
	}
	if code, _, _ := k.do("POST", "/api/groups", map[string]any{"name": "x"}, true); code != 201 {
		t.Errorf("proxy editor: %d", code)
	}
	// auto-create makes viewers
	owner.do("PUT", "/api/signin", map[string]any{"proxy": map[string]any{"enabled": true, "trusted": []string{"192.0.2.10"}, "autoCreate": "viewer"}}, true)
	if roleOf(via("192.0.2.10:3333", "guest").state()) != "viewer" {
		t.Error("auto-created viewer")
	}
	// off again: nobody through the header
	owner.do("PUT", "/api/signin", map[string]any{"proxy": map[string]any{"enabled": false, "trusted": []string{"192.0.2.10"}}}, true)
	if via("192.0.2.10:3333", "kid").state()["authed"] != false {
		t.Error("proxy login still on")
	}
	// the password always works, whatever the proxy says
	if code, _, _ := newClient(t, s).do("POST", "/api/auth/login", map[string]string{"password": "owner-password-test"}, true); code != 200 {
		t.Error("password login")
	}
}

// fakeIdP is an OpenID provider for tests.
type fakeIdP struct {
	srv    *httptest.Server
	key    *rsa.PrivateKey
	claims func(nonce string) map[string]any
	alg    string
	signer *rsa.PrivateKey   // signs tokens; key unless a test swaps it
	codes  map[string]string // code -> nonce
}

func newIdP(t *testing.T) *fakeIdP {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &fakeIdP{key: key, signer: key, alg: "RS256", codes: map[string]string{}}
	mux := http.NewServeMux()
	p.srv = httptest.NewServer(mux)
	t.Cleanup(p.srv.Close)
	iss := p.srv.URL
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"issuer": iss, "authorization_endpoint": iss + "/auth",
			"token_endpoint": iss + "/token", "jwks_uri": iss + "/jwks"})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{"kty": "RSA", "kid": "k1", "use": "sig", "alg": "RS256",
			"n": b64(key.N.Bytes()), "e": b64(big.NewInt(int64(key.E)).Bytes())}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		id, secret, _ := r.BasicAuth()
		nonce, ok := p.codes[r.Form.Get("code")]
		if id != "casadash" || secret != "client-secret-0123456789abcdef-test" || !ok || r.Form.Get("code_verifier") == "" {
			w.WriteHeader(400)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		delete(p.codes, r.Form.Get("code"))
		_ = json.NewEncoder(w).Encode(map[string]string{"id_token": p.sign(p.claims(nonce))})
	})
	p.claims = func(nonce string) map[string]any {
		return map[string]any{"iss": iss, "aud": "casadash", "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(),
			"nonce": nonce, "preferred_username": "kid", "email": "kid@example.com", "email_verified": true}
	}
	return p
}

func (p *fakeIdP) sign(claims map[string]any) string {
	hb, _ := json.Marshal(map[string]string{"alg": p.alg, "kid": "k1", "typ": "JWT"})
	cb, _ := json.Marshal(claims)
	signed := b64(hb) + "." + b64(cb)
	var sig []byte
	switch p.alg {
	case "RS256":
		sum := sha256.Sum256([]byte(signed))
		sig, _ = rsa.SignPKCS1v15(rand.Reader, p.signer, crypto.SHA256, sum[:])
	case "none":
	default: // HS256 with the public key as the secret, the classic attack
		sig = []byte("forged")
	}
	return signed + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// ssoLogin runs the browser's side of a sign-in; it returns the client and
// where CasaDash sent it at the end.
func ssoLogin(t *testing.T, s *Server, p *fakeIdP, tamper func(q url.Values, c *client)) (*client, string) {
	t.Helper()
	c := newClient(t, s)
	code, _, resp := c.do("GET", "/api/auth/oidc/start", nil, false)
	if code != 302 {
		t.Fatalf("start: %d", code)
	}
	auth, _ := url.Parse(resp.Header.Get("Location"))
	q := auth.Query()
	if !strings.HasPrefix(auth.String(), p.srv.URL+"/auth") || q.Get("code_challenge_method") != "S256" || q.Get("nonce") == "" {
		t.Fatalf("auth redirect: %s", auth)
	}
	p.codes["code-1"] = q.Get("nonce")
	cb := url.Values{"code": {"code-1"}, "state": {q.Get("state")}}
	if tamper != nil {
		tamper(cb, c)
	}
	_, _, resp = c.do("GET", oidcCallbackPath+"?"+cb.Encode(), nil, false)
	return c, resp.Header.Get("Location")
}

func TestOIDC(t *testing.T) {
	s := testServer(t)
	owner := setupOwner(t, s)
	addUser(t, owner, "kid", "viewer", "")
	p := newIdP(t)

	if code, _, _ := owner.do("PUT", "/api/signin", map[string]any{"oidc": map[string]any{"enabled": true, "issuer": p.srv.URL}}, true); code != 400 {
		t.Errorf("SSO without a client: %d", code)
	}
	if code, _, _ := owner.do("PUT", "/api/signin", map[string]any{"oidc": map[string]any{"enabled": true, "issuer": p.srv.URL + "/wrong",
		"clientId": "casadash", "publicUrl": "https://dash.example.com"}}, true); code != 400 {
		t.Errorf("SSO with a provider that doesn't answer: %d", code)
	}
	cfg := map[string]any{"enabled": true, "issuer": p.srv.URL + "/", "clientId": "casadash", "clientSecret": "client-secret-0123456789abcdef-test",
		"publicUrl": "https://dash.example.com/", "label": "Authentik"}
	if code, out, _ := owner.do("PUT", "/api/signin", map[string]any{"oidc": cfg}, true); code != 200 {
		t.Fatalf("SSO on: %d %v", code, out)
	}
	// the secret is masked, and kept when the mask comes back
	_, out, _ := owner.do("GET", "/api/signin", nil, false)
	o := out["signin"].(map[string]any)["oidc"].(map[string]any)
	if o["clientSecret"] != tokenMask || out["callbackUrl"] != "https://dash.example.com"+oidcCallbackPath {
		t.Fatalf("admin view: %v", out)
	}
	owner.do("PUT", "/api/signin", map[string]any{"oidc": o}, true)
	if s.loadSignIn(context.Background()).OIDC.ClientSecret != "client-secret-0123456789abcdef-test" {
		t.Fatal("mask overwrote the secret")
	}
	if st := newClient(t, s).state(); st["sso"] != "Authentik" {
		t.Fatalf("visitors see the button: %v", st["sso"])
	}

	// it works
	c, to := ssoLogin(t, s, p, nil)
	if to != "/" || roleOf(c.state()) != "viewer" {
		t.Fatalf("sign-in: %s %v", to, c.state())
	}

	refused := map[string]func(q url.Values, c *client){
		"state from another browser": func(q url.Values, c *client) { delete(c.cookies, oidcCookie) },
		"state changed":              func(q url.Values, c *client) { q.Set("state", "x") },
		"provider error":             func(q url.Values, c *client) { q.Set("error", "access_denied") },
		"wrong code":                 func(q url.Values, c *client) { q.Set("code", "other") },
		"wrong audience":             func(url.Values, *client) { p.claims = withClaim(p.claims, "aud", "someone-else") },
		"wrong issuer":               func(url.Values, *client) { p.claims = withClaim(p.claims, "iss", "https://evil.example.com") },
		"expired":                    func(url.Values, *client) { p.claims = withClaim(p.claims, "exp", time.Now().Add(-time.Hour).Unix()) },
		"wrong nonce":                func(url.Values, *client) { p.claims = withClaim(p.claims, "nonce", "other") },
		"other azp":                  func(url.Values, *client) { p.claims = withClaim(p.claims, "azp", "other-client") },
		"unknown user":               func(url.Values, *client) { p.claims = withClaim(p.claims, "preferred_username", "stranger") },
		"no name":                    func(url.Values, *client) { p.claims = withClaim(p.claims, "preferred_username", "") },
		"alg none":                   func(url.Values, *client) { p.alg = "none" },
		"alg HS256":                  func(url.Values, *client) { p.alg = "HS256" },
		"another key": func(url.Values, *client) {
			k, _ := rsa.GenerateKey(rand.Reader, 2048)
			p.signer = k
		},
	}
	base := p.claims
	for name, tamper := range refused {
		p.claims, p.alg, p.signer = base, "RS256", p.key
		c, to := ssoLogin(t, s, p, tamper)
		if !strings.HasPrefix(to, "/?login_error=") || c.state()["authed"] != false {
			t.Errorf("%s: signed in (%s)", name, to)
		}
	}
	p.claims, p.alg, p.signer = base, "RS256", p.key

	// a sign-in can be finished once
	c = newClient(t, s)
	_, _, resp := c.do("GET", "/api/auth/oidc/start", nil, false)
	auth, _ := url.Parse(resp.Header.Get("Location"))
	p.codes["code-1"] = auth.Query().Get("nonce")
	state := auth.Query().Get("state")
	cb := oidcCallbackPath + "?" + url.Values{"code": {"code-1"}, "state": {state}}.Encode()
	saved := c.cookies[oidcCookie]
	c.do("GET", cb, nil, false)
	c2 := newClient(t, s)
	c2.cookies[oidcCookie] = saved
	p.codes["code-1"] = auth.Query().Get("nonce")
	if _, _, resp := c2.do("GET", cb, nil, false); !strings.Contains(resp.Header.Get("Location"), "login_error") {
		t.Error("state used twice")
	}

	// email matching needs a verified email
	cfg["claim"], cfg["clientSecret"] = "email", tokenMask
	owner.do("PUT", "/api/signin", map[string]any{"oidc": cfg}, true)
	addUser(t, owner, "kid@example.com", "editor", "")
	if c, _ := ssoLogin(t, s, p, nil); roleOf(c.state()) != "editor" {
		t.Error("email sign-in")
	}
	p.claims = withClaim(base, "email_verified", false)
	if c, _ := ssoLogin(t, s, p, nil); c.state()["authed"] != false {
		t.Error("unverified email signed in")
	}
	p.claims = base

	// auto-create never makes owners, even for the owner's name
	cfg["claim"], cfg["autoCreate"] = "preferred_username", "viewer"
	owner.do("PUT", "/api/signin", map[string]any{"oidc": cfg}, true)
	p.claims = withClaim(base, "preferred_username", "newkid")
	if c, _ := ssoLogin(t, s, p, nil); roleOf(c.state()) != "viewer" {
		t.Error("auto-created viewer")
	}

	// the secret stays out of backups; off means off; the password always works
	_, _, resp = owner.do("GET", "/api/export", nil, false)
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	if strings.Contains(buf.String(), "client-secret-0123456789abcdef-test") || strings.Contains(buf.String(), p.srv.URL) {
		t.Error("backup holds the SSO settings")
	}
	cfg["enabled"] = false
	owner.do("PUT", "/api/signin", map[string]any{"oidc": cfg}, true)
	if code, _, _ := newClient(t, s).do("GET", "/api/auth/oidc/start", nil, false); code != 404 {
		t.Errorf("SSO off but start works: %d", code)
	}
	p.srv.Close() // the provider is down
	if code, _, _ := newClient(t, s).do("POST", "/api/auth/login", map[string]string{"password": "owner-password-test"}, true); code != 200 {
		t.Error("password login with the provider down")
	}
}

func withClaim(f func(string) map[string]any, k string, v any) func(string) map[string]any {
	return func(n string) map[string]any {
		m := f(n)
		if v == "" {
			delete(m, k)
		} else {
			m[k] = v
		}
		return m
	}
}
