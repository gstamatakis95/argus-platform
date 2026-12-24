// Command temper is a demo of argus as the source of knowledge for an app that acts. An agent reads the graph of argus
// over MCP and proposes follow-up tasks. A person approves, and only then is a task made. The proposals are kept in
// memory, or on a Temper server when -temper names one. README.md says how to run both.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"time"
)

// main runs a command and reports its error.
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "temper demo:", err)
		os.Exit(1)
	}
}

// run picks the command. Without one it serves the page.
func run(ctx context.Context, args []string) error {
	switch {
	case len(args) == 2 && args[0] == "keys":
		return MakeKeys(args[1])
	case len(args) == 3 && args[0] == "register":
		folder, err := Register(ctx, args[1], args[2])
		if err == nil {
			fmt.Println(folder)
		}
		return err
	case len(args) == 3 && args[0] == "deploy":
		return Deploy(ctx, args[1], args[2])
	}
	return serve(ctx, args)
}

// serve shows the page until it is interrupted.
func serve(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("temper", flag.ContinueOnError)
	argus := fs.String("argus", "http://127.0.0.1:8080", "address of argus")
	folder := fs.String("temper", "", "folder made by start-temper.sh. Without it the proposals are kept in memory")
	addr := fs.String("addr", "127.0.0.1:8099", "address of the page")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var proposals Proposals = NewMemory(time.Now)
	if *folder != "" {
		t, err := OpenTemper(*folder)
		if err != nil {
			return err
		}
		proposals = t
	}
	knows, err := DialArgus(ctx, *argus+"/mcp")
	if err != nil {
		return err
	}
	defer func() { _ = knows.Close() }()
	desk := &List{}
	a := &Agent{Knows: knows, Proposals: proposals, Desk: desk}
	go work(ctx, a)
	p := &Page{Agent: a, Tasks: desk, Argus: *argus}
	s := &http.Server{Addr: *addr, Handler: p.Handler(), ReadHeaderTimeout: 5 * time.Second}
	context.AfterFunc(ctx, func() { _ = s.Close() })
	slog.Info("open http://"+*addr, "proposals", proposals.Name())
	if err := s.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// work lets the agent carry out what was approved, once a second. It logs a problem once and not every second.
func work(ctx context.Context, a *Agent) {
	last := ""
	for tick := time.Tick(time.Second); ; {
		select {
		case <-ctx.Done():
			return
		case <-tick:
		}
		now := ""
		if err := a.Work(ctx); err != nil {
			now = err.Error()
		}
		if now != last && now != "" {
			slog.Warn("the agent could not finish its work and tries again", "problem", now)
		}
		last = now
	}
}
