package plugins

import "testing"

func TestManifestMinCasaDash(t *testing.T) {
	mk := func(extra string) []byte {
		return []byte(`{"api":1,"id":"x","name":"X","version":"1.0.0"` + extra +
			`,"fetch":{"url":"https://example.com/feed","format":"feed"},"widget":{"type":"list","items":"items","item":{"title":"{{.title}}"}}}`)
	}
	m, err := Parse(mk(`,"minCasaDash":"0.20.0"`))
	if err != nil || m.MinCasaDash != "0.20.0" {
		t.Fatalf("%v %+v", err, m)
	}
	for _, bad := range []string{`"v0.20.0"`, `"0.20"`, `"soon"`, `"0.20.0-rc1"`} {
		if _, err := Parse(mk(`,"minCasaDash":` + bad)); err == nil {
			t.Errorf("accepted minCasaDash %s", bad)
		}
	}
	// read even when the rest of the manifest is from a newer CasaDash
	if got := MinCasaDash(mk(`,"minCasaDash":"0.21.0","somethingNew":{"a":1}`)); got != "0.21.0" {
		t.Errorf("MinCasaDash = %q", got)
	}
	for _, b := range []string{`{"minCasaDash":"later"}`, `not json`, `{}`} {
		if got := MinCasaDash([]byte(b)); got != "" {
			t.Errorf("MinCasaDash(%s) = %q", b, got)
		}
	}
}
