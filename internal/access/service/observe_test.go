// Tests of what the access service reports about its calls. They need no database.

package service

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"

	accessv1 "github.com/gstamatakis95/argus-platform/gen/go/argus/access/v1"

	"github.com/gstamatakis95/argus-core/ports/telemetry"
)

// TestObserve checks the code tag of good, refused and broken calls, and which of them count as faults.
func TestObserve(t *testing.T) {
	m := &telemetry.Memory{}
	telemetry.Use(m)
	defer telemetry.Use(telemetry.Null{})
	refused := connect.NewError(connect.CodePermissionDenied, errors.New("no"))
	broken := connect.NewError(connect.CodeInternal, errors.New("boom"))
	for _, err := range []error{nil, refused, broken} {
		call := Observe()(func(context.Context, connect.AnyRequest) (connect.AnyResponse, error) { return nil, err })
		if _, got := call(context.Background(), connect.NewRequest(&accessv1.CheckRequest{})); !errors.Is(got, err) {
			t.Fatalf("the error changed: %v", got)
		}
	}
	for _, code := range []string{"ok", "permission_denied", "internal"} {
		if m.Total("argus.access.requests", map[string]string{"code": code}) != 1 {
			t.Errorf("no call counted with code %s", code)
		}
	}
	if fault(nil) != nil || fault(refused) != nil || fault(broken) == nil {
		t.Error("only the service's own errors are faults")
	}
}
