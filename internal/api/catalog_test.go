package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPluginCatalog(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"api":1,"plugins":[
			{"id":"pihole","name":"Pi-hole","version":"1.0.0","manifest":"pihole/manifest.json","homepage":"javascript:alert(1)"},
			{"id":"pulse","name":"Pulse","version":"1.1.0","manifest":"pulse/manifest.json","homepage":"https://example.com/pulse"}]}`))
	}))
	defer srv.Close()
	s := testServer(t)
	s.catalogURL = srv.URL + "/dist/catalog.json"
	code, out := call(t, s.handlePluginCatalog, "GET", "/", nil)
	if code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	ps := out["plugins"].([]any)
	if len(ps) != 1 {
		t.Fatalf("Pulse is built in and should not be offered: %v", ps)
	}
	first := ps[0].(map[string]any)
	if first["manifest"] != srv.URL+"/dist/pihole/manifest.json" || first["homepage"] != nil {
		t.Errorf("entry: %v", first)
	}
	call(t, s.handlePluginCatalog, "GET", "/", nil)
	if hits != 1 {
		t.Errorf("catalog not cached: %d fetches", hits)
	}
}
