// What the engines report: each decision with who made it, how it went and how long it took.

package authz

import (
	"context"
	"time"

	"github.com/gstamatakis95/argus-core/ports/telemetry"

	"github.com/gstamatakis95/argus-platform/internal/access/policy"
	_ "github.com/gstamatakis95/argus-platform/internal/app/metrics" // argus.access.*
)

// Observed reports the decisions of Next.
type Observed struct{ Next Engine }

// Decide asks Next and reports the answer.
func (o Observed) Decide(ctx context.Context, r Request) (policy.Decision, error) {
	start := time.Now()
	d, err := o.Next.Decide(ctx, r)
	outcome := "deny"
	if d.Allowed {
		outcome = "allow"
	}
	if err != nil {
		outcome = "error"
	}
	telemetry.Count("argus.access.decisions", 1, map[string]string{"engine": d.Engine, "outcome": outcome})
	telemetry.Timed("argus.access.decision.latency", start, map[string]string{"engine": d.Engine})
	return d, err
}
