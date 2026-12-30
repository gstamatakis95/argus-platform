// Command workbench writes the workbench UI of the argus-knowledge-base release go.mod pins into a folder, for the edge
// Worker to serve as static assets (edge/scripts/sync-assets.mjs and deploy/images/edge.Dockerfile):
//
//	go run ./tools/workbench [-rum-application ID -rum-token TOKEN] [-env NAME] [-version V] DIR
//
// With the two -rum flags the page also loads Datadog's browser monitoring, as it does when argus-platform serves it.
// The flags -env and -version say which deploy the sessions belong to.
//
// It compiles nothing but the files themselves, so it is quick. DIR must not hold other files of the same names.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/gstamatakis95/argus-knowledge-base/workbench"

	"github.com/gstamatakis95/argus-platform/internal/datadog/rum"
)

// main writes the files and exits with 1 on failure.
func main() {
	var r rum.RUM
	flag.StringVar(&r.ApplicationID, "rum-application", "", "id of the application in Datadog")
	flag.StringVar(&r.ClientToken, "rum-token", "", "its client token")
	env := flag.String("env", "", "the environment the page is for")
	version := flag.String("version", "", "the version the page belongs to")
	flag.Parse()
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	if err := write(flag.Arg(0), r.Head(*env, *version)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// write puts the files into dir, with head at the end of the head of the page. The page is there by then
// and keeps the rights the copy gave it.
func write(dir, head string) error {
	if err := os.CopyFS(dir, workbench.App()); err != nil {
		return err
	}
	index := filepath.Join(dir, "index.html")
	page, err := os.ReadFile(index)
	if err != nil {
		return err
	}
	return os.WriteFile(index, workbench.WithHead(page, head), 0o600)
}
