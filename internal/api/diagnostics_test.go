package api

import (
	"context"
	"encoding/json"
	"log"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/robogrikis/casadash/internal/diag"
	"github.com/robogrikis/casadash/internal/store"
)

// The diagnostics report must not contain names, addresses or secrets,
// wherever they turn up: settings, plugin errors, health checks or logs.
func TestDiagnosticsHidesPrivateData(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	ring := diag.NewRing(50)
	s.logs = ring
	const (
		agentToken = "agent-0123456789abcdef-test"
		pulseURL   = "http://pulse.example.invalid:7655"
		tileName   = "My Private Tile"
	)

	st := s.loadSettings(ctx)
	st.Pulse = &PulseConfig{URL: pulseURL, Token: testPulseToken}
	st.Widgets.Pulse = true
	st.Docker = []DockerEndpoint{{ID: "d1", Name: "Docker", URL: "http://docker1.example.invalid:9380", Token: agentToken, HostAddr: "192.168.1.77"}}
	if err := s.store.SetJSON(ctx, "settings", st); err != nil {
		t.Fatal(err)
	}
	g, _ := s.store.CreateGroup(ctx, 1, "Private Group")
	if _, err := s.store.CreateTile(ctx, store.Tile{GroupID: g.ID, Name: tileName, URL: "http://nas.example.invalid:5000", Ping: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.migrate(ctx); err != nil { // makes a Pulse widget
		t.Fatal(err)
	}
	wid := s.loadPlugins(ctx).Widgets[0].ID
	if code, out := call(t, s.handleWidgetData, "GET", "/", nil, "id", wid); code != 200 || out["error"] == nil {
		t.Fatalf("expected a failed run: %d %v", code, out)
	}
	// sign-in settings and user names stay out too
	const ssoSecret = "sso-0123456789abcdef-test"
	if err := s.store.SetJSON(ctx, "signin", SignIn{OIDC: OIDCConfig{Issuer: "https://auth.example.invalid/app", ClientID: "client-0123456789abcdef-test",
		ClientSecret: ssoSecret, PublicURL: "https://dash2.example.invalid"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.CreateUser(ctx, store.User{Name: "kid@example.org", Group: store.GroupUser, DisplayName: "Little Kiddo"}); err != nil {
		t.Fatal(err)
	}
	logger := log.New(ring, "", 0)
	logger.Printf("sso: %s (%s) from %s with %s refused", "kid@example.org", "Little Kiddo", "https://auth.example.invalid/app", ssoSecret)
	logger.Printf("agent %s token %s failed at 192.168.1.77, nas.example.invalid and owner@example.com", "docker1.example.invalid", agentToken)

	req := httptest.NewRequest("GET", "/api/diagnostics", nil)
	req.Host = "dash.example.invalid:3000"
	rec := httptest.NewRecorder()
	s.handleDiagnostics(rec, req)
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Disposition"), "casadash-diagnostics-") {
		t.Fatalf("%d %v", rec.Code, rec.Header())
	}
	for _, leak := range []string{agentToken, testPulseToken, "example.invalid", "192.168.1.77", "owner@example.com", tileName, "Private Group", ssoSecret, "client-0123456789abcdef-test", "kid@example.org", "Little Kiddo"} {
		if strings.Contains(body, leak) {
			t.Errorf("report contains %q:\n%s", leak, body)
		}
	}

	var rep diagReport
	if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if len(rep.Widgets) != 1 || rep.Widgets[0].Runs == nil || rep.Widgets[0].Runs.Errors != 1 || rep.Widgets[0].Runs.LastError == "" {
		t.Fatalf("widget runs: %+v", rep.Widgets)
	}
	if rep.Widgets[0].Settings["token"] != "(set)" || rep.Widgets[0].Settings["url"] != "(set)" {
		t.Errorf("settings: %v", rep.Widgets[0].Settings)
	}
	if len(rep.Plugins) == 0 || len(rep.Docker) != 1 || !rep.Docker[0].HasToken || rep.Dashboard.Tiles != 1 || rep.CasaDash.Version != "test" {
		t.Errorf("report: %+v", rep)
	}
	if len(rep.Log) == 0 || !strings.Contains(rep.Log[len(rep.Log)-1], "<host-") || !strings.Contains(rep.Log[len(rep.Log)-1], "••••") {
		t.Errorf("log: %q", rep.Log)
	}
}
