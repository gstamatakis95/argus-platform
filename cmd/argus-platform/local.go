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

	"github.com/gstamatakis95/argus-knowledge-base/ports/scope"
	"github.com/gstamatakis95/argus-knowledge-base/server"

	"github.com/gstamatakis95/argus-platform/internal/app/database"
	"github.com/gstamatakis95/argus-platform/internal/app/objects"
	"github.com/gstamatakis95/argus-platform/internal/app/opensearch"
)

// demo seeds sample data and serves it without credentials, on this machine only.
func demo(ctx context.Context, p *process, out io.Writer) error {
	var d server.Demo
	addr, alerts := "", true
	cfg, err := p.begin("demo", func(fs *flag.FlagSet) {
		fs.StringVar(&addr, "addr", "127.0.0.1:8000", "where to listen")
		fs.StringVar(&d.Domain, "domain", "saas_support", "saas_support | insurance_claims | knowledge | temporal")
		fs.BoolVar(&alerts, "alerts", true, "add watches and a few calls that raise alerts")
		fs.BoolVar(&d.Backdate, "backdate", false, "temporal only: learn each call the day after it took place")
		fs.BoolVar(&d.Team, "team", false, "make the demo team members, as the browser suites need it")
	})
	if err != nil {
		return err
	}
	if !cfg.Local() {
		return fmt.Errorf("the demo runs only when env is local or test, not %q", cfg.Env)
	}
	cfg.Addr, cfg.Open = addr, true
	a, err := open(ctx, cfg)
	if err != nil {
		return err
	}
	defer a.core.Close()
	if !cfg.NoSample {
		if err := a.core.Welcome(ctx, "reviewer"); err != nil {
			return err
		}
	}
	d.NoAlerts = !alerts
	d.Log = func(format string, v ...any) { _, _ = fmt.Fprintf(out, format+"\n", v...) }
	if err := a.core.Seed(ctx, d); err != nil {
		return err
	}
	return a.serve(ctx, cfg)
}

// wait returns once Postgres and OpenSearch answer and, with --migrated, the database has the tables of this version.
// It gives up at once when the database belongs to a later version.
func wait(ctx context.Context, p *process, _ io.Writer) error {
	migrated, limit := false, 10*time.Minute
	cfg, err := p.begin("wait", func(fs *flag.FlagSet) {
		fs.BoolVar(&migrated, "migrated", false, "also wait until migrate has run")
		fs.DurationVar(&limit, "timeout", limit, "how long to wait")
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	ready := database.Up
	if migrated {
		ready = database.Migrated
	}
	if err := until(ctx, "Postgres", func(ctx context.Context) error {
		return ready(ctx, cfg.DatabaseURL)
	}); err != nil || !cfg.SearchOutside() {
		return err
	}
	ix, err := opensearch.Open(ctx, cfg.SearchURL)
	if err != nil {
		return err
	}
	return until(ctx, "OpenSearch", ix.Ready)
}

// until tries fn every two seconds until it works, ctx ends, or a later version owns the database.
func until(ctx context.Context, what string, fn func(context.Context) error) error {
	for {
		err := fn(ctx)
		if err == nil {
			slog.Info(what + " is ready")
			return nil
		}
		if errors.Is(err, server.ErrNewer) {
			return err
		}
		slog.Debug("not ready", "what", what, "err", err)
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s did not get ready: %w", what, err)
		case <-time.After(2 * time.Second):
		}
	}
}

// check tries what a process depends on: its Postgres role is bound by row-level security, the queue answers, search
// is there, and the bucket takes, returns and drops an object.
func check(ctx context.Context, p *process, out io.Writer) error {
	cfg, err := p.begin("check", nil)
	if err != nil {
		return err
	}
	role, err := database.Role(ctx, cfg.DatabaseURL)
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
