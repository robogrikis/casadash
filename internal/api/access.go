package api

// Who may see and change which page, group, app and widget.
//
//   - A page is public (everyone), shared (with chosen users, groups or
//     everyone logged in) or private. Pages of the shared dashboard (Owner
//     0) are also seen and changed by users with Edit; a user's own page
//     (Owner = their id) is changed by that user (with Own pages), and seen
//     by them and admins (System), who can also remove it.
//   - Making a page public needs Edit or System: a user's own page can be
//     shared with people, not published to visitors.
//   - Groups and apps follow their page.
//   - Widgets of the shared dashboard are changed with Plugins (any widget)
//     or Edit (CasaDash's own ones); a user's own widgets (CasaDash's own
//     kinds only) by that user. A user can place on their pages only their
//     own widgets and shared ones that aren't private.

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/robogrikis/casadash/internal/store"
)

func (id identity) seesPage(p store.Page) bool {
	if p.Public || id.seesAll() || p.Owner != 0 && p.Owner == id.ID {
		return true
	}
	if p.Owner == 0 && id.can(PermEdit) {
		return true
	}
	return slices.Contains(p.Shared, "all") || slices.Contains(p.Shared, "u:"+strconv.FormatInt(id.ID, 10)) ||
		slices.Contains(p.Shared, "g:"+id.Group)
}

func (id identity) editsPage(p store.Page) bool {
	if p.Owner == 0 {
		return id.can(PermEdit)
	}
	return p.Owner == id.ID && id.can(PermOwnPages)
}

func (id identity) removesPage(p store.Page) bool {
	return id.editsPage(p) || p.Owner != 0 && id.seesAll()
}

// errNoPage: the page doesn't exist or the user may not change it (the same
// answer, so nobody learns about pages they can't see).
const errNoPage = "page not found, or not yours to change"

// mayEditPage: the request's user may change the page (and its groups and
// apps). Calls without a user (approved MCP requests, tests) may.
func (s *Server) mayEditPage(ctx context.Context, pageID int64) bool {
	p, ok := s.page(ctx, pageID)
	if !ok {
		return false
	}
	id, signed := userFrom(ctx)
	return !signed || id.editsPage(p)
}

// groupPage: the page a group is on.
func (s *Server) groupPage(ctx context.Context, groupID int64) (int64, bool) {
	groups, _ := s.store.Layout(ctx)
	for _, g := range groups {
		if g.ID == groupID {
			return g.PageID, true
		}
	}
	return 0, false
}

// tilePage: the page an app or placed widget is on.
func (s *Server) tilePage(ctx context.Context, tileID int64) (int64, bool) {
	groups, _ := s.store.Layout(ctx)
	for _, g := range groups {
		for _, t := range g.Tiles {
			if t.ID == tileID {
				return g.PageID, true
			}
		}
	}
	return 0, false
}

func (s *Server) mayEditGroup(ctx context.Context, groupID int64) bool {
	p, ok := s.groupPage(ctx, groupID)
	return ok && s.mayEditPage(ctx, p)
}

func (s *Server) mayEditTile(ctx context.Context, tileID int64) bool {
	p, ok := s.tilePage(ctx, tileID)
	return ok && s.mayEditPage(ctx, p)
}

// pageGate wraps a handler on /{id} of a page, group or tile: it answers
// 404 unless the user may change it.
func (s *Server) pageGate(kind string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := pathID(r)
		if err != nil {
			httpErr(w, http.StatusBadRequest, "bad id")
			return
		}
		ok := false
		switch kind {
		case "page":
			ok = s.mayEditPage(r.Context(), id)
		case "group":
			ok = s.mayEditGroup(r.Context(), id)
		case "tile":
			ok = s.mayEditTile(r.Context(), id)
		}
		if !ok {
			httpErr(w, http.StatusNotFound, kind+" not found, or not yours to change")
			return
		}
		h(w, r)
	}
}

// ---------- widgets ----------

// mayChangeWidget: the request's user may edit or remove the widget.
func mayChangeWidget(ctx context.Context, wd pluginWidget) bool {
	id, signed := userFrom(ctx)
	switch {
	case !signed:
		return true
	case wd.Owner != 0:
		return wd.Owner == id.ID && id.can(PermOwnPages)
	case builtinPkgs[wd.Plugin] != nil:
		return id.can(PermEdit) || id.can(PermPlugins)
	}
	return id.can(PermPlugins)
}

// mayRemoveWidget: also admins, for users' own widgets.
func mayRemoveWidget(ctx context.Context, wd pluginWidget) bool {
	id, signed := userFrom(ctx)
	return mayChangeWidget(ctx, wd) || signed && wd.Owner != 0 && id.seesAll()
}

// newWidgetOwner: who a new widget of this plugin belongs to, or ok=false
// if the user may not add it. own asks for a widget of their own.
func newWidgetOwner(ctx context.Context, plugin string, own bool) (int64, bool) {
	id, signed := userFrom(ctx)
	if !signed {
		return 0, true
	}
	if builtinPkgs[plugin] == nil {
		return 0, id.can(PermPlugins)
	}
	if plugin == releasesID { // it makes the server contact other hosts: never a user's own widget
		return 0, id.can(PermEdit) || id.can(PermPlugins)
	}
	if !own && (id.can(PermEdit) || id.can(PermPlugins)) {
		return 0, true
	}
	return id.ID, id.can(PermOwnPages)
}

const errWidgetRights = "you can't change this widget"

// mayPlaceWidget: the request's user may put the widget (ref "host" or
// "plugin:<id>") on a page.
func (s *Server) mayPlaceWidget(ctx context.Context, ref string, pageID int64) bool {
	id, signed := userFrom(ctx)
	if !signed || ref == "" || id.can(PermPlugins) {
		return true
	}
	p, _ := s.page(ctx, pageID)
	if ref == "host" || ref == "pulse" {
		return p.Owner == 0 && id.can(PermEdit)
	}
	wid := strings.TrimPrefix(ref, "plugin:")
	for _, wd := range s.loadPlugins(ctx).Widgets {
		if wd.ID != wid {
			continue
		}
		if wd.Owner != 0 {
			return wd.Owner == id.ID
		}
		// the shared dashboard's widgets: on its pages with Edit, elsewhere
		// only the ones visitors may see anyway
		return p.Owner == 0 && id.can(PermEdit) || !wd.Private
	}
	return false
}

// ---------- settings ----------

// editorSettings: what someone with Edit but not System sees of the
// settings: the title and the appearance.
func editorSettings(st Settings) Settings {
	return Settings{Title: st.Title, Appearance: st.Appearance, Docker: []DockerEndpoint{}}
}
