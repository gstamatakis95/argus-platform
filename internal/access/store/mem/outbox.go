// The outbox of policy changes, over every tenant.

package mem

import (
	"context"
	"slices"
	"time"

	"github.com/gstamatakis95/argus-platform/internal/access/store"
)

// outbox is a transaction over the policy changes.
type outbox struct{ *tables }

// Outbox runs fn in a transaction that is bound to no tenant. Other transactions wait while it runs, so this store is
// not for a target that is slow to answer.
func (d *DB) Outbox(ctx context.Context, fn func(store.Outbox) error) error {
	return d.run(ctx, func(t *tables) error { return fn(&outbox{t}) })
}

// Waiting counts the changes that wait and gives the age in seconds of the oldest.
func (d *DB) Waiting(ctx context.Context) (n int, age float64, err error) {
	err = d.run(ctx, func(t *tables) error {
		for _, w := range t.waits {
			n, age = n+1, max(age, time.Since(w.created).Seconds())
		}
		return nil
	})
	return n, age, err
}

// Due returns the changes that are due, only the newest of each grant.
func (o *outbox) Due(_ context.Context, limit int) ([]store.Change, error) {
	newest := map[key]int64{}
	for _, w := range o.waits {
		k := key{w.Tenant, w.Grant}
		newest[k] = max(newest[k], w.ID)
	}
	var out []store.Change
	for _, w := range o.waits {
		if len(out) < limit && newest[key{w.Tenant, w.Grant}] == w.ID && !w.next.After(time.Now()) {
			out = append(out, w.Change)
		}
	}
	return out, nil
}

// PolicyOf is the id the other side gave a grant's policy, or "".
func (o *outbox) PolicyOf(_ context.Context, tenant, grant string) (string, error) {
	return o.policies[key{tenant, grant}], nil
}

// Applied remembers the policy's id and drops the change with the older ones of its grant.
func (o *outbox) Applied(_ context.Context, c store.Change, policyID string) error {
	k := key{c.Tenant, c.Grant}
	o.policies[k] = policyID
	if policyID == "" {
		delete(o.policies, k)
	}
	o.waits = slices.DeleteFunc(o.waits, func(w waiting) bool {
		return w.Tenant == c.Tenant && w.Grant == c.Grant && w.ID <= c.ID
	})
	return nil
}

// Failed notes a failure and makes the change due again after wait.
func (o *outbox) Failed(_ context.Context, c store.Change, wait time.Duration, _ string) error {
	for i, w := range o.waits {
		if w.ID == c.ID {
			o.waits[i].Attempts, o.waits[i].next = w.Attempts+1, time.Now().Add(wait)
		}
	}
	return nil
}
