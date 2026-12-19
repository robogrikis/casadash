package store

// What each user marked as viewed in Releases widgets: per project (its
// source key) the version they saw. Per user, never shown to others or to
// visitors, not in backups (its own table) and removed with the user.

import (
	"context"
	"strings"
	"time"
)

const releaseSchema = `
CREATE TABLE IF NOT EXISTS release_views (
	user_id INTEGER NOT NULL,
	project TEXT NOT NULL,
	version TEXT NOT NULL,
	at INTEGER NOT NULL,
	PRIMARY KEY (user_id, project)
);
`

// ReleaseViews returns the versions the user marked as viewed, by project.
func (s *Store) ReleaseViews(ctx context.Context, userID int64) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT project, version FROM release_views WHERE user_id=?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var p, v string
		if err := rows.Scan(&p, &v); err != nil {
			return nil, err
		}
		out[p] = v
	}
	return out, rows.Err()
}

// MarkReleasesViewed records versions (by project) as viewed by the user.
func (s *Store) MarkReleasesViewed(ctx context.Context, userID int64, seen map[string]string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	for p, v := range seen {
		if p == "" || v == "" || len(p) > 400 || len(v) > 100 || strings.ContainsRune(p, 0) {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO release_views (user_id, project, version, at) VALUES (?, ?, ?, ?)
			ON CONFLICT (user_id, project) DO UPDATE SET version=excluded.version, at=excluded.at`, userID, p, v, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}
