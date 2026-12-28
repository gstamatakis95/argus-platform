// Tests of how jobs are run.

package work

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/gstamatakis95/argus-knowledge-base/ports/blob"
	"github.com/gstamatakis95/argus-knowledge-base/ports/jobs"
	"github.com/gstamatakis95/argus-knowledge-base/ports/scope"
	"github.com/gstamatakis95/argus-knowledge-base/ports/telemetry"
	"github.com/gstamatakis95/argus-knowledge-base/server"

	"github.com/gstamatakis95/argus-platform/internal/app/uploads"
)

// errBroken is what the job of the fake core fails with.
var errBroken = errors.New("broken")

// core is a core with one kind of job, which fails.
type core struct{}

// ReadFile is not called here.
func (core) ReadFile(context.Context, scope.Scope, server.File) (map[string]any, error) {
	return nil, nil
}

// ResumeRules has nothing to go on with.
func (core) ResumeRules(context.Context) error { return nil }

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
