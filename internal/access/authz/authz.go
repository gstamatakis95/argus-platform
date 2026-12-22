// Package authz decides requests. Postgres holds the truth (grants and their compiled Cedar); cedar-go evaluates it
// in-process, and in the cloud Amazon Verified Permissions holds a copy of every grant's policy, written by the
// outbox relay. The hybrid engine asks Verified Permissions only for tenants whose copy is current, so a change
// (a revoke above all) takes effect at once, and it compares both answers to catch drift.
package authz

import (
	"context"
	"log/slog"

	"github.com/gstamatakis95/argus-core/ports/telemetry"

	"github.com/gstamatakis95/argus-platform/internal/access/policy"
)

// Request is one question with everything an engine needs to answer it.
type Request struct {
	Tenant     string
	Namespace  string
	Subject    string
	Email      string
	Action     string
	Teams      []string
	Namespaces []string
	Policies   []policy.Compiled
	Synced     bool
}

// Engine answers requests.
type Engine interface {
	Decide(ctx context.Context, r Request) (policy.Decision, error)
}

// Including answers like the engine it wraps, and also allows what a wider right includes: whoever may edit the
// ontology may suggest facts. Roles made before there was a right to suggest keep working without a change.
type Including struct {
	Engine
}

// Decide asks for the action itself, and when that is refused for the right that includes it.
func (i Including) Decide(ctx context.Context, r Request) (policy.Decision, error) {
	d, err := i.Engine.Decide(ctx, r)
	if err != nil || d.Allowed || r.Action != policy.Suggest {
		return d, err
	}
	r.Action = policy.Edit
	return i.Engine.Decide(ctx, r)
}

// Local evaluates with cedar-go.
type Local struct{}

// Decide evaluates the request's policies against its entities.
func (Local) Decide(_ context.Context, r Request) (policy.Decision, error) {
	ps, err := policy.Set(r.Policies)
	if err != nil {
		return policy.Decision{}, err
	}
	em := policy.Entities(r.Tenant, r.Subject, r.Email, r.Teams, r.Namespaces)
	return policy.Decide(ps, em, r.Subject, r.Action, policy.ResourceUID(r.Tenant, r.Namespace)), nil
}

// Hybrid asks Remote when the tenant's policies are synced and Local otherwise, and logs any disagreement.
type Hybrid struct {
	Remote Engine
	Log    *slog.Logger
}

// Decide answers from Verified Permissions when it is current for the tenant, else from cedar-go.
func (h Hybrid) Decide(ctx context.Context, r Request) (policy.Decision, error) {
	local, err := Local{}.Decide(ctx, r)
	if err != nil || !r.Synced || h.Remote == nil {
		return local, err
	}
	remote, err := h.Remote.Decide(ctx, r)
	if err != nil {
		telemetry.Count("argus.access.engine_errors", 1, nil)
		h.logger().Warn("verified permissions unavailable, answered with cedar-go", "err", err, "tenant", r.Tenant)
		return local, nil
	}
	if remote.Allowed != local.Allowed {
		h.logger().Error("decision drift between verified permissions and cedar-go", "tenant", r.Tenant,
			"action", r.Action, "namespace", r.Namespace, "remote", remote.Allowed, "local", local.Allowed)
		return policy.Decision{Allowed: false, Engine: "drift"}, nil
	}
	return remote, nil
}

// logger is the configured logger or the default.
func (h Hybrid) logger() *slog.Logger {
	if h.Log != nil {
		return h.Log
	}
	return slog.Default()
}
