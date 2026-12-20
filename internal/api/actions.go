package api

// MCP actions: tools that change the dashboard (add, edit or remove apps,
// add or dismiss detected apps, start/stop/restart containers).
//
// Only tokens with the "actions" scope see them. An action never runs when
// the AI asks: it becomes a pending request that the logged-in admin
// approves or rejects in CasaDash (GET /api/actions, POST .../approve).
// The AI can't approve its own request, since that needs a browser login,
// not a token. Tokens that also have "direct" skip this: the action runs
// at once and the AI client's own "allow this tool?" prompt is the only
// check.
//
// Requests live in memory only: they expire after actionTTL and are lost
// on restart, which is fine for something the admin decides within minutes.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/robogrikis/casadash/internal/store"
)

const (
	actionTTL     = 10 * time.Minute // a request not decided by then expires
	maxPending    = 20               // waiting at once
	keepFinished  = time.Hour        // action_status can still see the outcome
	maxKept       = 100
	actionRunTime = 60 * time.Second // the action itself, e.g. stopping a container
)

// statusWait is how long action_status waits for the admin's decision
// before answering "still pending". Change tools don't wait at all: some
// MCP clients give up on a call after 15 seconds.
var statusWait = 8 * time.Second

// actionPlan is a checked request: what will happen, in plain words, and
// the code that does it.
type actionPlan struct {
	Summary string
	Details map[string]any
	run     func(ctx context.Context) (map[string]any, error)
	// runSel, instead of run, takes the parts the admin ticked (nil: all),
	// e.g. the groups and apps of a proposed setup.
	runSel func(ctx context.Context, sel []string) (map[string]any, error)
}

type pendingAction struct {
	ID          string         `json:"id"`
	Tool        string         `json:"tool"`
	Summary     string         `json:"summary"`
	Details     map[string]any `json:"details,omitempty"`
	Destructive bool           `json:"destructive,omitempty"`
	Token       string         `json:"token"` // the name of the token that asked
	TokenID     int64          `json:"-"`     // for logs (names stay out of them)
	Created     time.Time      `json:"created"`
	Expires     time.Time      `json:"expires"`
	// Status: pending, running, done, failed, rejected or expired
	Status  string         `json:"status"`
	Result  map[string]any `json:"result,omitempty"`
	Error   string         `json:"error,omitempty"`
	Decided *time.Time     `json:"decided,omitempty"`
	// Selectable: the admin may approve only some parts (Details.items)
	Selectable bool `json:"selectable,omitempty"`

	run    func(ctx context.Context) (map[string]any, error)
	runSel func(ctx context.Context, sel []string) (map[string]any, error)
	done   chan struct{} // closed once it is decided and, if approved, has run
}

type actionQueue struct {
	mu    sync.Mutex
	items []*pendingAction // oldest first
}

var errTooMany = errors.New("too many requests are waiting for approval in CasaDash; ask the user to approve or reject them first")

func newActionID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// prune expires undecided requests and forgets old outcomes. Call with mu held.
func (q *actionQueue) prune(now time.Time) {
	kept := q.items[:0]
	for _, a := range q.items {
		if a.Status == "pending" && now.After(a.Expires) {
			a.Status, a.Error = "expired", "nobody approved it in time"
			a.Decided = &now
			close(a.done)
		}
		if a.Decided != nil && now.Sub(*a.Decided) > keepFinished {
			continue
		}
		kept = append(kept, a)
	}
	for i := len(kept); i < len(q.items); i++ {
		q.items[i] = nil
	}
	q.items = kept
	if over := len(q.items) - maxKept; over > 0 {
		q.items = q.items[over:]
	}
}

func (q *actionQueue) add(a *pendingAction) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	now := time.Now()
	q.prune(now)
	n := 0
	for _, x := range q.items {
		if x.Status == "pending" {
			n++
		}
	}
	if n >= maxPending {
		return errTooMany
	}
	a.ID, a.Status, a.Created, a.Expires = newActionID(), "pending", now, now.Add(actionTTL)
	a.done = make(chan struct{})
	q.items = append(q.items, a)
	return nil
}

// find returns the request (live, so read it under mu or after done).
func (q *actionQueue) find(id string) *pendingAction {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.prune(time.Now())
	for _, a := range q.items {
		if a.ID == id {
			return a
		}
	}
	return nil
}

// snapshot copies a request under mu.
func (q *actionQueue) snapshot(a *pendingAction) pendingAction {
	q.mu.Lock()
	defer q.mu.Unlock()
	return *a
}

// pending lists the requests waiting for the admin, oldest first.
func (q *actionQueue) pending() []pendingAction {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.prune(time.Now())
	out := []pendingAction{}
	for _, a := range q.items {
		if a.Status == "pending" {
			out = append(out, *a)
		}
	}
	return out
}

var errNotPending = errors.New("this request is no longer waiting (it was decided or it expired)")

// decide approves (and runs) or rejects a pending request.
func (q *actionQueue) decide(id string, approve bool, sel []string) (pendingAction, error) {
	a := q.find(id)
	if a == nil {
		return pendingAction{}, errNotFound
	}
	q.mu.Lock()
	if a.Status != "pending" {
		q.mu.Unlock()
		return pendingAction{}, errNotPending
	}
	now := time.Now()
	a.Decided = &now
	if !approve {
		a.Status = "rejected"
		close(a.done)
		out := *a
		q.mu.Unlock()
		return out, nil
	}
	a.Status = "running"
	q.mu.Unlock()
	q.execute(a, sel)
	return q.snapshot(a), nil
}

// execute runs an approved request (sel: the parts ticked, nil for all)
// and records the outcome.
func (q *actionQueue) execute(a *pendingAction, sel []string) {
	ctx, cancel := context.WithTimeout(context.Background(), actionRunTime)
	defer cancel()
	var res map[string]any
	var err error
	if a.runSel != nil {
		res, err = a.runSel(ctx, sel)
	} else {
		res, err = a.run(ctx)
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if err != nil {
		a.Status, a.Error = "failed", err.Error()
	} else {
		a.Status, a.Result = "done", res
	}
	close(a.done)
}

var errNotFound = errors.New("no such request")

// ---------- admin API ----------

func (s *Server) handleActionList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.actions.pending())
}

func (s *Server) handleActionDecide(w http.ResponseWriter, r *http.Request) {
	approve := r.PathValue("decision") == "approve"
	if !approve && r.PathValue("decision") != "reject" {
		httpErr(w, http.StatusNotFound, "not found")
		return
	}
	// optional body: {"select": [...]} for requests approved in parts
	var body struct {
		Select []string `json:"select"`
	}
	if err := readJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
		httpErr(w, http.StatusBadRequest, "bad request")
		return
	}
	if len(body.Select) > 1000 {
		httpErr(w, http.StatusBadRequest, "too many parts selected")
		return
	}
	if approve {
		// both the token's user and the approver must be allowed to do it
		if code, msg := s.mayApprove(r, r.PathValue("id")); code != 0 {
			httpErr(w, code, msg)
			return
		}
	}
	a, err := s.actions.decide(r.PathValue("id"), approve, body.Select)
	switch {
	case errors.Is(err, errNotFound):
		httpErr(w, http.StatusNotFound, "This request is gone: it expired or CasaDash restarted.")
		return
	case err != nil:
		httpErr(w, http.StatusConflict, err.Error())
		return
	}
	log.Printf("mcp: request %s (%s) from token #%d: %s", a.ID, a.Tool, a.TokenID, a.Status)
	s.settleRequests(r.Context()) // the bell's entry for it
	writeJSON(w, http.StatusOK, a)
}

// ---------- the MCP side ----------

// actionAnswer is what the AI gets back about a request.
func actionAnswer(a pendingAction) (map[string]any, bool) {
	out := map[string]any{"request": a.ID, "status": a.Status, "summary": a.Summary}
	switch a.Status {
	case "pending":
		out["note"] = "Waiting for the user to approve this in CasaDash (a card on the dashboard). " +
			"Tell them, then call action_status with this request id to see the outcome (it waits a few seconds each time). " +
			"It expires at " + a.Expires.Format(time.RFC3339) + "."
	case "done":
		out["result"] = a.Result
	case "failed", "expired":
		out["error"] = a.Error
	case "rejected":
		out["note"] = "The user rejected this request. Don't ask again unless they say so."
	}
	return out, a.Status == "failed" || a.Status == "expired"
}

// requestAction files a planned action and waits a while for the admin.
// Direct tokens run it at once.
func (s *Server) requestAction(ctx context.Context, t *mcpTool, tok store.APIToken, p *actionPlan) (map[string]any, bool) {
	p = s.trackPlan(t, tok, p)
	a := &pendingAction{Tool: t.Name, Summary: clip(p.Summary, 300), Details: p.Details, Destructive: t.Destructive, Token: tok.Name, TokenID: tok.ID,
		run: p.run, runSel: p.runSel, Selectable: p.runSel != nil}
	if tok.Has(store.ScopeDirect) && !t.Approve {
		now := time.Now()
		a.ID, a.Status, a.Created, a.Decided, a.done = newActionID(), "running", now, &now, make(chan struct{})
		var lastID int64 // the history entry it makes, for the bell's Undo
		if h, err := s.store.History(ctx, 0, 1); err == nil && len(h) > 0 {
			lastID = h[0].ID
		}
		log.Printf("mcp: token #%d ran %s without approval (direct token)", tok.ID, t.Name)
		var q actionQueue
		q.execute(a, nil)
		out, isErr := actionAnswer(*a)
		out["note"] = "Done without approval in CasaDash (this token is allowed to)."
		if isErr {
			delete(out, "note")
		} else if t.Name != "scan_network" {
			var data json.RawMessage
			if h, err := s.store.History(ctx, 0, 1); err == nil && len(h) > 0 && h[0].ID > lastID && h[0].Source == "mcp" && h[0].Actor == tok.Name && h[0].Undoable {
				data, _ = json.Marshal(map[string]any{"history": h[0].ID})
			}
			s.notify(ctx, store.Notification{Source: "ai", Severity: store.SevNotice, Subject: fmt.Sprintf("token:%d", tok.ID), Kind: "ai-change",
				Title: tok.Name + " changed the dashboard without asking", Data: data,
				Body: a.Summary + ". Undo it here or in Settings → History if you didn't want it.", Link: "history"})
		}
		return out, isErr
	}
	if err := s.actions.add(a); err != nil {
		return map[string]any{"error": err.Error()}, true
	}
	log.Printf("mcp: token #%d asks for %s (request %s), waiting for approval", tok.ID, t.Name, a.ID)
	data, _ := json.Marshal(map[string]any{"action": a.ID, "selectable": a.Selectable, "destructive": a.Destructive})
	s.notify(ctx, store.Notification{Source: "actions", Severity: store.SevNotice, State: store.StateOpen, Subject: "action:" + a.ID, Kind: "request",
		Title: tok.Name + " asks for your approval", Data: data, Body: a.Summary, Link: "actions", Key: "action:" + a.ID})
	return actionAnswer(s.actions.snapshot(a))
}

// waitAction waits up to statusWait for a decision.
func (s *Server) waitAction(ctx context.Context, a *pendingAction) (map[string]any, bool) {
	timer := time.NewTimer(statusWait)
	defer timer.Stop()
	select {
	case <-a.done:
	case <-timer.C:
	case <-ctx.Done():
	}
	return actionAnswer(s.actions.snapshot(a))
}

// mayApprove: the request's tool is within the rights of the token's user
// (as they are now) and of the admin approving it.
func (s *Server) mayApprove(r *http.Request, id string) (int, string) {
	var tool string
	var tokenID int64
	if a := s.actions.find(id); a != nil {
		snap := s.actions.snapshot(a)
		tool, tokenID = snap.Tool, snap.TokenID
	}
	if tool == "" {
		return 0, "" // decide answers for requests that are gone
	}
	perm := mcpToolPerm(tool)
	if me, ok := userFrom(r.Context()); ok && !me.can(perm) {
		return http.StatusForbidden, "you aren't allowed to do this yourself, so you can't approve it"
	}
	toks, _ := s.store.Tokens(r.Context())
	for _, t := range toks {
		if t.ID == tokenID {
			if who, ok := s.tokenUser(r.Context(), t); ok && who.can(perm) {
				return 0, ""
			}
		}
	}
	return http.StatusForbidden, "the token's user isn't allowed to do this (any more); reject it"
}
