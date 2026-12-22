// The processes: how each one puts core and the platform's adapters together.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/gstamatakis95/argus-core/ports/jobs"
	"github.com/gstamatakis95/argus-core/ports/scope"
	"github.com/gstamatakis95/argus-core/ports/telemetry"
	"github.com/gstamatakis95/argus-core/server"

	"github.com/gstamatakis95/argus-platform/internal/app/config"
	"github.com/gstamatakis95/argus-platform/internal/app/datadog"
	"github.com/gstamatakis95/argus-platform/internal/app/gate"
	"github.com/gstamatakis95/argus-platform/internal/app/objects"
	"github.com/gstamatakis95/argus-platform/internal/app/opensearch"
	"github.com/gstamatakis95/argus-platform/internal/app/uploads"
	"github.com/gstamatakis95/argus-platform/internal/app/work"
)

// app is core with the platform's adapters, open.
type app struct {
	core   *server.Server
	bucket objects.Store
}

// flags parses a command's flags.
func flags(name string, args []string, add func(*flag.FlagSet)) error {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	add(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%s takes no argument %q", name, fs.Arg(0))
	}
	return nil
}

// open opens core. Without ARGUS_SEARCH_URL search runs in the process, and without ARGUS_UPLOADS_BUCKET dropped
// files stay on the disk of the process that took them.
func open(ctx context.Context, cfg config.Config) (*app, error) {
	a := &app{}
	o := server.Options{DatabaseURL: cfg.DatabaseURL, Version: version, AccessLog: true}
	if cfg.SearchURL != "" {
		ix, err := opensearch.Open(ctx, cfg.SearchURL)
		if err != nil {
			return nil, err
		}
		o.Index = ix
	}
	if cfg.Bucket != "" {
		b, err := objects.Open(ctx, cfg.Bucket)
		if err != nil {
			return nil, err
		}
		a.bucket, o.Blobs = b, b
	}
	g := gate.New(cfg)
	o.Scope, o.Authenticator, o.Authorizer = g.Scope, g, g
	o.Wrap = func(next http.Handler) http.Handler {
		mux := http.NewServeMux()
		mux.Handle("/", next)
		mux.HandleFunc("GET /healthz", healthy(cfg.Env))
		up := &uploads.Uploads{Cfg: cfg, Gate: g, Queue: a.core.Queue(), Bucket: a.bucket}
		up.Routes(mux)
		return datadog.Wrap(g.Wrap(mux))
	}
	core, err := server.Open(ctx, o)
	if err != nil {
		return nil, err
	}
	a.core = core
	return a, nil
}

// healthy answers GET /healthz: the process runs.
func healthy(env string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		server.SetRoute(r.Context(), "/healthz")
		gate.Answer(w, http.StatusOK, map[string]string{"status": "ok", "version": version, "env": env})
	}
}

// serve serves everything. Without a bucket the process also reads the files dropped on its workbench.
func serve(ctx context.Context, cfg config.Config, args []string, _ io.Writer) error {
	if err := flags("serve", args, func(fs *flag.FlagSet) {
		fs.StringVar(&cfg.Addr, "addr", cfg.Addr, "where to listen")
	}); err != nil {
		return err
	}
	if err := cfg.CheckAuth(); err != nil {
		return err
	}
	a, err := open(ctx, cfg)
	if err != nil {
		return err
	}
	defer a.core.Close()
	return a.serve(ctx, cfg)
}

// serve serves an open app until ctx ends.
func (a *app) serve(ctx context.Context, cfg config.Config) error {
	telemetry.AddGaugeSource(func() {
		if err := a.core.Gauges(ctx); err != nil && ctx.Err() == nil {
			slog.Error("could not count the knowledge base", "err", err)
		}
	})
	if a.bucket == nil {
		go func() {
			if err := a.core.Work(ctx); err != nil && ctx.Err() == nil {
				slog.Error("dropped files are not read any more", "err", err)
			}
		}()
	} else {
		go func() {
			if err := a.core.ResumeRules(ctx); err != nil && ctx.Err() == nil {
				slog.Error("could not go on with every rule", "err", err)
			}
		}()
	}
	slog.Info("serving", "addr", cfg.Addr, "version", version, "search", cfg.SearchURL != "",
		"bucket", cfg.Bucket != "")
	return a.core.Serve(ctx, cfg.Addr)
}

// relay keeps the search documents behind the rows.
func relay(ctx context.Context, cfg config.Config, args []string, out io.Writer) error {
	once := false
	if err := flags("relay", args, func(fs *flag.FlagSet) {
		fs.BoolVar(&once, "once", false, "refresh every scope once and stop")
	}); err != nil {
		return err
	}
	if cfg.SearchURL == "" {
		return errors.New("the relay needs ARGUS_SEARCH_URL (opensearch+http://...)")
	}
	a, err := open(ctx, cfg)
	if err != nil {
		return err
	}
	defer a.core.Close()
	if once {
		n, lag, err := a.core.RelayOnce(ctx)
		return errors.Join(err, answer(out, map[string]any{"documents": n, "lag_s": lag}))
	}
	return a.core.Relay(ctx, cfg.RelayInterval)
}

// worker runs the jobs of the queue.
func worker(ctx context.Context, cfg config.Config, args []string, out io.Writer) error {
	once := false
	if err := flags("worker", args, func(fs *flag.FlagSet) {
		fs.BoolVar(&once, "once", false, "run at most one batch and stop")
	}); err != nil {
		return err
	}
	a, err := open(ctx, cfg)
	if err != nil {
		return err
	}
	defer a.core.Close()
	w := &work.Worker{Cfg: cfg, Core: a.core, Queue: a.core.Queue()}
	if a.bucket != nil {
		w.Bucket = a.bucket
	}
	if once {
		n, err := w.Once(ctx)
		return errors.Join(err, answer(out, map[string]int{"jobs": n}))
	}
	return w.Run(ctx)
}

// migrate creates and upgrades the tables and the search indexes. The search documents of a scope are built by
// whoever first looks at it, --reindex builds all of them again now.
func migrate(ctx context.Context, cfg config.Config, args []string, out io.Writer) error {
	reindex := false
	if err := flags("migrate", args, func(fs *flag.FlagSet) {
		fs.BoolVar(&reindex, "reindex", false, "build the search documents of every scope again")
	}); err != nil {
		return err
	}
	if err := server.Migrate(ctx, cfg.DatabaseURL); err != nil {
		return err
	}
	res := map[string]any{"schemas": server.Schemas()}
	if cfg.SearchURL != "" {
		ix, err := opensearch.Open(ctx, cfg.SearchURL)
		if err != nil {
			return err
		}
		if err := ix.Setup(ctx); err != nil {
			return err
		}
		res["search"] = ix.Name()
	}
	if reindex {
		n, err := rebuild(ctx, cfg)
		if err != nil {
			return err
		}
		res["documents"] = n
	}
	return answer(out, res)
}

// rebuild builds the search documents of every scope again and counts them per scope and kind.
func rebuild(ctx context.Context, cfg config.Config) (map[string]map[string]int, error) {
	a, err := open(ctx, cfg)
	if err != nil {
		return nil, err
	}
	defer a.core.Close()
	scopes, err := a.core.Scopes(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]int{}
	for _, s := range scopes {
		if out[s.Tenant+"/"+s.Namespace], err = a.core.Reindex(ctx, s); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// stdio serves MCP to an agent on the same machine, in the default tenant.
func stdio(ctx context.Context, cfg config.Config, args []string, _ io.Writer) error {
	namespace := ""
	if err := flags("mcp", args, func(fs *flag.FlagSet) {
		fs.StringVar(&namespace, "namespace", "", "the namespace to work in")
	}); err != nil {
		return err
	}
	s, err := scope.New(cfg.DefaultTenant, namespace)
	if err != nil {
		return err
	}
	a, err := open(ctx, cfg)
	if err != nil {
		return err
	}
	defer a.core.Close()
	return a.core.Stdio(ctx, s)
}

// jobsCommand shows the queue or sends dead jobs back.
func jobsCommand(ctx context.Context, cfg config.Config, args []string, out io.Writer) error {
	if len(args) == 0 || (args[0] != "stats" && args[0] != "requeue") {
		return errors.New("usage: argus-platform jobs stats | jobs requeue [--id N,N] [--kind K]")
	}
	var list, kind string
	if err := flags("jobs "+args[0], args[1:], func(fs *flag.FlagSet) {
		if args[0] == "requeue" {
			fs.StringVar(&list, "id", "", "only these jobs, separated by commas")
			fs.StringVar(&kind, "kind", "", "only jobs of this kind")
		}
	}); err != nil {
		return err
	}
	q, err := jobs.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer q.Close()
	if args[0] == "stats" {
		st, err := q.Stats(ctx)
		return errors.Join(err, answer(out, st))
	}
	var ids []int64
	for _, s := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' }) {
		id, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		if err != nil {
			return fmt.Errorf("--id %s is not a job", s)
		}
		ids = append(ids, id)
	}
	n, err := q.Requeue(ctx, ids, kind)
	return errors.Join(err, answer(out, map[string]int64{"requeued": n}))
}

// answer writes a command's result as JSON.
func answer(out io.Writer, v any) error {
	e := json.NewEncoder(out)
	e.SetIndent("", " ")
	return e.Encode(v)
}
