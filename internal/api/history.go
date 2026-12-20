package api

// Change history and undo. Every change to the dashboard (pages, groups,
// apps, widgets placed in groups, plugin widgets, the appearance) is
// recorded as one set per "thing that happened": one request from the
// browser, one edit-mode session (the UI sends X-CasaDash-Batch), one
// approved MCP request, an import, an undo. Each set keeps what it touched
// before and after, so it can be undone; an undo that would overwrite a
// later change says so instead. Restore points are snapshots of the whole
// dashboard taken before risky changes and before the first change of a
// day. Secret plugin settings never go into either (they are stripped from
// snapshots), and neither is in backups.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/robogrikis/casadash/internal/plugins"
	"github.com/robogrikis/casadash/internal/store"
)

const (
	maxHistoryEntries   = 500
	maxRestorePoints    = 30
	keepRestorePoints   = 30 * 24 * time.Hour
	batchWindow         = 20 * time.Minute // one edit-mode session, until it pauses this long
	dailyRestorePointAt = 20 * time.Hour   // a new one if the last is older
)

// ---------- snapshots ----------

type appearanceState struct {
	Title      string     `json:"title"`
	Appearance Appearance `json:"appearance"`
}

// snapshot is the part of the dashboard history covers.
type snapshot struct {
	Pages      []store.Page    `json:"pages"`
	Groups     []store.Group   `json:"groups"` // without tiles
	Tiles      []store.Tile    `json:"tiles"`
	Appearance appearanceState `json:"appearance"`
	Widgets    []pluginWidget  `json:"widgets"` // no secrets, state or dismissals
	// Connections without their secrets
	Connections []connection `json:"connections,omitempty"`
}

func (s *Server) snapshot(ctx context.Context) (snapshot, error) {
	var sn snapshot
	var err error
	if sn.Pages, err = s.store.Pages(ctx); err != nil {
		return sn, fmt.Errorf("reading pages: %w", err)
	}
	if sn.Groups, err = s.store.Groups(ctx); err != nil {
		return sn, fmt.Errorf("reading groups: %w", err)
	}
	if sn.Tiles, err = s.store.Tiles(ctx); err != nil {
		return sn, fmt.Errorf("reading apps: %w", err)
	}
	st := s.loadSettings(ctx)
	sn.Appearance = appearanceState{Title: st.Title, Appearance: st.Appearance}
	ps := s.loadPlugins(ctx)
	for _, wd := range ps.Widgets {
		// with its connection's address and options (not its secrets), so
		// history from before the widget used a connection still matches
		sn.Widgets = append(sn.Widgets, historyWidget(s.manifestFor(ps, wd.Plugin), s.effectiveWidget(ps, wd)))
	}
	for _, c := range ps.Connections {
		sn.Connections = append(sn.Connections, publicConn(c))
	}
	return sn, nil
}

// historyWidget is a widget as history keeps it: without secret settings
// (all settings, if the plugin is gone and nobody knows which are secret),
// its run state or dismissed suggestions.
func historyWidget(m *plugins.Manifest, wd pluginWidget) pluginWidget {
	clean := map[string]any{}
	if m != nil {
		for k, v := range wd.Settings {
			if !m.Secret(k) {
				clean[k] = v
			}
		}
	}
	return pluginWidget{ID: wd.ID, Plugin: wd.Plugin, Title: wd.Title, Enabled: wd.Enabled, Private: wd.Private, Settings: clean, Connection: wd.Connection}
}

func mustRaw(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// entities splits a snapshot into keyed items: "page:1", "group:2",
// "tile:3", "widget:wabc", "widgets:order" and "appearance".
func (sn snapshot) entities() map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	for _, p := range sn.Pages {
		out["page:"+strconv.FormatInt(p.ID, 10)] = mustRaw(p)
	}
	for _, g := range sn.Groups {
		g.Tiles = nil
		out["group:"+strconv.FormatInt(g.ID, 10)] = mustRaw(g)
	}
	for _, t := range sn.Tiles {
		out["tile:"+strconv.FormatInt(t.ID, 10)] = mustRaw(t)
	}
	var order []string
	for _, wd := range sn.Widgets {
		out["widget:"+wd.ID] = mustRaw(wd)
		order = append(order, wd.ID)
	}
	if len(order) > 1 {
		out["widgets:order"] = mustRaw(order)
	}
	for _, c := range sn.Connections {
		out["connection:"+c.ID] = mustRaw(c)
	}
	out["appearance"] = mustRaw(sn.Appearance)
	return out
}

// change is one item a set touched; nil Before or After: it didn't exist.
type change struct {
	Key    string          `json:"key"`
	Before json.RawMessage `json:"before,omitempty"`
	After  json.RawMessage `json:"after,omitempty"`
}

func kindOf(key string) string {
	k, _, _ := strings.Cut(key, ":")
	return k
}

var kindRank = map[string]int{"page": 0, "group": 1, "tile": 2, "connection": 3, "widget": 4, "widgets": 5, "appearance": 6}

func sortChanges(ch []change) {
	sort.SliceStable(ch, func(i, j int) bool {
		ki, kj := kindRank[kindOf(ch[i].Key)], kindRank[kindOf(ch[j].Key)]
		if ki != kj {
			return ki < kj
		}
		return ch[i].Key < ch[j].Key
	})
}

func diff(before, after map[string]json.RawMessage) []change {
	var out []change
	for k, b := range before {
		if a, ok := after[k]; !ok || !bytes.Equal(a, b) {
			out = append(out, change{Key: k, Before: b, After: after[k]})
		}
	}
	for k, a := range after {
		if _, ok := before[k]; !ok {
			out = append(out, change{Key: k, After: a})
		}
	}
	sortChanges(out)
	return out
}

// merge adds later changes to a set: the first before, the last after;
// items that ended up as they were drop out.
func merge(first, later []change) []change {
	idx := map[string]int{}
	out := slices.Clone(first)
	for i, c := range out {
		idx[c.Key] = i
	}
	for _, c := range later {
		if i, ok := idx[c.Key]; ok {
			out[i].After = c.After
		} else {
			idx[c.Key] = len(out)
			out = append(out, c)
		}
	}
	out = slices.DeleteFunc(out, func(c change) bool { return bytes.Equal(c.Before, c.After) })
	sortChanges(out)
	return out
}

// ---------- plain words ----------

// names finds page and group names for summaries, from the changes and the
// dashboard as it is now.
type nameIdx struct{ pages, groups map[int64]string }

// onPage: ` on page "Name"`, to tell apart groups of the same name.
func (n nameIdx) onPage(id int64) string {
	if name := n.pages[id]; name != "" {
		return fmt.Sprintf(" on page %q", name)
	}
	return ""
}

func (s *Server) nameIndex(ctx context.Context, sets ...[]change) nameIdx {
	n := nameIdx{pages: map[int64]string{}, groups: map[int64]string{}}
	if pages, err := s.store.Pages(ctx); err == nil {
		for _, p := range pages {
			n.pages[p.ID] = p.Name
		}
	}
	if groups, err := s.store.Groups(ctx); err == nil {
		for _, g := range groups {
			n.groups[g.ID] = g.Name
		}
	}
	for _, set := range sets {
		for _, c := range set {
			for _, raw := range []json.RawMessage{c.Before, c.After} {
				if raw == nil {
					continue
				}
				switch kindOf(c.Key) {
				case "page":
					var p store.Page
					if json.Unmarshal(raw, &p) == nil && n.pages[p.ID] == "" {
						n.pages[p.ID] = p.Name
					}
				case "group":
					var g store.Group
					if json.Unmarshal(raw, &g) == nil && n.groups[g.ID] == "" {
						n.groups[g.ID] = g.Name
					}
				}
			}
		}
	}
	return n
}

// phrase is one line of a description; cat and noun let many similar
// lines be counted ("added 5 apps").
type phrase struct{ text, cat, noun string }

// sameBut reports whether two items differ only in the given JSON fields.
func sameBut(a, b json.RawMessage, fields ...string) bool {
	var ma, mb map[string]any
	if json.Unmarshal(a, &ma) != nil || json.Unmarshal(b, &mb) != nil {
		return false
	}
	for _, f := range fields {
		delete(ma, f)
		delete(mb, f)
	}
	return bytes.Equal(mustRaw(ma), mustRaw(mb))
}

// changedFields lists the JSON fields that differ, in plain words.
func changedFields(a, b json.RawMessage, words map[string]string) []string {
	var ma, mb map[string]any
	_ = json.Unmarshal(a, &ma)
	_ = json.Unmarshal(b, &mb)
	var out []string
	keys := map[string]bool{}
	for k := range ma {
		keys[k] = true
	}
	for k := range mb {
		keys[k] = true
	}
	for _, k := range slices.Sorted(func(y func(string) bool) {
		for k := range keys {
			if !y(k) {
				return
			}
		}
	}) {
		if !bytes.Equal(mustRaw(ma[k]), mustRaw(mb[k])) {
			w, ok := words[k]
			if !ok {
				w = k
			}
			if w != "" && !slices.Contains(out, w) {
				out = append(out, w)
			}
		}
	}
	return out
}

var tileWords = map[string]string{"name": "name", "url": "link", "icon": "icon", "description": "description", "statusUrl": "health check address",
	"newTab": "new tab", "ping": "health check", "size": "size", "private": "visibility", "position": "", "groupId": "", "id": "", "widget": ""}
var lookWords = map[string]string{"title": "title"}

func (n nameIdx) phrases(ch []change) []phrase {
	var out []phrase
	add := func(text, cat, noun string) { out = append(out, phrase{text, cat, noun}) }
	for _, c := range ch {
		switch kindOf(c.Key) {
		case "page":
			var b, a store.Page
			_ = json.Unmarshal(c.Before, &b)
			_ = json.Unmarshal(c.After, &a)
			switch {
			case c.Before == nil && a.PhoneOf != 0:
				add(fmt.Sprintf("added a phone version of page %q", n.pages[a.PhoneOf]), "added", "page")
			case c.After == nil && b.PhoneOf != 0:
				add(fmt.Sprintf("removed the phone version %q", b.Name), "deleted", "page")
			case c.Before == nil:
				add(fmt.Sprintf("added page %q", a.Name), "added", "page")
			case c.After == nil:
				add(fmt.Sprintf("deleted page %q", b.Name), "deleted", "page")
			case sameBut(c.Before, c.After, "position"):
				add("reordered pages", "order", "")
			default:
				if a.Name != b.Name {
					add(fmt.Sprintf("renamed page %q to %q", b.Name, a.Name), "renamed", "page")
				}
				if a.Public != b.Public {
					add(fmt.Sprintf("made page %q %s", a.Name, map[bool]string{true: "public", false: "private"}[a.Public]), "changed", "page")
				}
				if a.Sidebar != b.Sidebar {
					add(fmt.Sprintf("%s the side column on page %q", map[bool]string{true: "showed", false: "hid"}[a.Sidebar], a.Name), "changed", "page")
				}
				if !sameBut(mustRaw(a.Arrange), mustRaw(b.Arrange)) {
					add(fmt.Sprintf("rearranged the phone version %q", a.Name), "order", "page")
				}
				if string(a.Look) != string(b.Look) {
					f := changedFields(b.Look, a.Look, lookNames)
					add(fmt.Sprintf("changed the look of page %q (%s)", a.Name, strings.Join(f, ", ")), "changed", "page")
				}
			}
		case "group":
			var b, a store.Group
			_ = json.Unmarshal(c.Before, &b)
			_ = json.Unmarshal(c.After, &a)
			switch {
			case c.Before == nil:
				add(fmt.Sprintf("added group %q to page %q", a.Name, n.pages[a.PageID]), "added", "group")
			case c.After == nil:
				add(fmt.Sprintf("deleted group %q%s", b.Name, n.onPage(b.PageID)), "deleted", "group")
			case sameBut(c.Before, c.After, "position"):
				add("reordered groups", "order", "")
			default:
				if a.Name != b.Name {
					add(fmt.Sprintf("renamed group %q to %q%s", b.Name, a.Name, n.onPage(a.PageID)), "renamed", "group")
				}
				if a.PageID != b.PageID {
					add(fmt.Sprintf("moved group %q to page %q", a.Name, n.pages[a.PageID]), "moved", "group")
				}
				if a.Layout != b.Layout {
					add(fmt.Sprintf("showed group %q%s as %s", a.Name, n.onPage(a.PageID), layoutWord(a.Layout)), "changed", "group")
				}
			}
		case "tile":
			var b, a store.Tile
			_ = json.Unmarshal(c.Before, &b)
			_ = json.Unmarshal(c.After, &a)
			t := a
			if c.After == nil {
				t = b
			}
			if t.Widget != "" {
				switch {
				case c.Before == nil:
					add(fmt.Sprintf("placed a widget in group %q", n.groups[a.GroupID]), "placed", "widget")
				case c.After == nil:
					add("moved a widget back to the side column", "unplaced", "widget")
				case sameBut(c.Before, c.After, "position"):
					add(fmt.Sprintf("reordered group %q", n.groups[a.GroupID]), "order", "")
				default:
					add("moved or resized a widget", "changed", "widget")
				}
				continue
			}
			switch {
			case c.Before == nil:
				add(fmt.Sprintf("added app %q to group %q", a.Name, n.groups[a.GroupID]), "added", "app")
			case c.After == nil:
				add(fmt.Sprintf("removed app %q from group %q", b.Name, n.groups[b.GroupID]), "removed", "app")
			case sameBut(c.Before, c.After, "position"):
				add(fmt.Sprintf("reordered group %q", n.groups[a.GroupID]), "order", "")
			default:
				if a.GroupID != b.GroupID {
					add(fmt.Sprintf("moved app %q to group %q", a.Name, n.groups[a.GroupID]), "moved", "app")
				}
				if f := changedFields(c.Before, c.After, tileWords); len(f) > 0 {
					add(fmt.Sprintf("changed app %q (%s)", a.Name, strings.Join(f, ", ")), "changed", "app")
				}
			}
		case "widget":
			var b, a pluginWidget
			_ = json.Unmarshal(c.Before, &b)
			_ = json.Unmarshal(c.After, &a)
			name := func(w pluginWidget) string {
				if w.Title != "" {
					return w.Title
				}
				return w.Plugin
			}
			switch {
			case c.Before == nil:
				add(fmt.Sprintf("added widget %q", name(a)), "added", "widget")
			case c.After == nil:
				add(fmt.Sprintf("removed widget %q", name(b)), "removed", "widget")
			case a.Enabled != b.Enabled && sameBut(c.Before, c.After, "enabled"):
				add(fmt.Sprintf("%s widget %q", map[bool]string{true: "showed", false: "hid"}[a.Enabled], name(a)), "changed", "widget")
			default:
				add(fmt.Sprintf("changed widget %q", name(a)), "changed", "widget")
			}
		case "connection":
			var b, a connection
			_ = json.Unmarshal(c.Before, &b)
			_ = json.Unmarshal(c.After, &a)
			switch {
			case c.Before == nil:
				add(fmt.Sprintf("added connection %q", a.Name), "added", "connection")
			case c.After == nil:
				add(fmt.Sprintf("removed connection %q", b.Name), "removed", "connection")
			default:
				add(fmt.Sprintf("changed connection %q", a.Name), "changed", "connection")
			}
		case "widgets":
			add("reordered the side column", "order", "")
		case "appearance":
			var b, a appearanceState
			_ = json.Unmarshal(c.Before, &b)
			_ = json.Unmarshal(c.After, &a)
			f := changedFields(mustRaw(b.Appearance), mustRaw(a.Appearance), map[string]string{"tileSize": "tile size", "showGreeting": "greeting",
				"timeZone": "time zone", "timeFormat": "time format", "dateFormat": "date format", "dateCustom": "date format", "videoPaused": "video",
				"fallback": "wallpaper", "brand": "logo", "tileCss": "tile style"})
			if a.Title != b.Title {
				f = append([]string{"title"}, f...)
			}
			add("changed the appearance ("+strings.Join(f, ", ")+")", "changed", "appearance")
		}
	}
	// the same line once ("reordered groups" for every group)
	seen := map[string]bool{}
	return slices.DeleteFunc(out, func(p phrase) bool {
		if seen[p.text] {
			return true
		}
		seen[p.text] = true
		return false
	})
}

// describe sums a set up in one line.
func describe(ps []phrase) string {
	if len(ps) == 0 {
		return "no visible change"
	}
	if len(ps) <= 3 {
		var t []string
		for _, p := range ps {
			t = append(t, p.text)
		}
		return capitalize(strings.Join(t, "; "))
	}
	type key struct{ cat, noun string }
	count := map[key]int{}
	var order []key
	for _, p := range ps {
		k := key{p.cat, p.noun}
		if count[k] == 0 {
			order = append(order, k)
		}
		count[k]++
	}
	var t []string
	for _, k := range order {
		switch {
		case k.cat == "order":
			t = append(t, "changed the order")
		case k.noun == "appearance":
			t = append(t, "changed the appearance")
		case count[k] == 1:
			t = append(t, k.cat+" 1 "+k.noun)
		default:
			t = append(t, fmt.Sprintf("%s %d %ss", k.cat, count[k], k.noun))
		}
	}
	return capitalize(strings.Join(slices.Compact(t), ", "))
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// ---------- recording ----------

// historyDays is how long entries are kept.
func (s *Server) historyDays(ctx context.Context) int {
	if d := s.loadSettings(ctx).History.Days; d > 0 {
		return d
	}
	return 90
}

// record saves the changes between two snapshots as one set (or adds them
// to the open batch). It returns the entry, or ID 0 if nothing changed.
func (s *Server) record(ctx context.Context, actor, source, batch, summary string, before, after snapshot, undoes int64) (store.HistoryEntry, error) {
	ch := diff(before.entities(), after.entities())
	if len(ch) == 0 {
		return store.HistoryEntry{}, nil
	}
	uid := userID(ctx)
	if batch != "" {
		if last, err := s.store.History(ctx, 0, 1); err == nil && len(last) == 1 {
			e := last[0]
			if e.Batch == batch && e.Actor == actor && e.UserID == uid && e.UndoneBy == 0 && time.Since(e.At) < batchWindow {
				var prev []change
				if json.Unmarshal(e.Changes, &prev) == nil {
					merged := merge(prev, ch)
					if len(merged) == 0 { // back to how it was
						return e, s.store.DeleteHistory(ctx, e.ID)
					}
					e.Changes = mustRaw(merged)
					e.Summary = describe(s.nameIndex(ctx, merged).phrases(merged))
					e.At = time.Now().UTC()
					return e, s.store.UpdateHistory(ctx, e)
				}
			}
		}
	}
	if summary == "" {
		summary = describe(s.nameIndex(ctx, ch).phrases(ch))
	}
	e, err := s.store.AddHistory(ctx, store.HistoryEntry{Actor: actor, UserID: uid, Source: source, Batch: batch, Summary: clip(summary, 300),
		Changes: mustRaw(ch), Undoable: true, Undoes: undoes})
	if err != nil {
		return e, fmt.Errorf("saving history: %w", err)
	}
	days := time.Duration(s.historyDays(ctx)) * 24 * time.Hour
	if err := s.store.PruneHistory(ctx, days, maxHistoryEntries, keepRestorePoints, maxRestorePoints); err != nil {
		log.Printf("history: pruning: %v", err)
	}
	return e, nil
}

// note records something outside the dashboard that can't be undone, such
// as restarting a container.
func (s *Server) note(ctx context.Context, actor, source, summary string) {
	if _, err := s.store.AddHistory(ctx, store.HistoryEntry{Actor: actor, UserID: userID(ctx), Source: source, Summary: clip(summary, 300), Changes: json.RawMessage("[]")}); err != nil {
		log.Printf("history: %v", err)
	}
}

// restorePoint saves a snapshot; daily ones only if the last is old.
func (s *Server) restorePoint(ctx context.Context, reason string, sn snapshot, daily bool) {
	if daily {
		if pts, err := s.store.RestorePoints(ctx); err == nil && len(pts) > 0 && time.Since(pts[0].At) < dailyRestorePointAt {
			return
		}
	}
	if _, err := s.store.AddRestorePoint(ctx, reason, mustRaw(sn)); err != nil {
		log.Printf("history: restore point: %v", err)
	}
}

// tracked runs a change and records it. risky: take a restore point first.
func (s *Server) tracked(ctx context.Context, actor, source, batch, summary, risky string, fn func(ctx context.Context) error) (store.HistoryEntry, error) {
	s.histMu.Lock()
	defer s.histMu.Unlock()
	before, serr := s.snapshot(ctx)
	if serr != nil {
		log.Printf("history: %v", serr)
	} else if risky != "" {
		s.restorePoint(ctx, risky, before, false)
	} else {
		s.restorePoint(ctx, "Before the first change of the day", before, true)
	}
	if err := fn(ctx); err != nil {
		return store.HistoryEntry{}, err
	}
	if serr != nil {
		return store.HistoryEntry{}, nil
	}
	after, err := s.snapshot(ctx)
	if err != nil {
		log.Printf("history: %v", err)
		return store.HistoryEntry{}, nil
	}
	e, err := s.record(ctx, actor, source, batch, summary, before, after, 0)
	if err != nil {
		log.Printf("history: %v", err)
	}
	return e, nil
}

// statusWriter remembers the status code a handler sent.
type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

var batchRe = regexp.MustCompile(`^[A-Za-z0-9-]{1,40}$`)

// recorded wraps an admin handler that changes the dashboard. risky names
// the restore point taken before it ("" for none).
func (s *Server) recorded(h http.HandlerFunc, risky string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		batch := r.Header.Get("X-CasaDash-Batch")
		if !batchRe.MatchString(batch) {
			batch = ""
		}
		_, _ = s.tracked(r.Context(), whoName(r.Context()), "browser", batch, "", risky, func(context.Context) error {
			sw := &statusWriter{ResponseWriter: w}
			h(sw, r)
			if sw.code >= 300 {
				return errors.New("the change failed") // nothing to record
			}
			return nil
		})
	}
}

// ---------- undo ----------

var errConflict = errors.New("later changes touched the same things")

func changesOf(e store.HistoryEntry) []change {
	var ch []change
	_ = json.Unmarshal(e.Changes, &ch)
	return ch
}

func tileOf(raw json.RawMessage) (store.Tile, bool) {
	var t store.Tile
	return t, raw != nil && json.Unmarshal(raw, &t) == nil
}

func groupOf(raw json.RawMessage) (store.Group, bool) {
	var g store.Group
	return g, raw != nil && json.Unmarshal(raw, &g) == nil
}

// sameNow: the item is as the set left it, apart from its position (a
// later reorder doesn't stop an undo).
func sameNow(cur, after json.RawMessage) bool {
	switch {
	case cur == nil || after == nil:
		return cur == nil && after == nil
	case bytes.Equal(cur, after):
		return true
	}
	return sameBut(cur, after, "position")
}

// connectionSplit: a widget that only moved its settings into a connection
// since (the 0.20 migration, or picking a connection with the same
// address): no conflict.
func connectionSplit(cur, after json.RawMessage) bool {
	if cur == nil || after == nil {
		return false
	}
	var a, b struct {
		Connection string `json:"connection"`
	}
	if json.Unmarshal(cur, &a) != nil || json.Unmarshal(after, &b) != nil || (a.Connection == "") == (b.Connection == "") {
		return false
	}
	return sameBut(cur, after, "position", "connection")
}

// conflicts lists the keys that changed since the set (or that undoing it
// would break: apps added later to a group it would delete, a group it
// would bring back onto a page deleted since).
func conflicts(ch []change, cur map[string]json.RawMessage) []string {
	mine := map[string]change{}
	for _, c := range ch {
		mine[c.Key] = c
	}
	var out []string
	for _, c := range ch {
		if !sameNow(cur[c.Key], c.After) && !connectionSplit(cur[c.Key], c.After) {
			out = append(out, c.Key)
		}
	}
	for k, raw := range cur {
		if _, ok := mine[k]; ok {
			continue
		}
		switch kindOf(k) {
		case "tile":
			if t, ok := tileOf(raw); ok {
				if c, ok := mine["group:"+strconv.FormatInt(t.GroupID, 10)]; ok && c.Before == nil {
					out = append(out, k)
				}
			}
		case "group":
			if g, ok := groupOf(raw); ok {
				if c, ok := mine["page:"+strconv.FormatInt(g.PageID, 10)]; ok && c.Before == nil {
					out = append(out, k)
				}
			}
		case "widget": // a widget using a connection the set added
			var wd struct {
				Connection string `json:"connection"`
			}
			if json.Unmarshal(raw, &wd) == nil && wd.Connection != "" {
				if c, ok := mine["connection:"+wd.Connection]; ok && c.Before == nil {
					out = append(out, k)
				}
			}
		}
	}
	for _, c := range ch {
		if c.Before == nil {
			continue
		}
		parent := ""
		switch kindOf(c.Key) {
		case "tile":
			if t, ok := tileOf(c.Before); ok {
				parent = "group:" + strconv.FormatInt(t.GroupID, 10)
			}
		case "group":
			if g, ok := groupOf(c.Before); ok {
				parent = "page:" + strconv.FormatInt(g.PageID, 10)
			}
		}
		if parent != "" && cur[parent] == nil {
			if pc, ok := mine[parent]; !ok || pc.Before == nil {
				out = append(out, parent)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// laterTouching lists later sets, not undone, that touched any of keys,
// following them on (their own keys too), newest first.
func (s *Server) laterTouching(ctx context.Context, id int64, keys []string) ([]store.HistoryEntry, error) {
	later, err := s.store.HistoryAfter(ctx, id)
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, k := range keys {
		want[k] = true
	}
	var out []store.HistoryEntry
	picked := map[int64]bool{}
	for grew := true; grew; {
		grew = false
		for _, e := range later {
			if picked[e.ID] || e.UndoneBy != 0 || !e.Undoable {
				continue
			}
			ch := changesOf(e)
			if !slices.ContainsFunc(ch, func(c change) bool { return want[c.Key] }) {
				continue
			}
			picked[e.ID], grew = true, true
			out = append(out, e)
			for _, c := range ch {
				want[c.Key] = true
			}
		}
	}
	slices.SortFunc(out, func(a, b store.HistoryEntry) int { return int(b.ID - a.ID) })
	return out, nil
}

// undoWant is what undoing a set should put back: its befores, keeping an
// item's current position unless the set moved it.
func undoWant(ch []change, cur map[string]json.RawMessage) map[string]json.RawMessage {
	want := map[string]json.RawMessage{}
	for _, c := range ch {
		v := c.Before
		if v != nil && c.After != nil && cur[c.Key] != nil && kindOf(c.Key) != "appearance" {
			var b, a, n map[string]any
			if json.Unmarshal(c.Before, &b) == nil && json.Unmarshal(c.After, &a) == nil && json.Unmarshal(cur[c.Key], &n) == nil &&
				bytes.Equal(mustRaw(b["position"]), mustRaw(a["position"])) && n["position"] != nil {
				b["position"] = n["position"]
				v = mustRaw(b)
			}
		}
		want[c.Key] = v
	}
	return want
}

type conflictInfo struct {
	ID      int64     `json:"id"`
	At      time.Time `json:"at"`
	Actor   string    `json:"actor"`
	Summary string    `json:"summary"`
}

type undoError struct {
	msg       string
	conflicts []conflictInfo
}

func (e *undoError) Error() string { return e.msg }

// undo takes back a set. If later sets touched the same things it refuses,
// naming them, unless withLater: then those are undone too (newest first),
// and anything else changed since is overwritten.
func (s *Server) undo(ctx context.Context, id int64, withLater bool, actor, source string) (store.HistoryEntry, []string, error) {
	s.histMu.Lock()
	defer s.histMu.Unlock()
	e, err := s.store.HistoryEntry(ctx, id)
	if err != nil {
		return e, nil, err
	}
	switch {
	case !e.Undoable:
		return e, nil, &undoError{msg: "this can't be undone: it happened outside the dashboard"}
	case e.UndoneBy != 0:
		return e, nil, &undoError{msg: "this was undone already"}
	}
	before, err := s.snapshot(ctx)
	if err != nil {
		return e, nil, err
	}
	cur := before.entities()
	ch := changesOf(e)
	if me, ok := userFrom(ctx); ok && !me.can(PermSystem) {
		// a user undoes only the parts on things they may change: a new
		// page of theirs shifted the shared pages, say, and those stay
		ch = mayUndoParts(me, ch, before)
		if len(ch) == 0 {
			return e, nil, &undoError{msg: "nothing in it is yours to change now; ask an admin"}
		}
	}
	keys := conflicts(ch, cur)
	sets := []store.HistoryEntry{e}
	if len(keys) > 0 {
		later, err := s.laterTouching(ctx, id, keys)
		if err != nil {
			return e, nil, err
		}
		if !withLater {
			ue := &undoError{msg: "later changes touched the same things: undo them too, or leave it"}
			for _, l := range later {
				ue.conflicts = append(ue.conflicts, conflictInfo{l.ID, l.At, l.Actor, l.Summary})
			}
			if len(later) == 0 {
				ue.msg = "some of it was changed since in a way the history doesn't show; undoing it overwrites that"
			}
			return e, nil, ue
		}
		sets = append(later, e)
	}
	s.restorePoint(ctx, "Before undoing: "+clip(e.Summary, 120), before, false)
	var warnings []string
	for _, x := range sets { // newest first
		now, err := s.snapshot(ctx)
		if err != nil {
			return e, nil, err
		}
		xc := changesOf(x)
		if x.ID == e.ID {
			xc = ch
		}
		w, err := s.applyEntities(ctx, undoWant(xc, now.entities()), now.entities(), false)
		if err != nil {
			// put everything back as it was before this undo
			if _, rerr := s.applyEntities(ctx, fullWant(before, now), now.entities(), true); rerr != nil {
				log.Printf("history: rolling back a failed undo: %v", rerr)
			}
			return e, nil, &undoError{msg: "can't undo: " + err.Error()}
		}
		warnings = append(warnings, w...)
	}
	after, err := s.snapshot(ctx)
	if err != nil {
		return e, nil, err
	}
	summary := "Undid: " + e.Summary
	if len(sets) > 1 {
		summary = fmt.Sprintf("Undid: %s (and %s)", e.Summary, plural(len(sets)-1, "later change"))
	}
	if e.Undoes != 0 {
		summary = "Redid: " + strings.TrimPrefix(e.Summary, "Undid: ")
	}
	ne, err := s.record(ctx, actor, source, "", summary, before, after, e.ID)
	if err != nil {
		return e, nil, err
	}
	if ne.ID == 0 {
		return e, nil, &undoError{msg: "nothing to undo: it was changed back already"}
	}
	for _, x := range sets {
		if err := s.store.MarkUndone(ctx, x.ID, ne.ID); err != nil {
			log.Printf("history: %v", err)
		}
	}
	return ne, warnings, nil
}

// mayUndoParts keeps the changes a user without System may undo: on pages
// they may change (and the groups and apps on them), on widgets they may
// change, and the appearance only with Edit. The order of the widgets is
// shared, so it stays.
func mayUndoParts(me identity, ch []change, now snapshot) []change {
	pages := map[int64]store.Page{}
	groups := map[int64]int64{} // group -> page
	for _, p := range now.Pages {
		pages[p.ID] = p
	}
	for _, g := range now.Groups {
		groups[g.ID] = g.PageID
	}
	// what the change itself knew (removed pages and groups come back)
	for _, c := range ch {
		for _, raw := range []json.RawMessage{c.Before, c.After} {
			if len(raw) == 0 {
				continue
			}
			switch kindOf(c.Key) {
			case "page":
				var p store.Page
				if json.Unmarshal(raw, &p) == nil {
					if _, ok := pages[p.ID]; !ok {
						pages[p.ID] = p
					}
				}
			case "group":
				var g store.Group
				if json.Unmarshal(raw, &g) == nil {
					if _, ok := groups[g.ID]; !ok {
						groups[g.ID] = g.PageID
					}
				}
			}
		}
	}
	onPage := func(id int64) bool {
		p, ok := pages[id]
		return ok && me.editsPage(p)
	}
	ctx := withUser(context.Background(), me)
	out := []change{}
	for _, c := range ch {
		ok := true
		for _, raw := range []json.RawMessage{c.Before, c.After} {
			if len(raw) == 0 || !ok {
				continue
			}
			switch kindOf(c.Key) {
			case "page":
				var p store.Page
				ok = json.Unmarshal(raw, &p) == nil && me.editsPage(p)
			case "group":
				var g store.Group
				ok = json.Unmarshal(raw, &g) == nil && onPage(g.PageID)
			case "tile":
				var t store.Tile
				ok = json.Unmarshal(raw, &t) == nil && onPage(groups[t.GroupID])
			case "widget":
				var wd pluginWidget
				ok = json.Unmarshal(raw, &wd) == nil && mayChangeWidget(ctx, wd)
			case "appearance":
				ok = me.can(PermEdit)
			case "connection":
				ok = me.can(PermPlugins)
			default:
				ok = false
			}
		}
		if ok {
			out = append(out, c)
		}
	}
	return out
}

// fullWant is everything in the snapshot, and the removal of anything
// that isn't in it.
func fullWant(target, now snapshot) map[string]json.RawMessage {
	want := target.entities()
	for k := range now.entities() {
		if _, ok := want[k]; !ok {
			want[k] = nil
		}
	}
	return want
}

// restoreTo goes back to a restore point (itself recorded, so undoable).
func (s *Server) restoreTo(ctx context.Context, id int64, actor, source string) (store.HistoryEntry, []string, error) {
	s.histMu.Lock()
	defer s.histMu.Unlock()
	p, err := s.store.RestorePoint(ctx, id)
	if err != nil {
		return store.HistoryEntry{}, nil, err
	}
	var target snapshot
	if err := json.Unmarshal(p.Snapshot, &target); err != nil {
		return store.HistoryEntry{}, nil, fmt.Errorf("reading the restore point: %w", err)
	}
	before, err := s.snapshot(ctx)
	if err != nil {
		return store.HistoryEntry{}, nil, err
	}
	s.restorePoint(ctx, "Before going back to "+p.At.Local().Format("Jan 2 15:04"), before, false)
	warnings, err := s.applyEntities(ctx, fullWant(target, before), before.entities(), true)
	if err != nil {
		return store.HistoryEntry{}, nil, err
	}
	after, err := s.snapshot(ctx)
	if err != nil {
		return store.HistoryEntry{}, nil, err
	}
	e, err := s.record(ctx, actor, source, "", fmt.Sprintf("Went back to the restore point of %s (%s)", p.At.Local().Format("Jan 2 15:04"), p.Reason), before, after, 0)
	return e, warnings, err
}

// applyEntities makes the dashboard match want (nil: remove) for the keys
// in it. lenient: skip widgets whose plugin is gone instead of failing.
func (s *Server) applyEntities(ctx context.Context, want, cur map[string]json.RawMessage, lenient bool) ([]string, error) {
	var lc store.LayoutChange
	var warnings []string
	var wPut []pluginWidget
	var wDel []string
	var cPut []connection
	var cDel []string
	var order []string
	var look *appearanceState
	keys := slices.Sorted(func(y func(string) bool) {
		for k := range want {
			if !y(k) {
				return
			}
		}
	})
	for _, k := range keys {
		v := want[k]
		_, idStr, _ := strings.Cut(k, ":")
		id, _ := strconv.ParseInt(idStr, 10, 64)
		switch kindOf(k) {
		case "page":
			if v == nil {
				if cur[k] != nil {
					lc.DelPages = append(lc.DelPages, id)
				}
				continue
			}
			var p store.Page
			if err := json.Unmarshal(v, &p); err != nil {
				return nil, err
			}
			lc.Pages = append(lc.Pages, p)
		case "group":
			if v == nil {
				if cur[k] != nil {
					lc.DelGroups = append(lc.DelGroups, id)
				}
				continue
			}
			var g store.Group
			if err := json.Unmarshal(v, &g); err != nil {
				return nil, err
			}
			lc.Groups = append(lc.Groups, g)
		case "tile":
			if v == nil {
				if cur[k] != nil {
					lc.DelTiles = append(lc.DelTiles, id)
				}
				continue
			}
			var t store.Tile
			if err := json.Unmarshal(v, &t); err != nil {
				return nil, err
			}
			lc.Tiles = append(lc.Tiles, t)
		case "widget":
			if v == nil {
				wDel = append(wDel, idStr)
				continue
			}
			var wd pluginWidget
			if err := json.Unmarshal(v, &wd); err != nil {
				return nil, err
			}
			wPut = append(wPut, wd)
		case "connection":
			if v == nil {
				cDel = append(cDel, idStr)
				continue
			}
			var c connection
			if err := json.Unmarshal(v, &c); err != nil {
				return nil, err
			}
			cPut = append(cPut, c)
		case "widgets":
			if v != nil {
				_ = json.Unmarshal(v, &order)
			}
		case "appearance":
			if v != nil {
				look = &appearanceState{}
				if err := json.Unmarshal(v, look); err != nil {
					return nil, err
				}
			}
		}
	}
	// check widgets before changing anything
	ps := s.loadPlugins(ctx)
	keep := wPut[:0]
	for _, wd := range wPut {
		if s.manifestFor(ps, wd.Plugin) == nil {
			if !lenient {
				return nil, fmt.Errorf("widget %q needs the plugin %q, which is not installed any more", widgetName(wd, nil), wd.Plugin)
			}
			warnings = append(warnings, fmt.Sprintf("widget %q was left out: its plugin %q is not installed", widgetName(wd, nil), wd.Plugin))
			continue
		}
		keep = append(keep, wd)
	}
	wPut = keep
	if err := s.store.ApplyLayout(ctx, lc); err != nil {
		if errors.Is(err, store.ErrLastPage) {
			return nil, errors.New("that would leave the dashboard without pages")
		}
		return nil, fmt.Errorf("putting the layout back: %w", err)
	}
	if look != nil {
		st := s.loadSettings(ctx)
		st.Title, st.Appearance = look.Title, look.Appearance
		if err := s.store.SetJSON(ctx, "settings", st); err != nil {
			return warnings, fmt.Errorf("putting the appearance back: %w", err)
		}
	}
	if len(wPut) > 0 || len(wDel) > 0 || order != nil || len(cPut) > 0 || len(cDel) > 0 {
		// connections first (widgets refer to them); their secrets stay as
		// they are now, and one that comes back has none
		for _, c := range cPut {
			i := slices.IndexFunc(ps.Connections, func(x connection) bool { return x.ID == c.ID })
			if i < 0 {
				c.Secrets = nil
				ps.Connections = append(ps.Connections, c)
				if k, ok := findKind(s.connKinds(ps), c.Kind); ok && len(k.spec.Secrets) > 0 {
					warnings = append(warnings, fmt.Sprintf("connection %q is back without its secrets: enter them again in Settings → Plugins and connections → Connections", c.Name))
				}
				continue
			}
			c.Secrets = ps.Connections[i].Secrets
			ps.Connections[i] = c
		}
		for _, wd := range wPut {
			m := s.manifestFor(ps, wd.Plugin)
			i := slices.IndexFunc(ps.Widgets, func(w pluginWidget) bool { return w.ID == wd.ID })
			if i < 0 {
				if _, ok := ps.conn(wd.Connection); wd.Connection != "" && !ok {
					warnings = append(warnings, fmt.Sprintf("widget %q is back, but its connection is gone: give it one in Settings → Widgets", widgetName(wd, m)))
					wd.Connection = ""
				}
				if spec := m.ConnSpec(); wd.Connection != "" && spec != nil {
					wd.Settings = without(wd.Settings, spec)
				}
				for _, f := range m.Settings {
					if f.Type == "secret" && wd.Connection == "" {
						warnings = append(warnings, fmt.Sprintf("widget %q is back without its %s: enter it again in Settings → Widgets", widgetName(wd, m), f.Label))
						break
					}
				}
				ps.Widgets = append(ps.Widgets, wd)
				continue
			}
			cur := &ps.Widgets[i]
			settings := map[string]any{}
			for k, v := range wd.Settings {
				settings[k] = v
			}
			for k, v := range cur.Settings { // secrets stay as they are now
				if m.Secret(k) {
					settings[k] = v
				}
			}
			settings, conn := s.undoConnection(ps, m, *cur, wd, settings, &warnings)
			cur.Title, cur.Enabled, cur.Private, cur.Settings, cur.Connection = wd.Title, wd.Enabled, wd.Private, settings, conn
			s.plugEng.Forget(wd.ID)
		}
		for _, id := range wDel {
			ps.Widgets = slices.DeleteFunc(ps.Widgets, func(w pluginWidget) bool { return w.ID == id })
			s.plugEng.Forget(id)
		}
		// a connection taken away while widgets still use it: they keep a
		// copy of its settings, so they go on working
		for _, id := range cDel {
			for i := range ps.Widgets {
				if wd := &ps.Widgets[i]; wd.Connection == id {
					wd.Settings, wd.Connection = s.effective(ps, *wd), ""
					s.plugEng.Forget(wd.ID)
				}
			}
			ps.Connections = slices.DeleteFunc(ps.Connections, func(c connection) bool { return c.ID == id })
		}
		if order != nil {
			pos := map[string]int{}
			for i, id := range order {
				pos[id] = i
			}
			slices.SortStableFunc(ps.Widgets, func(a, b pluginWidget) int {
				pa, oka := pos[a.ID]
				pb, okb := pos[b.ID]
				if !oka {
					pa = len(order)
				}
				if !okb {
					pb = len(order)
				}
				return pa - pb
			})
		}
		if err := s.savePlugins(ctx, ps); err != nil {
			return warnings, fmt.Errorf("putting the widgets back: %w", err)
		}
	}
	s.pinger.Kick()
	return warnings, nil
}

// ---------- admin API ----------

type historyView struct {
	store.HistoryEntry
	Lines []string `json:"lines"`
}

func (s *Server) historyViews(ctx context.Context, list []store.HistoryEntry) []historyView {
	sets := make([][]change, len(list))
	for i, e := range list {
		sets[i] = changesOf(e)
	}
	n := s.nameIndex(ctx, sets...)
	out := make([]historyView, len(list))
	for i, e := range list {
		v := historyView{HistoryEntry: e, Lines: []string{}}
		for _, p := range n.phrases(sets[i]) {
			v.Lines = append(v.Lines, p.text)
		}
		out[i] = v
	}
	return out
}

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	const page = 50
	list, err := s.store.History(r.Context(), before, page+1)
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	more := len(list) > page
	if more {
		list = list[:page]
	}
	if !canCtx(r.Context(), PermSystem) {
		// without System: your own changes only (others' may name pages
		// you can't see); no restore points
		me := userID(r.Context())
		mine := list[:0]
		for _, e := range list {
			if ownEntry(e, me) {
				mine = append(mine, e)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"entries": s.historyViews(r.Context(), mine), "more": more, "restorePoints": []store.RestorePoint{}})
		return
	}
	points, err := s.store.RestorePoints(r.Context())
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": s.historyViews(r.Context(), list), "more": more, "restorePoints": points})
}

// userID: the request's signed-in user, 0 for none (CasaDash itself, or an
// approved MCP request).
func userID(ctx context.Context) int64 {
	if id, ok := userFrom(ctx); ok {
		return id.ID
	}
	return 0
}

// ownEntry: a change the user made in the browser (or undid there). It goes
// by the user's id, never the name: names can be reused or renamed.
func ownEntry(e store.HistoryEntry, uid int64) bool {
	return uid != 0 && e.UserID == uid && (e.Source == "browser" || e.Source == "undo")
}

func (s *Server) handleUndo(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpErr(w, http.StatusBadRequest, "bad id")
		return
	}
	var body struct {
		WithLater bool `json:"withLater"`
	}
	_ = readJSON(r, &body)
	if !canCtx(r.Context(), PermSystem) {
		// without System: your own changes, one at a time
		if he, err := s.store.HistoryEntry(r.Context(), id); err != nil || !ownEntry(he, userID(r.Context())) {
			httpErr(w, http.StatusForbidden, "you can undo your own changes; ask an admin to undo others")
			return
		} else if body.WithLater {
			httpErr(w, http.StatusForbidden, "only admins can undo several changes at once")
			return
		}
	}
	e, warnings, err := s.undo(r.Context(), id, body.WithLater, whoName(r.Context()), "undo")
	var ue *undoError
	switch {
	case errors.Is(err, store.ErrNotFound):
		httpErr(w, http.StatusNotFound, "no such change")
	case errors.As(err, &ue):
		writeJSON(w, http.StatusConflict, map[string]any{"error": ue.msg, "conflicts": ue.conflicts})
	case err != nil:
		httpErr(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"entry": e, "warnings": warnings})
	}
}

func (s *Server) handleRestorePoint(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpErr(w, http.StatusBadRequest, "bad id")
		return
	}
	e, warnings, err := s.restoreTo(r.Context(), id, whoName(r.Context()), "restore")
	switch {
	case errors.Is(err, store.ErrNotFound):
		httpErr(w, http.StatusNotFound, "no such restore point")
	case err != nil:
		httpErr(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"entry": e, "warnings": warnings})
	}
}

func (s *Server) handleSaveRestorePoint(w http.ResponseWriter, r *http.Request) {
	s.histMu.Lock()
	defer s.histMu.Unlock()
	sn, err := s.snapshot(r.Context())
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	p, err := s.store.AddRestorePoint(r.Context(), "Saved by you", mustRaw(sn))
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

// ---------- MCP ----------

type actorKey struct{}

// riskyTools take a restore point before they run.
var riskyTools = map[string]bool{"propose_setup": true, "delete_page": true, "delete_group": true, "uninstall_plugin": true}

// trackPlan records what an approved MCP request changes, as one set under
// the token's name. Container actions happen outside the dashboard: they are
// listed but can't be undone. An undo records itself.
func (s *Server) trackPlan(t *mcpTool, tok store.APIToken, p *actionPlan) *actionPlan {
	switch t.Name {
	case "undo_change": // records itself, under the token's name
		np := *p
		run := p.run
		np.run = func(ctx context.Context) (map[string]any, error) {
			return run(context.WithValue(ctx, actorKey{}, tok.Name))
		}
		return &np
	case "scan_network", "dismiss_detected_app":
		return p
	}
	risky := ""
	if riskyTools[t.Name] {
		risky = "Before an AI request: " + clip(p.Summary, 120)
	}
	wrap := func(run func(ctx context.Context) (map[string]any, error)) func(ctx context.Context) (map[string]any, error) {
		return func(ctx context.Context) (map[string]any, error) {
			if t.Name == "container_action" {
				out, err := run(ctx)
				if err == nil {
					s.note(ctx, tok.Name, "mcp", p.Summary)
				}
				return out, err
			}
			var out map[string]any
			_, err := s.tracked(ctx, tok.Name, "mcp", "", p.Summary, risky, func(ctx context.Context) error {
				var err error
				out, err = run(ctx)
				return err
			})
			return out, err
		}
	}
	np := *p
	if p.run != nil {
		np.run = wrap(p.run)
	}
	if p.runSel != nil {
		sel := p.runSel
		np.runSel = func(ctx context.Context, picked []string) (map[string]any, error) {
			return wrap(func(ctx context.Context) (map[string]any, error) { return sel(ctx, picked) })(ctx)
		}
	}
	return &np
}

func init() {
	mcpTools = append(mcpTools, mcpTool{
		Name: "list_history", Title: "Change history",
		Description: "Recent changes to the dashboard, newest first: who made them (a CasaDash user's name for changes made in the browser, " +
			"\"you\" for the owner before CasaDash 0.19, otherwise an API token's name), what changed in plain words, and whether each can still be undone (see undo_change).",
		Props: map[string]any{"limit": numProp("How many changes, 1 to 50. Default 20.")},
		run:   (*Server).mcpListHistory,
	})
	mcpActionTools = append(mcpActionTools, mcpTool{
		Name: "undo_change", Title: "Undo a change", Scope: store.ScopeActions,
		Description: "Undoes one change from list_history. If later changes touched the same things it refuses and names them, unless " +
			"withLater is true: then those are undone too. Needs the user's approval in CasaDash unless this token may skip it.",
		Props: map[string]any{
			"change":    numProp("The change's id (from list_history)."),
			"withLater": boolProp("Also undo later changes to the same things. Default false."),
		},
		Required: []string{"change"},
		plan:     (*Server).planUndo,
	})
}

func (s *Server) mcpListHistory(ctx context.Context, args map[string]any) (map[string]any, error) {
	limit, ok, err := argNum(args, "limit")
	if err != nil {
		return nil, err
	}
	if !ok || limit < 1 || limit > 50 {
		limit = 20
	}
	list, err := s.store.History(ctx, 0, limit)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, v := range s.historyViews(ctx, list) {
		e := map[string]any{"id": v.ID, "at": v.At, "by": v.Actor, "summary": v.Summary, "details": v.Lines, "canUndo": v.Undoable && v.UndoneBy == 0}
		if v.UndoneBy != 0 {
			e["undoneBy"] = v.UndoneBy
		}
		if v.Undoes != 0 {
			e["undoes"] = v.Undoes
		}
		out = append(out, e)
	}
	return map[string]any{"changes": out}, nil
}

func (s *Server) planUndo(ctx context.Context, args map[string]any) (*actionPlan, error) {
	id, ok, err := argNum(args, "change")
	if err != nil || !ok {
		return nil, errors.New("give the change's id (see list_history)")
	}
	e, err := s.store.HistoryEntry(ctx, int64(id))
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("no change %d (see list_history)", id)
	} else if err != nil {
		return nil, err
	}
	switch {
	case !e.Undoable:
		return nil, errors.New("this can't be undone: it happened outside the dashboard")
	case e.UndoneBy != 0:
		return nil, errors.New("this was undone already")
	}
	withLater, _ := argBool(args, "withLater")
	summary := "Undo: " + e.Summary
	cur, err := s.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	if keys := conflicts(changesOf(e), cur.entities()); len(keys) > 0 {
		later, err := s.laterTouching(ctx, e.ID, keys)
		if err != nil {
			return nil, err
		}
		if !withLater {
			var l []string
			for _, x := range later {
				l = append(l, fmt.Sprintf("%d (%s)", x.ID, x.Summary))
			}
			if len(l) == 0 {
				return nil, errors.New("some of it was changed since; ask again with withLater to overwrite that")
			}
			return nil, fmt.Errorf("later changes touched the same things: %s. Ask again with withLater to undo them too", strings.Join(l, "; "))
		}
		if len(later) > 0 {
			summary += fmt.Sprintf(", and %s to the same things", plural(len(later), "later change"))
		}
	}
	return &actionPlan{
		Summary: summary,
		Details: map[string]any{"change": e.ID, "by": e.Actor, "when": e.At.Local().Format("Jan 2 15:04")},
		run: func(ctx context.Context) (map[string]any, error) {
			actor, _ := ctx.Value(actorKey{}).(string)
			ne, warnings, err := s.undo(ctx, e.ID, withLater, actor, "mcp")
			if err != nil {
				return nil, err
			}
			out := map[string]any{"undone": e.ID, "change": ne.ID, "summary": ne.Summary}
			if len(warnings) > 0 {
				out["warnings"] = warnings
			}
			return out, nil
		},
	}, nil
}

func layoutWord(l string) string {
	if l == "" {
		return "tiles"
	}
	return l
}
