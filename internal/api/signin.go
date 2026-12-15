package api

// Other ways to sign in, set by the owner under Settings → Users. Both are
// off by default; the password login always works.
//
//   - Proxy (forward auth): an authentication proxy in front of CasaDash
//     (Authelia, Authentik) signs people in and passes their user name in
//     a header. CasaDash believes that header only on connections from the
//     proxy addresses the owner listed (the connection's own address, never
//     X-Forwarded-For), and only for names of CasaDash users (or adds a
//     newcomer to the group the owner chose).
//   - Single sign-on (OIDC, oidc.go): a button on the login form. A user is
//     tied to the provider account (issuer and subject) that first signs in
//     as them.
//
// Neither signs in the owner or anyone whose group has System unless the
// owner allowed it (Admins): a header that slips through a misconfigured
// proxy, or a provider account with the owner's name, must not make anyone
// an admin. Newcomers never join a group that manages users, the system or
// tokens.
//
// The settings live in their own key, outside Settings, so backups never
// hold them; the client secret is masked for the browser and kept out of
// the diagnostics report.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"github.com/robogrikis/casadash/internal/store"
)

type SignIn struct {
	Proxy ProxyAuth  `json:"proxy"`
	OIDC  OIDCConfig `json:"oidc"`
}

type ProxyAuth struct {
	Enabled bool `json:"enabled"`
	// Header with the user name, e.g. Remote-User (Authelia) or
	// X-authentik-username (Authentik).
	Header string `json:"header"`
	// Trusted: addresses or networks (CIDR) of the proxy.
	Trusted []string `json:"trusted"`
	// AutoCreate: the group people new to CasaDash join ("" refuses them).
	AutoCreate string `json:"autoCreate"`
	// Admins: the owner and people whose group has System may sign in this
	// way too. Off: a header that slips through the proxy can't make
	// anyone an admin; they use their password.
	Admins bool `json:"admins"`
	// LogoutURL: where "Log out" goes (the proxy's own logout), optional.
	LogoutURL string `json:"logoutUrl"`
}

type OIDCConfig struct {
	Enabled      bool   `json:"enabled"`
	Issuer       string `json:"issuer"`
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
	Label        string `json:"label"`      // the button: "Sign in with ..."
	Claim        string `json:"claim"`      // preferred_username or email
	AutoCreate   string `json:"autoCreate"` // the group new people join; "" refuses them
	Admins       bool   `json:"admins"`     // the owner and System users may sign in this way too
	// PublicURL: the dashboard's address as people open it; the provider
	// sends them back to PublicURL + /api/auth/oidc/callback.
	PublicURL string `json:"publicUrl"`
}

func (s *Server) loadSignIn(ctx context.Context) SignIn {
	var si SignIn
	_, _ = s.store.GetJSON(ctx, "signin", &si)
	if si.Proxy.Header == "" {
		si.Proxy.Header = "Remote-User"
	}
	if si.OIDC.Claim == "" {
		si.OIDC.Claim = "preferred_username"
	}
	return si
}

// admin: for the owner's settings form; the client secret masked.
func (si SignIn) admin() SignIn {
	if si.OIDC.ClientSecret != "" {
		si.OIDC.ClientSecret = tokenMask
	}
	if si.Proxy.Trusted == nil {
		si.Proxy.Trusted = []string{}
	}
	return si
}

var headerRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,63}$`)

// headers a proxy user name must never be read from
var reservedHeaders = map[string]bool{"cookie": true, "authorization": true, "host": true, "x-casadash": true, "x-casadash-batch": true,
	"x-forwarded-for": true, "x-real-ip": true, "content-type": true, "content-length": true, "user-agent": true, "referer": true, "origin": true}

// normalize checks the owner's sign-in settings; prev gives the stored
// client secret back when the mask comes back.
func (si *SignIn) normalize(prev SignIn) error {
	p := &si.Proxy
	p.Header = strings.TrimSpace(p.Header)
	if p.Header == "" {
		p.Header = "Remote-User"
	}
	if !headerRe.MatchString(p.Header) || reservedHeaders[strings.ToLower(p.Header)] {
		return fmt.Errorf("%q can't be the user name header", p.Header)
	}
	var trusted []string
	for _, t := range p.Trusted {
		if t = strings.TrimSpace(t); t == "" {
			continue
		}
		pr, err := parseTrusted(t)
		if err != nil {
			return err
		}
		trusted = append(trusted, pr.String())
	}
	p.Trusted = trusted
	if p.Enabled && len(p.Trusted) == 0 {
		return errors.New("add the address of your proxy (as CasaDash sees it) before turning on proxy login")
	}
	if err := checkAutoCreate(p.AutoCreate); err != nil {
		return err
	}
	if p.LogoutURL = strings.TrimSpace(p.LogoutURL); p.LogoutURL != "" && !isHTTP(p.LogoutURL) {
		return errors.New("the logout address must start with http:// or https://")
	}

	o := &si.OIDC
	o.Issuer = strings.TrimRight(strings.TrimSpace(o.Issuer), "/")
	o.PublicURL = strings.TrimRight(strings.TrimSpace(o.PublicURL), "/")
	o.ClientID = strings.TrimSpace(o.ClientID)
	o.Label = clip(o.Label, 40)
	if o.ClientSecret == tokenMask {
		o.ClientSecret = prev.OIDC.ClientSecret
	}
	switch o.Claim {
	case "", "preferred_username":
		o.Claim = "preferred_username"
	case "email":
	default:
		return errors.New("match users by preferred_username or email")
	}
	if err := checkAutoCreate(o.AutoCreate); err != nil {
		return err
	}
	for _, u := range []string{o.Issuer, o.PublicURL} {
		if u != "" && !isHTTP(u) {
			return fmt.Errorf("%q must start with http:// or https://", u)
		}
	}
	if o.Enabled && (o.Issuer == "" || o.ClientID == "" || o.PublicURL == "") {
		return errors.New("single sign-on needs the provider's address (issuer), a client ID and this dashboard's address")
	}
	if len(o.ClientID) > 200 || len(o.ClientSecret) > 500 {
		return errors.New("client ID or secret too long")
	}
	return nil
}

func isHTTP(u string) bool {
	return (strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://")) && len(u) < 500 && !strings.ContainsAny(u, " \"'<>\\")
}

// checkAutoCreate: the group people new to CasaDash are put in ("" = they
// are refused); never Owner or Admin, nor a group that manages users, the
// system or tokens. handleSignInPut checks that it exists; sign-in checks
// again, as a group's switches can change later.
func checkAutoCreate(g string) error {
	if g == store.GroupOwner || g == store.GroupAdmin {
		return errors.New("new people can't become owners or admins by signing in; add them to a group without those rights")
	}
	return nil
}

func (s *Server) checkAutoCreateGroup(ctx context.Context, g string) error {
	if err := checkAutoCreate(g); err != nil || g == "" {
		return err
	}
	if !s.groupExists(ctx, g) {
		return errors.New("no such group for new people")
	}
	for _, p := range s.groupPerms(ctx, g) {
		if p == PermUsers || p == PermSystem || p == PermTokens {
			return errors.New("new people can't join a group that manages users, the system or API tokens by signing in; pick a group without those switches")
		}
	}
	return nil
}

// strongUser: the owner or someone whose group has System. They sign in
// through a proxy or single sign-on only if the owner allowed it.
func (s *Server) strongUser(ctx context.Context, u store.User) bool {
	return u.Group == store.GroupOwner || slices.Contains(s.groupPerms(ctx, u.Group), PermSystem)
}

// parseTrusted: an address or a network; never everything (/0) or huge networks.
func parseTrusted(t string) (netip.Prefix, error) {
	if a, err := netip.ParseAddr(t); err == nil {
		a = a.Unmap()
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	p, err := netip.ParsePrefix(t)
	if err != nil {
		return p, fmt.Errorf("%q is not an address or network like 192.168.1.5 or 172.18.0.0/16", t)
	}
	if (p.Addr().Is4() && p.Bits() < 8) || (p.Addr().Is6() && p.Bits() < 32) {
		return p, fmt.Errorf("%q is too wide: list only your proxy's address or network", t)
	}
	return p.Masked(), nil
}

// proxyUser: the user a trusted proxy says is making the request.
func (s *Server) proxyUser(r *http.Request) (store.User, bool) {
	si := s.loadSignIn(r.Context())
	p := si.Proxy
	if !p.Enabled || len(p.Trusted) == 0 {
		return store.User{}, false
	}
	name := strings.TrimSpace(r.Header.Get(p.Header))
	if name == "" {
		return store.User{}, false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return store.User{}, false
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return store.User{}, false
	}
	addr = addr.Unmap()
	trusted := false
	for _, t := range p.Trusted {
		if pr, err := netip.ParsePrefix(t); err == nil && pr.Contains(addr) {
			trusted = true
			break
		}
	}
	if !trusted {
		return store.User{}, false // anyone can send the header; only the proxy is believed
	}
	n, err := cleanUserName(name)
	if err != nil {
		return store.User{}, false
	}
	if u, err := s.store.UserByName(r.Context(), n); err == nil {
		if s.strongUser(r.Context(), u) && !p.Admins {
			return store.User{}, false // the owner and admins use their password
		}
		return u, true
	}
	if p.AutoCreate == "" {
		return store.User{}, false
	}
	if s.checkAutoCreateGroup(r.Context(), p.AutoCreate) != nil {
		return store.User{}, false
	}
	u, err := s.store.CreateUser(r.Context(), store.User{Name: n, Group: p.AutoCreate})
	if errors.Is(err, store.ErrNameTaken) { // made by a request at the same time
		u, err = s.store.UserByName(r.Context(), n)
	}
	return u, err == nil
}

func (s *Server) handleSignInGet(w http.ResponseWriter, r *http.Request) {
	si := s.loadSignIn(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"signin":      si.admin(),
		"callbackUrl": si.OIDC.PublicURL + oidcCallbackPath,
		// what CasaDash sees as this request's address: the proxy's, when it goes through one
		"yourAddress": func() string { h, _, _ := net.SplitHostPort(r.RemoteAddr); return h }(),
	})
}

func (s *Server) handleSignInPut(w http.ResponseWriter, r *http.Request) {
	var si SignIn
	if err := readJSON(r, &si); err != nil {
		httpErr(w, http.StatusBadRequest, "bad request")
		return
	}
	prev := s.loadSignIn(r.Context())
	if err := si.normalize(prev); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	for _, g := range []string{si.Proxy.AutoCreate, si.OIDC.AutoCreate} {
		if err := s.checkAutoCreateGroup(r.Context(), g); err != nil {
			httpErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if si.OIDC.Enabled {
		if _, err := s.oidc.discover(r.Context(), si.OIDC.Issuer); err != nil {
			httpErr(w, http.StatusBadRequest, "the provider didn't answer as expected: "+err.Error())
			return
		}
	}
	if err := s.store.SetJSON(r.Context(), "signin", si); err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if si.OIDC.Issuer != prev.OIDC.Issuer {
		// accounts at another provider are other people
		if err := s.store.ClearSSO(r.Context()); err != nil {
			log.Printf("sso: untying users: %v", err)
		}
	}
	writeJSON(w, http.StatusOK, si.admin())
}
