package plugins

import (
	"fmt"
	"io/fs"
	"path"
	"sort"
)

// Package is a plugin as shipped or installed: its manifest and README.
type Package struct {
	Manifest *Manifest `json:"manifest"`
	Readme   string    `json:"readme"`
	UI       string    `json:"-"`                // the plugin's own widget UI (HTML), if any
	Native   bool      `json:"native,omitempty"` // compiled into CasaDash
}

// LoadCatalog reads every <dir>/manifest.json (+ README.md) in fsys.
func LoadCatalog(fsys fs.FS) ([]Package, error) {
	dirs, err := fs.Glob(fsys, "*/manifest.json")
	if err != nil {
		return nil, err
	}
	var out []Package
	for _, p := range dirs {
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return nil, err
		}
		m, err := Parse(b)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		if dir := path.Dir(p); dir != m.ID {
			return nil, fmt.Errorf("%s: folder name must equal id %q", p, m.ID)
		}
		readme, _ := fs.ReadFile(fsys, path.Join(path.Dir(p), "README.md"))
		out = append(out, Package{Manifest: m, Readme: string(readme)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Manifest.Name < out[j].Manifest.Name })
	return out, nil
}
