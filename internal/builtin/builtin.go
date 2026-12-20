// Package builtin lists the native plugins: plugins from casadash-plugins
// that are compiled into CasaDash and run without the WebAssembly sandbox.
//
// Only add a plugin here after reviewing its code: it runs with CasaDash's
// own rights. It must use in.Fetch / in.GetJSON / in.LAN / in.Log from the
// SDK, so its requests still go through CasaDash's host and LAN rules.
package builtin

import (
	"fmt"
	"io/fs"

	"github.com/robogrikis/casadash-plugins/plugins/karakeep"
	"github.com/robogrikis/casadash-plugins/plugins/pihole"
	"github.com/robogrikis/casadash-plugins/plugins/ps5"
	"github.com/robogrikis/casadash-plugins/plugins/pulse"
	"github.com/robogrikis/casadash-plugins/sdk"
	"github.com/robogrikis/casadash-plugins/sdk/ui"

	"github.com/robogrikis/casadash/internal/plugins"
)

type native struct {
	files fs.FS // manifest.json, README.md, optional ui.html
	run   plugins.NativeFunc
}

var natives = []native{
	{pulse.Files, sdk.Native(pulse.Run)},
	{pihole.Files, sdk.Native(pihole.Run)},
	{ps5.Files, sdk.Native(ps5.Run)},
	{karakeep.Files, sdk.Native(karakeep.Run)},
}

// Load returns the native plugins' packages and run functions by id.
func Load() ([]plugins.Package, map[string]plugins.NativeFunc, error) {
	var pkgs []plugins.Package
	runs := map[string]plugins.NativeFunc{}
	for _, n := range natives {
		b, err := fs.ReadFile(n.files, "manifest.json")
		if err != nil {
			return nil, nil, err
		}
		m, err := plugins.ParseNative(b)
		if err != nil {
			return nil, nil, fmt.Errorf("native plugin: %w", err)
		}
		readme, _ := fs.ReadFile(n.files, "README.md")
		p := plugins.Package{Manifest: m, Readme: string(readme), Native: true}
		if m.UI != "" {
			html, err := fs.ReadFile(n.files, m.UI)
			if err != nil {
				return nil, nil, fmt.Errorf("native plugin %s: %w", m.ID, err)
			}
			p.UI = string(ui.Inline(html))
		}
		pkgs = append(pkgs, p)
		runs[m.ID] = n.run
	}
	return pkgs, runs, nil
}
