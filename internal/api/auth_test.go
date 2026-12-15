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
	r, _ := u["group"].(string)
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
	if got["authed"] != true || roleOf(got) != store.GroupOwner {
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
	code, out, _ := owner.do("POST", "/api/users", map[string]any{"name": name, "group": role, "password": pw}, true)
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

func TestProxyAuth(t *testing.T) {
	s := testServer(t)
	owner := setupOwner(t, s)
	addUser(t, owner, "kid", "user", "")

	// refused settings
	for _, p := range []map[string]any{
		{"enabled": true, "trusted": []string{}},                                 // no proxy listed
		{"enabled": true, "trusted": []string{"0.0.0.0/0"}},                      // everyone
		{"enabled": true, "trusted": []string{"10.0.0.0/4"}},                     // too wide
		{"enabled": true, "trusted": []string{"proxy.example.com"}},              // not an address
		{"enabled": true, "trusted": []string{"192.0.2.10"}, "header": "Cookie"}, // reserved header
		{"enabled": true, "trusted": []string{"192.0.2.10"}, "header": "X-Forwarded-For"},
		{"enabled": true, "trusted": []string{"192.0.2.10"}, "header": "Bad Header"},
		{"enabled": true, "trusted": []string{"192.0.2.10"}, "autoCreate": "owner"},   // never owners
		{"enabled": true, "trusted": []string{"192.0.2.10"}, "autoCreate": "admin"},   // nor admins
		{"enabled": true, "trusted": []string{"192.0.2.10"}, "autoCreate": "gnosuch"}, // nor unknown groups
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
	if st := via("192.0.2.10:3333", "kid").state(); st["authed"] != true || roleOf(st) != "user" {
		t.Fatalf("trusted proxy: %v", st)
	}
	if roleOf(via("198.51.100.7:3333", "KID").state()) != "user" {
		t.Error("trusted network")
	}
	if roleOf(via("[::ffff:192.0.2.10]:3333", "kid").state()) != "user" {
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
	if code, _, _ := k.do("PUT", "/api/settings", map[string]any{"title": "x"}, true); code != 403 {
		t.Errorf("proxy user changed settings: %d", code)
	}
	if code, _, _ := owner.do("PUT", "/api/users/2", map[string]any{"group": "manager"}, true); code != 200 {
		t.Fatal("promote")
	}
	if code, _, _ := k.do("POST", "/api/groups", map[string]any{"name": "x"}, false); code != 403 {
		t.Errorf("proxy editor without the CSRF header: %d", code)
	}
	if code, _, _ := k.do("POST", "/api/groups", map[string]any{"name": "x"}, true); code != 201 {
		t.Errorf("proxy editor: %d", code)
	}
	// the owner and admins sign in with their password unless the owner allows the proxy for them
	addUser(t, owner, "boss", "admin", "member-password-test")
	for _, n := range []string{"admin", "boss"} {
		if via("192.0.2.10:3333", n).state()["authed"] != false {
			t.Errorf("proxy signed in %s without the owner allowing it", n)
		}
	}
	owner.do("PUT", "/api/signin", map[string]any{"proxy": map[string]any{"enabled": true, "trusted": []string{"192.0.2.10"}, "admins": true}}, true)
	if roleOf(via("192.0.2.10:3333", "admin").state()) != "owner" {
		t.Error("owner through the proxy when allowed")
	}
	// auto-create makes users, never members of a group that manages users, the system or tokens
	owner.do("PUT", "/api/signin", map[string]any{"proxy": map[string]any{"enabled": true, "trusted": []string{"192.0.2.10"}, "autoCreate": "user"}}, true)
	if roleOf(via("192.0.2.10:3333", "guest").state()) != "user" {
		t.Error("auto-created viewer")
	}
	for _, perms := range [][]string{{"own_pages", "users"}, {"system"}, {"system", "tokens"}} {
		code, g, _ := owner.do("POST", "/api/usergroups", map[string]any{"name": "Strong " + strings.Join(perms, " "), "perms": perms}, true)
		if code != 201 && code != 200 {
			t.Fatalf("group %v: %d %v", perms, code, g)
		}
		if code, _, _ := owner.do("PUT", "/api/signin", map[string]any{"proxy": map[string]any{"enabled": true, "trusted": []string{"192.0.2.10"}, "autoCreate": idOf(t, g)}}, true); code != 400 {
			t.Errorf("auto-create into %v: %d", perms, code)
		}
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
			"nonce": nonce, "sub": "sub-kid", "preferred_username": "kid", "email": "kid@example.com", "email_verified": true}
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
	addUser(t, owner, "kid", "user", "")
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
	if to != "/" || roleOf(c.state()) != "user" {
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
		"unknown user": func(url.Values, *client) {
			p.claims = withClaim(withClaim(p.claims, "preferred_username", "stranger"), "sub", "sub-stranger")
		},
		"no subject": func(url.Values, *client) { p.claims = withClaim(p.claims, "sub", "") },
		// kid is tied to sub-kid now: another provider account with the same name isn't kid
		"same name, other account": func(url.Values, *client) { p.claims = withClaim(p.claims, "sub", "sub-impostor") },
		// the owner and admins use their password unless the owner allows SSO for them
		"owner by name": func(url.Values, *client) {
			p.claims = withClaim(withClaim(p.claims, "preferred_username", "admin"), "sub", "sub-owner")
		},
		"no name":   func(url.Values, *client) { p.claims = withClaim(p.claims, "preferred_username", "") },
		"alg none":  func(url.Values, *client) { p.alg = "none" },
		"alg HS256": func(url.Values, *client) { p.alg = "HS256" },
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
	addUser(t, owner, "kid@example.com", "manager", "")
	base = withClaim(base, "sub", "sub-kid-mail")
	p.claims = base
	if c, _ := ssoLogin(t, s, p, nil); roleOf(c.state()) != "manager" {
		t.Error("email sign-in")
	}
	p.claims = withClaim(base, "email_verified", false)
	if c, _ := ssoLogin(t, s, p, nil); c.state()["authed"] != false {
		t.Error("unverified email signed in")
	}
	p.claims = base

	// auto-create never makes owners, even for the owner's name
	cfg["claim"], cfg["autoCreate"] = "preferred_username", "user"
	owner.do("PUT", "/api/signin", map[string]any{"oidc": cfg}, true)
	p.claims = withClaim(withClaim(base, "preferred_username", "newkid"), "sub", "sub-newkid")
	if c, _ := ssoLogin(t, s, p, nil); roleOf(c.state()) != "user" {
		t.Error("auto-created user")
	}
	// never into a group that manages users, the system or tokens
	code, g, _ := owner.do("POST", "/api/usergroups", map[string]any{"name": "Owner2", "perms": allPerms}, true)
	if code != 201 && code != 200 {
		t.Fatalf("custom group: %d %v", code, g)
	}
	strong := idOf(t, g)
	cfg["autoCreate"] = strong
	if code, _, _ := owner.do("PUT", "/api/signin", map[string]any{"oidc": cfg}, true); code != 400 {
		t.Errorf("auto-create into a group with every switch: %d", code)
	}
	code, g, _ = owner.do("POST", "/api/usergroups", map[string]any{"name": "Family", "perms": []string{"own_pages"}}, true)
	if code != 201 && code != 200 {
		t.Fatalf("custom group: %d %v", code, g)
	}
	fam := idOf(t, g)
	cfg["autoCreate"] = fam
	if code, out, _ := owner.do("PUT", "/api/signin", map[string]any{"oidc": cfg}, true); code != 200 {
		t.Fatalf("auto-create into Family: %d %v", code, out)
	}
	// the group gains admin switches later: sign-in refuses then
	if code, out, _ := owner.do("PUT", "/api/usergroups/"+fam, map[string]any{"name": "Family", "perms": []string{"own_pages", "users"}}, true); code != 200 {
		t.Fatalf("widen Family: %d %v", code, out)
	}
	p.claims = withClaim(withClaim(base, "preferred_username", "newkid2"), "sub", "sub-newkid2")
	if c, _ := ssoLogin(t, s, p, nil); c.state()["authed"] != false {
		t.Error("auto-created into a group that manages users")
	}
	// the owner may allow SSO for the owner and admins
	cfg["autoCreate"], cfg["admins"] = "", true
	if code, out, _ := owner.do("PUT", "/api/signin", map[string]any{"oidc": cfg}, true); code != 200 {
		t.Fatalf("allow admins: %d %v", code, out)
	}
	p.claims = withClaim(withClaim(base, "preferred_username", "admin"), "sub", "sub-owner")
	if c, _ := ssoLogin(t, s, p, nil); roleOf(c.state()) != "owner" {
		t.Error("owner by SSO when allowed")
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
