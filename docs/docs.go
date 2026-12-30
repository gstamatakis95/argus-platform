// Package docs embeds the platform's guides with their diagrams, which argus-platform shows at /docs/platform/ beside
// core's.
package docs

import (
	"embed"
)

// Files holds the guides, their menu (site.json) and the diagrams.
//
//go:embed pages/*.html site.json diagrams/*.svg
var Files embed.FS
