package api

// Users, groups and profiles. Managing users needs the Users switch, and
// perms.go keeps anyone from giving out more than they have or touching
// the owner. Handing on ownership is the owner's alone, with their
// password; recovery without it is `casadash user reset-owner` on the
// server (cmd/casadash), never the web or MCP.

import (
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/robogrikis/casadash/internal/store"
	"golang.org/x/crypto/bcrypt"
)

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
	Managed  bool `json:"managed"` // you may change or remove them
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
		out = append(out, userInfo{User: u, Password: u.Hash != "", You: u.ID == me.ID, Managed: s.mayManage(r.Context(), me, u)})
	}
	writeJSON(w, http.StatusOK, out)
}

type userBody struct {
	Name     *string `json:"name"`
	Group    *string `json:"group"`
	Password *string `json:"password"` // "" removes it (SSO or proxy only)
	Display  *string `json:"displayName"`
}

func (s *Server) applyUser(r *http.Request, b userBody, u *store.User, isNew bool) error {
	me, _ := userFrom(r.Context())
	if b.Name != nil {
		n, err := cleanUserName(*b.Name)
		if err != nil {
			return err
		}
		u.Name = n
	}
	if b.Group != nil && *b.Group != u.Group {
		if u.Group == store.GroupOwner {
			return errors.New("the owner stays the owner; hand ownership on instead")
		}
		if !s.mayAssign(r.Context(), me, *b.Group) {
			return errForbidden("you can't put people in that group")
		}
		u.Group = *b.Group
	}
	if isNew && u.Group == "" {
		return errors.New("pick a group")
	}
	if b.Display != nil {
		u.DisplayName = clip(strings.TrimSpace(*b.Display), 40)
	}
	if b.Password != nil {
		switch {
		case *b.Password == "" && u.Group == store.GroupOwner:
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

// errForbidden: a refusal answered with 403.
type errForbidden string

func (e errForbidden) Error() string { return string(e) }

func userErr(w http.ResponseWriter, err error) {
	var f errForbidden
	switch {
	case errors.As(err, &f):
		httpErr(w, http.StatusForbidden, err.Error())
	case errors.Is(err, store.ErrNameTaken):
		httpErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, store.ErrNotFound):
		httpErr(w, http.StatusNotFound, "no such user")
	default:
		httpErr(w, http.StatusBadRequest, err.Error())
	}
}

func (s *Server) handleUserCreate(w http.ResponseWriter, r *http.Request) {
	var b userBody
	if err := readJSON(r, &b); err != nil || b.Name == nil {
		httpErr(w, http.StatusBadRequest, "name and group required")
		return
	}
	var u store.User
	if err := s.applyUser(r, b, &u, true); err != nil {
		userErr(w, err)
		return
	}
	u, err := s.store.CreateUser(r.Context(), u)
	if err != nil {
		userErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, userInfo{User: u, Password: u.Hash != "", Managed: true})
}

func (s *Server) handleUserUpdate(w http.ResponseWriter, r *http.Request) {
	me, _ := userFrom(r.Context())
	id, err := pathID(r)
	if err != nil {
		httpErr(w, http.StatusBadRequest, "bad id")
		return
	}
	u, err := s.store.UserByID(r.Context(), id)
	if err != nil {
		userErr(w, err)
		return
	}
	if !s.mayManage(r.Context(), me, u) {
		httpErr(w, http.StatusForbidden, "you can't change this user")
		return
	}
	var b userBody
	if err := readJSON(r, &b); err != nil {
		httpErr(w, http.StatusBadRequest, "bad request")
		return
	}
	before := u
	if err := s.applyUser(r, b, &u, false); err != nil {
		userErr(w, err)
		return
	}
	if err := s.store.UpdateUser(r.Context(), u); err != nil {
		userErr(w, err)
		return
	}
	if u.Group == store.GroupOwner && u.Hash != before.Hash {
		_ = s.setOwnerHash(r.Context(), u.Hash)
	}
	// a new password, name or group signs them out everywhere (whoever
	// changed their own stays signed in here)
	if u.Hash != before.Hash || u.Name != before.Name || u.Group != before.Group {
		_ = s.store.DeleteUserSessions(r.Context(), u.ID)
		if me.ID == u.ID && me.Via == "session" {
			_ = s.startSession(w, r, u.ID)
		}
	}
	writeJSON(w, http.StatusOK, userInfo{User: u, Password: u.Hash != "", Managed: true, You: me.ID == u.ID})
}

func (s *Server) handleUserDelete(w http.ResponseWriter, r *http.Request) {
	me, _ := userFrom(r.Context())
	id, err := pathID(r)
	if err != nil {
		httpErr(w, http.StatusBadRequest, "bad id")
		return
	}
	u, err := s.store.UserByID(r.Context(), id)
	if err != nil {
		userErr(w, err)
		return
	}
	if u.Group == store.GroupOwner {
		httpErr(w, http.StatusForbidden, "the owner can't be removed")
		return
	}
	if u.ID == me.ID || !s.mayManage(r.Context(), me, u) {
		httpErr(w, http.StatusForbidden, "you can't remove this user")
		return
	}
	// their own widgets go with them
	ps := s.loadPlugins(r.Context())
	keep := ps.Widgets[:0]
	for _, wd := range ps.Widgets {
		if wd.Owner != id {
			keep = append(keep, wd)
		} else {
			_ = s.store.DeleteWidgetTiles(r.Context(), "plugin:"+wd.ID)
		}
	}
	ps.Widgets = keep
	_ = s.savePlugins(r.Context(), ps)
	s.storeResult(w, s.store.DeleteUser(r.Context(), id))
}

// handleOwnerTransfer: the owner hands ownership to another user, confirmed
// with their password, and becomes an admin.
func (s *Server) handleOwnerTransfer(w http.ResponseWriter, r *http.Request) {
	me, _ := userFrom(r.Context())
	id, err := pathID(r)
	var b struct {
		Password string `json:"password"`
	}
	if err != nil || readJSON(r, &b) != nil {
		httpErr(w, http.StatusBadRequest, "bad request")
		return
	}
	if !me.isOwner() {
		httpErr(w, http.StatusForbidden, "only the owner can hand on ownership")
		return
	}
	owner, err := s.store.UserByID(r.Context(), me.ID)
	if err != nil || bcrypt.CompareHashAndPassword([]byte(owner.Hash), []byte(b.Password)) != nil {
		httpErr(w, http.StatusForbidden, "your password is wrong")
		return
	}
	u, err := s.store.UserByID(r.Context(), id)
	if err != nil || u.ID == me.ID {
		httpErr(w, http.StatusBadRequest, "pick another user")
		return
	}
	if u.Hash == "" {
		httpErr(w, http.StatusBadRequest, "give them a password first: the owner always has one, as the way back in")
		return
	}
	if err := s.store.SetOwner(r.Context(), u.ID); err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.setOwnerHash(r.Context(), u.Hash)
	_ = s.store.DeleteUserSessions(r.Context(), u.ID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- groups ----------

type groupInfo struct {
	store.CustomGroup
	Preset bool `json:"preset"`
	Users  int  `json:"users"`
	Mine   bool `json:"assignable"` // you may put people in it
}

func (s *Server) handleGroups(w http.ResponseWriter, r *http.Request) {
	me, _ := userFrom(r.Context())
	us, _ := s.store.Users(r.Context())
	count := map[string]int{}
	for _, u := range us {
		count[u.Group]++
	}
	out := []groupInfo{}
	for _, g := range presetGroups {
		out = append(out, groupInfo{CustomGroup: g, Preset: true, Users: count[g.ID], Mine: s.mayAssign(r.Context(), me, g.ID)})
	}
	gs, _ := s.store.CustomGroups(r.Context())
	for _, g := range gs {
		out = append(out, groupInfo{CustomGroup: g, Users: count[g.ID], Mine: s.mayAssign(r.Context(), me, g.ID)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"groups": out, "perms": allPerms})
}

func (s *Server) handleGroupSave(w http.ResponseWriter, r *http.Request) {
	me, _ := userFrom(r.Context())
	var g store.CustomGroup
	if err := readJSON(r, &g); err != nil {
		httpErr(w, http.StatusBadRequest, "bad request")
		return
	}
	if id := r.PathValue("id"); id != "" {
		if isPreset(id) {
			httpErr(w, http.StatusBadRequest, "the preset groups can't be changed; make a custom group")
			return
		}
		if !s.groupExists(r.Context(), id) {
			httpErr(w, http.StatusNotFound, "no such group")
			return
		}
		// a group you couldn't make, you can't change either
		if !mayShapeGroup(me, s.groupPerms(r.Context(), id)) {
			httpErr(w, http.StatusForbidden, "that group can do more than you, or has System (only the owner changes those)")
			return
		}
		g.ID = id
	} else {
		g.ID = ""
	}
	g.Name = clip(strings.TrimSpace(g.Name), 40)
	if g.Name == "" {
		httpErr(w, http.StatusBadRequest, "name required")
		return
	}
	perms, err := cleanPerms(g.Perms)
	if err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if !mayShapeGroup(me, perms) {
		httpErr(w, http.StatusForbidden, "you can only give out permissions you have, and only the owner gives out System")
		return
	}
	g.Perms = perms
	gs, _ := s.store.CustomGroups(r.Context())
	if slices.ContainsFunc(append(gs, presetGroups...), func(o store.CustomGroup) bool {
		return strings.EqualFold(o.Name, g.Name) && o.ID != g.ID
	}) {
		httpErr(w, http.StatusConflict, "there is already a group with that name")
		return
	}
	g, err = s.store.SaveCustomGroup(r.Context(), g)
	if err != nil {
		userErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

func (s *Server) handleGroupDelete(w http.ResponseWriter, r *http.Request) {
	me, _ := userFrom(r.Context())
	id := r.PathValue("id")
	if isPreset(id) {
		httpErr(w, http.StatusBadRequest, "the preset groups stay")
		return
	}
	if !mayShapeGroup(me, s.groupPerms(r.Context(), id)) {
		httpErr(w, http.StatusForbidden, "that group can do more than you, or has System (only the owner removes those)")
		return
	}
	err := s.store.DeleteCustomGroup(r.Context(), id)
	if errors.Is(err, store.ErrGroupInUse) {
		httpErr(w, http.StatusConflict, err.Error())
		return
	}
	s.storeResult(w, err)
}

// ---------- profile ----------

// handleProfile: users set their own display name and avatar.
func (s *Server) handleProfile(w http.ResponseWriter, r *http.Request) {
	me, _ := userFrom(r.Context())
	var b struct {
		DisplayName *string `json:"displayName"`
		Avatar      *string `json:"avatar"`
	}
	if err := readJSON(r, &b); err != nil {
		httpErr(w, http.StatusBadRequest, "bad request")
		return
	}
	u, err := s.store.UserByID(r.Context(), me.ID)
	if err != nil {
		userErr(w, err)
		return
	}
	if b.DisplayName != nil {
		u.DisplayName = clip(strings.TrimSpace(*b.DisplayName), 40)
	}
	if b.Avatar != nil {
		a := strings.TrimSpace(*b.Avatar)
		// only an uploaded image (the media library's rules), or none
		if a != "" && !(strings.HasPrefix(a, "/uploads/") && uploadName.MatchString(strings.TrimPrefix(a, "/uploads/")) && !videoExt(a)) {
			httpErr(w, http.StatusBadRequest, "upload a picture for the avatar")
			return
		}
		u.Avatar = a
	}
	if err := s.store.UpdateUser(r.Context(), u); err != nil {
		userErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"displayName": u.DisplayName, "avatar": u.Avatar})
}
