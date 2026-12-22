// Command diagrams draws every diagram in docs/diagrams. Run it after changing a drawing, and with -check in CI.
//
// A diagram is a function that places things by hand on a canvas 960 wide. The look, the layout check and what each
// colour means come from argus-core's package tools/draw.
package main

import "github.com/gstamatakis95/argus-core/tools/draw"

// Short names for what every drawing uses.
type (
	canvas = draw.Canvas
	pt     = draw.Point
)

// book lists every diagram by file name.
var book = draw.Book{
	"overview":        overview,
	"two-repos":       twoRepos,
	"one-request":     oneRequest,
	"write-to-search": writeToSearch,
	"local-and-cloud": localAndCloud,
	"upload":          upload,
	"fair-queue":      fairQueue,
	"invite":          invite,
	"permissions":     permissions,
	"who-asks":        whoAsks,
	"telemetry":       telemetry,
	"dashboards":      dashboards,
	"stacks":          stacks,
	"deployment":      deployment,
	"front-door":      frontDoor,
	"credentials":     credentials,
	"organization":    organization,
	"wiki-tap":        wikiTap,
	"pull-request":    pullRequest,
}

// main draws the book.
func main() { book.Main("docs/diagrams") }
