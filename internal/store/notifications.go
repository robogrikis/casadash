package store

// Notifications for the bell in the header (admin only).

import (
	"context"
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

type Notification struct {
	ID     int64     `json:"id"`
	At     time.Time `json:"at"`
	Source string    `json:"source"` // health, actions, ai, detected, tokens, releases
	Level  string    `json:"level"`  // info, warn, ok
	Title  string    `json:"title"`
	Body   string    `json:"body,omitempty"`
	Link   string    `json:"link,omitempty"` // history:12, actions, detected, settings:about, ...
	Key    string    `json:"-"`              // the same key isn't notified twice within a day
	Read   bool      `json:"read"`
}

// AddNotification stores n unless one with the same key came in the last
// day; it reports whether it was stored.
func (s *Store) AddNotification(ctx context.Context, n Notification) (Notification, bool, error) {
	if n.At.IsZero() {
		n.At = time.Now().UTC()
	}
	if n.Key != "" {
		var c int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM notifications WHERE key=? AND at>?`, n.Key, n.At.Add(-24*time.Hour).Unix()).Scan(&c); err != nil {
			return n, false, err
		}
		if c > 0 {
			return n, false, nil
		}
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO notifications(at, source, level, title, body, link, key) VALUES(?,?,?,?,?,?,?)`,
		n.At.Unix(), n.Source, n.Level, n.Title, n.Body, n.Link, n.Key)
	if err != nil {
		return n, false, err
	}
	n.ID, _ = res.LastInsertId()
	// keep the last 200, and nothing older than 30 days
	_, _ = s.db.ExecContext(ctx, `DELETE FROM notifications WHERE at<? OR id NOT IN (SELECT id FROM notifications ORDER BY id DESC LIMIT 200)`,
		time.Now().Add(-30*24*time.Hour).Unix())
	return n, true, nil
}

// Notifications lists the newest first, with the number unread.
func (s *Store) Notifications(ctx context.Context, limit int) ([]Notification, int, error) {
	var unread int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM notifications WHERE read=0`).Scan(&unread); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, at, source, level, title, body, link, key, read FROM notifications ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Notification{}
	for rows.Next() {
		var n Notification
		var at int64
		if err := rows.Scan(&n.ID, &at, &n.Source, &n.Level, &n.Title, &n.Body, &n.Link, &n.Key, &n.Read); err != nil {
			return nil, 0, err
		}
		n.At = time.Unix(at, 0).UTC()
		out = append(out, n)
	}
	return out, unread, rows.Err()
}

// UnreadNotifications counts unread notifications.
func (s *Store) UnreadNotifications(ctx context.Context) int {
	var n int
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM notifications WHERE read=0`).Scan(&n)
	return n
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

func (s *Store) ClearNotifications(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM notifications`)
	return err
}
