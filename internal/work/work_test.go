// Tests of how jobs are run.

package work

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/gstamatakis95/argus-knowledge-base/ports/blob"
	"github.com/gstamatakis95/argus-knowledge-base/ports/jobs"
	"github.com/gstamatakis95/argus-knowledge-base/ports/scope"
	"github.com/gstamatakis95/argus-knowledge-base/server"
)

// errBroken is what the job of the fake core fails with.
var errBroken = errors.New("broken")

// core is a core with one kind of job, which fails, and a stream that ends with the error deaf at once.
type core struct{ deaf error }

// ReadFile is not called here.
func (core) ReadFile(context.Context, scope.Scope, server.File) (map[string]any, error) {
	return nil, nil
}

// ResumeRules has nothing to go on with.
func (core) ResumeRules(context.Context) error { return nil }

// Listen fails with deaf, or listens until ctx ends.
func (c core) Listen(ctx context.Context) error {
	if c.deaf == nil {
		<-ctx.Done()
	}
	return c.deaf
}

// JobHandlers has the one job, and the one that reads dropped files.
func (core) JobHandlers() map[string]jobs.Handler {
	broken := func(context.Context, jobs.Job) (json.RawMessage, error) { return nil, errBroken }
	return map[string]jobs.Handler{"broken": broken, server.ReadJob: broken}
}

// noBucket is a bucket nobody asks for anything.
type noBucket struct{ blob.Store }

// TestHandlers runs the handlers of a worker and looks for their errors.
func TestHandlers(t *testing.T) {
	h := (&Worker{Core: core{}, Bucket: noBucket{}}).queueWorker().Handlers
	if _, err := h["broken"](t.Context(), jobs.Job{}); !errors.Is(err, errBroken) {
		t.Errorf("the job's error became %v", err)
	}
	if _, err := h[Kind](t.Context(), jobs.Job{}); err == nil {
		t.Error("an upload without a file was read")
	}
	if h = (&Worker{Core: core{}}).queueWorker().Handlers; h[server.ReadJob] != nil || h[Kind] != nil {
		t.Error("a worker without a bucket takes files that another process has")
	}
}

// TestAWorkerListens stops a worker that listens, and one whose stream can never work.
func TestAWorkerListens(t *testing.T) {
	q, err := jobs.Open(t.Context(), "memory://listens")
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	if err := (&Worker{Core: core{deaf: errBroken}, Queue: q}).Run(t.Context()); !errors.Is(err, errBroken) {
		t.Errorf("a stream that can never work ended the worker with %v", err)
	}
	ctx, stop := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer stop()
	if err := (&Worker{Core: core{}, Queue: q}).Run(ctx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a worker that was told to stop failed: %v", err)
	}
}

// Agents can do what people can: every route of the platform is an operation or is left out for a reason that is
// written down, and every change says how to undo it.

// TestAgentsReachEverything fails when a route is added and no catalogue names it, and when a catalogue names
// one that is gone.
func TestAgentsReachEverything(t *testing.T) {
	served := map[string]bool{}
	src, err := os.ReadFile("work.go")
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
			t.Errorf("agents cannot reach %s: name it in a catalogue of internal/work", at)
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
