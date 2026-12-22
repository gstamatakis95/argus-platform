// The commands around a deployment: sample data, waiting for what the processes need, and checking it.

package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/gstamatakis95/argus-core/ports/scope"
	"github.com/gstamatakis95/argus-core/server"

	"github.com/gstamatakis95/argus-platform/internal/app/config"
	"github.com/gstamatakis95/argus-platform/internal/app/objects"
	"github.com/gstamatakis95/argus-platform/internal/app/opensearch"
)

// startingUp is what Postgres says while it starts.
const startingUp = "57P03"

// demo seeds sample data and serves it without credentials, on this machine only.
func demo(ctx context.Context, cfg config.Config, args []string, out io.Writer) error {
	var d server.Demo
	cfg.Addr = "127.0.0.1:8000"
	if err := flags("demo", args, func(fs *flag.FlagSet) {
		fs.StringVar(&cfg.Addr, "addr", cfg.Addr, "where to listen")
		fs.StringVar(&d.Domain, "domain", "saas_support", "saas_support | insurance_claims | knowledge | temporal")
		fs.StringVar(&d.GoldDir, "gold", "benchmarks/gold", "folder of the gold sets (in a checkout of argus-core)")
		fs.BoolVar(&d.Backdate, "backdate", false, "temporal only: learn each call the day after it took place")
	}); err != nil {
		return err
	}
	if !cfg.Local() {
		return fmt.Errorf("the demo runs only when ARGUS_ENV is local or test, not %q", cfg.Env)
	}
	cfg.RequireAuth = false
	a, err := open(ctx, cfg)
	if err != nil {
		return err
	}
	defer a.core.Close()
	d.Log = func(format string, v ...any) { _, _ = fmt.Fprintf(out, format+"\n", v...) }
	if err := a.core.Seed(ctx, d); err != nil {
		return err
	}
	return a.serve(ctx, cfg)
}

// wait returns once Postgres and OpenSearch answer and, with --migrated, the tables are there for this role.
func wait(ctx context.Context, cfg config.Config, args []string, _ io.Writer) error {
	migrated, limit := false, 10*time.Minute
	if err := flags("wait", args, func(fs *flag.FlagSet) {
		fs.BoolVar(&migrated, "migrated", false, "also wait until migrate has run")
		fs.DurationVar(&limit, "timeout", limit, "how long to wait")
	}); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	if err := until(ctx, "Postgres", func(ctx context.Context) error {
		return postgresUp(ctx, cfg.DatabaseURL, migrated)
	}); err != nil || cfg.SearchURL == "" {
		return err
	}
	ix, err := opensearch.Open(ctx, cfg.SearchURL)
	if err != nil {
		return err
	}
	return until(ctx, "OpenSearch", ix.Ready)
}

// until tries fn every two seconds until it works or ctx ends.
func until(ctx context.Context, what string, fn func(context.Context) error) error {
	for {
		err := fn(ctx)
		if err == nil {
			slog.Info(what + " is ready")
			return nil
		}
		slog.Debug("not ready", "what", what, "err", err)
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s did not get ready: %w", what, err)
		case <-time.After(2 * time.Second):
		}
	}
}

// postgresUp tells whether Postgres answers. Before migrate has run, an answer that refuses this role is fine: the
// role is made by then.
func postgresUp(ctx context.Context, url string, migrated bool) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	c, err := pgx.Connect(ctx, url)
	var said *pgconn.PgError
	if !migrated && errors.As(err, &said) && said.Code != startingUp {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = c.Close(ctx) }()
	if !migrated {
		return nil
	}
	schemas := server.Schemas()
	var n int
	err = c.QueryRow(ctx, `SELECT count(DISTINCT n.nspname) FROM pg_namespace n JOIN pg_class c
		ON c.relnamespace = n.oid AND c.relkind = 'r' WHERE n.nspname = ANY ($1)`, schemas).Scan(&n)
	if err == nil && n < len(schemas) {
		err = fmt.Errorf("%d of %d schemas have tables", n, len(schemas))
	}
	return err
}

// check tries what a process depends on: its Postgres role is bound by row-level security, the queue answers, search
// is there, and the bucket takes, returns and drops an object.
func check(ctx context.Context, cfg config.Config, args []string, out io.Writer) error {
	if err := flags("check", args, func(*flag.FlagSet) {}); err != nil {
		return err
	}
	role, err := boundRole(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	a, err := open(ctx, cfg)
	if err != nil {
		return err
	}
	defer a.core.Close()
	st, err := a.core.Status(ctx)
	if err != nil {
		return err
	}
	jobs, err := a.core.Queue().Stats(ctx)
	if err != nil {
		return err
	}
	res := map[string]any{"role": role, "search": st["engine"], "jobs": jobs, "bucket": "none"}
	if a.bucket != nil {
		if err := roundTrip(ctx, a.bucket); err != nil {
			return fmt.Errorf("the bucket: %w", err)
		}
		res["bucket"] = "ok"
	}
	return answer(out, res)
}

// boundRole names the role of the database URL, which must not be able to look past row-level security.
func boundRole(ctx context.Context, url string) (string, error) {
	c, err := pgx.Connect(ctx, url)
	if err != nil {
		return "", err
	}
	defer func() { _ = c.Close(ctx) }()
	var role string
	var free bool
	err = c.QueryRow(ctx, `SELECT rolname, rolsuper OR rolbypassrls FROM pg_roles
		WHERE rolname = current_user`).Scan(&role, &free)
	if err == nil && free {
		err = fmt.Errorf("the role %s bypasses row-level security", role)
	}
	return role, err
}

// roundTrip writes, reads and deletes an object.
func roundTrip(ctx context.Context, b objects.Store) error {
	key, err := objects.UploadKey(scope.Default, 0, fmt.Sprintf("check-%d", time.Now().UnixNano()))
	if err != nil {
		return err
	}
	want := []byte("argus")
	if _, err := b.Put(ctx, key, bytes.NewReader(want), "text/plain"); err != nil {
		return err
	}
	r, _, err := b.Get(ctx, key)
	if err != nil {
		return err
	}
	got, err := io.ReadAll(r)
	_ = r.Close()
	if err == nil && !bytes.Equal(got, want) {
		err = errors.New("an object came back changed")
	}
	return errors.Join(err, b.Delete(ctx, key))
}
