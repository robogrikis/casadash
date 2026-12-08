// Package bundled embeds the Light plugins that shipped inside CasaDash up
// to 0.7. Since 0.8 they live in the casadash-plugins repository and are
// installed from there; these copies are only used to keep existing installs
// working without a download, and for the RSS widget on a fresh install.
// Change a plugin in casadash-plugins first, then copy it here.
package bundled

import "embed"

//go:embed */manifest.json */README.md
var FS embed.FS
