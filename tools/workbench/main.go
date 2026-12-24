// Command workbench writes the workbench UI of the argus-core release go.mod pins into a folder, for the edge Worker
// to serve as static assets (edge/scripts/sync-assets.mjs and deploy/images/edge.Dockerfile):
//
//	go run ./tools/workbench DIR
//
// With ARGUS_RUM_APPLICATION_ID and ARGUS_RUM_CLIENT_TOKEN set, the page also loads Datadog's browser monitoring, as it
// does when core serves it. DD_ENV and DD_VERSION say which deploy the sessions belong to.
//
// It compiles nothing but the files themselves, so it is quick. DIR must not hold other files of the same names.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/gstamatakis95/argus-core/workbench"
)

// main writes the files and exits with 1 on failure.
func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: go run ./tools/workbench DIR")
		os.Exit(2)
	}
	if err := write(os.Args[1], os.Getenv("DD_VERSION")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// write puts the files into dir, with the monitoring script in the page when it is set up. The page is there by then
// and keeps the rights the copy gave it.
func write(dir, version string) error {
	if err := os.CopyFS(dir, workbench.App()); err != nil {
		return err
	}
	index := filepath.Join(dir, "index.html")
	page, err := os.ReadFile(index)
	if err != nil {
		return err
	}
	return os.WriteFile(index, workbench.Monitored(page, version), 0o600)
}
