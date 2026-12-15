package api

// Permissions. Every user is in one group; a group is a set of switches.
// The presets are fixed; the admin can make custom groups from the same
// switches. Visitors (not logged in) have none: they get the public view.
//
// Nobody can give out more than they have: a user who manages users can
// only put people in groups whose switches they hold themselves, only
// change users whose group is no stronger than theirs, and never touch the
// owner. There is exactly one owner; only the owner can hand that on.

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/robogrikis/casadash/internal/store"
)

// The switches.
const (
	PermOwnPages   = "own_pages"  // make their own pages, with links and CasaDash's own widgets
	PermEdit       = "edit"       // change the shared dashboard: pages, groups, apps, the appearance
	PermContainers = "containers" // start, stop and restart Docker containers
	PermPlugins    = "plugins"    // install, remove and configure plugins and their widgets
	PermUsers      = "users"      // manage users and groups
	PermSystem     = "system"     // settings, Docker hosts, updates, backups, diagnostics, notifications; sees every page
	PermTokens     = "tokens"     // make API tokens (needs system)
)

// allPerms in the order the UI lists them.
var allPerms = []string{PermOwnPages, PermEdit, PermContainers, PermPlugins, PermUsers, PermSystem, PermTokens}

// presetGroups: the built-in groups.
var presetGroups = []store.CustomGroup{
	{ID: store.GroupOwner, Name: "Owner", Perms: allPerms},
	{ID: store.GroupAdmin, Name: "Admin", Perms: allPerms},
	{ID: store.GroupManager, Name: "Manager", Perms: []string{PermOwnPages, PermEdit}},
	{ID: store.GroupUser, Name: "User", Perms: []string{PermOwnPages}},
}

func isPreset(id string) bool {
	return slices.ContainsFunc(presetGroups, func(g store.CustomGroup) bool { return g.ID == id })
}

// groupPerms: a group's switches; unknown groups have none.
func (s *Server) groupPerms(ctx context.Context, id string) []string {
	for _, g := range presetGroups {
		if g.ID == id {
			return g.Perms
		}
	}
	gs, _ := s.store.CustomGroups(ctx)
	for _, g := range gs {
		if g.ID == id {
			return g.Perms
		}
	}
	return nil
}

func (s *Server) groupExists(ctx context.Context, id string) bool {
	if isPreset(id) {
		return true
	}
	gs, _ := s.store.CustomGroups(ctx)
	return slices.ContainsFunc(gs, func(g store.CustomGroup) bool { return g.ID == id })
}

// cleanPerms checks a list of switches: known ones, each once, and API
// tokens only with system (a token can read the whole dashboard).
func cleanPerms(in []string) ([]string, error) {
	out := []string{}
	for _, p := range allPerms {
		if slices.Contains(in, p) {
			out = append(out, p)
		}
	}
	for _, p := range in {
		if !slices.Contains(allPerms, p) {
			return nil, errors.New("unknown permission " + p)
		}
	}
	if slices.Contains(out, PermTokens) && !slices.Contains(out, PermSystem) {
		return nil, errors.New("API tokens need the System permission too: a token can read the whole dashboard")
	}
	return out, nil
}

// subset: every switch in a is in b.
func subset(a, b []string) bool {
	for _, p := range a {
		if !slices.Contains(b, p) {
			return false
		}
	}
	return true
}

// can: the identity holds the switch. The owner holds every switch.
func (id identity) can(perm string) bool {
	return perm == "" || id.Group == store.GroupOwner || slices.Contains(id.Perms, perm)
}

func (id identity) isOwner() bool { return id.Group == store.GroupOwner }

// seesAll: admins see every page, including users' own.
func (id identity) seesAll() bool { return id.can(PermSystem) }

// canCtx: the request's user holds the switch. A context without a user is
// CasaDash calling a handler itself (an approved MCP request, or a test):
// every HTTP route sets one (requirePerm), and MCP checks the token's user
// before it gets here.
func canCtx(ctx context.Context, perm string) bool {
	id, ok := userFrom(ctx)
	return !ok || id.can(perm)
}

// mayManage: me may change or remove user u (never the owner, unless me is
// the owner changing themself, and never someone stronger). People whose
// group has System are the owner's alone to manage: otherwise any admin
// could take over any other.
func (s *Server) mayManage(ctx context.Context, me identity, u store.User) bool {
	if u.Group == store.GroupOwner {
		return me.isOwner() && me.ID == u.ID
	}
	if me.isOwner() {
		return true
	}
	theirs := s.groupPerms(ctx, u.Group)
	return me.can(PermUsers) && !slices.Contains(theirs, PermSystem) && subset(theirs, me.Perms)
}

// mayAssign: me may put someone in group g. Only the owner makes admins
// (groups with System).
func (s *Server) mayAssign(ctx context.Context, me identity, g string) bool {
	if g == store.GroupOwner || !s.groupExists(ctx, g) {
		return false
	}
	if me.isOwner() {
		return true
	}
	theirs := s.groupPerms(ctx, g)
	return me.can(PermUsers) && !slices.Contains(theirs, PermSystem) && subset(theirs, me.Perms)
}

// mayShapeGroup: me may make, change or remove a custom group with these
// switches: only ones they hold, and System only for the owner.
func mayShapeGroup(me identity, perms []string) bool {
	return me.isOwner() || !slices.Contains(perms, PermSystem) && subset(perms, me.Perms)
}

// groupName for messages.
func (s *Server) groupName(ctx context.Context, id string) string {
	for _, g := range presetGroups {
		if g.ID == id {
			return g.Name
		}
	}
	gs, _ := s.store.CustomGroups(ctx)
	for _, g := range gs {
		if g.ID == id {
			return g.Name
		}
	}
	return strings.TrimPrefix(id, "g")
}
