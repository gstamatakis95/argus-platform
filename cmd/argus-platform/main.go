// Command argus-platform is Argus as the platform runs it: core (github.com/gstamatakis95/argus-core/server) with
// OpenSearch for the search documents, S3 for files, the access gate in front and Datadog behind. Every process is
// this binary with a subcommand:
//
//	argus-platform serve [--addr :8000]   the API, the workbench, gRPC and MCP at /mcp
//	argus-platform relay [--once]         keeps OpenSearch behind Postgres
//	argus-platform worker [--once]        runs the jobs of the queue
//	argus-platform migrate [--reindex]    creates and upgrades the tables and the search indexes
//	argus-platform mcp                    MCP on standard input and output, for a local agent
//	argus-platform jobs stats             the jobs and the age of the oldest, per state
//	argus-platform jobs requeue [--id N,N] [--kind K]   sends dead jobs back with fresh attempts
//	argus-platform demo [--domain D]      seeds sample data into an empty database and serves it (local runs only)
//	argus-platform wait [--migrated]      waits for Postgres and OpenSearch, and for the tables
//	argus-platform check                  tries what this process depends on and says what it found
//	argus-platform version
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/gstamatakis95/argus-core/ports/telemetry"

	"github.com/gstamatakis95/argus-platform/internal/app/config"
	"github.com/gstamatakis95/argus-platform/internal/app/datadog"
)

// version is set when the image is built.
var version = "dev"

const usage = "usage: argus-platform serve|relay|worker|migrate|mcp|jobs|demo|wait|check|version (docs/27, docs/28)"

// command is one subcommand; service names its process in Datadog, and is empty for commands that send nothing.
type command struct {
	service string
	run     func(ctx context.Context, cfg config.Config, args []string, out io.Writer) error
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
		return fmt.Errorf("unknown command %q; %s", args[0], usage)
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	level, err := logs(cfg.LogLevel)
	if err != nil {
		return err
	}
	if c.service != "" {
		datadog.Register(c.service, version, level)
		telemetry.Configure(cfg.Telemetry)
		defer func() { telemetry.Current().Close() }()
	}
	return c.run(ctx, cfg, args[1:], out)
}

// logs writes JSON lines to standard error until a telemetry sink takes over; standard output belongs to the
// commands that answer on it.
func logs(name string) (slog.Level, error) {
	var level slog.Level
	if err := level.UnmarshalText([]byte(strings.Replace(strings.ToUpper(name), "WARNING", "WARN", 1))); err != nil {
		return level, fmt.Errorf("ARGUS_LOG_LEVEL: %w", err)
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: level})))
	return level, nil
}
