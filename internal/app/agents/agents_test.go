// Agents can do what people can: every route of the platform is an operation or is left out for a reason that is
// written down, and every change says how to undo it.

package agents

import (
	"os"
	"regexp"
	"testing"
)

// TestAgentsReachEverything fails when a route is added and no catalogue names it, and when a catalogue names
// one that is gone.
func TestAgentsReachEverything(t *testing.T) {
	served := map[string]bool{}
	src, err := os.ReadFile("../uploads/uploads.go")
	if err != nil {
		t.Fatal(err)
	}
	route := regexp.MustCompile(`"([A-Z]+ /(?:platform|internal)/[^"]+)"`)
	for _, m := range route.FindAllStringSubmatch(string(src), -1) {
		served[m[1]] = true
	}
	known := map[string]bool{}
	for _, c := range Operations() {
		for _, a := range c.Areas {
			for _, o := range a.Operations {
				known[o.At] = true
				if o.Reads != (!o.Tries && o.Undo == "") {
					t.Errorf("%s: a change needs either tries or undo, and what only reads needs neither", o.Name)
				}
			}
		}
		for at, why := range c.LeftOut {
			known[at] = why != ""
		}
	}
	for at := range served {
		if !known[at] {
			t.Errorf("agents cannot reach %s: name it in a catalogue of internal/app/agents", at)
		}
	}
	for at := range known {
		if !served[at] {
			t.Errorf("a catalogue names %s, which is not served", at)
		}
	}
	if len(served) < 4 {
		t.Errorf("only %d routes were looked at", len(served))
	}
}
