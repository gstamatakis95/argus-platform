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
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/gstamatakis95/argus-knowledge-base/ports/telemetry"

	"github.com/gstamatakis95/argus-platform/internal/app/config"
	"github.com/gstamatakis95/argus-platform/internal/app/database"
	"github.com/gstamatakis95/argus-platform/internal/app/datadog"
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
	cfg.DatabaseURL = database.Named(cfg.DatabaseURL, p.service)
	if p.service != "" {
		datadog.Register(p.service, version, cfg.Env, level)
		telemetry.Configure(cfg.Telemetry)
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
