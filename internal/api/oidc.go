package api

// Single sign-on with OpenID Connect (Authentik, Authelia, Keycloak,
// Pocket ID, Google, ...): the authorization code flow with PKCE, state and
// nonce. The ID token's signature is checked against the provider's keys
// (RSA, ECDSA or Ed25519; never "none" or shared-secret HMAC), and its
// issuer, audience, expiry and nonce. The person becomes the CasaDash user
// whose name matches the chosen claim (preferred_username, or a verified
// email); others are refused unless the owner lets new users be made as
// viewers or editors. CasaDash contacts only the issuer the owner typed and
// the endpoints its discovery document names.

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/robogrikis/casadash/internal/store"
)

const (
	oidcCallbackPath = "/api/auth/oidc/callback"
	oidcCookie       = "casadash_oidc"
	oidcPendingTTL   = 10 * time.Minute
)

type oidcDiscovery struct {
	Issuer   string `json:"issuer"`
	AuthURL  string `json:"authorization_endpoint"`
	TokenURL string `json:"token_endpoint"`
	JWKSURL  string `json:"jwks_uri"`
}

type oidcPending struct {
	nonce, verifier string
	expires         time.Time
}

type jwk struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

type oidcClient struct {
	http    *http.Client
	mu      sync.Mutex
	disc    map[string]oidcCached[oidcDiscovery]
	keys    map[string]oidcCached[[]jwk]
	pending map[string]oidcPending
	now     func() time.Time
}

type oidcCached[T any] struct {
	v       T
	fetched time.Time
}

func newOIDC() *oidcClient {
	return &oidcClient{
		http: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("the provider answered with a redirect")
		}},
		disc: map[string]oidcCached[oidcDiscovery]{}, keys: map[string]oidcCached[[]jwk]{},
		pending: map[string]oidcPending{}, now: time.Now,
	}
}

func (c *oidcClient) getJSON(ctx context.Context, u string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d from %s", resp.StatusCode, u)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(v)
}

// discover reads the provider's discovery document (cached 10 minutes).
func (c *oidcClient) discover(ctx context.Context, issuer string) (oidcDiscovery, error) {
	c.mu.Lock()
	if d, ok := c.disc[issuer]; ok && c.now().Sub(d.fetched) < 10*time.Minute {
		c.mu.Unlock()
		return d.v, nil
	}
	c.mu.Unlock()
	var d oidcDiscovery
	if err := c.getJSON(ctx, issuer+"/.well-known/openid-configuration", &d); err != nil {
		return d, err
	}
	if strings.TrimRight(d.Issuer, "/") != issuer {
		return d, fmt.Errorf("the provider calls itself %q, not %q: copy the issuer address exactly", d.Issuer, issuer)
	}
	for _, u := range []string{d.AuthURL, d.TokenURL, d.JWKSURL} {
		if !isHTTP(u) {
			return d, errors.New("the discovery document lacks its endpoints")
		}
	}
	c.mu.Lock()
	c.disc[issuer] = oidcCached[oidcDiscovery]{d, c.now()}
	c.mu.Unlock()
	return d, nil
}

// jwks: the provider's signing keys; refresh=true fetches them again (a
// key we don't know yet may be new).
func (c *oidcClient) jwks(ctx context.Context, u string, refresh bool) ([]jwk, error) {
	c.mu.Lock()
	if k, ok := c.keys[u]; ok && !refresh && c.now().Sub(k.fetched) < time.Hour {
		c.mu.Unlock()
		return k.v, nil
	}
	c.mu.Unlock()
	var set struct {
		Keys []jwk `json:"keys"`
	}
	if err := c.getJSON(ctx, u, &set); err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.keys[u] = oidcCached[[]jwk]{set.Keys, c.now()}
	c.mu.Unlock()
	return set.Keys, nil
}

func randomToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// handleOIDCStart sends the browser to the provider.
func (s *Server) handleOIDCStart(w http.ResponseWriter, r *http.Request) {
	o := s.loadSignIn(r.Context()).OIDC
	if !o.Enabled {
		httpErr(w, http.StatusNotFound, "single sign-on is off")
		return
	}
	d, err := s.oidc.discover(r.Context(), o.Issuer)
	if err != nil {
		log.Printf("sso: %v", err)
		http.Redirect(w, r, "/?login_error=provider", http.StatusFound)
		return
	}
	state, nonce, verifier := randomToken(), randomToken(), randomToken()
	c := s.oidc
	c.mu.Lock()
	now := c.now()
	for k, p := range c.pending {
		if now.After(p.expires) {
			delete(c.pending, k)
		}
	}
	if len(c.pending) >= 200 {
		c.mu.Unlock()
		httpErr(w, http.StatusTooManyRequests, "too many sign-ins at once; try again in a few minutes")
		return
	}
	c.pending[state] = oidcPending{nonce: nonce, verifier: verifier, expires: now.Add(oidcPendingTTL)}
	c.mu.Unlock()
	// the state is also bound to this browser, so nobody can finish a
	// sign-in they started in someone else's browser
	http.SetCookie(w, &http.Cookie{Name: oidcCookie, Value: state, Path: "/api/auth/oidc", HttpOnly: true,
		Secure: s.secure || r.TLS != nil, SameSite: http.SameSiteLaxMode, MaxAge: int(oidcPendingTTL.Seconds())})
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"response_type": {"code"}, "client_id": {o.ClientID}, "redirect_uri": {o.PublicURL + oidcCallbackPath},
		"scope": {"openid profile email"}, "state": {state}, "nonce": {nonce},
		"code_challenge": {b64(sum[:])}, "code_challenge_method": {"S256"},
	}
	sep := "?"
	if strings.Contains(d.AuthURL, "?") {
		sep = "&"
	}
	http.Redirect(w, r, d.AuthURL+sep+q.Encode(), http.StatusFound)
}

// errSSO: a sign-in that failed for a reason the person may see.
type errSSO struct{ code, msg string }

func (e errSSO) Error() string { return e.msg }

func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: oidcCookie, Value: "", Path: "/api/auth/oidc", MaxAge: -1, HttpOnly: true})
	u, err := s.oidcFinish(r)
	if err != nil {
		code := "failed"
		var e errSSO
		if errors.As(err, &e) {
			code = e.code
		}
		log.Printf("sso: sign-in refused: %v", err)
		http.Redirect(w, r, "/?login_error="+code, http.StatusFound)
		return
	}
	if err := s.startSession(w, r, u.ID); err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	http.Redirect(w, r, "/", http.StatusFound)
}

func (s *Server) oidcFinish(r *http.Request) (store.User, error) {
	ctx := r.Context()
	o := s.loadSignIn(ctx).OIDC
	if !o.Enabled {
		return store.User{}, errSSO{"off", "single sign-on is off"}
	}
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		return store.User{}, errSSO{"denied", "the provider said: " + clip(e, 60)}
	}
	state := q.Get("state")
	c, err := r.Cookie(oidcCookie)
	if state == "" || err != nil || c.Value != state {
		return store.User{}, errSSO{"state", "the sign-in didn't start in this browser"}
	}
	s.oidc.mu.Lock()
	p, ok := s.oidc.pending[state]
	delete(s.oidc.pending, state) // each sign-in can be finished once
	s.oidc.mu.Unlock()
	if !ok || s.oidc.now().After(p.expires) {
		return store.User{}, errSSO{"state", "the sign-in expired or was already used"}
	}
	code := q.Get("code")
	if code == "" {
		return store.User{}, errSSO{"failed", "no code from the provider"}
	}
	d, err := s.oidc.discover(ctx, o.Issuer)
	if err != nil {
		return store.User{}, errSSO{"provider", err.Error()}
	}
	idToken, err := s.oidc.exchange(ctx, d, o, code, p.verifier)
	if err != nil {
		return store.User{}, errSSO{"provider", err.Error()}
	}
	claims, err := s.oidc.verify(ctx, d, o, idToken, p.nonce)
	if err != nil {
		return store.User{}, errSSO{"token", err.Error()}
	}
	var name string
	switch o.Claim {
	case "email":
		name, _ = claims["email"].(string)
		if v, _ := claims["email_verified"].(bool); !v {
			return store.User{}, errSSO{"email", "the provider hasn't verified that email address"}
		}
	default:
		name, _ = claims["preferred_username"].(string)
	}
	n, err := cleanUserName(name)
	if err != nil {
		return store.User{}, errSSO{"user", fmt.Sprintf("the provider gave no usable %s", o.Claim)}
	}
	sub, _ := claims["sub"].(string)
	if sub == "" {
		return store.User{}, errSSO{"token", "the provider gave no subject (sub)"}
	}
	link := o.Issuer + " " + sub
	// someone who signed in before: by the provider's own id for them
	if u, err := s.store.UserBySSO(ctx, link); err == nil {
		if s.strongUser(ctx, u) && !o.Admins {
			return store.User{}, errSSO{"admin", fmt.Sprintf("%q signs in with a password", u.Name)}
		}
		return u, nil
	}
	// first time: a CasaDash user of that name, not yet tied to another account
	if u, err := s.store.UserByName(ctx, n); err == nil {
		if s.strongUser(ctx, u) && !o.Admins {
			return store.User{}, errSSO{"admin", fmt.Sprintf("%q signs in with a password", u.Name)}
		}
		if prev, err := s.store.UserSSO(ctx, u.ID); err != nil || prev != "" {
			return store.User{}, errSSO{"user", fmt.Sprintf("%q is tied to another account at the provider", u.Name)}
		}
		return u, s.store.SetUserSSO(ctx, u.ID, link)
	}
	if o.AutoCreate == "" {
		return store.User{}, errSSO{"user", fmt.Sprintf("%q is not a CasaDash user", n)}
	}
	if s.checkAutoCreateGroup(ctx, o.AutoCreate) != nil {
		return store.User{}, errSSO{"user", "new people can't be added to that group"}
	}
	u, err := s.store.CreateUser(ctx, store.User{Name: n, Group: o.AutoCreate})
	if errors.Is(err, store.ErrNameTaken) {
		return store.User{}, errSSO{"user", "try again"}
	}
	if err != nil {
		return u, err
	}
	return u, s.store.SetUserSSO(ctx, u.ID, link)
}

// exchange trades the code for the ID token at the token endpoint.
func (c *oidcClient) exchange(ctx context.Context, d oidcDiscovery, o OIDCConfig, code, verifier string) (string, error) {
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {o.PublicURL + oidcCallbackPath},
		"code_verifier": {verifier}, "client_id": {o.ClientID}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if o.ClientSecret != "" {
		req.SetBasicAuth(url.QueryEscape(o.ClientID), url.QueryEscape(o.ClientSecret))
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var tr struct {
		IDToken string `json:"id_token"`
		Error   string `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tr)
	if resp.StatusCode != http.StatusOK || tr.IDToken == "" {
		if tr.Error != "" {
			return "", fmt.Errorf("token endpoint: %s (check the client ID and secret)", clip(tr.Error, 60))
		}
		return "", fmt.Errorf("token endpoint: HTTP %d", resp.StatusCode)
	}
	return tr.IDToken, nil
}

// verify checks the ID token and returns its claims.
func (c *oidcClient) verify(ctx context.Context, d oidcDiscovery, o OIDCConfig, tok, nonce string) (map[string]any, error) {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return nil, errors.New("not a signed token")
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	hb, err1 := base64.RawURLEncoding.DecodeString(parts[0])
	pb, err2 := base64.RawURLEncoding.DecodeString(parts[1])
	sig, err3 := base64.RawURLEncoding.DecodeString(parts[2])
	if err1 != nil || err2 != nil || err3 != nil || json.Unmarshal(hb, &hdr) != nil {
		return nil, errors.New("a malformed token")
	}
	signed := []byte(parts[0] + "." + parts[1])
	ok := false
	for _, refresh := range []bool{false, true} {
		keys, err := c.jwks(ctx, d.JWKSURL, refresh)
		if err != nil {
			return nil, fmt.Errorf("the provider's keys: %w", err)
		}
		for _, k := range keys {
			if (hdr.Kid != "" && k.Kid != hdr.Kid) || (k.Use != "" && k.Use != "sig") || (k.Alg != "" && k.Alg != hdr.Alg) {
				continue
			}
			if verifySig(hdr.Alg, k, signed, sig) == nil {
				ok = true
				break
			}
		}
		if ok {
			break
		}
	}
	if !ok {
		return nil, fmt.Errorf("the token's signature (%s) doesn't match the provider's keys", clip(hdr.Alg, 10))
	}
	var cl map[string]any
	if err := json.Unmarshal(pb, &cl); err != nil {
		return nil, errors.New("a malformed token")
	}
	if iss, _ := cl["iss"].(string); strings.TrimRight(iss, "/") != o.Issuer {
		return nil, errors.New("the token is from another issuer")
	}
	if !audHas(cl["aud"], o.ClientID) {
		return nil, errors.New("the token is for another client")
	}
	if azp, ok := cl["azp"].(string); ok && azp != o.ClientID {
		return nil, errors.New("the token was issued to another client")
	}
	now := c.now().Unix()
	exp, _ := cl["exp"].(float64)
	if int64(exp) < now-60 {
		return nil, errors.New("the token has expired (check the clocks)")
	}
	if iat, ok := cl["iat"].(float64); ok && int64(iat) > now+300 {
		return nil, errors.New("the token is from the future (check the clocks)")
	}
	if n, _ := cl["nonce"].(string); n == "" || n != nonce {
		return nil, errors.New("the token's nonce doesn't match")
	}
	return cl, nil
}

func audHas(aud any, id string) bool {
	switch a := aud.(type) {
	case string:
		return a == id
	case []any:
		for _, x := range a {
			if x == id {
				return true
			}
		}
	}
	return false
}

// verifySig checks a JWS signature with one key. HMAC and "none" are never
// accepted: the key set is public.
func verifySig(alg string, k jwk, signed, sig []byte) error {
	hashOf := func(h crypto.Hash) []byte {
		switch h {
		case crypto.SHA384:
			s := sha512.Sum384(signed)
			return s[:]
		case crypto.SHA512:
			s := sha512.Sum512(signed)
			return s[:]
		}
		s := sha256.Sum256(signed)
		return s[:]
	}
	switch alg {
	case "RS256", "RS384", "RS512", "PS256", "PS384", "PS512":
		if k.Kty != "RSA" {
			return errors.New("not an RSA key")
		}
		n, err1 := base64.RawURLEncoding.DecodeString(k.N)
		e, err2 := base64.RawURLEncoding.DecodeString(k.E)
		if err1 != nil || err2 != nil || len(e) > 4 {
			return errors.New("bad RSA key")
		}
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
		if pub.N.BitLen() < 2048 {
			return errors.New("RSA key too short")
		}
		h := map[string]crypto.Hash{"256": crypto.SHA256, "384": crypto.SHA384, "512": crypto.SHA512}[alg[2:]]
		if alg[0] == 'P' {
			return rsa.VerifyPSS(pub, h, hashOf(h), sig, nil)
		}
		return rsa.VerifyPKCS1v15(pub, h, hashOf(h), sig)
	case "ES256", "ES384", "ES512":
		curves := map[string]struct {
			c elliptic.Curve
			h crypto.Hash
			n string
		}{"ES256": {elliptic.P256(), crypto.SHA256, "P-256"}, "ES384": {elliptic.P384(), crypto.SHA384, "P-384"}, "ES512": {elliptic.P521(), crypto.SHA512, "P-521"}}
		cv := curves[alg]
		if k.Kty != "EC" || k.Crv != cv.n {
			return errors.New("not a matching EC key")
		}
		x, err1 := base64.RawURLEncoding.DecodeString(k.X)
		y, err2 := base64.RawURLEncoding.DecodeString(k.Y)
		size := (cv.c.Params().BitSize + 7) / 8
		if err1 != nil || err2 != nil || len(sig) != 2*size {
			return errors.New("bad EC key or signature")
		}
		pub := &ecdsa.PublicKey{Curve: cv.c, X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
		if !pub.Curve.IsOnCurve(pub.X, pub.Y) {
			return errors.New("bad EC key")
		}
		if !ecdsa.Verify(pub, hashOf(cv.h), new(big.Int).SetBytes(sig[:size]), new(big.Int).SetBytes(sig[size:])) {
			return errors.New("bad signature")
		}
		return nil
	case "EdDSA":
		x, err := base64.RawURLEncoding.DecodeString(k.X)
		if k.Kty != "OKP" || k.Crv != "Ed25519" || err != nil || len(x) != ed25519.PublicKeySize {
			return errors.New("not an Ed25519 key")
		}
		if !ed25519.Verify(ed25519.PublicKey(x), signed, sig) {
			return errors.New("bad signature")
		}
		return nil
	}
	return fmt.Errorf("algorithm %q isn't accepted", alg)
}
