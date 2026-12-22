// Package relay copies grant policies from the policy outbox into Amazon Verified Permissions. It runs inside the
// access service, follows the outbox continuously (no batch job), applies only the newest change of each grant, and
// retries a failing change with backoff. Until a tenant's outbox is empty the service answers that tenant with
// cedar-go, so nothing waits for the relay.
package relay

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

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
	DB       *store.DB
	Target   Target
	Interval time.Duration
	Log      *slog.Logger
}

// change is one due outbox row, the newest of its grant.
type change struct {
	id                       int64
	tenant, grant, op, cedar string
	attempts                 int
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
	err := r.DB.Tx(ctx, store.Bind{}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, tenant, grant_id, op, cedar, attempts
			FROM policy_outbox o WHERE next_at <= now()
			AND NOT EXISTS (SELECT 1 FROM policy_outbox n WHERE n.tenant = o.tenant AND n.grant_id = o.grant_id
			AND n.id > o.id) ORDER BY id LIMIT 20 FOR UPDATE SKIP LOCKED`)
		if err != nil {
			return err
		}
		changes, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (change, error) {
			var c change
			return c, row.Scan(&c.id, &c.tenant, &c.grant, &c.op, &c.cedar, &c.attempts)
		})
		if err != nil {
			return err
		}
		for _, c := range changes {
			err := r.apply(ctx, tx, c)
			report(c, err)
			if err != nil {
				r.Log.Warn("policy change failed", "tenant", c.tenant, "grant", c.grant, "err", err)
				if err := retry(ctx, tx, c, err); err != nil {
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
func report(c change, err error) {
	outcome := "applied"
	if err != nil {
		outcome = "failed"
	}
	telemetry.Count("argus.access.policy_changes", 1, map[string]string{"op": c.op, "outcome": outcome})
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

// apply sends one change and drops it (and older rows of the grant) from the outbox.
func (r *Relay) apply(ctx context.Context, tx pgx.Tx, c change) error {
	var existing string
	err := tx.QueryRow(ctx, `SELECT policy_id FROM avp_policies WHERE tenant = $1 AND grant_id = $2`, c.tenant,
		c.grant).Scan(&existing)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if c.op == "put" {
		id, err := r.Target.Put(ctx, c.tenant, c.grant, existing, c.cedar)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO avp_policies (tenant, grant_id, policy_id) VALUES ($1, $2, $3)
			ON CONFLICT (tenant, grant_id) DO UPDATE SET policy_id = EXCLUDED.policy_id`, c.tenant, c.grant, id)
		if err != nil {
			return err
		}
	} else if existing != "" {
		if err := r.Target.Delete(ctx, existing); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM avp_policies WHERE tenant = $1 AND grant_id = $2`, c.tenant,
			c.grant); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `DELETE FROM policy_outbox WHERE tenant = $1 AND grant_id = $2 AND id <= $3`, c.tenant,
		c.grant, c.id)
	return err
}

// retry records a failure and backs off: 5 s doubling, at most 10 minutes.
func retry(ctx context.Context, tx pgx.Tx, c change, cause error) error {
	backoff := min(5*time.Second<<min(c.attempts, 7), 10*time.Minute)
	_, err := tx.Exec(ctx, `UPDATE policy_outbox SET attempts = attempts + 1,
		next_at = now() + make_interval(secs => $2),
		last_error = $3 WHERE id = $1`, c.id, backoff.Seconds(), cause.Error())
	return err
}
