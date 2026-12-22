// Tests of the relay on every store: only the newest change of a grant is applied, mappings follow, failures back off.

package relay

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/gstamatakis95/argus-platform/internal/access/store"
	"github.com/gstamatakis95/argus-platform/internal/access/store/storetest"
)

// fakeTarget records puts and deletes.
type fakeTarget struct {
	puts, deletes []string
	fail          bool
	failed        int
}

// Put records the policy text.
func (f *fakeTarget) Put(_ context.Context, tenant, grantID, _, cedar string) (string, error) {
	if f.fail {
		f.failed++
		return "", errors.New("throttled")
	}
	f.puts = append(f.puts, cedar)
	return "avp-" + tenant + "-" + grantID, nil
}

// Delete records the policy id.
func (f *fakeTarget) Delete(_ context.Context, id string) error {
	f.deletes = append(f.deletes, id)
	return nil
}

// waiting checks how many changes the outbox still holds.
func waiting(t *testing.T, db store.Store, want int) {
	t.Helper()
	if n, age, err := db.Waiting(context.Background()); err != nil || n != want || age < 0 {
		t.Fatalf("%d waiting for %f s, want %d, err %v", n, age, want, err)
	}
}

// put grants ann a role on a namespace with a policy text.
func put(t *testing.T, db store.Store, ns, cedar string) {
	t.Helper()
	storetest.In(t, db, store.Bind{Tenant: "acme"}, func(ctx context.Context, tx store.Tx) error {
		_, err := tx.PutGrant(ctx, "acme", store.Grant{ID: "g-" + ns, SubjectKind: "user", SubjectID: "ann",
			Role: "editor", Namespace: ns, Cedar: cedar})
		return err
	})
}

// TestRelay applies the newest change per grant and backs off on failure.
func TestRelay(t *testing.T) {
	storetest.Each(t, func(t *testing.T, db store.Store) {
		ctx := context.Background()
		storetest.Workspace(t, db, "acme")
		put(t, db, "one", "old")
		put(t, db, "one", "new")
		put(t, db, "two", "x")
		f := &fakeTarget{}
		r := &Relay{DB: db, Target: f, Log: slog.Default()}
		waiting(t, db, 3)
		if n, err := r.Once(ctx); err != nil || n != 2 || len(f.puts) != 2 || f.puts[0] == "old" {
			t.Fatalf("applied %d, puts %v, err %v", n, f.puts, err)
		}
		waiting(t, db, 0)
		storetest.In(t, db, store.Bind{Tenant: "acme"}, func(ctx context.Context, tx store.Tx) error {
			return tx.DeleteNamespaceGrant(ctx, "acme", "g-one")
		})
		if _, err := r.Once(ctx); err != nil || len(f.deletes) != 1 || f.deletes[0] != "avp-acme-g-one" {
			t.Fatalf("deletes %v, err %v", f.deletes, err)
		}
		put(t, db, "three", "y")
		f.fail = true
		if n, err := r.Once(ctx); err != nil || n != 0 || f.failed != 1 {
			t.Fatalf("failing pass: %d applied, %d failed, err %v", n, f.failed, err)
		}
		if _, err := r.Once(ctx); err != nil || f.failed != 1 {
			t.Fatalf("a change that failed was tried again at once, err %v", err)
		}
		waiting(t, db, 1)
	})
}
