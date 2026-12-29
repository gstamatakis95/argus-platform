// Tests of how jobs are run.

package work

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/gstamatakis95/argus-knowledge-base/ports/blob"
	"github.com/gstamatakis95/argus-knowledge-base/ports/jobs"
	"github.com/gstamatakis95/argus-knowledge-base/ports/scope"
	"github.com/gstamatakis95/argus-knowledge-base/ports/telemetry"
	"github.com/gstamatakis95/argus-knowledge-base/server"

	"github.com/gstamatakis95/argus-platform/internal/app/uploads"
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

// TestEveryJobHasASpan runs the handlers of a worker and looks for their spans and errors.
func TestEveryJobHasASpan(t *testing.T) {
	mem := &telemetry.Memory{}
	telemetry.Use(mem)
	defer telemetry.Use(telemetry.Null{})
	h := (&Worker{Core: core{}, Bucket: noBucket{}}).queueWorker().Handlers
	if _, err := h["broken"](t.Context(), jobs.Job{}); !errors.Is(err, errBroken) {
		t.Errorf("the job's error became %v", err)
	}
	if _, err := h[uploads.Kind](t.Context(), jobs.Job{}); err == nil {
		t.Error("an upload without a file was read")
	}
	if !slices.Equal(mem.Spans, []string{"argus.job", "argus.job"}) {
		t.Errorf("spans %v, want one for each job", mem.Spans)
	}
	if h = (&Worker{Core: core{}}).queueWorker().Handlers; h[server.ReadJob] != nil || h[uploads.Kind] != nil {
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
