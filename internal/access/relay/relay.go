// Package relay copies grant policies from the policy outbox into Amazon Verified Permissions. It runs inside the
// access service, follows the outbox continuously (no batch job), applies only the newest change of each grant, and
// retries a failing change with backoff. Until a tenant's outbox is empty the service answers that tenant with
// cedar-go, so nothing waits for the relay.
package relay

import (
	"context"
	"log/slog"
	"time"

	"github.com/gstamatakis95/argus-core/ports/telemetry"

	"github.com/gstamatakis95/argus-platform/internal/access/store"
	_ "github.com/gstamatakis95/argus-platform/internal/app/metrics" // argus.access.*
)

// Target is where policies go.
type Target interface {
	Put(ctx context.Context, tenant, grantID, existing, cedar string) (string, error)
	Delete(ctx context.Context, policyID string) error
}

// Relay follows the outbox.
type Relay struct {
	DB       store.Store
	Target   Target
	Interval time.Duration
	Log      *slog.Logger
}

// Run applies changes until ctx ends.
func (r *Relay) Run(ctx context.Context) {
	t := time.NewTicker(r.Interval)
	defer t.Stop()
	for {
		n, err := r.Once(ctx)
		if err != nil {
			r.Log.Warn("policy relay pass failed", "err", err)
		}
		if n > 0 {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Once applies up to 20 due changes and returns how many it applied.
func (r *Relay) Once(ctx context.Context) (int, error) {
	applied := 0
	err := r.DB.Outbox(ctx, func(o store.Outbox) error {
		changes, err := o.Due(ctx, 20)
		if err != nil {
			return err
		}
		for _, c := range changes {
			err := r.apply(ctx, o, c)
			report(c, err)
			if err != nil {
				r.Log.Warn("policy change failed", "tenant", c.Tenant, "grant", c.Grant, "err", err)
				if err := o.Failed(ctx, c, backoff(c.Attempts), err.Error()); err != nil {
					return err
				}
				continue
			}
			applied++
		}
		return nil
	})
	return applied, err
}

// report counts one change sent to the target.
func report(c store.Change, err error) {
	outcome := "applied"
	if err != nil {
		outcome = "failed"
	}
	telemetry.Count("argus.access.policy_changes", 1, map[string]string{"op": c.Op, "outcome": outcome})
}

// Gauges reports how many changes wait for the target and for how long the oldest has.
func (r *Relay) Gauges(ctx context.Context) error {
	n, age, err := r.DB.Waiting(ctx)
	if err != nil {
		return err
	}
	telemetry.Gauge("argus.access.outbox.pending", float64(n), nil)
	telemetry.Gauge("argus.access.outbox.oldest_age_seconds", age, nil)
	return nil
}

// apply sends one change and drops it (and older ones of the grant) from the outbox.
func (r *Relay) apply(ctx context.Context, o store.Outbox, c store.Change) error {
	id, err := o.PolicyOf(ctx, c.Tenant, c.Grant)
	if err != nil {
		return err
	}
	if c.Op == "put" {
		id, err = r.Target.Put(ctx, c.Tenant, c.Grant, id, c.Cedar)
	} else if id != "" {
		err, id = r.Target.Delete(ctx, id), ""
	}
	if err != nil {
		return err
	}
	return o.Applied(ctx, c, id)
}

// backoff is how long a change waits after it failed again: 5 s doubling, at most 10 minutes.
func backoff(attempts int) time.Duration {
	return min(5*time.Second<<min(attempts, 7), 10*time.Minute)
}
