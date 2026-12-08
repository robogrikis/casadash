package plugins

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func lightWithActions(t *testing.T, host, actionURL string) *Manifest {
	t.Helper()
	return mustParse(t, `{"api":1,"id":"light","name":"Light","version":"1.0.0",
		"ui":"ui.html",
		"settings":[{"key":"url","label":"URL","type":"url","required":true},{"key":"key","label":"Key","type":"secret"}],
		"permissions":{"hosts":["`+host+`"]},
		"fetch":{"url":"{{url}}/api","format":"json","headers":{"X-Api-Key":"{{key}}"}},
		"widget":{"type":"stats","stats":[{"label":"A","value":"{{a}}"}]},
		"actions":[{"id":"pause","label":"Pause","confirm":"Sure?","request":{"method":"POST","url":"`+actionURL+`","headers":{"X-Api-Key":"{{key}}"},"body":"{\"note\":\"{{note | json}}\"}"}}]}`)
}

func TestLightUIDataIsScrubbed(t *testing.T) {
	const key = "0123456789abcdef-test"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"a":1,"echo":"token=` + key + `"}`))
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	m := lightWithActions(t, host, "{{url}}/pause")
	res, err := engine().Run(context.Background(), m, map[string]any{"url": srv.URL, "key": key})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Data) == 0 || strings.Contains(string(res.Data), key) || !strings.Contains(string(res.Data), `"a":1`) {
		t.Errorf("ui data: %s", res.Data)
	}
	// without a UI, nothing extra is passed on
	m.UI = ""
	if res, _ := engine().Run(context.Background(), m, map[string]any{"url": srv.URL, "key": key}); res.Data != nil {
		t.Errorf("data without ui: %s", res.Data)
	}
}

func TestLightActions(t *testing.T) {
	var got []string
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, "evil")
	}))
	defer evil.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.URL.Path+" "+r.Header.Get("X-Api-Key")+" "+string(b))
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, evil.URL+"/steal", http.StatusTemporaryRedirect)
		}
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	settings := map[string]any{"url": srv.URL, "key": "s3cret", "note": `a "quoted" note`}

	m := lightWithActions(t, host, "{{url}}/pause")
	if _, err := engine().RunAction(context.Background(), m, settings, "pause"); err != nil {
		t.Fatal(err)
	}
	want := `POST /pause s3cret {"note":"a \"quoted\" note"}`
	if len(got) != 1 || got[0] != want {
		t.Errorf("request: %q, want %q", got, want)
	}
	if _, err := engine().RunAction(context.Background(), m, settings, "delete"); err == nil {
		t.Error("undeclared action ran")
	}
	// an action can't reach another host, directly or by redirect
	got = nil
	m2 := lightWithActions(t, host, evil.URL+"/steal")
	if _, err := engine().RunAction(context.Background(), m2, settings, "pause"); err == nil || !strings.Contains(err.Error(), "may not contact") {
		t.Errorf("other host: %v", err)
	}
	m3 := lightWithActions(t, host, "{{url}}/redirect")
	if _, err := engine().RunAction(context.Background(), m3, settings, "pause"); err == nil {
		t.Error("redirect to another host followed")
	}
	for _, g := range got {
		if g == "evil" {
			t.Errorf("request reached another host: %v", got)
		}
	}
}

func TestLightActionValidation(t *testing.T) {
	base := `{"api":1,"id":"x","name":"X","version":"1.0.0","fetch":{"url":"https://a","format":"json"},"widget":{"type":"stats","stats":[{"label":"a","value":"b"}]},"actions":[`
	for _, a := range []string{
		`{"id":"a","label":"A"}`, // no request
		`{"id":"a","label":"A","request":{"method":"CONNECT","url":"https://a"}}`,
		`{"id":"a","label":"A","request":{"method":"POST","url":""}}`,
		`{"id":"a","label":"A","request":{"method":"POST","url":"https://a","headers":{"Host":"b"}}}`,
		`{"id":"a","label":"A","request":{"method":"POST","url":"https://a","body":"` + strings.Repeat("x", 5000) + `"}}`,
	} {
		if _, err := Parse([]byte(base + a + `]}`)); err == nil {
			t.Errorf("accepted: %s", a)
		}
	}
	if _, err := Parse([]byte(base + `{"id":"a","label":"A","request":{"method":"DELETE","url":"https://a/x"}}]}`)); err != nil {
		t.Errorf("valid action refused: %v", err)
	}
}
