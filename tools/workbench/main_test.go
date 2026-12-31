// Tests of what the edge gets to serve.

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gstamatakis95/argus-platform/internal/datadog/rum"
)

// TestWrite checks that the page has the monitoring script only once its two ids are set.
func TestWrite(t *testing.T) {
	for _, id := range []string{"", "app-id"} {
		dir := t.TempDir()
		if err := write(dir, rum.RUM{ApplicationID: id, ClientToken: id}.Head("dev", "abc123")); err != nil {
			t.Fatal(err)
		}
		page, err := os.ReadFile(filepath.Join(dir, "index.html"))
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(string(page), "DD_RUM"); got != (id != "") {
			t.Errorf("with the id %q the page has monitoring: %v", id, got)
		}
		if id != "" && !strings.Contains(string(page), `"version":"abc123"`) {
			t.Error("the sessions do not say which deploy they belong to")
		}
	}
}

// readsFile has the calls that only read, for the edge to tell them from those that change something.
var readsFile = filepath.Join("..", "..", "edge", "src", "reads.json")

// reads lists the calls of the pinned core that change nothing. Its table of calls is no part of its public packages, so
// it is read from the module as Go keeps it.
func reads(t *testing.T) []string {
	t.Helper()
	dir, err := exec.CommandContext(t.Context(), "go", "list", "-m", "-f", "{{.Dir}}",
		"github.com/gstamatakis95/argus-knowledge-base").Output()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(dir)), "internal", "operations", "catalogue.json"))
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Areas []struct {
			Operations []struct {
				Name, At string
				Reads    bool
			}
		}
		Same map[string]string
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	var out []string
	named := map[string]bool{}
	for _, a := range table.Areas {
		for _, o := range a.Operations {
			if named[o.Name] = o.Reads; o.Reads {
				out = append(out, o.At)
			}
		}
	}
	for at, name := range table.Same {
		if named[name] {
			out = append(out, at)
		}
	}
	out = slices.DeleteFunc(out, func(at string) bool { return strings.Contains(at, " ") })
	slices.Sort(out)
	return slices.Compact(out)
}

// TestTheEdgeKnowsWhatReads fails when the list of the edge is not that of the pinned core (UPDATE=1 rewrites it).
func TestTheEdgeKnowsWhatReads(t *testing.T) {
	calls := reads(t)
	if len(calls) < 100 || !slices.Contains(calls, "argus.search.v1.SearchService/Search") ||
		slices.Contains(calls, "argus.ingest.v1.IngestService/PutDocument") {
		t.Fatalf("core's table of calls has another form: %d calls that read", len(calls))
	}
	want, err := json.MarshalIndent(calls, "", "\t")
	if err != nil {
		t.Fatal(err)
	}
	want = append(want, '\n')
	if os.Getenv("UPDATE") == "1" {
		if err := os.WriteFile(readsFile, want, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(readsFile)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("%s is stale: run UPDATE=1 go test ./tools/workbench (%v)", readsFile, err)
	}
}
