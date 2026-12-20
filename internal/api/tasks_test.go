package api

import (
	"context"
	"log"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/robogrikis/casadash/internal/diag"
)

// Settings → Background tasks and Logs: admin only, "Run now" works and
// respects the switches, the logs keep addresses but never secrets.
func TestTasksAndLogs(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()

	// signed out: refused
	for _, p := range []string{"/api/tasks", "/api/logs"} {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		if rec.Code != 401 && rec.Code != 403 {
			t.Fatalf("%s without login: %d", p, rec.Code)
		}
	}

	code, out := call(t, s.handleTasks, "GET", "/api/tasks", nil)
	if code != 200 {
		t.Fatalf("tasks: %d", code)
	}
	ids := map[string]map[string]any{}
	for _, x := range out["tasks"].([]any) {
		m := x.(map[string]any)
		ids[m["id"].(string)] = m
	}
	for _, id := range []string{"health", "notify", "tokens", "detected", "releases", "projects", "update", "restore"} {
		if ids[id] == nil {
			t.Fatalf("task %s missing: %v", id, ids)
		}
	}
	if ids["releases"]["on"] != false || ids["releases"]["canRun"] != false {
		t.Fatalf("release notifications are off by default: %v", ids["releases"])
	}

	// a switched-off check doesn't run by hand either (it would contact GitHub)
	if code, _ := call(t, s.handleTaskRun, "POST", "/", nil, "id", "releases"); code != 409 {
		t.Fatalf("off task ran: %d", code)
	}
	if code, _ := call(t, s.handleTaskRun, "POST", "/", nil, "id", "nope"); code != 404 {
		t.Fatalf("unknown task: %d", code)
	}
	if code, _ := call(t, s.handleTaskRun, "POST", "/", nil, "id", "widget:nope"); code != 404 {
		t.Fatalf("unknown widget: %d", code)
	}

	// restore point by hand
	before, _ := s.store.RestorePoints(ctx)
	if code, _ := call(t, s.handleTaskRun, "POST", "/", nil, "id", "restore"); code != 200 {
		t.Fatalf("restore: %d", code)
	}
	after, _ := s.store.RestorePoints(ctx)
	if len(after) != len(before)+1 {
		t.Fatalf("no restore point: %d -> %d", len(before), len(after))
	}
	if code, _ := call(t, s.handleTaskRun, "POST", "/", nil, "id", "health"); code != 200 {
		t.Fatalf("health: %d", code)
	}

	// logs: secrets hidden, addresses kept
	const agentToken = "agent-0123456789abcdef-test"
	st := s.loadSettings(ctx)
	st.Docker = []DockerEndpoint{{ID: "d1", Name: "Docker", URL: "http://192.168.1.77:9380", Token: agentToken}}
	if err := s.store.SetJSON(ctx, "settings", st); err != nil {
		t.Fatal(err)
	}
	ring := diag.NewRing(20)
	s.logs = ring
	log.New(ring, "", 0).Printf("agent at 192.168.1.77 refused token %s and cdt_abcdefghijkl234567", agentToken)
	code, out = call(t, s.handleLogs, "GET", "/api/logs", nil)
	lines := out["lines"].([]any)
	if code != 200 || len(lines) != 1 {
		t.Fatalf("logs: %d %v", code, out)
	}
	l := lines[0].(string)
	if strings.Contains(l, agentToken) || strings.Contains(l, "cdt_abcdefghijkl234567") || !strings.Contains(l, "192.168.1.77") {
		t.Fatalf("log line: %s", l)
	}
}
