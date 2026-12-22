// The outbox of policy changes, over every tenant.

package pg

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/gstamatakis95/argus-platform/internal/access/store"
)

// outbox is a transaction over the policy changes.
type outbox struct{ tx pgx.Tx }

// Outbox runs fn in a transaction that is bound to no tenant.
func (d *DB) Outbox(ctx context.Context, fn func(store.Outbox) error) error {
	return d.begin(ctx, store.Bind{}, func(p pgx.Tx) error { return fn(&outbox{p}) })
}

// Waiting counts the changes that wait and gives the age in seconds of the oldest.
func (d *DB) Waiting(ctx context.Context) (n int, age float64, err error) {
	err = d.begin(ctx, store.Bind{}, func(p pgx.Tx) error {
		return p.QueryRow(ctx, `SELECT count(*), COALESCE(EXTRACT(EPOCH FROM now() - min(created_at)), 0)::float8
			FROM policy_outbox`).Scan(&n, &age)
	})
	return n, age, err
}

// Due locks the changes that are due, skipping those another process has locked.
func (o *outbox) Due(ctx context.Context, limit int) ([]store.Change, error) {
	rows, err := o.tx.Query(ctx, `SELECT id, tenant, grant_id, op, cedar, attempts
		FROM policy_outbox o WHERE next_at <= now()
		AND NOT EXISTS (SELECT 1 FROM policy_outbox n WHERE n.tenant = o.tenant AND n.grant_id = o.grant_id
		AND n.id > o.id) ORDER BY id LIMIT $1 FOR UPDATE SKIP LOCKED`, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (store.Change, error) {
		var c store.Change
		return c, row.Scan(&c.ID, &c.Tenant, &c.Grant, &c.Op, &c.Cedar, &c.Attempts)
	})
}

// PolicyOf is the id the other side gave a grant's policy, or "".
func (o *outbox) PolicyOf(ctx context.Context, tenant, grant string) (string, error) {
	var id string
	err := o.tx.QueryRow(ctx, `SELECT policy_id FROM avp_policies WHERE tenant = $1 AND grant_id = $2`, tenant, grant).
		Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// Applied remembers the policy's id and drops the change with the older ones of its grant.
func (o *outbox) Applied(ctx context.Context, c store.Change, policyID string) error {
	sql, args := `DELETE FROM avp_policies WHERE tenant = $1 AND grant_id = $2`, []any{c.Tenant, c.Grant}
	if policyID != "" {
		sql, args = `INSERT INTO avp_policies (tenant, grant_id, policy_id) VALUES ($1, $2, $3)
			ON CONFLICT (tenant, grant_id) DO UPDATE SET policy_id = EXCLUDED.policy_id`, append(args, policyID)
	}
	if _, err := o.tx.Exec(ctx, sql, args...); err != nil {
		return err
	}
	_, err := o.tx.Exec(ctx, `DELETE FROM policy_outbox WHERE tenant = $1 AND grant_id = $2 AND id <= $3`, c.Tenant,
		c.Grant, c.ID)
	return err
}

// Failed notes a failure and makes the change due again after wait.
func (o *outbox) Failed(ctx context.Context, c store.Change, wait time.Duration, cause string) error {
	_, err := o.tx.Exec(ctx, `UPDATE policy_outbox SET attempts = attempts + 1,
		next_at = now() + make_interval(secs => $2), last_error = $3 WHERE id = $1`, c.ID, wait.Seconds(), cause)
	return err
}
