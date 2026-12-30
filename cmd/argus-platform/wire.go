// The processes: how each one puts core and the platform's adapters together.

package main

import (
	"cmp"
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
	"sync"
	"time"

	coredocs "github.com/gstamatakis95/argus-knowledge-base/docs"
	"github.com/gstamatakis95/argus-knowledge-base/ports/jobs"
	"github.com/gstamatakis95/argus-knowledge-base/ports/llmgateway/adapter"
	"github.com/gstamatakis95/argus-knowledge-base/ports/scope"
	"github.com/gstamatakis95/argus-knowledge-base/ports/telemetry"
	"github.com/gstamatakis95/argus-knowledge-base/server"

	"github.com/gstamatakis95/argus-platform/docs"
	"github.com/gstamatakis95/argus-platform/internal/app/agents"
	"github.com/gstamatakis95/argus-platform/internal/app/bedrock"
	"github.com/gstamatakis95/argus-platform/internal/app/cognito"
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
	stub   *cognito.Stub
}

// open opens core. Without search_url search runs in the process, and without uploads_bucket dropped files stay on
// the disk of the process that took them.
func open(ctx context.Context, cfg config.Config) (*app, error) {
	a := &app{}
	o := server.Options{DatabaseURL: cfg.DatabaseURL, Config: cfg.Config, Version: version, AccessLog: true,
		Head: cfg.RUM.Head(cfg.Env, version),
		Guides: []server.Guides{
			{Repository: "argus-knowledge-base", Files: coredocs.Files},
			{Folder: "platform", Repository: "argus-platform", Files: docs.Files}}}
	if cfg.SearchOutside() {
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
	if cfg.Bedrock.Region != "" {
		p, err := model(ctx, cfg)
		if err != nil {
			return nil, fmt.Errorf("bedrock: %w", err)
		}
		o.Models = append(o.Models, p)
	}
	g := gate.New(cfg)
	stub, err := signIn(cfg, &o)
	if err != nil {
		return nil, err
	}
	if err := rights(ctx, cfg, &o); err != nil {
		return nil, err
	}
	a.stub, o.Token, o.Operations = stub, g.Token(), agents.Operations()
	o.Wrap = func(next http.Handler) http.Handler {
		mux := http.NewServeMux()
		mux.Handle("/", next)
		if stub != nil {
			mux.Handle(cognito.StubPath+"/", http.StripPrefix(cognito.StubPath, stub.Handler()))
		}
		mux.HandleFunc("GET /healthz", healthy(cfg.Env))
		up := &uploads.Uploads{Cfg: cfg, Guard: a.core.Guard, Queue: a.core.Queue(), Bucket: a.bucket}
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

// model is the provider for Bedrock, with the prices that the operator set over the list prices of Claude.
func model(ctx context.Context, cfg config.Config) (*bedrock.Provider, error) {
	cfg.Bedrock.Prices = adapter.ClaudePrices.With(cfg.Models.Prices)
	return bedrock.New(ctx, cfg.Bedrock)
}

// healthy answers GET /healthz: the process runs.
func healthy(env string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		server.SetRoute(r.Context(), "/healthz")
		gate.Answer(w, http.StatusOK, map[string]string{"status": "ok", "version": version, "env": env})
	}
}

// serve serves everything. Without a bucket the process also reads the files dropped on its workbench.
func serve(ctx context.Context, p *process, _ io.Writer) error {
	addr := ""
	cfg, err := p.begin("serve", func(fs *flag.FlagSet) {
		fs.StringVar(&addr, "addr", "", "where to listen (:8000)")
	})
	if err != nil {
		return err
	}
	cfg.Addr = cmp.Or(addr, cfg.Addr)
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

// drain is how long serve waits for running jobs once it serves no more. Core gives open requests up to 8 seconds
// before that, so a stop takes at most 23 seconds. That leaves a margin in the 30 that Kubernetes gives the process
// (terminationGracePeriodSeconds in deploy/charts/argus/templates/app.yaml), in which telemetry sends what is left.
const drain = 15 * time.Second

// beside runs serve with work next to it until ctx ends or one of them fails, and stops both. It returns once work has
// ended, or after wait, so that what they share can be closed. Work that ends early without an error stops nothing.
func beside(ctx context.Context, wait time.Duration, serve, work func(ctx context.Context) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		err := work(ctx)
		if ctx.Err() != nil && errors.Is(err, context.Canceled) {
			err = nil
		}
		done <- err
		if err != nil {
			cancel()
		}
	}()
	err := serve(ctx)
	cancel()
	late := time.NewTimer(wait)
	defer late.Stop()
	select {
	case failed := <-done:
		return errors.Join(err, failed)
	case <-late.C:
		slog.Warn("stopping while jobs still run, they are tried again later", "waited", wait.String())
	}
	return err
}

// serve serves an open app until ctx ends or its worker fails, and copies the changes of rights to where they are
// followed. It returns when all of it has stopped.
func (a *app) serve(ctx context.Context, cfg config.Config) error {
	slog.Info("serving", "addr", cfg.Addr, "version", version, "search", cfg.SearchOutside(),
		"bucket", cfg.Bucket != "", "sign_in", cfg.Cognito.Issuer != "", "policy_store", cfg.PolicyStore != "")
	ctx, stop := context.WithCancel(ctx)
	var follow sync.WaitGroup
	defer follow.Wait()
	defer stop()
	follow.Go(func() { a.core.FollowGrants(ctx) })
	return beside(ctx, drain, func(ctx context.Context) error {
		telemetry.AddGaugeSource(func() {
			if ctx.Err() != nil {
				return
			}
			if err := a.core.Gauges(ctx); err != nil && ctx.Err() == nil {
				slog.Error("could not count the knowledge base", "err", err)
			}
		})
		if err := a.core.Serve(ctx, cfg.Addr); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}, a.work)
}

// work is what goes on beside serving. Without a bucket the process reads the files dropped on its workbench until ctx
// ends. With one the worker does, and this process only goes on with the rules that it left when it stopped.
func (a *app) work(ctx context.Context) error {
	if a.bucket == nil {
		if err := a.core.Work(ctx); err != nil {
			return fmt.Errorf("the worker stopped: %w", err)
		}
		return nil
	}
	if err := a.core.ResumeRules(ctx); err != nil && ctx.Err() == nil {
		slog.Error("could not go on with every rule", "err", err)
	}
	return nil
}

// relayEvery is how often the relay looks for changes.
const relayEvery = time.Second

// relay keeps the search documents behind the rows.
func relay(ctx context.Context, p *process, out io.Writer) error {
	once := false
	cfg, err := p.begin("relay", func(fs *flag.FlagSet) {
		fs.BoolVar(&once, "once", false, "refresh every scope once and stop")
	})
	if err != nil {
		return err
	}
	if !cfg.SearchOutside() {
		return errors.New("the relay needs search_url (opensearch+http://...)")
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
	return a.core.Relay(ctx, relayEvery)
}

// worker runs the jobs of the queue and listens to the streams.
func worker(ctx context.Context, p *process, out io.Writer) error {
	once := false
	cfg, err := p.begin("worker", func(fs *flag.FlagSet) {
		fs.BoolVar(&once, "once", false, "run at most one batch and stop")
	})
	if err != nil {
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

// migrate creates and upgrades the tables and the search indexes, and says what it found, so the log of a deploy tells
// whether there is a way back. With --check it only says that. The search documents of a scope are built by whoever
// first looks at it, --reindex builds all of them again now.
func migrate(ctx context.Context, p *process, out io.Writer) error {
	reindex, check := false, false
	cfg, err := p.begin("migrate", func(fs *flag.FlagSet) {
		fs.BoolVar(&check, "check", false,
			"only say what it would do, and fail when this version can't use the database")
		fs.BoolVar(&reindex, "reindex", false, "build the search documents of every scope again")
	})
	if err != nil {
		return err
	}
	found, err := server.Look(ctx, cfg.DatabaseURL)
	if err != nil || check {
		return errors.Join(err, answer(out, found))
	}
	if err := server.Migrate(ctx, cfg.DatabaseURL, version); err != nil {
		return err
	}
	res := map[string]any{"database": found}
	if cfg.SearchOutside() {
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
func stdio(ctx context.Context, p *process, _ io.Writer) error {
	namespace := ""
	cfg, err := p.begin("mcp", func(fs *flag.FlagSet) {
		fs.StringVar(&namespace, "namespace", "", "the namespace to work in")
	})
	if err != nil {
		return err
	}
	s, err := scope.New("", namespace)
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
func jobsCommand(ctx context.Context, p *process, out io.Writer) error {
	if len(p.args) == 0 || (p.args[0] != "stats" && p.args[0] != "requeue") {
		return errors.New("usage: argus-platform jobs stats | jobs requeue [--id N,N] [--kind K]")
	}
	verb := p.args[0]
	p.args = p.args[1:]
	var list, kind string
	cfg, err := p.begin("jobs "+verb, func(fs *flag.FlagSet) {
		if verb == "requeue" {
			fs.StringVar(&list, "id", "", "only these jobs, separated by commas")
			fs.StringVar(&kind, "kind", "", "only jobs of this kind")
		}
	})
	if err != nil {
		return err
	}
	q, err := jobs.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer q.Close()
	if verb == "stats" {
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
