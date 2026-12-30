// Tests of what the edge gets to serve.

package main

import (
	"os"
	"path/filepath"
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
