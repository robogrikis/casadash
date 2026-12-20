package store

// Notifications for the bell in the header (admin only).
//
// A notification is an event with a state. Events about the same subject
// (an app, an AI request, a token, a report) are one entry: while it is
// open, a repeat counts up instead of adding a line, and an entry resolved
// within the last day opens again ("down, 3rd time today"). Problems
// resolve themselves (an app back up); people mark things done.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const notifySchema = `
CREATE TABLE IF NOT EXISTS notifications (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	at INTEGER NOT NULL,
	source TEXT NOT NULL,
	level TEXT NOT NULL DEFAULT 'info',
	title TEXT NOT NULL,
	body TEXT NOT NULL DEFAULT '',
	link TEXT NOT NULL DEFAULT '',
	key TEXT NOT NULL DEFAULT '',
	read INTEGER NOT NULL DEFAULT 0
);
`

// States of a notification.
const (
	StateOpen     = "open"     // a problem or a request that is still there
	StateResolved = "resolved" // it went away by itself (the app is back up)
	StateDone     = "done"     // someone marked it done, or it was decided
	StateInfo     = "info"     // just news (a release, a new app found)
)

// Severities, most important first.
const (
	SevCritical = "critical" // CasaDash itself in trouble (an update failed)
	SevProblem  = "problem"  // an app down, a token about to expire, a report
	SevNotice   = "notice"   // news and requests
	SevOK       = "ok"       // resolved, or went well
)

// Retention: open entries are never deleted by age or count.
const (
	notifyKeep    = 1000
	notifyKeepAge = 90 * 24 * time.Hour
	// reopenWithin: a resolved entry about the same subject comes back
	// (counting up) instead of a new line when it happens again within this.
	reopenWithin = 24 * time.Hour
)

type Notification struct {
	ID     int64     `json:"id"`
	At     time.Time `json:"at"`     // first time
	Source string    `json:"source"` // health, actions, ai, detected, tokens, releases, projects, reports, update
	// Level is the old three-step scale (info, warn, ok), kept in step with
	// Severity for webhooks and older versions reading the table.
	Level    string `json:"level"`
	Severity string `json:"severity"`
	State    string `json:"state"`
	// Subject is what it is about (app:12, action:ab12, token:3); Kind the
	// event (down, flapping, request, expiry, ...). One open entry per pair.
	Subject    string     `json:"subject,omitempty"`
	Kind       string     `json:"kind,omitempty"`
	Count      int        `json:"count"`
	LastAt     time.Time  `json:"lastAt"`
	ResolvedAt *time.Time `json:"resolvedAt,omitempty"`
	Title      string     `json:"title"`
	Body       string     `json:"body,omitempty"`
	Link       string     `json:"link,omitempty"` // history:12, actions, detected, settings:about, ...
	// Data holds what the bell's buttons need (a request id, detected apps).
	// Admin only: never pushed.
	Data json.RawMessage `json:"data,omitempty"`
	Key  string          `json:"-"` // a key is notified only once (while kept)
	Read bool            `json:"read"`
}

// Outcome of adding a notification.
type Outcome int

const (
	Skipped  Outcome = iota // the key was seen before
	Added                   // a new entry
	Repeated                // an open entry counted up
	Reopened                // a resolved entry about the same subject opened again
)

// LevelFor maps a severity to the old level.
func LevelFor(sev string) string {
	switch sev {
	case SevCritical, SevProblem:
		return "warn"
	case SevOK:
		return "ok"
	}
	return "info"
}

// migrateNotifications adds the event columns and fills them in for
// entries from before (0.20 and older): they become news, except reports
// not read yet, which stay open until someone marks them done.
func migrateNotifications(db *sql.DB) error {
	added := false
	for _, c := range []struct{ col, decl string }{
		{"subject", "TEXT NOT NULL DEFAULT ''"},
		{"kind", "TEXT NOT NULL DEFAULT ''"},
		{"state", "TEXT NOT NULL DEFAULT 'info'"},
		{"severity", "TEXT NOT NULL DEFAULT ''"},
		{"count", "INTEGER NOT NULL DEFAULT 1"},
		{"last_at", "INTEGER NOT NULL DEFAULT 0"},
		{"resolved_at", "INTEGER NOT NULL DEFAULT 0"},
		{"snoozed_until", "INTEGER NOT NULL DEFAULT 0"},
		{"data", "TEXT NOT NULL DEFAULT ''"},
	} {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('notifications') WHERE name=?`, c.col).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			if _, err := db.Exec(`ALTER TABLE notifications ADD COLUMN ` + c.col + ` ` + c.decl); err != nil {
				return fmt.Errorf("add column notifications.%s: %w", c.col, err)
			}
			added = true
		}
	}
	if added {
		if _, err := db.Exec(`UPDATE notifications SET
			severity = CASE level WHEN 'warn' THEN 'problem' WHEN 'ok' THEN 'ok' ELSE 'notice' END,
			last_at = at,
			subject = CASE WHEN link LIKE 'app:%' THEN link ELSE '' END,
			kind = CASE source WHEN 'reports' THEN 'report' ELSE '' END,
			state = CASE WHEN source='reports' AND read=0 THEN 'open' WHEN source='reports' THEN 'done' ELSE 'info' END
			WHERE severity=''`); err != nil {
			return fmt.Errorf("notifications: %w", err)
		}
	}
	_, err := db.Exec(`CREATE INDEX IF NOT EXISTS notifications_subject ON notifications(subject, kind, state)`)
	return err
}

const notifyCols = `id, at, source, level, severity, state, subject, kind, count, last_at, resolved_at, title, body, link, data, key, read`

func scanNotification(sc interface{ Scan(...any) error }) (Notification, error) {
	var n Notification
	var at, last, res int64
	var data string
	if err := sc.Scan(&n.ID, &at, &n.Source, &n.Level, &n.Severity, &n.State, &n.Subject, &n.Kind, &n.Count, &last, &res,
		&n.Title, &n.Body, &n.Link, &data, &n.Key, &n.Read); err != nil {
		return n, err
	}
	n.At, n.LastAt = time.Unix(at, 0).UTC(), time.Unix(last, 0).UTC()
	if last == 0 {
		n.LastAt = n.At
	}
	if res > 0 {
		t := time.Unix(res, 0).UTC()
		n.ResolvedAt = &t
	}
	if data != "" {
		n.Data = json.RawMessage(data)
	}
	return n, nil
}

func (n *Notification) fill() {
	if n.At.IsZero() {
		n.At = time.Now().UTC()
	}
	if n.Severity == "" {
		switch n.Level {
		case "warn":
			n.Severity = SevProblem
		case "ok":
			n.Severity = SevOK
		default:
			n.Severity = SevNotice
		}
	}
	n.Level = LevelFor(n.Severity)
	if n.State == "" {
		n.State = StateInfo
	}
	if n.Count < 1 {
		n.Count = 1
	}
	n.LastAt = n.At
}

// AddNotification stores n. A key already stored is skipped. An open
// event (Subject and Kind set, State open) counts up the open entry about
// the same subject, or opens again one resolved within a day.
func (s *Store) AddNotification(ctx context.Context, n Notification) (Notification, Outcome, error) {
	n.fill()
	if n.Key != "" {
		var c int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM notifications WHERE key=?`, n.Key).Scan(&c); err != nil {
			return n, Skipped, err
		}
		if c > 0 {
			return n, Skipped, nil
		}
	}
	if n.Subject != "" && n.Kind != "" && n.State == StateOpen {
		prev, err := scanNotification(s.db.QueryRowContext(ctx, `SELECT `+notifyCols+` FROM notifications
			WHERE subject=? AND kind=? AND (state='open' OR (state='resolved' AND resolved_at>?)) ORDER BY id DESC LIMIT 1`,
			n.Subject, n.Kind, n.At.Add(-reopenWithin).Unix()))
		switch {
		case err == nil:
			out := Repeated
			read := prev.Read
			if prev.State == StateResolved {
				out, read = Reopened, false
			}
			if _, err := s.db.ExecContext(ctx, `UPDATE notifications SET state='open', count=count+?, last_at=?, resolved_at=0,
				severity=?, level=?, title=?, body=?, link=?, data=?, read=? WHERE id=?`,
				n.Count, n.At.Unix(), n.Severity, n.Level, n.Title, n.Body, n.Link, string(n.Data), read, prev.ID); err != nil {
				return n, Skipped, err
			}
			n.ID, n.At, n.Count, n.ResolvedAt, n.Read = prev.ID, prev.At, prev.Count+n.Count, nil, read
			return n, out, nil
		case !errors.Is(err, sql.ErrNoRows):
			return n, Skipped, err
		}
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO notifications(at, source, level, severity, state, subject, kind, count, last_at, title, body, link, data, key)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		n.At.Unix(), n.Source, n.Level, n.Severity, n.State, n.Subject, n.Kind, n.Count, n.At.Unix(), n.Title, n.Body, n.Link, string(n.Data), n.Key)
	if err != nil {
		return n, Skipped, err
	}
	n.ID, _ = res.LastInsertId()
	s.pruneNotifications(ctx, n.At)
	return n, Added, nil
}

// pruneNotifications keeps the newest notifyKeep and nothing older than
// notifyKeepAge, except open entries.
func (s *Store) pruneNotifications(ctx context.Context, now time.Time) {
	_, _ = s.db.ExecContext(ctx, `DELETE FROM notifications WHERE state!='open' AND (last_at<? OR id NOT IN
		(SELECT id FROM notifications ORDER BY last_at DESC, id DESC LIMIT ?))`, now.Add(-notifyKeepAge).Unix(), notifyKeep)
}

// OpenNotification finds the open entry about subject and kind.
func (s *Store) OpenNotification(ctx context.Context, subject, kind string) (Notification, bool, error) {
	n, err := scanNotification(s.db.QueryRowContext(ctx, `SELECT `+notifyCols+` FROM notifications
		WHERE subject=? AND kind=? AND state='open' ORDER BY id DESC LIMIT 1`, subject, kind))
	if errors.Is(err, sql.ErrNoRows) {
		return n, false, nil
	}
	return n, err == nil, err
}

// OpenNotifications lists the open entries of a source.
func (s *Store) OpenNotifications(ctx context.Context, source string) ([]Notification, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+notifyCols+` FROM notifications WHERE state='open' AND source=? ORDER BY id`, source)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Notification{}
	for rows.Next() {
		n, err := scanNotification(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// CloseNotification ends the open entry about subject and kind: state is
// resolved (it went away) or done (decided, or it no longer applies), with
// a new title and body when given. It reports the entry if there was one.
func (s *Store) CloseNotification(ctx context.Context, subject, kind, state, title, body string, at time.Time) (Notification, bool, error) {
	n, ok, err := s.OpenNotification(ctx, subject, kind)
	if !ok || err != nil {
		return n, false, err
	}
	if title != "" {
		n.Title = title
	}
	if body != "" {
		n.Body = body
	}
	n.State = state
	if state == StateResolved {
		n.Severity = SevOK
		n.ResolvedAt = &at
	}
	n.Level = LevelFor(n.Severity)
	res := int64(0)
	if n.ResolvedAt != nil {
		res = n.ResolvedAt.Unix()
	}
	r, err := s.db.ExecContext(ctx, `UPDATE notifications SET state=?, severity=?, level=?, title=?, body=?, resolved_at=? WHERE id=? AND state='open'`,
		n.State, n.Severity, n.Level, n.Title, n.Body, res, n.ID)
	if err != nil {
		return n, false, err
	}
	c, _ := r.RowsAffected()
	return n, c > 0, nil
}

// UpdateOpenNotification changes the text of an open entry without
// counting up (a token's "expires in 3 days" becoming "in 2 days").
func (s *Store) UpdateOpenNotification(ctx context.Context, id int64, severity, title, body string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE notifications SET severity=?, level=?, title=?, body=? WHERE id=? AND state='open'`,
		severity, LevelFor(severity), title, body, id)
	return err
}

// MarkNotificationDone marks one entry done (and read), whatever its
// state. It reports whether it exists.
func (s *Store) MarkNotificationDone(ctx context.Context, id int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE notifications SET state='done', read=1 WHERE id=?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// NotificationCounts: unread entries, open entries, and open ones that
// are problems (critical or problem).
type NotificationCounts struct {
	Unread   int `json:"unread"`
	Open     int `json:"open"`
	Problems int `json:"problems"`
}

func (s *Store) notificationCounts(ctx context.Context) (NotificationCounts, error) {
	var c NotificationCounts
	err := s.db.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(read=0), 0),
		COALESCE(SUM(state='open'), 0),
		COALESCE(SUM(state='open' AND severity IN ('critical','problem')), 0) FROM notifications`).Scan(&c.Unread, &c.Open, &c.Problems)
	return c, err
}

// Notifications lists open entries first (most important, then newest),
// then the rest newest first, with the counts.
func (s *Store) Notifications(ctx context.Context, limit int) ([]Notification, NotificationCounts, error) {
	c, err := s.notificationCounts(ctx)
	if err != nil {
		return nil, c, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+notifyCols+` FROM notifications ORDER BY
		state='open' DESC,
		CASE WHEN state='open' THEN CASE severity WHEN 'critical' THEN 0 WHEN 'problem' THEN 1 ELSE 2 END ELSE 0 END,
		last_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, c, err
	}
	defer rows.Close()
	out := []Notification{}
	for rows.Next() {
		n, err := scanNotification(rows)
		if err != nil {
			return nil, c, err
		}
		out = append(out, n)
	}
	return out, c, rows.Err()
}

// NotificationLog lists entries newest first (by their last time), for
// the log in Settings → Notifications: all, only open ones, or only
// problems (critical or problem, any state). more says whether there are
// older ones.
func (s *Store) NotificationLog(ctx context.Context, filter string, offset, limit int) ([]Notification, bool, error) {
	where := "1"
	switch filter {
	case "open":
		where = "state='open'"
	case "problems":
		// app outages stay problems after they resolved
		where = "(severity IN ('critical','problem') OR kind IN ('down','flapping'))"
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+notifyCols+` FROM notifications WHERE `+where+`
		ORDER BY last_at DESC, id DESC LIMIT ? OFFSET ?`, limit+1, offset)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := []Notification{}
	for rows.Next() {
		n, err := scanNotification(rows)
		if err != nil {
			return nil, false, err
		}
		out = append(out, n)
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	return out, more, rows.Err()
}

// UnreadNotifications counts unread notifications.
func (s *Store) UnreadNotifications(ctx context.Context) int {
	c, _ := s.notificationCounts(ctx)
	return c.Unread
}

// MarkNotificationsRead marks the given ones read (none given: all).
func (s *Store) MarkNotificationsRead(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		_, err := s.db.ExecContext(ctx, `UPDATE notifications SET read=1`)
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `UPDATE notifications SET read=1 WHERE id=?`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ClearNotifications deletes everything except open entries: those go
// when they are resolved or marked done.
func (s *Store) ClearNotifications(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM notifications WHERE state!='open'`)
	return err
}
