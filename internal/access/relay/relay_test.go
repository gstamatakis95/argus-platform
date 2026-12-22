// Tests of the relay on Postgres: only the newest change of a grant is applied, mappings follow, failures back off.

package relay

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/gstamatakis95/argus-platform/internal/access/store"
)

// fakeTarget records puts and deletes.
type fakeTarget struct {
	puts, deletes []string
	fail          bool
}

// Put records the policy text.
func (f *fakeTarget) Put(_ context.Context, tenant, grantID, _, cedar string) (string, error) {
	if f.fail {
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

// freshDB opens a migrated schema, skipping without a test server.
func freshDB(t *testing.T) *store.DB {
	t.Helper()
	url := os.Getenv("ARGUS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("ARGUS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	schema := fmt.Sprintf("t_%x", rand.Uint64())
	db, err := store.Open(ctx, url, schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		db.Close()
	})
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return db
}

// waiting checks how many changes the outbox still holds.
func waiting(t *testing.T, db *store.DB, want int) {
	t.Helper()
	if n, age, err := db.Waiting(context.Background()); err != nil || n != want || age < 0 {
		t.Fatalf("%d waiting for %f s, want %d, err %v", n, age, want, err)
	}
}

// TestRelay applies the newest change per grant and backs off on failure.
func TestRelay(t *testing.T) {
	ctx := context.Background()
	db := freshDB(t)
	_, err := db.Pool.Exec(ctx, `INSERT INTO policy_outbox (tenant, grant_id, op, cedar) VALUES
		('acme', 'g1', 'put', 'old'), ('acme', 'g1', 'put', 'new'), ('acme', 'g2', 'put', 'x')`)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeTarget{}
	r := &Relay{DB: db, Target: f, Log: slog.Default()}
	waiting(t, db, 3)
	if n, err := r.Once(ctx); err != nil || n != 2 || len(f.puts) != 2 || f.puts[0] == "old" {
		t.Fatalf("applied %d, puts %v, err %v", n, f.puts, err)
	}
	_, err = db.Pool.Exec(ctx, `INSERT INTO policy_outbox (tenant, grant_id, op) VALUES ('acme', 'g1', 'delete')`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Once(ctx); err != nil || len(f.deletes) != 1 || f.deletes[0] != "avp-acme-g1" {
		t.Fatalf("deletes %v, err %v", f.deletes, err)
	}
	_, _ = db.Pool.Exec(ctx, `INSERT INTO policy_outbox (tenant, grant_id, op, cedar)
		VALUES ('acme', 'g3', 'put', 'y')`)
	f.fail = true
	if n, err := r.Once(ctx); err != nil || n != 0 {
		t.Fatalf("failing pass: %d %v", n, err)
	}
	var attempts int
	var due bool
	err = db.Pool.QueryRow(ctx, `SELECT attempts, next_at <= now() FROM policy_outbox WHERE grant_id = 'g3'`).
		Scan(&attempts, &due)
	if err != nil || attempts != 1 || due {
		t.Fatalf("attempts %d due %v err %v", attempts, due, err)
	}
}
