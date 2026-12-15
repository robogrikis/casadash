package api

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/robogrikis/casadash/internal/store"
)

// mcpAs calls a tool at /mcp with a bearer token; it returns the HTTP code
// and the tool's structured result.
func mcpAs(t *testing.T, s *Server, token, tool string, args map[string]any) (int, map[string]any) {
	t.Helper()
	msg, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": tool, "arguments": args}})
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(string(msg)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	var out struct {
		Result struct {
			Structured map[string]any `json:"structuredContent"`
		} `json:"result"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out.Result.Structured
}

func pageNames(st map[string]any) []string {
	var out []string
	ps, _ := st["pages"].([]any)
	for _, p := range ps {
		out = append(out, p.(map[string]any)["name"].(string))
	}
	return out
}

func hasPage(st map[string]any, name string) bool {
	for _, n := range pageNames(st) {
		if n == name {
			return true
		}
	}
	return false
}

func idOf(t *testing.T, out map[string]any) string {
	t.Helper()
	switch v := out["id"].(type) {
	case float64:
		return fmt.Sprint(int64(v))
	case string:
		return v
	}
	t.Fatalf("no id in %v", out)
	return ""
}

// Nobody gives out more than they have, and the owner is untouchable.
func TestRoleEscalation(t *testing.T) {
	s := testServer(t)
	owner := setupOwner(t, s)
	pw := "member-password-test"
	addUser(t, owner, "boss", "admin", pw)
	addUser(t, owner, "mgr", "manager", pw)
	uid := addUser(t, owner, "kid", "user", pw)
	mgr, kid, boss := login(t, s, "mgr", pw), login(t, s, "kid", pw), login(t, s, "boss", pw)

	// without the Users switch: no user management at all
	for _, c := range []*client{mgr, kid} {
		if code, _, _ := c.do("GET", "/api/users", nil, false); code != 403 {
			t.Errorf("user list without Users: %d", code)
		}
		if code, _, _ := c.do("POST", "/api/users", map[string]any{"name": "x", "group": "admin", "password": pw}, true); code != 403 {
			t.Errorf("add user without Users: %d", code)
		}
		if code, _, _ := c.do("PUT", fmt.Sprintf("/api/users/%d", uid), map[string]any{"group": "admin"}, true); code != 403 {
			t.Errorf("promote without Users: %d", code)
		}
		if code, _, _ := c.do("POST", "/api/usergroups", map[string]any{"name": "Root", "perms": allPerms}, true); code != 403 {
			t.Errorf("group without Users: %d", code)
		}
	}
	// a helper group: manages users but holds little else
	code, g, _ := owner.do("POST", "/api/usergroups", map[string]any{"name": "Helpers", "perms": []string{"own_pages", "users"}}, true)
	if code != 201 && code != 200 {
		t.Fatalf("custom group: %d %v", code, g)
	}
	helpers := idOf(t, g)
	hid := addUser(t, owner, "help", helpers, pw)
	help := login(t, s, "help", pw)
	if code, out, _ := help.do("POST", "/api/users", map[string]any{"name": "new1", "group": "user", "password": pw}, true); code != 201 {
		t.Errorf("helper adds a user: %d %v", code, out)
	}
	for _, grp := range []string{"admin", "manager", "owner"} {
		if code, _, _ := help.do("POST", "/api/users", map[string]any{"name": "x" + grp, "group": grp, "password": pw}, true); code != 403 && code != 400 {
			t.Errorf("helper gives %s: %d", grp, code)
		}
	}
	if code, _, _ := help.do("PUT", fmt.Sprintf("/api/users/%d", hid), map[string]any{"group": "admin"}, true); code != 403 && code != 400 {
		t.Errorf("helper promotes themself: %d", code)
	}
	if code, _, _ := help.do("PUT", "/api/users/2", map[string]any{"group": "user"}, true); code != 403 {
		t.Errorf("helper demotes an admin: %d", code)
	}
	if code, _, _ := help.do("POST", "/api/usergroups", map[string]any{"name": "More", "perms": []string{"users", "system"}}, true); code != 403 {
		t.Errorf("helper makes a stronger group: %d", code)
	}
	if code, _, _ := help.do("PUT", "/api/usergroups/"+helpers, map[string]any{"name": "Helpers", "perms": []string{"users", "edit"}}, true); code != 403 {
		t.Errorf("helper widens their own group: %d", code)
	}
	if code, _, _ := owner.do("PUT", "/api/usergroups/admin", map[string]any{"name": "Admin", "perms": []string{"own_pages"}}, true); code != 400 {
		t.Errorf("preset changed: %d", code)
	}
	if code, _, _ := owner.do("POST", "/api/usergroups", map[string]any{"name": "T", "perms": []string{"tokens"}}, true); code != 400 {
		t.Errorf("tokens without system: %d", code)
	}
	if code, _, _ := owner.do("DELETE", "/api/usergroups/"+helpers, nil, true); code == 200 {
		t.Error("group in use deleted")
	}

	// the owner: nobody else removes, demotes or replaces them
	for _, c := range []*client{boss, help} {
		if code, _, _ := c.do("DELETE", "/api/users/1", nil, true); code != 403 {
			t.Errorf("owner deleted: %d", code)
		}
		if code, _, _ := c.do("PUT", "/api/users/1", map[string]any{"group": "user"}, true); code != 403 {
			t.Errorf("owner demoted: %d", code)
		}
		if code, _, _ := c.do("PUT", "/api/users/1", map[string]any{"password": "taken-over-password"}, true); code != 403 {
			t.Errorf("owner's password changed: %d", code)
		}
	}
	if code, _, _ := boss.do("POST", "/api/users/2/owner", map[string]any{"password": pw}, true); code != 403 {
		t.Errorf("admin takes ownership: %d", code)
	}
	if code, _, _ := boss.do("PUT", "/api/users/2", map[string]any{"group": "owner"}, true); code != 403 && code != 400 {
		t.Errorf("admin makes themself owner: %d", code)
	}
	if code, _, _ := owner.do("PUT", "/api/users/1", map[string]any{"group": "admin"}, true); code == 200 {
		t.Error("the owner left without handing on ownership")
	}
	if code, _, _ := owner.do("DELETE", "/api/users/1", nil, true); code == 200 {
		t.Error("the owner deleted themself")
	}
	// handing it on: needs the owner's password, then they are an admin
	// 403, not 401: a wrong password here doesn't sign anyone out (the
	// browser treats 401 as "logged out" and opens the Log in box)
	if code, _, _ := owner.do("POST", "/api/users/2/owner", map[string]any{"password": "wrong"}, true); code != 403 {
		t.Errorf("transfer with a wrong password: %d", code)
	}
	if code, _, _ := owner.do("POST", "/api/auth/password", map[string]any{"current": "wrong", "new": "new-password-test-1"}, true); code != 403 {
		t.Errorf("password change with a wrong current password: %d", code)
	}
	if code, out, _ := owner.do("POST", "/api/users/2/owner", map[string]any{"password": "owner-password-test"}, true); code != 200 {
		t.Fatalf("transfer: %d %v", code, out)
	}
	if roleOf(owner.state()) != "admin" {
		t.Errorf("old owner is %q", roleOf(owner.state()))
	}
	boss = login(t, s, "boss", pw)
	if roleOf(boss.state()) != "owner" {
		t.Error("new owner")
	}
	us, _ := s.store.Users(t.Context())
	n := 0
	for _, u := range us {
		if u.Group == "owner" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d owners", n)
	}
	if code, _, _ := owner.do("DELETE", "/api/users/2", nil, true); code != 403 {
		t.Errorf("former owner deletes the new one: %d", code)
	}
}

// Users' own pages: private unless shared, never public without the rights.
func TestPagePrivacy(t *testing.T) {
	s := testServer(t)
	owner := setupOwner(t, s)
	pw := "member-password-test"
	addUser(t, owner, "boss", "admin", pw)
	bid := addUser(t, owner, "bob", "user", pw)
	addUser(t, owner, "amy", "user", pw)
	amy, bob, boss := login(t, s, "amy", pw), login(t, s, "bob", pw), login(t, s, "boss", pw)
	visitor := newClient(t, s)

	code, p, _ := amy.do("POST", "/api/pages", map[string]any{"name": "Amy's"}, true)
	if code != 201 && code != 200 {
		t.Fatalf("own page: %d %v", code, p)
	}
	pid := idOf(t, p)
	if !hasPage(amy.state(), "Amy's") || hasPage(bob.state(), "Amy's") || hasPage(visitor.state(), "Amy's") {
		t.Error("private page leaked or missing")
	}
	if !hasPage(boss.state(), "Amy's") || !hasPage(owner.state(), "Amy's") {
		t.Error("admins see users' pages")
	}
	// others can't change it, nor put things on it
	if code, _, _ := bob.do("PUT", "/api/pages/"+pid, map[string]any{"name": "mine now"}, true); code != 404 {
		t.Errorf("other user renames it: %d", code)
	}
	if code, _, _ := bob.do("DELETE", "/api/pages/"+pid, nil, true); code != 404 && code != 403 {
		t.Errorf("other user deletes it: %d", code)
	}
	if code, _, _ := bob.do("POST", "/api/pages/"+pid+"/duplicate", nil, true); code != 404 && code != 403 {
		t.Errorf("other user copies it: %d", code)
	}
	if code, _, _ := bob.do("POST", "/api/groups", map[string]any{"name": "x", "pageId": mustInt(pid)}, true); code != 404 && code != 403 {
		t.Errorf("other user adds a group to it: %d", code)
	}
	// users don't make pages public, nor change the shared dashboard
	if code, _, _ := amy.do("PUT", "/api/pages/"+pid, map[string]any{"public": true}, true); code != 403 {
		t.Errorf("user makes a page public: %d", code)
	}
	if code, _, _ := amy.do("POST", "/api/pages", map[string]any{"name": "pub", "public": true}, true); code != 403 {
		t.Errorf("user makes a public page: %d", code)
	}
	home := owner.state()["pages"].([]any)[0].(map[string]any)
	if code, _, _ := amy.do("PUT", fmt.Sprintf("/api/pages/%d", int64(home["id"].(float64))), map[string]any{"name": "hacked"}, true); code != 404 {
		t.Errorf("user renames the shared page: %d", code)
	}
	if code, _, _ := amy.do("PUT", "/api/settings", map[string]any{"title": "hacked"}, true); code != 403 {
		t.Errorf("user changes settings: %d", code)
	}
	// shared with bob: he sees it but can't change it
	if code, out, _ := amy.do("PUT", "/api/pages/"+pid, map[string]any{"shared": []string{fmt.Sprintf("u:%d", bid)}}, true); code != 200 {
		t.Fatalf("share: %d %v", code, out)
	}
	if !hasPage(bob.state(), "Amy's") || hasPage(visitor.state(), "Amy's") {
		t.Error("sharing with one user")
	}
	if code, _, _ := bob.do("PUT", "/api/pages/"+pid, map[string]any{"name": "mine now"}, true); code != 404 && code != 403 {
		t.Errorf("shared page changed by the one it's shared with: %d", code)
	}
	if code, _, _ := amy.do("PUT", "/api/pages/"+pid, map[string]any{"shared": []string{"u:999"}}, true); code != 400 {
		t.Errorf("shared with a user that doesn't exist: %d", code)
	}
	// admins remove users' pages
	if code, _, _ := boss.do("DELETE", "/api/pages/"+pid, nil, true); code != 200 && code != 204 {
		t.Errorf("admin removes a user's page: %d", code)
	}
	// a user's widgets: theirs alone
	code, wd, _ := amy.do("POST", "/api/plugins/widgets", map[string]any{"plugin": "notes", "settings": map[string]any{"text": "hi"}}, true)
	if code != 201 && code != 200 {
		t.Fatalf("user's notes widget: %d %v", code, wd)
	}
	wid := idOf(t, wd)
	if code, _, _ := bob.do("PUT", "/api/plugins/widgets/"+wid, map[string]any{"plugin": "notes", "settings": map[string]any{"text": "x"}}, true); code != 403 {
		t.Errorf("other user changes the widget: %d", code)
	}
	if code, _, _ := bob.do("DELETE", "/api/plugins/widgets/"+wid, nil, true); code != 403 {
		t.Errorf("other user deletes the widget: %d", code)
	}
}

func mustInt(s string) int64 {
	var n int64
	_, _ = fmt.Sscan(s, &n)
	return n
}

// Only Owner and Admin (the Plugins switch) touch plugins.
func TestPluginAdminOnly(t *testing.T) {
	s := testServer(t)
	owner := setupOwner(t, s)
	pw := "member-password-test"
	addUser(t, owner, "mgr", "manager", pw)
	addUser(t, owner, "kid", "user", pw)
	for _, name := range []string{"mgr", "kid"} {
		c := login(t, s, name, pw)
		for _, rq := range []struct{ m, p string }{
			{"POST", "/api/plugins"}, {"DELETE", "/api/plugins/rss"}, {"GET", "/api/plugins/catalog"},
			{"PUT", "/api/plugins/repos"}, {"POST", "/api/widgets/plugin/w1/action"}, {"GET", "/api/suggestions"},
			{"GET", "/api/docker/suggestions"}, {"POST", "/api/test/docker"}, {"GET", "/api/export"},
			{"GET", "/api/diagnostics"}, {"POST", "/api/update"}, {"GET", "/api/notifications"},
			{"POST", "/api/tokens"}, {"GET", "/api/actions"}, {"POST", "/api/scan"},
		} {
			if code, _, _ := c.do(rq.m, rq.p, map[string]any{}, true); code != 403 {
				t.Errorf("%s %s %s: %d", name, rq.m, rq.p, code)
			}
		}
		// plugin widgets: not even with a plugin that isn't CasaDash's own
		if code, _, _ := c.do("POST", "/api/plugins/widgets", map[string]any{"plugin": "rss", "settings": map[string]any{}}, true); code != 403 {
			t.Errorf("%s adds a plugin widget: %d", name, code)
		}
		if code, _, _ := c.do("POST", "/api/plugins/test", map[string]any{"plugin": "rss", "settings": map[string]any{}}, true); code != 403 {
			t.Errorf("%s tests a plugin widget: %d", name, code)
		}
		_, list, _ := c.do("GET", "/api/plugins", nil, false)
		if inst, _ := list["installed"].([]any); len(inst) != 0 {
			t.Errorf("%s sees installed plugins", name)
		}
	}
	// visitors: nothing
	v := newClient(t, s)
	if code, _, _ := v.do("POST", "/api/report", map[string]any{"message": "hi"}, true); code != 401 {
		t.Errorf("visitor reports: %d", code)
	}
}

// API tokens never do more than their user may, now.
func TestMCPTokenLimits(t *testing.T) {
	s := testServer(t)
	owner := setupOwner(t, s)
	pw := "member-password-test"
	bossID := addUser(t, owner, "boss", "admin", pw)
	boss := login(t, s, "boss", pw)
	code, g, _ := owner.do("POST", "/api/usergroups", map[string]any{"name": "Ops", "perms": []string{"system", "tokens"}}, true)
	if code != 201 && code != 200 {
		t.Fatalf("group: %d %v", code, g)
	}
	ops := idOf(t, g)

	code, tok, _ := boss.do("POST", "/api/tokens", map[string]any{"name": "assistant", "actions": true}, true)
	if code != 201 {
		t.Fatalf("token: %d %v", code, tok)
	}
	token := tok["token"].(string)
	if code, out := mcpAs(t, s, token, "list_apps", map[string]any{}); code != 200 || out == nil {
		t.Fatalf("read with the admin's token: %d %v", code, out)
	}
	// someone else's tokens: not listed, not changeable
	_, otok, _ := owner.do("POST", "/api/tokens", map[string]any{"name": "owner's"}, true)
	oid := fmt.Sprint(int64(otok["info"].(map[string]any)["id"].(float64)))
	if code, _, _ := boss.do("DELETE", "/api/tokens/"+oid, nil, true); code != 404 {
		t.Errorf("admin deletes the owner's token: %d", code)
	}
	if code, _, _ := boss.do("PUT", "/api/tokens/"+oid, map[string]any{"name": "x", "actions": true, "direct": true}, true); code != 404 {
		t.Errorf("admin widens the owner's token: %d", code)
	}

	// a request filed while allowed, approved after the user lost Edit
	code, out := mcpAs(t, s, token, "create_group", map[string]any{"name": "From AI"})
	if code != 200 || out["status"] != "pending" {
		t.Fatalf("request: %d %v", code, out)
	}
	req := out["request"].(string)
	if code, _, _ := owner.do("PUT", fmt.Sprintf("/api/users/%d", bossID), map[string]any{"group": ops}, true); code != 200 {
		t.Fatal("move to Ops")
	}
	if code, _, _ := owner.do("POST", "/api/actions/"+req+"/approve", nil, true); code != 403 {
		t.Errorf("approved beyond the token user's rights: %d", code)
	}
	// and new ones are refused at once; reading still works
	if _, out := mcpAs(t, s, token, "create_group", map[string]any{"name": "From AI"}); out["status"] == "pending" || out["error"] == nil {
		t.Errorf("change tool without Edit: %v", out)
	}
	if code, _ := mcpAs(t, s, token, "list_apps", map[string]any{}); code != 200 {
		t.Errorf("read with Ops: %d", code)
	}
	// without the Tokens switch the token stops working altogether
	if code, _, _ := owner.do("PUT", fmt.Sprintf("/api/users/%d", bossID), map[string]any{"group": "manager"}, true); code != 200 {
		t.Fatal("demote")
	}
	if code, _ := mcpAs(t, s, token, "list_apps", map[string]any{}); code != 403 {
		t.Errorf("token of a manager: %d", code)
	}
	boss = login(t, s, "boss", pw)
	if code, _, _ := boss.do("POST", "/api/tokens", map[string]any{"name": "again"}, true); code != 403 {
		t.Errorf("manager makes a token: %d", code)
	}
	// a removed user's tokens go with them
	if code, _, _ := owner.do("DELETE", fmt.Sprintf("/api/users/%d", bossID), nil, true); code != 200 {
		t.Fatal("delete")
	}
	if code, _ := mcpAs(t, s, token, "list_apps", map[string]any{}); code != 401 && code != 403 {
		t.Errorf("token of a removed user: %d", code)
	}
}

// Bug reports: short, a few an hour, redacted, into the admin's bell.
func TestReport(t *testing.T) {
	s := testServer(t)
	owner := setupOwner(t, s)
	pw := "member-password-test"
	addUser(t, owner, "kid", "user", pw)
	kid := login(t, s, "kid", pw)
	if code, _, _ := kid.do("POST", "/api/report", map[string]any{"message": strings.Repeat("x", 1001)}, true); code != 400 {
		t.Errorf("long report: %d", code)
	}
	if code, _, _ := kid.do("POST", "/api/report", map[string]any{"message": "  "}, true); code != 400 {
		t.Errorf("empty report: %d", code)
	}
	if code, _, _ := kid.do("POST", "/api/report", map[string]any{"message": "hi"}, false); code != 403 {
		t.Errorf("report without the CSRF header: %d", code)
	}
	for i := 0; i < reportsPerHour; i++ {
		if code, out, _ := kid.do("POST", "/api/report", map[string]any{"message": "The weather widget is empty", "page": "Home"}, true); code != 200 {
			t.Fatalf("report %d: %d %v", i, code, out)
		}
	}
	if code, _, _ := kid.do("POST", "/api/report", map[string]any{"message": "again"}, true); code != 429 {
		t.Errorf("over the limit: %d", code)
	}
	if code, _, _ := kid.do("GET", "/api/notifications", nil, false); code != 403 {
		t.Errorf("user reads the bell: %d", code)
	}
	_, n, _ := owner.do("GET", "/api/notifications", nil, false)
	b, _ := json.Marshal(n)
	if !strings.Contains(string(b), "Problem reported by kid") || !strings.Contains(string(b), "weather widget is empty") {
		t.Errorf("not in the bell: %s", b)
	}
}

// Backups carry users, groups, sharing and profiles, never password hashes.
func TestBackupUsers(t *testing.T) {
	s := testServer(t)
	owner := setupOwner(t, s)
	pw := "member-password-test"
	code, g, _ := owner.do("POST", "/api/usergroups", map[string]any{"name": "Family", "perms": []string{"own_pages"}}, true)
	if code != 201 && code != 200 {
		t.Fatal(code)
	}
	fam := idOf(t, g)
	kidID := addUser(t, owner, "kid", fam, pw)
	kid := login(t, s, "kid", pw)
	kid.do("PUT", "/api/profile", map[string]any{"displayName": "The Kid"}, true)
	_, p, _ := kid.do("POST", "/api/pages", map[string]any{"name": "Kid page", "shared": []string{"g:" + fam}}, true)
	_ = p
	req := httptest.NewRequest("GET", "/api/export", nil)
	req.RemoteAddr = owner.remote
	for k, v := range owner.cookies {
		req.Header.Set("Cookie", k+"="+v)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `"kid"`) || !strings.Contains(body, "The Kid") || !strings.Contains(body, "Family") {
		t.Fatalf("export: %d %s", rec.Code, body)
	}
	for _, leak := range []string{"$2a$", "$2b$", "hash", pw} {
		if strings.Contains(body, leak) {
			t.Errorf("backup holds %q", leak)
		}
	}
	// restored on a new install: the new owner stays owner, the kid comes back without a password
	s2 := testServer(t)
	owner2 := setupOwner(t, s2)
	var b map[string]any
	_ = json.Unmarshal([]byte(body), &b)
	if code, out, _ := owner2.do("POST", "/api/import/backup", b, true); code != 200 {
		t.Fatalf("import: %d %v", code, out)
	}
	u, err := s2.store.UserByName(t.Context(), "kid")
	if err != nil || u.Hash != "" || u.DisplayName != "The Kid" || !strings.HasPrefix(u.Group, "g") {
		t.Fatalf("restored user: %+v %v", u, err)
	}
	if roleOf(owner2.state()) != "owner" {
		t.Error("import changed the owner")
	}
	pages, _ := s2.store.Pages(t.Context())
	found := false
	for _, pg := range pages {
		if pg.Name == "Kid page" {
			found = pg.Owner == u.ID && len(pg.Shared) == 1 && pg.Shared[0] == "g:"+u.Group
		}
	}
	if !found {
		t.Errorf("kid's page not restored as theirs (old id %d): %+v", kidID, pages)
	}
	// a restored user can't log in until given a password
	c := newClient(t, s2)
	if code, _, _ := c.do("POST", "/api/auth/login", map[string]string{"name": "kid", "password": pw}, true); code != 401 {
		t.Errorf("restored user logs in with the old password: %d", code)
	}
}

// Private widgets and apps: editors and the dashboard's admins see them,
// plain users and visitors don't; a user sees private things on their own page.
func TestPrivateForEditors(t *testing.T) {
	s := testServer(t)
	owner := setupOwner(t, s)
	pw := "member-password-test"
	addUser(t, owner, "mgr", "manager", pw)
	addUser(t, owner, "kid", "user", pw)
	mgr, kid, visitor := login(t, s, "mgr", pw), login(t, s, "kid", pw), newClient(t, s)

	code, wd, _ := owner.do("POST", "/api/plugins/widgets", map[string]any{"plugin": "notes", "private": true,
		"settings": map[string]any{"text": "wifi password: example-test"}}, true)
	if code != 201 && code != 200 {
		t.Fatalf("private notes: %d %v", code, wd)
	}
	wid := idOf(t, wd)
	home := int64(owner.state()["pages"].([]any)[0].(map[string]any)["id"].(float64))
	code, g, _ := owner.do("POST", "/api/groups", map[string]any{"name": "Infra", "pageId": home}, true)
	if code != 201 && code != 200 {
		t.Fatalf("group: %d %v", code, g)
	}
	gid := mustInt(idOf(t, g))
	if code, out, _ := owner.do("POST", "/api/tiles", map[string]any{"groupId": gid, "name": "Secret router", "url": "http://192.168.1.1", "private": true}, true); code != 201 {
		t.Fatalf("private tile: %d %v", code, out)
	}
	if code, out, _ := owner.do("POST", "/api/tiles", map[string]any{"groupId": gid, "name": "Open app", "url": "http://192.168.1.2"}, true); code != 201 {
		t.Fatalf("tile: %d %v", code, out)
	}
	if code, out, _ := owner.do("PUT", fmt.Sprintf("/api/pages/%d", home), map[string]any{"shared": []string{"all"}}, true); code != 200 {
		t.Fatalf("share home: %d %v", code, out)
	}
	seen := func(c *client) (widget, tile, open bool) {
		st := c.state()
		raw, _ := json.Marshal(st)
		widget = strings.Contains(string(raw), wid)
		tile = strings.Contains(string(raw), "Secret router")
		open = strings.Contains(string(raw), "Open app")
		return
	}
	for name, c := range map[string]*client{"user": kid, "visitor": visitor} {
		w, tl, open := seen(c)
		if w || tl {
			t.Errorf("%s sees private things: widget %v, tile %v", name, w, tl)
		}
		if name == "user" && !open {
			t.Error("user misses the ordinary app on a shared page")
		}
		if code, out, _ := c.do("GET", "/api/widgets/plugin/"+wid, nil, false); code == 200 || strings.Contains(fmt.Sprint(out), "example-test") {
			t.Errorf("%s reads the private widget: %d", name, code)
		}
	}
	for name, c := range map[string]*client{"manager": mgr, "owner": owner} {
		if w, tl, _ := seen(c); !w || !tl {
			t.Errorf("%s misses private things: widget %v, tile %v", name, w, tl)
		}
	}
	// a user's private app on their own page: theirs to see
	code, p, _ := kid.do("POST", "/api/pages", map[string]any{"name": "Kid's"}, true)
	if code != 201 && code != 200 {
		t.Fatalf("own page: %d %v", code, p)
	}
	code, g, _ = kid.do("POST", "/api/groups", map[string]any{"name": "Games", "pageId": mustInt(idOf(t, p))}, true)
	if code != 201 && code != 200 {
		t.Fatalf("own group: %d %v", code, g)
	}
	if code, out, _ := kid.do("POST", "/api/tiles", map[string]any{"groupId": mustInt(idOf(t, g)), "name": "Kid secret", "url": "http://192.168.1.3", "private": true}, true); code != 201 {
		t.Fatalf("own private tile: %d %v", code, out)
	}
	raw, _ := json.Marshal(kid.state())
	if !strings.Contains(string(raw), "Kid secret") {
		t.Error("user misses their own private app")
	}
}

// Reordering widgets: each once, and only your own move.
func TestWidgetOrderRights(t *testing.T) {
	s := testServer(t)
	owner := setupOwner(t, s)
	pw := "member-password-test"
	addUser(t, owner, "kid", "user", pw)
	kid := login(t, s, "kid", pw)
	mk := func(c *client, text string) string {
		code, wd, _ := c.do("POST", "/api/plugins/widgets", map[string]any{"plugin": "notes", "settings": map[string]any{"text": text}}, true)
		if code != 201 && code != 200 {
			t.Fatalf("widget: %d %v", code, wd)
		}
		return idOf(t, wd)
	}
	a, b := mk(owner, "shared a"), mk(owner, "shared b")
	mine1, mine2 := mk(kid, "kid 1"), mk(kid, "kid 2")
	order := func() []string {
		var out []string
		for _, wd := range s.loadPlugins(t.Context()).Widgets {
			out = append(out, wd.ID)
		}
		return out
	}
	before := order()
	if code, _, _ := kid.do("PUT", "/api/plugins/widgets/order", []string{a, a, mine1}, true); code != 400 {
		t.Errorf("repeated widget: %d", code)
	}
	if code, _, _ := kid.do("PUT", "/api/plugins/widgets/order", []string{"nope"}, true); code != 400 {
		t.Errorf("unknown widget: %d", code)
	}
	if fmt.Sprint(order()) != fmt.Sprint(before) {
		t.Fatalf("refused order changed something: %v", order())
	}
	// the shared ones are listed last, but only kid's own swap
	if code, out, _ := kid.do("PUT", "/api/plugins/widgets/order", []string{mine2, mine1, b, a}, true); code != 200 {
		t.Fatalf("own order: %d %v", code, out)
	}
	want := []string{}
	for _, id := range before {
		switch id {
		case mine1:
			want = append(want, mine2)
		case mine2:
			want = append(want, mine1)
		default:
			want = append(want, id)
		}
	}
	if fmt.Sprint(order()) != fmt.Sprint(want) {
		t.Errorf("order %v, want %v", order(), want)
	}
}

// History belongs to a user by id: a user named "you", or one who reuses a
// removed user's name, gets nobody else's changes.
func TestHistoryByUserID(t *testing.T) {
	s := testServer(t)
	owner := setupOwner(t, s)
	pw := "member-password-test"
	// a change from before 0.19 ("you", no user id)
	old, err := s.store.AddHistory(t.Context(), store.HistoryEntry{Actor: "you", Source: "browser", Summary: "old change",
		Changes: json.RawMessage("[]"), Undoable: true})
	if err != nil {
		t.Fatal(err)
	}
	addUser(t, owner, "you", "user", pw)
	amyID := addUser(t, owner, "amy", "user", pw)
	you, amy := login(t, s, "you", pw), login(t, s, "amy", pw)
	code, p, _ := amy.do("POST", "/api/pages", map[string]any{"name": "Amy's"}, true)
	if code != 201 && code != 200 {
		t.Fatalf("own page: %d %v", code, p)
	}
	entries := func(c *client) []any {
		_, out, _ := c.do("GET", "/api/history", nil, false)
		es, _ := out["entries"].([]any)
		return es
	}
	if es := entries(amy); len(es) != 1 {
		t.Fatalf("amy's own history: %v", es)
	}
	amyEntry := int64(entries(amy)[0].(map[string]any)["id"].(float64))
	if es := entries(you); len(es) != 0 {
		t.Errorf("a user named you sees others' history: %v", es)
	}
	if code, _, _ := you.do("POST", fmt.Sprintf("/api/history/%d/undo", old.ID), map[string]any{}, true); code != 403 {
		t.Errorf("a user named you undoes the owner's old change: %d", code)
	}
	// amy goes; a new amy gets none of her history
	if code, _, _ := owner.do("DELETE", fmt.Sprintf("/api/users/%d", amyID), nil, true); code != 200 && code != 204 {
		t.Fatalf("delete amy: %d", code)
	}
	addUser(t, owner, "amy", "user", pw)
	amy2 := login(t, s, "amy", pw)
	if es := entries(amy2); len(es) != 0 {
		t.Errorf("new user with a reused name sees the old one's history: %v", es)
	}
	if code, _, _ := amy2.do("POST", fmt.Sprintf("/api/history/%d/undo", amyEntry), map[string]any{}, true); code != 403 {
		t.Errorf("new user with a reused name undoes the old one's change: %d", code)
	}
}

// Admins don't manage each other: people and groups with System are the
// owner's alone.
func TestAdminsLeaveAdminsAlone(t *testing.T) {
	s := testServer(t)
	owner := setupOwner(t, s)
	pw := "member-password-test"
	addUser(t, owner, "boss", "admin", pw)
	other := addUser(t, owner, "boss2", "admin", pw)
	kid := addUser(t, owner, "kid", "user", pw)
	boss := login(t, s, "boss", pw)
	code, g, _ := owner.do("POST", "/api/usergroups", map[string]any{"name": "Sysops", "perms": []string{"own_pages", "system"}}, true)
	if code != 201 && code != 200 {
		t.Fatalf("owner makes a System group: %d %v", code, g)
	}
	sysops := idOf(t, g)
	ops := addUser(t, owner, "ops", sysops, pw)

	for _, uid := range []int64{other, ops} {
		path := fmt.Sprintf("/api/users/%d", uid)
		if code, _, _ := boss.do("PUT", path, map[string]any{"password": "taken-over-password"}, true); code != 403 {
			t.Errorf("admin resets a System user's password: %d", code)
		}
		if code, _, _ := boss.do("PUT", path, map[string]any{"group": "user"}, true); code != 403 {
			t.Errorf("admin moves a System user: %d", code)
		}
		if code, _, _ := boss.do("DELETE", path, nil, true); code != 403 {
			t.Errorf("admin deletes a System user: %d", code)
		}
	}
	if code, _, _ := boss.do("POST", "/api/users", map[string]any{"name": "newadmin", "group": "admin", "password": pw}, true); code != 403 && code != 400 {
		t.Errorf("admin makes an admin: %d", code)
	}
	if code, _, _ := boss.do("PUT", fmt.Sprintf("/api/users/%d", kid), map[string]any{"group": sysops}, true); code != 403 && code != 400 {
		t.Errorf("admin promotes a user into a System group: %d", code)
	}
	if code, _, _ := boss.do("POST", "/api/usergroups", map[string]any{"name": "Mine", "perms": []string{"system"}}, true); code != 403 {
		t.Errorf("admin makes a System group: %d", code)
	}
	if code, _, _ := boss.do("PUT", "/api/usergroups/"+sysops, map[string]any{"name": "Sysops", "perms": []string{"own_pages"}}, true); code != 403 {
		t.Errorf("admin changes a System group: %d", code)
	}
	if code, _, _ := boss.do("DELETE", "/api/usergroups/"+sysops, nil, true); code != 403 {
		t.Errorf("admin removes a System group: %d", code)
	}
	// admins still look after everyone else
	if code, out, _ := boss.do("PUT", fmt.Sprintf("/api/users/%d", kid), map[string]any{"group": "manager"}, true); code != 200 {
		t.Errorf("admin moves a user: %d %v", code, out)
	}
	if code, out, _ := boss.do("POST", "/api/users", map[string]any{"name": "newkid", "group": "user", "password": pw}, true); code != 201 {
		t.Errorf("admin adds a user: %d %v", code, out)
	}
	// and the owner manages admins
	if code, out, _ := owner.do("PUT", fmt.Sprintf("/api/users/%d", other), map[string]any{"group": "manager"}, true); code != 200 {
		t.Errorf("owner moves an admin: %d %v", code, out)
	}
}

// Pictures in use by a profile or a Links widget count as in use.
func TestUploadUsesAvatarsAndLinks(t *testing.T) {
	s := testServer(t)
	owner := setupOwner(t, s)
	ctx := t.Context()
	u, err := s.store.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	u.Avatar = "/uploads/me.png"
	if err := s.store.UpdateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	code, out, _ := owner.do("POST", "/api/plugins/widgets", map[string]any{"plugin": "links", "title": "Bookmarks",
		"settings": map[string]any{"links": []any{map[string]any{"name": "NAS", "url": "http://192.168.1.4", "icon": "/uploads/nas.png"}}}}, true)
	if code != 201 && code != 200 {
		t.Fatalf("links widget: %d %v", code, out)
	}
	uses := s.uploadUses(ctx)
	if len(uses["me.png"]) != 1 || !strings.Contains(uses["me.png"][0], u.Name) {
		t.Errorf("avatar: %v", uses["me.png"])
	}
	if len(uses["nas.png"]) != 1 || !strings.Contains(uses["nas.png"][0], "Bookmarks") {
		t.Errorf("links icon: %v", uses["nas.png"])
	}
}

// A user's undo puts back only what they may change: shared pages that
// their change shifted stay as they are now.
func TestUndoOnlyOwnParts(t *testing.T) {
	s := testServer(t)
	owner := setupOwner(t, s)
	pw := "member-password-test"
	amyID := addUser(t, owner, "amy", "user", pw)
	amy := login(t, s, "amy", pw)
	ctx := t.Context()
	code, p, _ := amy.do("POST", "/api/pages", map[string]any{"name": "Amy's"}, true)
	if code != 201 && code != 200 {
		t.Fatalf("own page: %d %v", code, p)
	}
	pages, _ := s.store.Pages(ctx)
	var home, mine store.Page
	for _, pg := range pages {
		if pg.Owner == 0 && home.ID == 0 {
			home = pg
		}
		if pg.Owner == amyID {
			mine = pg
		}
	}
	// an entry of amy's that also touched the shared Home page
	homeBefore, mineBefore := home, mine
	homeBefore.Name, mineBefore.Name = "Old home", "Old Amy's"
	ch := []change{
		{Key: fmt.Sprintf("page:%d", home.ID), Before: mustRaw(homeBefore), After: mustRaw(home)},
		{Key: fmt.Sprintf("page:%d", mine.ID), Before: mustRaw(mineBefore), After: mustRaw(mine)},
		{Key: "appearance", Before: json.RawMessage(`{"accent":"#000000"}`), After: json.RawMessage(`{"accent":"#4f8cff"}`)},
	}
	e, err := s.store.AddHistory(ctx, store.HistoryEntry{Actor: "amy", UserID: amyID, Source: "browser", Summary: "test",
		Changes: mustRaw(ch), Undoable: true})
	if err != nil {
		t.Fatal(err)
	}
	if code, out, _ := amy.do("POST", fmt.Sprintf("/api/history/%d/undo", e.ID), map[string]any{}, true); code != 200 {
		t.Fatalf("undo: %d %v", code, out)
	}
	if pg, _ := s.page(ctx, home.ID); pg.Name != home.Name {
		t.Errorf("a user's undo changed the shared page: %q", pg.Name)
	}
	if pg, _ := s.page(ctx, mine.ID); pg.Name != "Old Amy's" {
		t.Errorf("own page not undone: %q", pg.Name)
	}
	if s.loadSettings(ctx).Appearance.Accent == "#000000" {
		t.Error("a user's undo changed the appearance")
	}
	// only shared things in it: refused
	e2, _ := s.store.AddHistory(ctx, store.HistoryEntry{Actor: "amy", UserID: amyID, Source: "browser", Summary: "test 2",
		Changes: mustRaw(ch[:1]), Undoable: true})
	if code, _, _ := amy.do("POST", fmt.Sprintf("/api/history/%d/undo", e2.ID), map[string]any{}, true); code == 200 {
		t.Error("undo of shared things only")
	}
}
