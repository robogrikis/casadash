package builtin

import (
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	pkgs, runs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) == 0 || len(pkgs) != len(runs) {
		t.Fatalf("%d packages, %d run functions", len(pkgs), len(runs))
	}
	for _, p := range pkgs {
		m := p.Manifest
		if !p.Native || !m.Native || m.Code == nil || runs[m.ID] == nil || p.Readme == "" {
			t.Errorf("%s: %+v", m.ID, p)
		}
		if m.UI != "" && (strings.Contains(p.UI, `src="casadash.js"`) || !strings.Contains(p.UI, "const casadash")) {
			t.Errorf("%s: UI helper not inlined", m.ID)
		}
	}
}
