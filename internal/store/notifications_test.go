package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

// TestNotificationsMigration: a database from 0.20 (no event columns)
// keeps its notifications: old ones become news with a severity, reports
// not read yet stay open, read ones are done.
func TestNotificationsMigration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-time.Hour).Unix()
	if _, err := old.Exec(`CREATE TABLE notifications (id INTEGER PRIMARY KEY AUTOINCREMENT, at INTEGER NOT NULL, source TEXT NOT NULL,
		level TEXT NOT NULL DEFAULT 'info', title TEXT NOT NULL, body TEXT NOT NULL DEFAULT '', link TEXT NOT NULL DEFAULT '',
		key TEXT NOT NULL DEFAULT '', read INTEGER NOT NULL DEFAULT 0);
		INSERT INTO notifications(at, source, level, title, link) VALUES(?, 'health', 'warn', 'Jellyfin is down', 'app:4');
		INSERT INTO notifications(at, source, level, title, link) VALUES(?, 'health', 'ok', 'Jellyfin is back up', 'app:4');
		INSERT INTO notifications(at, source, level, title, key) VALUES(?, 'releases', 'info', 'CasaDash v0.20.0 is out', 'release:v0.20.0');
		INSERT INTO notifications(at, source, level, title, read) VALUES(?, 'reports', 'warn', 'Problem reported by kid', 0);
		INSERT INTO notifications(at, source, level, title, read) VALUES(?, 'reports', 'warn', 'Problem reported by ann', 1);`,
		at, at+1, at+2, at+3, at+4); err != nil {
		t.Fatal(err)
	}
	old.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	l, c, err := s.Notifications(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(l) != 5 || c.Open != 1 || c.Problems != 1 || c.Unread != 4 {
		t.Fatalf("after migration: %+v %+v", c, l)
	}
	want := map[string][3]string{ // title: severity, state, subject
		"Problem reported by kid": {SevProblem, StateOpen, ""},
		"Problem reported by ann": {SevProblem, StateDone, ""},
		"Jellyfin is down":        {SevProblem, StateInfo, "app:4"},
		"Jellyfin is back up":     {SevOK, StateInfo, "app:4"},
		"CasaDash v0.20.0 is out": {SevNotice, StateInfo, ""},
	}
	if l[0].Title != "Problem reported by kid" {
		t.Fatalf("open entry not first: %+v", l)
	}
	for _, n := range l {
		w := want[n.Title]
		if n.Severity != w[0] || n.State != w[1] || n.Subject != w[2] || n.Count != 1 || n.LastAt.Unix() != n.At.Unix() {
			t.Errorf("%s: %+v", n.Title, n)
		}
	}
	// the old key still counts: the release isn't notified again
	if _, out, _ := s.AddNotification(ctx, Notification{Source: "releases", Title: "again", Key: "release:v0.20.0"}); out != Skipped {
		t.Fatalf("old key notified again: %v", out)
	}
	// a new down event about the same app is a new entry (old ones are news)
	if _, out, _ := s.AddNotification(ctx, Notification{Source: "health", State: StateOpen, Subject: "app:4", Kind: "down", Title: "Jellyfin is down"}); out != Added {
		t.Fatalf("new down: %v", out)
	}
	s.Close()
	// opening it again changes nothing
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if l2, _, _ := s.Notifications(ctx, 10); len(l2) != 6 || l2[1].State != StateOpen {
		t.Fatalf("second open: %+v", l2)
	}
}

// TestNotificationsGroupingAndRetention: repeats of an open event count up;
// one resolved within a day opens again; keys are notified once; open
// entries survive the 1000 / 90 days limit.
func TestNotificationsGroupingAndRetention(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "n.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	down := Notification{Source: "health", Severity: SevProblem, State: StateOpen, Subject: "app:1", Kind: "down", Title: "Sonarr is down"}
	a, out, _ := s.AddNotification(ctx, down)
	if out != Added {
		t.Fatal(out)
	}
	b, out, _ := s.AddNotification(ctx, down)
	if out != Repeated || b.ID != a.ID || b.Count != 2 {
		t.Fatalf("repeat: %v %+v", out, b)
	}
	// another kind about the same subject is its own entry
	if f, out, _ := s.AddNotification(ctx, Notification{Source: "health", State: StateOpen, Subject: "app:1", Kind: "flapping", Title: "x"}); out != Added || f.ID == a.ID {
		t.Fatalf("other kind: %v", out)
	}
	r, ok, err := s.CloseNotification(ctx, "app:1", "down", StateResolved, "Sonarr is back up", "Down for a minute.", time.Now())
	if err != nil || !ok || r.State != StateResolved || r.Severity != SevOK || r.Level != "ok" || r.ResolvedAt == nil {
		t.Fatalf("resolve: %v %v %+v", ok, err, r)
	}
	if _, ok, _ := s.CloseNotification(ctx, "app:1", "down", StateResolved, "", "", time.Now()); ok {
		t.Fatal("resolved twice")
	}
	c, out, _ := s.AddNotification(ctx, down)
	if out != Reopened || c.ID != a.ID || c.Count != 3 || c.Title != "Sonarr is down" {
		t.Fatalf("reopen: %v %+v", out, c)
	}
	// resolved more than a day ago: a new entry
	_, _, _ = s.CloseNotification(ctx, "app:1", "down", StateResolved, "", "", time.Now().Add(-25*time.Hour))
	if d, out, _ := s.AddNotification(ctx, down); out != Added || d.ID == a.ID {
		t.Fatalf("old resolved reopened: %v", out)
	}
	// marked done: not reopened
	cur, _, _ := s.OpenNotification(ctx, "app:1", "down")
	if ok, _ := s.MarkNotificationDone(ctx, cur.ID); !ok {
		t.Fatal("done")
	}
	if e, out, _ := s.AddNotification(ctx, down); out != Added || e.ID == cur.ID {
		t.Fatalf("done reopened: %v", out)
	}

	// retention: open entries stay, the rest is cut to 1000 and 90 days
	old := time.Now().Add(-100 * 24 * time.Hour)
	if _, _, err := s.AddNotification(ctx, Notification{Source: "reports", State: StateOpen, Kind: "report", Title: "old open report", At: old}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AddNotification(ctx, Notification{Source: "releases", Title: "old news", At: old}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1005; i++ {
		if _, _, err := s.AddNotification(ctx, Notification{Source: "detected", Title: "news"}); err != nil {
			t.Fatal(err)
		}
	}
	var total, oldNews, oldOpen int
	_ = s.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(title='old news'),0), COALESCE(SUM(title='old open report'),0) FROM notifications`).Scan(&total, &oldNews, &oldOpen)
	if oldNews != 0 || oldOpen != 1 || total > notifyKeep+3 {
		t.Fatalf("retention: total %d, old news %d, old open %d", total, oldNews, oldOpen)
	}
	// clearing keeps open entries
	if err := s.ClearNotifications(ctx); err != nil {
		t.Fatal(err)
	}
	l, cnt, _ := s.Notifications(ctx, 100)
	for _, n := range l {
		if n.State != StateOpen {
			t.Fatalf("cleared: %+v", n)
		}
	}
	if len(l) != cnt.Open || cnt.Open == 0 {
		t.Fatalf("counts: %+v %d", cnt, len(l))
	}
}
