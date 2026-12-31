// Command argus-platform is Argus as the platform runs it: core (github.com/gstamatakis95/argus-knowledge-base/server)
// with OpenSearch for the search documents, S3 for files, the access gate in front and Datadog behind. Every process is
// this binary with a subcommand:
//
//	argus-platform serve [--addr :8000]   the API, the workbench, gRPC and MCP at /mcp
//	argus-platform relay [--once]         keeps OpenSearch behind Postgres
//	argus-platform worker [--once]        runs the jobs of the queue
//	argus-platform migrate [--check] [--reindex]   upgrades the tables and search indexes, or says what it would do
//	argus-platform mcp                    MCP on standard input and output, for a local agent
//	argus-platform jobs stats             the jobs and the age of the oldest, per state
//	argus-platform jobs requeue [--id N,N] [--kind K]   sends dead jobs back with fresh attempts
//	argus-platform demo [--domain D]      seeds sample data into an empty database and serves it (local runs only)
//	argus-platform wait [--migrated]      waits for Postgres and OpenSearch, and for the tables
//	argus-platform check                  tries what this process depends on and says what it found
//	argus-platform version
//
// Every command but version reads argus.yaml (docs/pages/configuration.html). The flag --config names another file, and
// --set path=value changes one value of it.
package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	vp "github.com/aws/aws-sdk-go-v2/service/verifiedpermissions"
	coredocs "github.com/gstamatakis95/argus-knowledge-base/docs"
	"github.com/gstamatakis95/argus-knowledge-base/ports/identity"
	"github.com/gstamatakis95/argus-knowledge-base/ports/jobs"
	"github.com/gstamatakis95/argus-knowledge-base/ports/llmgateway"
	"github.com/gstamatakis95/argus-knowledge-base/ports/scope"
	"github.com/gstamatakis95/argus-knowledge-base/ports/telemetry"
	"github.com/gstamatakis95/argus-knowledge-base/server"

	"github.com/gstamatakis95/argus-platform/docs"
	"github.com/gstamatakis95/argus-platform/internal/bedrock"
	"github.com/gstamatakis95/argus-platform/internal/config"
	"github.com/gstamatakis95/argus-platform/internal/datadog"
	"github.com/gstamatakis95/argus-platform/internal/gate"
	"github.com/gstamatakis95/argus-platform/internal/storage"
	"github.com/gstamatakis95/argus-platform/internal/work"
)

// version is set when the image is built.
var version = "dev"

const usage = "usage: argus-platform serve|relay|worker|migrate|mcp|jobs|demo|wait|check|version"

// command is one subcommand. The field service names its process in Datadog. Commands that send nothing leave it empty.
type command struct {
	service string
	run     func(ctx context.Context, p *process, out io.Writer) error
}

var commands = map[string]command{
	"serve":   {"argus-api", serve},
	"relay":   {"argus-relay", relay},
	"worker":  {"argus-worker", worker},
	"migrate": {"", migrate},
	"mcp":     {"", stdio},
	"jobs":    {"", jobsCommand},
	"demo":    {"argus-api", demo},
	"wait":    {"", wait},
	"check":   {"", check},
}

// process is one run of a command.
type process struct {
	service string
	args    []string
}

// main runs the command line and exits with 1 on failure.
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		slog.Error("argus-platform failed", "err", err)
		stop()
		os.Exit(1)
	}
}

// run dispatches a subcommand.
func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	if args[0] == "version" {
		_, err := fmt.Fprintln(out, version)
		return err
	}
	c, ok := commands[args[0]]
	if !ok {
		return fmt.Errorf("unknown command %q, %s", args[0], usage)
	}
	if c.service != "" {
		defer func() { telemetry.Current().Close() }()
	}
	return c.run(ctx, &process{service: c.service, args: args[1:]}, out)
}

// begin parses the flags of a command, which add declares, reads the settings and switches logs and telemetry on.
func (p *process) begin(name string, add func(*flag.FlagSet)) (config.Config, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	file := fs.String("config", "", "read this file instead of argus.yaml")
	var set []string
	fs.Func("set", "set one value of the file, as path=value (repeatable)", func(v string) error {
		set = append(set, v)
		return nil
	})
	if add != nil {
		add(fs)
	}
	if err := fs.Parse(p.args); err != nil {
		return config.Config{}, err
	}
	if fs.NArg() > 0 {
		return config.Config{}, fmt.Errorf("%s takes no argument %q", name, fs.Arg(0))
	}
	cfg, err := config.Load(*file, set)
	if err != nil {
		return cfg, err
	}
	level, err := logs(cfg.LogLevel)
	if err != nil {
		return cfg, err
	}
	cfg.DatabaseURL = storage.Named(cfg.DatabaseURL, p.service)
	if !slices.Contains(serving, name) {
		cfg.SignIn.Plugins = nil
	}
	if p.service != "" {
		datadog.Register(p.service, version, cfg.Env, level)
		if err := telemetry.Configure(cfg.Telemetry); err != nil {
			return cfg, err
		}
	}
	return cfg, nil
}

// logs writes JSON lines to standard error until a telemetry sink takes over. Standard output belongs to the
// commands that answer on it.
func logs(name string) (slog.Level, error) {
	var level slog.Level
	if err := level.UnmarshalText([]byte(name)); err != nil {
		return level, fmt.Errorf("log_level: %w", err)
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: level})))
	return level, nil
}

// Who signs people in and who decides about their rights. Everything else about people is core's.

// signIn adds Cognito or, on a laptop, the stub issuer, which it returns, and the providers in other processes, which
// have to answer now.
func signIn(ctx context.Context, cfg config.Config, o *server.Options) (stub *gate.Stub, err error) {
	switch cfg.Cognito.Issuer {
	case "":
	case config.StubIssuer:
		if stub, err = gate.NewStub(); err != nil {
			return nil, err
		}
		o.Providers = []identity.Provider{stub.Provider()}
	default:
		o.Providers = []identity.Provider{gate.NewCognito(cfg.Cognito.Issuer, cfg.Cognito.ClientID)}
	}
	if o.Providers, err = server.Plugins(ctx, o.Providers, cfg.SignIn.Plugins); err != nil {
		return nil, fmt.Errorf("sign_in.plugins: %w", err)
	}
	return stub, nil
}

// serving are the commands that take requests, and the one that tries what they need. Only these ask the providers in
// other processes, so the worker and the relay go on when one of those is away.
var serving = []string{"serve", "demo", "check"}

// rights has Cedar decide in the process. With a policy store Verified Permissions answers too, from its own copy of
// the grants.
func rights(ctx context.Context, cfg config.Config, o *server.Options) error {
	o.Engine = gate.Local{}
	if cfg.PolicyStore == "" {
		return nil
	}
	aws, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		return err
	}
	avp := gate.AVP{Client: vp.NewFromConfig(aws), StoreID: cfg.PolicyStore}
	o.Engine, o.Follower = gate.Hybrid{Remote: avp}, avp
	return nil
}

// The commands around a deployment: sample data, waiting for what the processes need, and checking it.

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
	if !cfg.NoSample && !cfg.SignsIn() {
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
	ready := storage.Up
	if migrated {
		ready = storage.Migrated
	}
	if err := until(ctx, "Postgres", func(ctx context.Context) error {
		return ready(ctx, cfg.DatabaseURL)
	}); err != nil || !cfg.SearchOutside() {
		return err
	}
	ix, err := storage.OpenIndex(ctx, cfg.SearchURL)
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
	role, err := storage.Role(ctx, cfg.DatabaseURL)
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
func roundTrip(ctx context.Context, b storage.Store) error {
	key, err := storage.UploadKey(scope.Default, 0, fmt.Sprintf("check-%d", time.Now().UnixNano()))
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

// The processes: how each one puts core and the platform's adapters together.

// app is core with the platform's adapters, open.
type app struct {
	core   *server.Server
	bucket storage.Store
	stub   *gate.Stub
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
		ix, err := storage.OpenIndex(ctx, cfg.SearchURL)
		if err != nil {
			return nil, err
		}
		o.Index = ix
	}
	if cfg.Bucket != "" {
		b, err := storage.OpenFiles(ctx, cfg.Bucket, cfg.BucketURL)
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
	stub, err := signIn(ctx, cfg, &o)
	if err != nil {
		return nil, err
	}
	if err := rights(ctx, cfg, &o); err != nil {
		return nil, err
	}
	a.stub, o.Token, o.Operations = stub, g.Token(), work.Operations()
	o.Wrap = func(next http.Handler) http.Handler {
		mux := http.NewServeMux()
		mux.Handle("/", next)
		if stub != nil {
			mux.Handle(gate.StubPath+"/", http.StripPrefix(gate.StubPath, stub.Handler()))
		}
		mux.HandleFunc("GET /healthz", healthy(cfg.Env))
		up := &work.Uploads{Cfg: cfg, Guard: a.core.Guard, Queue: a.core.Queue(), Bucket: a.bucket}
		up.Routes(mux)
		return g.Wrap(mux)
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
	cfg.Bedrock.Prices = llmgateway.ClaudePrices.With(cfg.Models.Prices)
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
		"bucket", cfg.Bucket != "", "sign_in", cfg.SignsIn(), "policy_store", cfg.PolicyStore != "")
	if !cfg.SignsIn() {
		slog.Warn("nobody signs in here: whoever gets through to this address is the owner and may do everything",
			"open", cfg.Open)
	}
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
		ix, err := storage.OpenIndex(ctx, cfg.SearchURL)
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
