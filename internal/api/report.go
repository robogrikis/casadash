package api

// Bug reports: a signed-in user writes a few lines from the dashboard, and
// they land in the admin's bell (notification source "reports") with the
// last log lines, passed through the diagnostics redactor so addresses and
// secrets stay out. A few per user per hour, and short.

import (
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/robogrikis/casadash/internal/store"
)

const (
	maxReport      = 1000 // characters
	reportsPerHour = 3
	reportLogLines = 20
)

type reportLimiter struct {
	mu   sync.Mutex
	sent map[int64][]time.Time
}

// allow: under the hourly limit for this user (and counts this one).
func (l *reportLimiter) allow(user int64, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sent == nil {
		l.sent = map[int64][]time.Time{}
	}
	keep := l.sent[user][:0]
	for _, t := range l.sent[user] {
		if now.Sub(t) < time.Hour {
			keep = append(keep, t)
		}
	}
	if len(keep) >= reportsPerHour {
		l.sent[user] = keep
		return false
	}
	l.sent[user] = append(keep, now)
	return true
}

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	me, _ := userFrom(r.Context())
	var b struct {
		Message string `json:"message"`
		Page    string `json:"page"`
	}
	if err := readJSON(r, &b); err != nil {
		httpErr(w, http.StatusBadRequest, "bad request")
		return
	}
	msg := strings.TrimSpace(b.Message)
	if msg == "" {
		httpErr(w, http.StatusBadRequest, "write what went wrong")
		return
	}
	if len([]rune(msg)) > maxReport {
		httpErr(w, http.StatusBadRequest, "keep it under 1000 characters")
		return
	}
	if !s.reports.allow(me.ID, time.Now()) {
		httpErr(w, http.StatusTooManyRequests, "that's enough reports for this hour; try again later")
		return
	}
	red := s.redactor(r)
	body := red.Clean(msg)
	if p := strings.TrimSpace(b.Page); p != "" {
		body += "\n\nPage: " + red.Clean(clip(p, 60))
	}
	if s.logs != nil {
		lines := s.logs.Lines()
		if len(lines) > reportLogLines {
			lines = lines[len(lines)-reportLogLines:]
		}
		if len(lines) > 0 {
			body += "\n\nRecent log:"
			for _, l := range lines {
				body += "\n" + red.Clean(l)
			}
		}
	}
	who := me.DisplayName
	if who == "" {
		who = me.Name
	}
	// open until an admin marks it done; never deleted while open
	n := store.Notification{Source: "reports", Severity: store.SevProblem, State: store.StateOpen, Kind: "report", Title: "Problem reported by " + who, Body: body}
	// notify() clips the body; the message comes first so it survives
	s.notify(r.Context(), n)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
