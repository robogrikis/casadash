package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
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
}

func (s *Server) handleCreatePage(w http.ResponseWriter, r *http.Request) {
	var b pageBody
	if err := readJSON(r, &b); err != nil || strings.TrimSpace(b.Name) == "" {
		httpErr(w, http.StatusBadRequest, "name required")
		return
	}
	// new pages are private until the admin makes them public
	p := store.Page{Name: clip(b.Name, 40), Sidebar: true}
	if b.Public != nil {
		p.Public = *b.Public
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
	if b.Public != nil {
		p.Public = *b.Public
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
	if !ok {
		httpErr(w, http.StatusNotFound, "page not found")
		return
	}
	name := clip(b.Name, 40)
	if name == "" {
		name = clip(src.Name+" copy", 40)
	}
	// the copy starts private, whatever the original is
	p, err := s.store.DuplicatePage(r.Context(), id, name, false)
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
	have := map[int64]bool{}
	for _, p := range pages {
		have[p.ID] = true
	}
	seen := map[int64]bool{}
	for _, id := range ids {
		if !have[id] || seen[id] {
			httpErr(w, http.StatusBadRequest, "unknown or repeated page")
			return
		}
		seen[id] = true
	}
	if len(ids) != len(pages) {
		httpErr(w, http.StatusBadRequest, "list every page once")
		return
	}
	s.storeResult(w, s.store.SetPageOrder(r.Context(), ids))
}

// pageOrHome returns id if that page exists, or the home page for 0.
func (s *Server) pageOrHome(ctx context.Context, id int64) (int64, bool) {
	if id == 0 {
		h, err := s.store.HomePage(ctx)
		return h.ID, err == nil
	}
	_, ok := s.page(ctx, id)
	return id, ok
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

// ---------- what visitors may see ----------

// view is what one visitor may see. The logged-in admin sees everything;
// a visitor sees public pages, the apps on them that aren't private, and
// widgets that aren't private and are shown on such a page (placed in one
// of its groups, or in the side column of a page that shows it).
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

func (s *Server) viewFor(ctx context.Context, authed bool, st Settings, ps pluginState, pages []store.Page, groups []store.Group) view {
	v := view{all: authed, pages: map[int64]bool{}, tiles: map[int64]bool{}, widgets: map[string]bool{}, placed: map[string]bool{}}
	for _, g := range groups {
		for _, t := range g.Tiles {
			if t.Widget != "" {
				v.placed[t.Widget] = true
			}
		}
	}
	if authed {
		return v
	}
	// widgets a visitor may see at all
	allowed := map[string]bool{"host": st.Widgets.Host && st.Widgets.Public}
	for _, wd := range ps.Widgets {
		if wd.Enabled && !wd.Private {
			allowed["plugin:"+wd.ID] = true
		}
	}
	side := false
	for _, p := range pages {
		if p.Public {
			v.pages[p.ID] = true
			side = side || p.Sidebar
		}
	}
	for _, g := range groups {
		if !v.pages[g.PageID] {
			continue
		}
		for _, t := range g.Tiles {
			if t.Private || t.Widget != "" && !allowed[t.Widget] {
				continue
			}
			v.tiles[t.ID] = true
			if t.Widget != "" {
				v.widgets[t.Widget] = true
			}
		}
	}
	if side {
		for ref, ok := range allowed {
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
	authed := s.isAuthed(r)
	if authed {
		return view{all: true}
	}
	pages, _ := s.store.Pages(ctx)
	groups, _ := s.store.Layout(ctx)
	return s.viewFor(ctx, false, s.loadSettings(ctx), s.loadPlugins(ctx), pages, groups)
}
