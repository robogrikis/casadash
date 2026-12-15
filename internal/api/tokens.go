package api

import (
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
	list, err := s.store.Tokens(r.Context())
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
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
	if body.Direct && !body.Actions {
		httpErr(w, http.StatusBadRequest, "skipping approval only makes sense for a token that may make changes")
		return
	}
	scopes := []string{store.ScopeRead}
	if body.Actions {
		scopes = append(scopes, store.ScopeActions)
	}
	if body.Direct {
		scopes = append(scopes, store.ScopeDirect)
	}
	plain, tok, err := s.store.CreateToken(r.Context(), name, scopes, exp)
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": plain, "info": tok})
}

func (s *Server) handleTokenDelete(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpErr(w, http.StatusBadRequest, "bad id")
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
