package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/robogrikis/casadash/internal/store"
)

// ---------- pages ----------

type pageBody struct {
	Name    string `json:"name"`
	Public  *bool  `json:"public"`
	Sidebar *bool  `json:"sidebar"`
	// Look: the page's own appearance settings; {} = all from the default
	Look *json.RawMessage `json:"look"`
	// Shared: who else sees it ("u:<id>", "g:<group>", "all")
	Shared *[]string `json:"shared"`
	// Own: make it the caller's own page (always so without Edit)
	Own bool `json:"own"`
}

// cleanShared checks a share list: known users and groups, each once.
func (s *Server) cleanShared(ctx context.Context, in []string) ([]string, error) {
	us, _ := s.store.Users(ctx)
	out := []string{}
	for _, x := range in {
		ok := x == "all"
		if strings.HasPrefix(x, "u:") {
			for _, u := range us {
				ok = ok || x == "u:"+strconv.FormatInt(u.ID, 10)
			}
		}
		if strings.HasPrefix(x, "g:") {
			ok = s.groupExists(ctx, strings.TrimPrefix(x, "g:"))
		}
		if !ok {
			return nil, errors.New("share with users, groups or everyone logged in")
		}
		if !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out, nil
}

// handleShareTargets: who a page can be shared with, for any signed-in
// user: everyone logged in, each group and each user (names only).
func (s *Server) handleShareTargets(w http.ResponseWriter, r *http.Request) {
	type target struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	out := []target{{ID: "all", Name: "Everyone logged in"}}
	// admins see every page anyway: only groups and users that don't
	gs, _ := s.store.CustomGroups(r.Context())
	for _, g := range append(slices.Clone(presetGroups), gs...) {
		if !slices.Contains(g.Perms, PermSystem) {
			out = append(out, target{ID: "g:" + g.ID, Name: "Group: " + g.Name})
		}
	}
	me, _ := userFrom(r.Context())
	us, _ := s.store.Users(r.Context())
	for _, u := range us {
		if u.ID == me.ID || u.Group == store.GroupOwner || slices.Contains(s.groupPerms(r.Context(), u.Group), PermSystem) {
			continue
		}
		n := u.Name
		if u.DisplayName != "" {
			n = u.DisplayName + " (" + u.Name + ")"
		}
		out = append(out, target{ID: "u:" + strconv.FormatInt(u.ID, 10), Name: n})
	}
	writeJSON(w, http.StatusOK, out)
}

// mayPublish: making a page visible to visitors needs Edit or System.
func mayPublish(ctx context.Context) bool {
	return canCtx(ctx, PermEdit) || canCtx(ctx, PermSystem)
}

func (s *Server) handleCreatePage(w http.ResponseWriter, r *http.Request) {
	var b pageBody
	if err := readJSON(r, &b); err != nil || strings.TrimSpace(b.Name) == "" {
		httpErr(w, http.StatusBadRequest, "name required")
		return
	}
	// new pages are private until the admin makes them public; without
	// Edit they are the user's own
	p := store.Page{Name: clip(b.Name, 40), Sidebar: true, Shared: []string{}}
	if me, ok := userFrom(r.Context()); ok && (b.Own || !me.can(PermEdit)) {
		p.Owner = me.ID
	}
	if b.Public != nil && *b.Public {
		if !mayPublish(r.Context()) {
			httpErr(w, http.StatusForbidden, "only admins and managers make pages public; share it with people instead")
			return
		}
		p.Public = true
	}
	if b.Shared != nil {
		sh, err := s.cleanShared(r.Context(), *b.Shared)
		if err != nil {
			httpErr(w, http.StatusBadRequest, err.Error())
			return
		}
		p.Shared = sh
	}
	if b.Sidebar != nil {
		p.Sidebar = *b.Sidebar
	}
	if b.Look != nil {
		p.Look = cleanLook(*b.Look)
	}
	p, err := s.store.CreatePage(r.Context(), p)
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) handleUpdatePage(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	var b pageBody
	if err != nil || readJSON(r, &b) != nil {
		httpErr(w, http.StatusBadRequest, "bad request")
		return
	}
	p, ok := s.page(r.Context(), id)
	if !ok {
		httpErr(w, http.StatusNotFound, "page not found")
		return
	}
	if name := clip(b.Name, 40); name != "" {
		p.Name = name
	}
	if p.PhoneOf != 0 {
		// a phone version is seen by whoever sees its full page, with its look
		if b.Public != nil && *b.Public != p.Public || b.Shared != nil {
			httpErr(w, http.StatusBadRequest, "a phone version is visible to whoever sees its full page: change that page instead")
			return
		}
		b.Look = nil
	}
	if b.Public != nil && *b.Public != p.Public {
		if !mayPublish(r.Context()) {
			httpErr(w, http.StatusForbidden, "only admins and managers make pages public; share it with people instead")
			return
		}
		p.Public = *b.Public
	}
	if b.Shared != nil {
		sh, err := s.cleanShared(r.Context(), *b.Shared)
		if err != nil {
			httpErr(w, http.StatusBadRequest, err.Error())
			return
		}
		p.Shared = sh
	}
	if b.Sidebar != nil {
		p.Sidebar = *b.Sidebar
	}
	if b.Look != nil {
		p.Look = cleanLook(*b.Look)
	}
	s.storeResult(w, s.store.UpdatePage(r.Context(), p))
}

func (s *Server) handleDeletePage(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpErr(w, http.StatusBadRequest, "bad id")
		return
	}
	p, ok := s.page(r.Context(), id)
	if me, signed := userFrom(r.Context()); !ok || signed && !me.removesPage(p) {
		httpErr(w, http.StatusNotFound, errNoPage)
		return
	}
	if err := s.store.DeletePage(r.Context(), id); errors.Is(err, store.ErrLastPage) {
		httpErr(w, http.StatusBadRequest, "The last page can't be deleted.")
		return
	} else {
		s.storeResult(w, err)
	}
	s.pinger.Kick()
}

func (s *Server) handleDuplicatePage(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpErr(w, http.StatusBadRequest, "bad id")
		return
	}
	var b pageBody
	_ = readJSON(r, &b)
	src, ok := s.page(r.Context(), id)
	me, signed := userFrom(r.Context())
	if !ok || signed && !me.seesPage(src) {
		httpErr(w, http.StatusNotFound, "page not found")
		return
	}
	if src.PhoneOf != 0 {
		httpErr(w, http.StatusBadRequest, "duplicate the full page instead: a phone version has no apps of its own")
		return
	}
	// the copy is the user's own unless they edit the shared dashboard
	var owner int64
	if signed && (b.Own || !me.can(PermEdit)) {
		owner = me.ID
	}
	name := clip(b.Name, 40)
	if name == "" {
		name = clip(src.Name+" copy", 40)
	}
	// the copy starts private, whatever the original is
	p, err := s.store.DuplicatePage(r.Context(), id, name, owner)
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.pinger.Kick()
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) handlePageOrder(w http.ResponseWriter, r *http.Request) {
	var ids []int64
	if err := readJSON(r, &ids); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	pages, err := s.store.Pages(r.Context())
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	// the pages this user may move keep the places they have, in the new
	// order; the others stay where they are
	me, signed := userFrom(r.Context())
	have := map[int64]bool{}
	for _, p := range pages {
		// phone versions aren't in the page tabs: they keep their places
		if p.PhoneOf == 0 && (!signed || me.editsPage(p)) {
			have[p.ID] = true
		}
	}
	seen := map[int64]bool{}
	for _, id := range ids {
		if !have[id] || seen[id] {
			httpErr(w, http.StatusBadRequest, "unknown or repeated page")
			return
		}
		seen[id] = true
	}
	if len(ids) != len(have) {
		httpErr(w, http.StatusBadRequest, "list every page you can change, once")
		return
	}
	full := make([]int64, 0, len(pages))
	next := 0
	for _, p := range pages {
		if have[p.ID] {
			full = append(full, ids[next])
			next++
		} else {
			full = append(full, p.ID)
		}
	}
	s.storeResult(w, s.store.SetPageOrder(r.Context(), full))
}

// pageOrHome returns id if that page exists, or the home page for 0. For
// a phone version it is its full page, which holds the groups and apps.
func (s *Server) pageOrHome(ctx context.Context, id int64) (int64, bool) {
	if id == 0 {
		h, err := s.store.HomePage(ctx)
		return h.ID, err == nil
	}
	p, ok := s.page(ctx, id)
	if ok && p.PhoneOf != 0 {
		return p.PhoneOf, true
	}
	return id, ok
}

// ---------- phone versions ----------

// handleCreatePhone makes the phone version of a page ("A – phone"): the
// same groups and apps in an arrangement of its own, seen by whoever sees A.
func (s *Server) handleCreatePhone(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	src, ok := s.page(r.Context(), id)
	if !ok {
		httpErr(w, http.StatusNotFound, errNoPage)
		return
	}
	var b pageBody
	_ = readJSON(r, &b)
	name := clip(b.Name, 40)
	if name == "" {
		name = clip(src.Name, 32) + " – phone"
	}
	p, err := s.store.CreatePhonePage(r.Context(), id, name)
	switch {
	case errors.Is(err, store.ErrIsPhone):
		httpErr(w, http.StatusBadRequest, "This is a phone version already.")
	case errors.Is(err, store.ErrHasPhone):
		httpErr(w, http.StatusConflict, "This page has a phone version already.")
	case err != nil:
		httpErr(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusCreated, p)
	}
}

// handleArrange saves how a phone version arranges its full page's items.
func (s *Server) handleArrange(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	var a store.Arrangement
	if err := readJSON(r, &a); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	p, ok := s.page(r.Context(), id)
	if !ok || p.PhoneOf == 0 {
		httpErr(w, http.StatusBadRequest, "only a phone version has an arrangement of its own")
		return
	}
	for k, v := range a.Sizes {
		size, err := validSize(v)
		if err != nil {
			httpErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if size == "" {
			size = "1x1" // the phone's own "small", over a bigger full-page size
		}
		a.Sizes[k] = size
	}
	groups, err := s.store.Layout(r.Context())
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.storeResult(w, s.store.SetArrangement(r.Context(), id, store.CleanArrangement(groups, p.PhoneOf, a)))
}

func (s *Server) page(ctx context.Context, id int64) (store.Page, bool) {
	pages, _ := s.store.Pages(ctx)
	for _, p := range pages {
		if p.ID == id {
			return p, true
		}
	}
	return store.Page{}, false
}

// ---------- what visitors and users may see ----------

// view is what one caller may see. Admins (System) see everything. Others
// see the pages they may (access.go), the apps on them (visitors only those
// that aren't private), and the widgets they may: placed on such a page, or
// in the side column of one (shared widgets visitors may see, or for a
// logged-in user also private ones), plus their own widgets.
type view struct {
	all     bool
	pages   map[int64]bool
	tiles   map[int64]bool
	widgets map[string]bool // "host", "plugin:<id>"
	placed  map[string]bool // widgets placed in a group on any page (not in the side column)
}

func (v view) page(id int64) bool     { return v.all || v.pages[id] }
func (v view) tile(id int64) bool     { return v.all || v.tiles[id] }
func (v view) widget(ref string) bool { return v.all || v.widgets[ref] }

// viewFor: who is nil for a visitor.
func (s *Server) viewFor(ctx context.Context, who *identity, st Settings, ps pluginState, pages []store.Page, groups []store.Group) view {
	v := view{pages: map[int64]bool{}, tiles: map[int64]bool{}, widgets: map[string]bool{}, placed: map[string]bool{}}
	for _, g := range groups {
		for _, t := range g.Tiles {
			if t.Widget != "" {
				v.placed[t.Widget] = true
			}
		}
	}
	if who != nil && who.seesAll() {
		v.all = true
		return v
	}
	// Private widgets and apps: only people who look after the dashboard
	// (edit, plugins or system) and, for things on their own page or their
	// own widgets, that user. Other signed-in users see what visitors see.
	priv := who != nil && (who.can(PermEdit) || who.can(PermPlugins))
	// widgets the caller may see in the side column, and anywhere placed
	side := map[string]bool{"host": st.Widgets.Host && (who != nil || st.Widgets.Public)}
	owned := map[string]bool{} // users' own widgets: seen where their owner placed them
	for _, wd := range ps.Widgets {
		ref := "plugin:" + wd.ID
		switch {
		case !wd.Enabled:
		case wd.Owner != 0:
			owned[ref] = true
			if who != nil && wd.Owner == who.ID {
				v.widgets[ref] = true // yours, anywhere
			}
		case !wd.Private || priv:
			side[ref] = true
		}
	}
	sidebar := false
	mine := map[int64]bool{} // the caller's own pages
	full := map[int64]bool{} // full pages the caller sees, for their phone versions
	for _, p := range pages {
		if p.PhoneOf == 0 && (who == nil && p.Public || who != nil && who.seesPage(p)) {
			full[p.ID] = true
		}
	}
	for _, p := range pages {
		if p.PhoneOf != 0 && !full[p.PhoneOf] {
			continue
		}
		if who == nil && p.Public || who != nil && who.seesPage(p) {
			v.pages[p.ID] = true
			sidebar = sidebar || p.Sidebar
		}
		if who != nil && p.Owner != 0 && p.Owner == who.ID {
			mine[p.ID] = true
		}
	}
	for _, g := range groups {
		if !v.pages[g.PageID] {
			continue
		}
		for _, t := range g.Tiles {
			if t.Private && !priv && !mine[g.PageID] {
				continue
			}
			if t.Widget != "" && !side[t.Widget] && !owned[t.Widget] && !v.widgets[t.Widget] {
				continue
			}
			v.tiles[t.ID] = true
			if t.Widget != "" {
				v.widgets[t.Widget] = true
			}
		}
	}
	if sidebar {
		for ref, ok := range side {
			if ok && !v.placed[ref] {
				v.widgets[ref] = true
			}
		}
	}
	return v
}

// visitorView builds the view for the caller of a request.
func (s *Server) visitorView(r *http.Request) view {
	ctx := r.Context()
	var who *identity
	if id, ok := s.identify(r); ok {
		if id.seesAll() {
			return view{all: true}
		}
		who = &id
	}
	pages, _ := s.store.Pages(ctx)
	groups, _ := s.store.Layout(ctx)
	return s.viewFor(ctx, who, s.loadSettings(ctx), s.loadPlugins(ctx), pages, groups)
}
