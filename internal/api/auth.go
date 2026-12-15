package api

// Logging in. CasaDash has users (internal/store/users.go), each in a group
// of permission switches (perms.go). A user is known from a session cookie
// (password or single sign-on), or from a header set by a trusted reverse
// proxy (signin.go). Every route says which switch it needs (requirePerm);
// unlisted ones are the owner's, so a new endpoint is safe by default.
// Writes always need the X-CasaDash header (CSRF guard), however the user
// signed in.

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/robogrikis/casadash/internal/store"
	"golang.org/x/crypto/bcrypt"
)

// identity: who made a request, how they signed in and what they may do.
type identity struct {
	store.User
	Via   string   // "session" (password or SSO) or "proxy"
	Perms []string // the switches of their group
}

type ctxKey int

const userKey ctxKey = 0

func withUser(ctx context.Context, id identity) context.Context {
	return context.WithValue(ctx, userKey, id)
}

// userFrom: the signed-in user of a request that passed requirePerm.
func userFrom(ctx context.Context) (identity, bool) {
	id, ok := ctx.Value(userKey).(identity)
	return id, ok
}

// identify: the user making the request, if any.
func (s *Server) identify(r *http.Request) (identity, bool) {
	if id, ok := userFrom(r.Context()); ok {
		return id, true
	}
	if c, err := r.Cookie(cookieName); err == nil {
		if u, ok := s.store.SessionUser(r.Context(), c.Value); ok {
			return s.identityOf(r.Context(), u, "session"), true
		}
	}
	if u, ok := s.proxyUser(r); ok {
		return s.identityOf(r.Context(), u, "proxy"), true
	}
	return identity{}, false
}

func (s *Server) identityOf(ctx context.Context, u store.User, via string) identity {
	return identity{User: u, Via: via, Perms: s.groupPerms(ctx, u.Group)}
}

// isAuthed: a signed-in user of any group.
func (s *Server) isAuthed(r *http.Request) bool {
	_, ok := s.identify(r)
	return ok
}

// anyOf: a requirePerm argument meaning "one of these switches".
func anyOf(perms ...string) string { return "any:" + joinPerms(perms) }

func joinPerms(p []string) string {
	out := ""
	for i, x := range p {
		if i > 0 {
			out += ","
		}
		out += x
	}
	return out
}

// requirePerm lets a request through only from a user holding the switch
// ("" = any signed-in user, "owner" = the owner only, anyOf(...) = one of
// them), and for writes only with the X-CasaDash header. Browsers can't send
// custom headers cross-site without a CORS preflight (which we never allow),
// so this blocks CSRF also when a proxy or SSO signed the user in.
func (s *Server) requirePerm(perm string, h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := s.identify(r)
		if !ok {
			httpErr(w, http.StatusUnauthorized, "login required")
			return
		}
		if r.Method != http.MethodGet && r.Header.Get("X-CasaDash") != "1" {
			httpErr(w, http.StatusForbidden, "missing X-CasaDash header")
			return
		}
		if !id.allows(perm) {
			httpErr(w, http.StatusForbidden, "your account can't do this; ask an admin")
			return
		}
		h(w, r.WithContext(withUser(r.Context(), id)))
	})
}

func (id identity) allows(perm string) bool {
	switch {
	case perm == "":
		return true
	case perm == store.GroupOwner:
		return id.isOwner()
	case len(perm) > 4 && perm[:4] == "any:":
		for _, p := range splitPerms(perm[4:]) {
			if id.can(p) {
				return true
			}
		}
		return false
	}
	return id.can(perm)
}

func splitPerms(s string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == ',' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return out
}

// whoName: how the history names the user of a request.
func whoName(ctx context.Context) string {
	if id, ok := userFrom(ctx); ok {
		return id.Name
	}
	return "you"
}

type authData struct {
	Hash string `json:"hash"`
}

// authConfigured: setup is done (there is an owner).
func (s *Server) authConfigured(ctx context.Context) bool {
	_, err := s.store.Owner(ctx)
	return err == nil
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, userID int64) error {
	tok, err := s.store.NewSession(r.Context(), userID, sessionTTL)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: tok, Path: "/", HttpOnly: true, Secure: s.secure || r.TLS != nil,
		SameSite: http.SameSiteLaxMode, MaxAge: int(sessionTTL.Seconds()),
	})
	return nil
}

func hashPassword(pw string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	return string(h), err
}

// setOwnerHash also keeps the pre-0.19 admin password in step, so going
// back to an older CasaDash still lets the owner in.
func (s *Server) setOwnerHash(ctx context.Context, hash string) error {
	return s.store.SetJSON(ctx, "auth", authData{Hash: hash})
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-CasaDash") != "1" {
		httpErr(w, http.StatusForbidden, "missing X-CasaDash header")
		return
	}
	if s.authConfigured(r.Context()) {
		httpErr(w, http.StatusConflict, "already set up")
		return
	}
	var body struct{ Password string }
	if err := readJSON(r, &body); err != nil || len(body.Password) < 8 {
		httpErr(w, http.StatusBadRequest, "password must be at least 8 characters")
		return
	}
	h, err := hashPassword(body.Password)
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	u, err := s.store.CreateUser(r.Context(), store.User{Name: "admin", Group: store.GroupOwner, Hash: h})
	if err == nil {
		err = s.setOwnerHash(r.Context(), h)
	}
	if err == nil {
		err = s.startSession(w, r, u.ID)
	}
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleLogin: name and password; without a name, the owner (as before
// there were users).
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-CasaDash") != "1" {
		httpErr(w, http.StatusForbidden, "missing X-CasaDash header")
		return
	}
	var body struct{ Name, Password string }
	if err := readJSON(r, &body); err != nil {
		httpErr(w, http.StatusBadRequest, "bad request")
		return
	}
	if !s.authConfigured(r.Context()) {
		httpErr(w, http.StatusConflict, "not set up")
		return
	}
	var u store.User
	var err error
	if name := strings.TrimSpace(body.Name); name == "" {
		u, err = s.store.Owner(r.Context())
	} else {
		u, err = s.store.UserByName(r.Context(), name)
	}
	// the same answer and delay for an unknown name, a user without a
	// password (SSO or proxy only) and a wrong password
	if err != nil || u.Hash == "" || bcrypt.CompareHashAndPassword([]byte(u.Hash), []byte(body.Password)) != nil {
		time.Sleep(700 * time.Millisecond) // slow down guessing
		msg := "wrong password"
		if body.Name != "" {
			msg = "wrong name or password"
		}
		httpErr(w, http.StatusUnauthorized, msg)
		return
	}
	if err := s.startSession(w, r, u.ID); err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		s.store.DeleteSession(r.Context(), c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handlePassword: a user changes their own password; their other sessions end.
func (s *Server) handlePassword(w http.ResponseWriter, r *http.Request) {
	id, _ := userFrom(r.Context())
	var body struct{ Current, New string }
	if err := readJSON(r, &body); err != nil || len(body.New) < 8 {
		httpErr(w, http.StatusBadRequest, "new password must be at least 8 characters")
		return
	}
	u, err := s.store.UserByID(r.Context(), id.ID)
	if err != nil {
		httpErr(w, http.StatusUnauthorized, "login required")
		return
	}
	if u.Hash == "" {
		httpErr(w, http.StatusBadRequest, "your account signs in through single sign-on or the proxy; the owner can give it a password")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(u.Hash), []byte(body.Current)) != nil {
		httpErr(w, http.StatusUnauthorized, "current password is wrong")
		return
	}
	if u.Hash, err = hashPassword(body.New); err == nil {
		err = s.store.UpdateUser(r.Context(), u)
	}
	if err == nil && u.Group == store.GroupOwner {
		err = s.setOwnerHash(r.Context(), u.Hash)
	}
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.store.DeleteUserSessions(r.Context(), u.ID)
	_ = s.startSession(w, r, u.ID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- users (owner only) ----------

// stateUser: who is signed in, for the browser (nil for visitors).
func stateUser(id identity, authed bool, si SignIn) map[string]any {
	if !authed {
		return nil
	}
	out := map[string]any{"id": id.ID, "name": id.Name, "group": id.Group, "perms": id.allPerms(), "via": id.Via, "password": id.Hash != "",
		"displayName": id.DisplayName, "avatar": id.Avatar}
	if id.Via == "proxy" && si.Proxy.LogoutURL != "" {
		out["logoutUrl"] = si.Proxy.LogoutURL
	}
	return out
}

// allPerms: the switches as the browser sees them (the owner has all).
func (id identity) allPerms() []string {
	if id.isOwner() {
		return allPerms
	}
	if id.Perms == nil {
		return []string{}
	}
	return id.Perms
}

// ssoButton: the label of the single sign-on button, "" when it's off.
func ssoButton(si SignIn) string {
	if !si.OIDC.Enabled {
		return ""
	}
	if si.OIDC.Label != "" {
		return si.OIDC.Label
	}
	return "Single sign-on"
}
