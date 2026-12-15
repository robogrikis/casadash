package docker

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const list = `[
 {"Id":"aaa","Names":["/media-jellyfin-1"],"Image":"jellyfin/jellyfin:latest","State":"running","Status":"Up 2 hours",
  "Labels":{"com.docker.compose.project":"media"},
  "Ports":[{"PrivatePort":8096,"PublicPort":8096,"Type":"tcp"},{"PrivatePort":8096,"PublicPort":8096,"Type":"tcp"}]},
 {"Id":"bbb","Names":["/radarr"],"Image":"lscr.io/linuxserver/radarr","State":"running","Status":"Up",
  "Labels":{"homepage.name":"Radarr","homepage.href":"https://radarr.lan","homepage.group":"Media"},"Ports":[]},
 {"Id":"ddd","Names":["/qbit"],"Image":"qbittorrent","State":"running","Status":"Up",
  "Labels":{},"Ports":[{"PrivatePort":8080,"PublicPort":8081,"Type":"tcp"},{"PrivatePort":6881,"PublicPort":6881,"Type":"tcp"},{"PrivatePort":6881,"PublicPort":6881,"Type":"udp"}]},
 {"Id":"ccc","Names":["/old"],"Image":"busybox","State":"exited","Status":"Exited (0)","Labels":{},"Ports":[{"PrivatePort":80,"PublicPort":8080,"Type":"tcp"}]}
]`

func TestListActionSuggest(t *testing.T) {
	var actions []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/containers/json":
			_, _ = w.Write([]byte(list))
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/containers/"):
			actions = append(actions, r.URL.Path)
			if strings.HasSuffix(r.URL.Path, "/stop") {
				w.WriteHeader(http.StatusForbidden) // blocked by agent/proxy
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	if _, err := mustNew(t, srv.URL, "wrong").List(context.Background()); err == nil || !strings.Contains(err.Error(), "token") {
		t.Errorf("wrong token should fail with a hint, got %v", err)
	}
	c := mustNew(t, "tcp://"+strings.TrimPrefix(srv.URL, "http://"), "tok")
	cs, err := c.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 4 || cs[0].Project != "" && cs[len(cs)-1].Project != "media" {
		t.Fatalf("list: %+v", cs)
	}
	var jf Container
	for _, x := range cs {
		if x.ID == "aaa" {
			jf = x
		}
	}
	if len(jf.Ports) != 1 || jf.Name != "media-jellyfin-1" {
		t.Errorf("ports not deduped or bad name: %+v", jf)
	}

	if err := c.Action(context.Background(), "aaa", "restart"); err != nil {
		t.Fatal(err)
	}
	if err := c.Action(context.Background(), "aaa", "stop"); err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Errorf("want blocked hint, got %v", err)
	}
	if err := c.Action(context.Background(), "aaa", "kill"); err != ErrBadAction {
		t.Errorf("kill should be rejected, got %v", err)
	}
	if err := c.Action(context.Background(), "../images", "start"); err == nil {
		t.Error("path traversal id accepted")
	}
	if len(actions) != 2 {
		t.Errorf("actions sent: %v", actions)
	}

	sg := Suggest(cs, "192.168.1.50")
	if len(sg) != 3 { // qbit's torrent port 6881 isn't a web page
		t.Fatalf("suggestions: %+v", sg)
	}
	got := map[string]Suggestion{}
	for _, s := range sg {
		got[s.Name] = s
	}
	if s := got["Jellyfin"]; s.URL != "http://192.168.1.50:8096" || s.Icon != "jellyfin" {
		t.Errorf("jellyfin suggestion: %+v", s)
	}
	if s := got["Qbit"]; s.URL != "http://192.168.1.50:8081" || s.Port != 8081 {
		t.Errorf("web port: %+v", got)
	}
	if s := got["Radarr"]; s.URL != "https://radarr.lan" || s.Group != "Media" || s.Icon != "radarr" {
		t.Errorf("label suggestion: %+v", s)
	}
}

func TestNewSchemes(t *testing.T) {
	for _, ok := range []string{"unix:///var/run/docker.sock", "tcp://proxy:2375", "http://x:2375", "https://x:2376"} {
		if _, err := New(ok, ""); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	if _, err := New("ftp://x", ""); err == nil {
		t.Error("ftp accepted")
	}
}

func mustNew(t *testing.T, ep, tok string) *Client {
	t.Helper()
	c, err := New(ep, tok)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestSuggestSkipsNonWeb(t *testing.T) {
	cs := []Container{
		{Name: "samba", Image: "dperson/samba", State: "running", Ports: []Port{{Private: 445, Public: 445, Type: "tcp"}}},
		{Name: "vpn", Image: "qmcgaw/gluetun", State: "running", Ports: []Port{{Private: 6881, Public: 6881, Type: "tcp"}, {Private: 8000, Public: 8000, Type: "tcp"}}},
		{Name: "agent", Image: "ghcr.io/robogrikis/casadash:latest", State: "running", Ports: []Port{{Private: 9380, Public: 9380, Type: "tcp"}}},
	}
	got := Suggest(cs, "192.168.1.50")
	if len(got) != 1 || got[0].URL != "http://192.168.1.50:8000" {
		t.Errorf("suggestions: %+v", got)
	}
}
