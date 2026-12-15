package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/robogrikis/casadash/internal/store"
)

// ---------- API tokens (admin) ----------
//
// Tokens let MCP clients read the dashboard through /mcp and, with the
// "actions" scope, ask for changes. The admin makes them in Settings; each
// is shown once and only its hash is kept.

const maxTokens = 50

func (s *Server) handleTokenList(w http.ResponseWriter, r *http.Request) {
	list, err := s.myTokens(r.Context())
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// myTokens: the owner sees every token (with whose it is), everyone else
// only their own.
func (s *Server) myTokens(ctx context.Context) ([]store.APIToken, error) {
	list, err := s.store.Tokens(ctx)
	me, signed := userFrom(ctx)
	if err != nil || !signed || me.isOwner() {
		return list, err
	}
	mine := []store.APIToken{}
	for _, t := range list {
		if t.UserID == me.ID {
			mine = append(mine, t)
		}
	}
	return mine, nil
}

// ownToken: the token is one the caller may change (see myTokens).
func (s *Server) ownToken(ctx context.Context, id int64) bool {
	list, _ := s.myTokens(ctx)
	for _, t := range list {
		if t.ID == id {
			return true
		}
	}
	return false
}

func (s *Server) handleTokenCreate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
		Days int    `json:"days"` // 0: never expires
		// Actions: may ask for changes. Direct: they run without approval in
		// CasaDash (the AI client's own prompt is the only check).
		Actions bool `json:"actions"`
		Direct  bool `json:"direct"`
	}
	if err := readJSON(r, &body); err != nil {
		httpErr(w, http.StatusBadRequest, "bad request")
		return
	}
	name := clip(body.Name, 60)
	if name == "" {
		httpErr(w, http.StatusBadRequest, "Give the token a name, e.g. the program that will use it.")
		return
	}
	if body.Days < 0 || body.Days > 3650 {
		httpErr(w, http.StatusBadRequest, "expiry must be 0 (never) to 3650 days")
		return
	}
	if list, err := s.store.Tokens(r.Context()); err == nil && len(list) >= maxTokens {
		httpErr(w, http.StatusBadRequest, "That's a lot of tokens: revoke some first.")
		return
	}
	var exp *time.Time
	if body.Days > 0 {
		e := time.Now().Add(time.Duration(body.Days) * 24 * time.Hour).Truncate(time.Second)
		exp = &e
	}
	scopes, err := tokenScopes(body.Actions, body.Direct)
	if err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	me, _ := userFrom(r.Context())
	plain, tok, err := s.store.CreateToken(r.Context(), me.ID, name, scopes, exp)
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": plain, "info": tok})
}

func tokenScopes(actions, direct bool) ([]string, error) {
	if direct && !actions {
		return nil, errors.New("skipping approval only makes sense for a token that may make changes")
	}
	scopes := []string{store.ScopeRead}
	if actions {
		scopes = append(scopes, store.ScopeActions)
	}
	if direct {
		scopes = append(scopes, store.ScopeDirect)
	}
	return scopes, nil
}

// handleTokenUpdate changes a token's name, permission or expiry. The token
// string stays the same, so MCP clients don't need to be set up again.
func (s *Server) handleTokenUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	var body struct {
		Name    string `json:"name"`
		Actions bool   `json:"actions"`
		Direct  bool   `json:"direct"`
		// Days: nil keeps the expiry, 0 means never, otherwise from now
		Days *int `json:"days"`
	}
	if err != nil || readJSON(r, &body) != nil {
		httpErr(w, http.StatusBadRequest, "bad request")
		return
	}
	var cur *store.APIToken
	list, err := s.myTokens(r.Context())
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	for i := range list {
		if list[i].ID == id {
			cur = &list[i]
		}
	}
	if cur == nil {
		httpErr(w, http.StatusNotFound, "no such token")
		return
	}
	name := clip(body.Name, 60)
	if name == "" {
		name = cur.Name
	}
	scopes, err := tokenScopes(body.Actions, body.Direct)
	if err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	exp := cur.Expires
	if body.Days != nil {
		if *body.Days < 0 || *body.Days > 3650 {
			httpErr(w, http.StatusBadRequest, "expiry must be 0 (never) to 3650 days")
			return
		}
		exp = nil
		if *body.Days > 0 {
			e := time.Now().Add(time.Duration(*body.Days) * 24 * time.Hour).Truncate(time.Second)
			exp = &e
		}
	}
	s.storeResult(w, s.store.UpdateToken(r.Context(), id, name, scopes, exp))
}

func (s *Server) handleTokenDelete(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpErr(w, http.StatusBadRequest, "bad id")
		return
	}
	if !s.ownToken(r.Context(), id) {
		httpErr(w, http.StatusNotFound, "no such token")
		return
	}
	s.storeResult(w, s.store.DeleteToken(r.Context(), id))
}

// bearerToken checks the Authorization header of an /mcp request.
func (s *Server) bearerToken(r *http.Request) (store.APIToken, error) {
	h := r.Header.Get("Authorization")
	scheme, tok, ok := strings.Cut(h, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return store.APIToken{}, store.ErrBadToken
	}
	return s.store.CheckToken(r.Context(), strings.TrimSpace(tok))
}
