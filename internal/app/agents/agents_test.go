// Agents can do what people can: every call of the access service and every route of the platform is an operation or is
// left out for a reason that is written down.

package agents

import (
	"os"
	"regexp"
	"testing"

	accessv1 "github.com/gstamatakis95/argus-platform/gen/go/argus/access/v1"
)

// TestAgentsReachEverything fails when a call or a route is added and no catalogue names it, and when a catalogue names
// one that is gone.
func TestAgentsReachEverything(t *testing.T) {
	served := map[string]bool{}
	svc := accessv1.File_argus_access_v1_access_proto.Services().ByName("AccessService")
	for i := range svc.Methods().Len() {
		served[string(svc.FullName())+"/"+string(svc.Methods().Get(i).Name())] = true
	}
	src, err := os.ReadFile("../uploads/uploads.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile(`"([A-Z]+ /[^"]+)":`).FindAllStringSubmatch(string(src), -1) {
		served[m[1]] = true
	}
	known := map[string]bool{}
	for _, c := range Operations("") {
		for _, a := range c.Areas {
			for _, o := range a.Operations {
				known[o.At] = true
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
	if len(served) < 30 {
		t.Errorf("only %d calls and routes were looked at", len(served))
	}
}
