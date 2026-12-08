// Package bundled embeds the plugins that ship with CasaDash.
// Each folder holds a manifest.json and a README.md; see docs/plugins.md.
package bundled

import "embed"

//go:embed */manifest.json */README.md
var FS embed.FS
