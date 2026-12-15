package api

// Logging in. CasaDash has users (internal/store/users.go): the owner (the
// admin made at setup, all rights), editors (change the dashboard: pages,
// groups, apps, CasaDash's own widgets, the appearance) and viewers (see
// what logged-in users see, change nothing). Every route is owner-only
// unless it says otherwise (requireRole), so a new endpoint is safe by
// default. A user is known from a session cookie (password or SSO login),
// or from a header set by a trusted reverse proxy (proxyauth.go). Writes
// always need the X-CasaDash header (CSRF guard), however the user signed in.

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/robogrikis/casadash/internal/store"
	"golang.org/x/crypto/bcrypt"
)

// identity: who made a request, and how they signed in.
type identity struct {
	store.User
	Via string // "session" (password or SSO) or "proxy"
}

type ctxKey int

const userKey ctxKey = 0

func withUser(ctx context.Context, id identity) context.Context {
	return context.WithValue(ctx, userKey, id)
}

// userFrom: the signed-in user of a request that passed requireRole.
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
			return identity{User: u, Via: "session"}, true
		}
	}
	if u, ok := s.proxyUser(r); ok {
		return identity{User: u, Via: "proxy"}, true
	}
	return identity{}, false
}

// isAuthed: a signed-in user of any role (they see private pages and apps).
func (s *Server) isAuthed(r *http.Request) bool {
	_, ok := s.identify(r)
	return ok
}

// isOwner: the request comes from the owner.
func (s *Server) isOwner(r *http.Request) bool {
	id, ok := s.identify(r)
	return ok && id.Role == store.RoleOwner
}

// requireRole lets a request through only from a user with at least that
// role, and for writes only with the X-CasaDash header. Browsers can't send
// custom headers cross-site without a CORS preflight (which we never allow),
// so this blocks CSRF also when a proxy or SSO signed the user in.
func (s *Server) requireRole(min string, h http.HandlerFunc) http.Handler {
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
		if store.RoleRank(id.Role) < store.RoleRank(min) {
			httpErr(w, http.StatusForbidden, "your account ("+id.Role+") can't do this; ask the owner")
			return
		}
		h(w, r.WithContext(withUser(r.Context(), id)))
	})
}

// whoName: how the history names the user of a request ("you" for the owner).
func whoName(ctx context.Context) string {
	if id, ok := userFrom(ctx); ok && id.Role != store.RoleOwner {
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
	u, err := s.store.CreateUser(r.Context(), store.User{Name: "admin", Role: store.RoleOwner, Hash: h})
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
	if err == nil && u.Role == store.RoleOwner {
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

var userNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._@+-]{0,63}$`)

func cleanUserName(n string) (string, error) {
	n = strings.ToLower(strings.TrimSpace(n))
	if !userNameRe.MatchString(n) {
		return "", errors.New("a name is 1 to 64 letters, digits and . _ @ + - (an email address works)")
	}
	return n, nil
}

type userInfo struct {
	store.User
	Password bool `json:"password"` // has a password (else SSO or proxy only)
	You      bool `json:"you"`
}

func (s *Server) handleUsers(w http.ResponseWriter, r *http.Request) {
	me, _ := userFrom(r.Context())
	us, err := s.store.Users(r.Context())
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := []userInfo{}
	for _, u := range us {
		out = append(out, userInfo{User: u, Password: u.Hash != "", You: u.ID == me.ID})
	}
	writeJSON(w, http.StatusOK, out)
}

type userBody struct {
	Name     *string `json:"name"`
	Role     *string `json:"role"`
	Password *string `json:"password"` // "" removes it (SSO or proxy only)
}

func (b userBody) apply(u *store.User, isNew bool) error {
	if b.Name != nil {
		n, err := cleanUserName(*b.Name)
		if err != nil {
			return err
		}
		u.Name = n
	}
	if b.Role != nil {
		if u.Role == store.RoleOwner && *b.Role != store.RoleOwner {
			return errors.New("the owner stays the owner")
		}
		if u.Role != store.RoleOwner && *b.Role != store.RoleEditor && *b.Role != store.RoleViewer {
			return errors.New("role is editor or viewer")
		}
		u.Role = *b.Role
	}
	if isNew && u.Role == "" {
		return errors.New("role is editor or viewer")
	}
	if b.Password != nil {
		switch {
		case *b.Password == "" && u.Role == store.RoleOwner:
			return errors.New("the owner keeps a password")
		case *b.Password == "":
			u.Hash = ""
		case len(*b.Password) < 8:
			return errors.New("a password is at least 8 characters")
		default:
			h, err := hashPassword(*b.Password)
			if err != nil {
				return err
			}
			u.Hash = h
		}
	}
	return nil
}

func (s *Server) handleUserCreate(w http.ResponseWriter, r *http.Request) {
	var b userBody
	if err := readJSON(r, &b); err != nil || b.Name == nil {
		httpErr(w, http.StatusBadRequest, "name and role required")
		return
	}
	var u store.User
	if err := b.apply(&u, true); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	u, err := s.store.CreateUser(r.Context(), u)
	if errors.Is(err, store.ErrNameTaken) {
		httpErr(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, userInfo{User: u, Password: u.Hash != ""})
}

func (s *Server) handleUserUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpErr(w, http.StatusBadRequest, "bad id")
		return
	}
	u, err := s.store.UserByID(r.Context(), id)
	if err != nil {
		s.storeResult(w, err)
		return
	}
	var b userBody
	if err := readJSON(r, &b); err != nil {
		httpErr(w, http.StatusBadRequest, "bad request")
		return
	}
	before := u
	if err := b.apply(&u, false); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.UpdateUser(r.Context(), u); err != nil {
		if errors.Is(err, store.ErrNameTaken) {
			httpErr(w, http.StatusConflict, err.Error())
			return
		}
		s.storeResult(w, err)
		return
	}
	if u.Role == store.RoleOwner && u.Hash != before.Hash {
		_ = s.setOwnerHash(r.Context(), u.Hash)
	}
	// a new password or name signs them out everywhere (the owner who
	// changed their own stays signed in here)
	if u.Hash != before.Hash || u.Name != before.Name {
		_ = s.store.DeleteUserSessions(r.Context(), u.ID)
		if me, _ := userFrom(r.Context()); me.ID == u.ID && me.Via == "session" {
			_ = s.startSession(w, r, u.ID)
		}
	}
	writeJSON(w, http.StatusOK, userInfo{User: u, Password: u.Hash != ""})
}

func (s *Server) handleUserDelete(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpErr(w, http.StatusBadRequest, "bad id")
		return
	}
	u, err := s.store.UserByID(r.Context(), id)
	if err != nil {
		s.storeResult(w, err)
		return
	}
	if u.Role == store.RoleOwner {
		httpErr(w, http.StatusBadRequest, "the owner can't be removed")
		return
	}
	s.storeResult(w, s.store.DeleteUser(r.Context(), id))
}

// ---------- what editors may touch ----------

// isOwnerCtx: the request is the owner's. A context without a user is
// CasaDash calling a handler itself (an MCP request the owner approved, or a
// test): every HTTP route goes through requireRole, which always sets one.
func isOwnerCtx(ctx context.Context) bool {
	id, ok := userFrom(ctx)
	return !ok || id.Role == store.RoleOwner
}

// mayUseWidget: owners manage every widget; editors only CasaDash's own
// (Links, Notes, Embed), which hold no secrets and fetch nothing.
func mayUseWidget(ctx context.Context, plugin string) bool {
	return isOwnerCtx(ctx) || builtinPkgs[plugin] != nil
}

const errOwnerWidget = "only the owner can change plugin widgets"

// editorSettings: what an editor sees of the settings, the title and the
// appearance (no Docker hosts, notifications, weather place or other
// owner settings).
func editorSettings(st Settings) Settings {
	return Settings{Title: st.Title, Appearance: st.Appearance, Docker: []DockerEndpoint{}}
}

// stateUser: who is signed in, for the browser (nil for visitors).
func stateUser(id identity, authed bool, si SignIn) map[string]any {
	if !authed {
		return nil
	}
	out := map[string]any{"name": id.Name, "role": id.Role, "via": id.Via, "password": id.Hash != ""}
	if id.Via == "proxy" && si.Proxy.LogoutURL != "" {
		out["logoutUrl"] = si.Proxy.LogoutURL
	}
	return out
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
