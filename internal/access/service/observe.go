// What the access service reports about its calls: a count, a latency and a trace span per method. The tags are the
// method and the answer's code, never a person, a workspace or an address.

package service

import (
	"context"
	"path"
	"time"

	"connectrpc.com/connect"

	"github.com/gstamatakis95/argus-core/ports/telemetry"

	_ "github.com/gstamatakis95/argus-platform/internal/app/metrics" // argus.access.*
)

// Observe reports every call.
func Observe() connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			start, method := time.Now(), path.Base(req.Spec().Procedure)
			ctx, end := telemetry.Span(ctx, "access.request", method, nil)
			res, err := next(ctx, req)
			code := codeOf(err)
			end(fault(err))
			telemetry.Count("argus.access.requests", 1, map[string]string{"method": method, "code": code})
			telemetry.Timed("argus.access.latency", start, map[string]string{"method": method})
			return res, err
		}
	}
}

// codeOf names the answer's code, ok without an error.
func codeOf(err error) string {
	if err == nil {
		return "ok"
	}
	return connect.CodeOf(err).String()
}

// fault keeps the errors that are the service's own: a refused or mistaken call is a good answer.
func fault(err error) error {
	switch connect.CodeOf(err) {
	case connect.CodeInternal, connect.CodeUnknown, connect.CodeUnavailable, connect.CodeDeadlineExceeded,
		connect.CodeDataLoss:
		return err
	}
	return nil
}
