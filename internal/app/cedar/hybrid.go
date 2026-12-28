// Verified Permissions next to Cedar in the process. Core's grants are the truth. The hybrid asks Verified Permissions
// only for workspaces whose copy is current, so a change (a revoke above all) takes effect at once, and it compares
// both answers to catch drift.

package cedar

import (
	"context"
	"log/slog"

	"github.com/gstamatakis95/argus-knowledge-base/ports/access"
	"github.com/gstamatakis95/argus-knowledge-base/ports/telemetry"

	_ "github.com/gstamatakis95/argus-platform/internal/app/metrics" // argus.access.engine_errors
)

// Hybrid asks Remote when the workspace's policies are there, and Local otherwise.
type Hybrid struct{ Remote access.Engine }

// Decide answers from Verified Permissions when its copy is current, else from Cedar in the process. When they disagree
// the answer is no.
func (h Hybrid) Decide(ctx context.Context, q access.Question) (access.Decision, error) {
	local, err := Local{}.Decide(ctx, q)
	if err != nil || !q.Synced {
		return local, err
	}
	remote, err := h.Remote.Decide(ctx, q)
	if err != nil {
		telemetry.Count("argus.access.engine_errors", 1, nil)
		slog.Warn("verified permissions unavailable, answered with cedar-go", "err", err, "tenant", q.Tenant)
		return local, nil
	}
	if remote.Allowed != local.Allowed {
		slog.Error("decision drift between verified permissions and cedar-go", "tenant", q.Tenant,
			"action", q.Action, "namespace", q.Namespace, "remote", remote.Allowed, "local", local.Allowed)
		return access.Decision{Engine: "drift"}, nil
	}
	local.Engine = remote.Engine
	return local, nil
}
