// Command workbench writes the workbench UI of the argus-core release go.mod pins into a folder, for the edge Worker
// to serve as static assets (edge/scripts/sync-assets.mjs and deploy/images/edge.Dockerfile):
//
//	go run ./tools/workbench DIR
//
// It compiles nothing but the files themselves, so it is quick. DIR must not hold other files of the same names.
package main

import (
	"fmt"
	"os"

	"github.com/gstamatakis95/argus-core/src/ontosvc/static"
)

// main writes the files and exits with 1 on failure.
func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: go run ./tools/workbench DIR")
		os.Exit(2)
	}
	if err := os.CopyFS(os.Args[1], static.App()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
