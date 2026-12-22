// Command argus-access is the access service: in-platform workspaces, members, teams, roles, grants, invites and the
// audit log, with Cedar decisions (docs/access.md). Subcommands: serve (the default), migrate, schema (print the Cedar
// schema Terraform gives Verified Permissions).
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"connectrpc.com/connect"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	vp "github.com/aws/aws-sdk-go-v2/service/verifiedpermissions"

	"github.com/gstamatakis95/argus-core/ports/telemetry"

	"github.com/gstamatakis95/argus-platform/gen/go/argus/access/v1/accessv1connect"
	"github.com/gstamatakis95/argus-platform/internal/access/authz"
	"github.com/gstamatakis95/argus-platform/internal/access/identity"
	"github.com/gstamatakis95/argus-platform/internal/access/policy"
	"github.com/gstamatakis95/argus-platform/internal/access/relay"
	"github.com/gstamatakis95/argus-platform/internal/access/service"
	"github.com/gstamatakis95/argus-platform/internal/access/store"
	"github.com/gstamatakis95/argus-platform/internal/access/store/mem"
	"github.com/gstamatakis95/argus-platform/internal/access/store/pg"
	"github.com/gstamatakis95/argus-platform/internal/access/web"
	"github.com/gstamatakis95/argus-platform/internal/app/datadog"
)

// version is set when the image is built.
var version = "dev"

// settings are the service's environment variables (docs/configuration.md).
type settings struct {
	env, addr, dbURL, schema, publicURL, issuer, clientID, authorizeURL, tokenURL, logoutURL string
	engine, storeID, serviceToken, telemetry                                                 string
	stub                                                                                     bool
	owners, creators                                                                         []string
}

// env reads a variable with a default.
func env(name, def string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return def
}

// list reads a comma separated variable.
func list(name, def string) []string {
	var out []string
	for _, p := range strings.Split(env(name, def), ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// load reads the settings and checks they fit together.
func load() (settings, error) {
	s := settings{
		env: env("ARGUS_ENV", "local"), addr: env("ARGUS_ACCESS_ADDR", ":8790"),
		dbURL:  env("ARGUS_ACCESS_DATABASE_URL", os.Getenv("ARGUS_DATABASE_URL")),
		schema: env("ARGUS_ACCESS_SCHEMA", "argus_access"), publicURL: env("ARGUS_ACCESS_PUBLIC_URL", ""),
		issuer: env("ARGUS_ACCESS_ISSUER", ""), clientID: env("ARGUS_ACCESS_CLIENT_ID", "argus-local"),
		authorizeURL: env("ARGUS_ACCESS_AUTHORIZE_URL", ""), tokenURL: env("ARGUS_ACCESS_TOKEN_URL", ""),
		logoutURL: env("ARGUS_ACCESS_LOGOUT_URL", ""), engine: env("ARGUS_ACCESS_ENGINE", "cedar-go"),
		storeID: env("ARGUS_ACCESS_POLICY_STORE_ID", ""), serviceToken: os.Getenv("ARGUS_ACCESS_SERVICE_TOKEN"),
		stub:     env("ARGUS_ACCESS_STUB_ISSUER", "") == "1",
		owners:   list("ARGUS_ACCESS_BOOTSTRAP_OWNERS", ""),
		creators: list("ARGUS_ACCESS_WORKSPACE_CREATORS", "*"), telemetry: env("ARGUS_TELEMETRY", "datadog"),
	}
	if s.publicURL == "" {
		s.publicURL = "http://localhost" + s.addr
	}
	s.publicURL = strings.TrimRight(s.publicURL, "/")
	if s.issuer == "" && !s.stub && slices.Contains([]string{"local", "test"}, s.env) {
		s.stub = true
	}
	return s, s.check()
}

// check refuses settings that would be unsafe or cannot work.
func (s settings) check() error {
	switch {
	case s.dbURL == "":
		return errors.New("ARGUS_ACCESS_DATABASE_URL (or ARGUS_DATABASE_URL) is required")
	case strings.HasPrefix(s.dbURL, "memory:") && !slices.Contains([]string{"local", "test"}, s.env):
		return errors.New("a store in memory ends with the process: it runs only with ARGUS_ENV local or test")
	case s.stub && !slices.Contains([]string{"local", "test"}, s.env):
		return errors.New("the stub issuer signs in anyone: it runs only with ARGUS_ENV local or test")
	case !s.stub && s.issuer == "":
		return errors.New("ARGUS_ACCESS_ISSUER is required without the stub issuer")
	case s.engine == "verified-permissions" && s.storeID == "":
		return errors.New("ARGUS_ACCESS_POLICY_STORE_ID is required with ARGUS_ACCESS_ENGINE=verified-permissions")
	case s.engine != "cedar-go" && s.engine != "verified-permissions":
		return fmt.Errorf("ARGUS_ACCESS_ENGINE %q: use cedar-go or verified-permissions", s.engine)
	}
	return nil
}

// main runs a subcommand.
func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(log)
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	if err := run(cmd, log); err != nil {
		log.Error("argus-access failed", "cmd", cmd, "err", err)
		os.Exit(1)
	}
}

// run runs one subcommand.
func run(cmd string, log *slog.Logger) error {
	if cmd == "schema" {
		b, err := policy.Schema()
		if err == nil {
			_, err = fmt.Println(string(b))
		}
		return err
	}
	s, err := load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, err := openStore(ctx, s, log)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil || cmd == "migrate" {
		return err
	}
	if cmd != "serve" {
		return fmt.Errorf("unknown command %q (serve, migrate, schema)", cmd)
	}
	datadog.Register("argus-access", version, slog.LevelInfo)
	telemetry.Configure(s.telemetry)
	defer func() { telemetry.Current().Close() }()
	return serve(ctx, s, db, slog.Default())
}

// serve wires the service and serves until ctx ends.
func serve(ctx context.Context, s settings, db store.Store, log *slog.Logger) error {
	mux := http.NewServeMux()
	cfg := web.Config{ClientID: s.clientID, RedirectURI: s.publicURL + "/access/", Scope: "openid email profile",
		Env: s.env, Issuer: s.issuer, AuthorizeURL: s.authorizeURL, TokenURL: s.tokenURL, LogoutURL: s.logoutURL}
	ver := &identity.Verifier{Issuer: s.issuer, ClientID: s.clientID, Source: &identity.RemoteKeys{Issuer: s.issuer}}
	if s.stub {
		st, err := identity.NewStub(s.publicURL+"/stub-idp", s.publicURL+"/access/")
		if err != nil {
			return err
		}
		mux.Handle("/stub-idp/", http.StripPrefix("/stub-idp", st.Handler()))
		ver = &identity.Verifier{Issuer: st.Issuer, ClientID: s.clientID, Source: st}
		cfg.Issuer, cfg.Stub = st.Issuer, true
		cfg.AuthorizeURL, cfg.TokenURL, cfg.LogoutURL = st.Issuer+"/oauth2/authorize", st.Issuer+"/oauth2/token",
			st.Issuer+"/logout"
		log.Warn("stub issuer on: any address signs in", "issuer", st.Issuer)
	}
	engine, err := engineFor(ctx, s, db, log)
	if err != nil {
		return err
	}
	svc := &service.Service{DB: db, Verifier: ver, Engine: authz.Observed{Next: authz.Including{Engine: engine}},
		Log: log, Cfg: service.Config{
			BootstrapOwners: s.owners, Creators: s.creators, ServiceToken: s.serviceToken}}
	path, h := accessv1connect.NewAccessServiceHandler(svc, connect.WithInterceptors(service.Observe()))
	mux.Handle(path, h)
	mux.Handle("/", web.Handler(cfg))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	srv := &http.Server{Addr: s.addr, Handler: mux, Protocols: protocols, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	log.Info("argus-access listening", "addr", s.addr, "engine", s.engine, "public_url", s.publicURL)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// engineFor builds cedar-go, or Verified Permissions behind the hybrid with its relay running.
func engineFor(ctx context.Context, s settings, db store.Store, log *slog.Logger) (authz.Engine, error) {
	if s.engine == "cedar-go" {
		return authz.Local{}, nil
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, err
	}
	avp := authz.AVP{Client: vp.NewFromConfig(awsCfg), StoreID: s.storeID}
	r := &relay.Relay{DB: db, Target: avp, Interval: time.Second, Log: log}
	go r.Run(ctx)
	telemetry.AddGaugeSource(func() {
		if err := r.Gauges(ctx); err != nil && ctx.Err() == nil {
			log.Error("could not count the waiting policy changes", "err", err)
		}
	})
	return authz.Hybrid{Remote: avp, Log: log}, nil
}

// openStore opens the store the database URL names: memory:// for one in the process, else Postgres.
func openStore(ctx context.Context, s settings, log *slog.Logger) (store.Store, error) {
	if strings.HasPrefix(s.dbURL, "memory:") {
		log.Warn("the store is in memory: everything is gone when this process ends")
		return mem.New(), nil
	}
	db, err := pg.Open(ctx, s.dbURL, s.schema)
	if err != nil {
		return nil, err
	}
	if skips, err := db.SkipsRowSecurity(ctx); err == nil && skips {
		log.Warn("the database role is a superuser or has BYPASSRLS: row-level security does not apply")
	}
	return db, nil
}
