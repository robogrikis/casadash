package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

const lanManifest = `{"api":1,"id":"lantest","name":"LAN test","version":"1.0.0",
 "settings":[{"key":"ip","label":"IP","type":"text"}],
 "permissions":{"lan":true},
 "actions":[{"id":"go","label":"Go"}],
 "code":{"every":"1m"}}`

// lanPlugin runs the LAN requests it gets in settings.reqs and returns
// the answers in its state.
func lanPlugin(_ context.Context, input []byte, _ func([]byte) []byte, lan func([]byte) []byte, _ func(string)) []byte {
	var in struct {
		Settings struct {
			Reqs []json.RawMessage `json:"reqs"`
		} `json:"settings"`
		State json.RawMessage `json:"state"`
	}
	_ = json.Unmarshal(input, &in)
	answers := []json.RawMessage{}
	for _, r := range in.Settings.Reqs {
		answers = append(answers, lan(r))
	}
	b, _ := json.Marshal(map[string]any{"state": map[string]any{"seen": string(in.State), "answers": answers},
		"suggestions": []map[string]string{
			{"key": "port:1", "name": "Web", "url": "http://192.168.1.9:6969/"},
			{"key": "port:1", "name": "dup", "url": "http://192.168.1.9:1/"},
			{"key": "bad", "name": "js", "url": "javascript:alert(1)"},
		}})
	return b
}

func lanEngine(t *testing.T) (*Engine, *Manifest) {
	t.Helper()
	m, err := ParseNative([]byte(lanManifest))
	if err != nil {
		t.Fatal(err)
	}
	e := NewEngine("test")
	e.Natives = map[string]NativeFunc{"lantest": lanPlugin}
	e.lanAddrOK = func(a netip.Addr) bool { return a.IsLoopback() || isPrivate(a) }
	return e, m
}

// lanRun runs the requests and returns the decoded answers.
func lanRun(t *testing.T, e *Engine, m *Manifest, opts RunOpts, ip string, reqs ...any) []lanResp {
	t.Helper()
	// settings normally come from CleanSettings; reqs is a test-only key
	settings := map[string]any{"ip": ip, "reqs": reqs}
	res, err := e.Run(WithRun(context.Background(), opts), m, settings)
	if err != nil {
		t.Fatal(err)
	}
	var st struct{ Answers []lanResp }
	if err := json.Unmarshal(res.State, &st); err != nil {
		t.Fatalf("%s: %v", res.State, err)
	}
	return st.Answers
}

func fakePS5(t *testing.T) int {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	go func() {
		buf := make([]byte, 512)
		for {
			n, from, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			if strings.HasPrefix(string(buf[:n]), "SRCH * HTTP/1.1\ndevice-discovery-protocol-version:00030010") {
				_, _ = conn.WriteToUDP([]byte("HTTP/1.1 620 Server Standby\nhost-id:0123456789AB\nhost-type:PS5\nhost-name:PS5-test\nsystem-version:09000000\nrunning-app-name:Test Game\nrunning-app-titleid:PPSA00000\n"), from)
			}
		}
	}()
	return conn.LocalAddr().(*net.UDPAddr).Port
}

func TestLANOperations(t *testing.T) {
	e, m := lanEngine(t)
	e.ddpPort = fakePS5(t)
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Server", "etaHEN")
		fmt.Fprint(w, "<html><head><TITLE>\n  PS5 &amp; Web  </TITLE></head></html>")
	}))
	defer web.Close()
	u, _ := url.Parse(web.URL)
	port, _ := strconv.Atoi(u.Port())
	closed := freePort(t)
	opts := RunOpts{Widget: "w1", LAN: true, State: json.RawMessage(`{"ports":[1]}`)}

	got := lanRun(t, e, m, opts, "127.0.0.1",
		map[string]any{"op": "ddp", "host": "127.0.0.1"},
		map[string]any{"op": "scan", "host": "127.0.0.1", "ports": []int{port, closed}},
		map[string]any{"op": "sniff", "host": "127.0.0.1", "ports": []int{port, closed}},
	)
	if d := got[0].Devices; len(d) != 1 || d[0].Status != 620 || d[0].Fields["host-name"] != "PS5-test" || d[0].Fields["running-app-name"] != "Test Game" || d[0].IP != "127.0.0.1" {
		t.Errorf("ddp: %+v", got[0])
	}
	if o := got[1].Open; len(o) != 1 || o[0] != port || got[1].Partial {
		t.Errorf("scan: %+v", got[1])
	}
	if p := got[2].Pages; len(p) != 1 || p[0].Title != "PS5 & Web" || p[0].Server != "etaHEN" || p[0].Status != 200 || p[0].URL != "http://"+u.Host+"/" {
		t.Errorf("sniff: %+v", got[2])
	}

	// an address found by DDP may be scanned later without being typed
	got = lanRun(t, e, m, opts, "", map[string]any{"op": "scan", "host": "127.0.0.1", "ports": []int{port}})
	if got[0].Error != "" || len(got[0].Open) != 1 {
		t.Errorf("scan of a DDP address: %+v", got[0])
	}
	// ...but not by another widget
	got = lanRun(t, e, m, RunOpts{Widget: "w2", LAN: true}, "", map[string]any{"op": "scan", "host": "127.0.0.1", "ports": []int{port}})
	if !strings.Contains(got[0].Error, "neither set") {
		t.Errorf("other widget: %+v", got[0])
	}
}

func TestLANStateAndSuggestions(t *testing.T) {
	e, m := lanEngine(t)
	res, err := e.Run(WithRun(context.Background(), RunOpts{Widget: "w1", LAN: true, State: json.RawMessage(`{"a":1}`)}), m, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(res.State), `"seen":"{\"a\":1}"`) {
		t.Errorf("state: %s", res.State)
	}
	if len(res.Suggestions) != 1 || res.Suggestions[0].URL != "http://192.168.1.9:6969/" {
		t.Errorf("suggestions: %+v", res.Suggestions)
	}
	b, _ := json.Marshal(res)
	if strings.Contains(string(b), "seen") {
		t.Errorf("state reaches the browser: %s", b)
	}
}

func TestLANRefusals(t *testing.T) {
	e, m := lanEngine(t)
	scan := func(host string) map[string]any {
		return map[string]any{"op": "scan", "host": host, "ports": []int{80}}
	}
	cases := []struct {
		name string
		opts RunOpts
		ip   string
		req  any
		want string
	}{
		{"not granted", RunOpts{LAN: false}, "127.0.0.1", scan("127.0.0.1"), "not granted"},
		{"not typed or found", RunOpts{LAN: true}, "192.168.1.5", scan("192.168.1.6"), "neither set"},
		{"public address", RunOpts{LAN: true}, "203.0.113.5", scan("203.0.113.5"), "only private"},
		{"host name", RunOpts{LAN: true}, "127.0.0.1", scan("localhost"), "IP address"},
		{"too many ports", RunOpts{LAN: true}, "127.0.0.1", map[string]any{"op": "scan", "host": "127.0.0.1", "from": 1, "to": 9001}, "at most"},
		{"bad range", RunOpts{LAN: true}, "127.0.0.1", map[string]any{"op": "scan", "host": "127.0.0.1", "from": 0, "to": 70000}, "between"},
		{"sniff too many", RunOpts{LAN: true}, "127.0.0.1", map[string]any{"op": "sniff", "host": "127.0.0.1", "from": 1000, "to": 1040}, "at most 32"},
		{"ddp to an address not typed", RunOpts{LAN: true}, "", map[string]any{"op": "ddp", "host": "192.168.1.5"}, "goes to everyone"},
		{"unknown op", RunOpts{LAN: true}, "127.0.0.1", map[string]any{"op": "shell"}, "unknown"},
	}
	for _, c := range cases {
		got := lanRun(t, e, m, c.opts, c.ip, c.req)
		if !strings.Contains(got[0].Error, c.want) {
			t.Errorf("%s: %+v", c.name, got[0])
		}
	}
	// the default rule refuses loopback
	e.lanAddrOK = nil
	if got := lanRun(t, e, m, RunOpts{LAN: true}, "127.0.0.1", scan("127.0.0.1")); !strings.Contains(got[0].Error, "only private") {
		t.Errorf("loopback: %+v", got[0])
	}
	// at most lanCallsPerRun operations
	var reqs []any
	for range lanCallsPerRun + 1 {
		reqs = append(reqs, map[string]any{"op": "nothing"})
	}
	got := lanRun(t, e, m, RunOpts{LAN: true}, "", reqs...)
	if !strings.Contains(got[lanCallsPerRun].Error, "more than") {
		t.Errorf("call limit: %+v", got[lanCallsPerRun])
	}
	// a plugin without the permission is refused even when granted
	m2 := *m
	m2.Permissions.LAN = false
	if got := lanRun(t, e, &m2, RunOpts{LAN: true}, "127.0.0.1", scan("127.0.0.1")); !strings.Contains(got[0].Error, "manifest does not ask") {
		t.Errorf("no permission: %+v", got[0])
	}
}

func TestLANOnlyNative(t *testing.T) {
	sha := strings.Repeat("a", 64)
	_, err := Parse([]byte(`{"api":1,"id":"x","name":"X","version":"1.0.0","permissions":{"lan":true},"code":{"wasm":"x.wasm","sha256":"` + sha + `"}}`))
	if err == nil || !strings.Contains(err.Error(), "permissions.lan") {
		t.Fatalf("downloaded plugin with lan: %v", err)
	}
}

func TestParseDDPAndTitle(t *testing.T) {
	d, ok := parseDDP([]byte("HTTP/1.1 200 Ok\r\nhost-name:My PS5\r\nhost-type:PS5\r\n"))
	if !ok || d.Status != 200 || d.Fields["host-name"] != "My PS5" {
		t.Errorf("%+v %v", d, ok)
	}
	if _, ok := parseDDP([]byte("garbage")); ok {
		t.Error("garbage parsed")
	}
	for in, want := range map[string]string{
		"<title>A</title>":              "A",
		"<title lang=en>B &lt;</title>": "B <",
		"no title":                      "",
		"<title>unclosed":               "",
	} {
		if got := pageTitle([]byte(in)); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestSubnetBroadcasts(t *testing.T) {
	for _, b := range subnetBroadcasts() {
		if !b.Is4() || !b.IsPrivate() {
			t.Errorf("not a private IPv4 broadcast: %s", b)
		}
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := l.Addr().(*net.TCPAddr).Port
	l.Close()
	return p
}
