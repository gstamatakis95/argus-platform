// Package work runs the jobs of the queue: files the browser put into S3, and core's own, which are
// files dropped on the workbench, facts to learn from a document, copies of namespaces and rules. Beside the jobs it
// returns expired leases, gives up on uploads that never came and on jobs no handler knows, samples the table into
// argus.jobs.*, and takes in the messages of the streams.
package work

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/gstamatakis95/argus-knowledge-base/ports/blob"
	"github.com/gstamatakis95/argus-knowledge-base/ports/jobs"
	"github.com/gstamatakis95/argus-knowledge-base/ports/scope"
	"github.com/gstamatakis95/argus-knowledge-base/ports/telemetry"
	"github.com/gstamatakis95/argus-knowledge-base/server"

	"github.com/gstamatakis95/argus-platform/internal/app/config"
	_ "github.com/gstamatakis95/argus-platform/internal/app/metrics" // argus.jobs.*
	"github.com/gstamatakis95/argus-platform/internal/app/uploads"
)

// How often the table is swept and sampled.
const (
	reapEvery   = time.Minute
	sampleEvery = 10 * time.Second
)

// How the queue is worked. A lease is renewed every third of it while its job runs, and the cap counts the running jobs
// of one tenant over all workers.
const (
	batch     = 4
	tenantCap = 2
	lease     = 5 * time.Minute
	keepDone  = 7 * 24 * time.Hour
)

// Reader is the part of core the handlers use.
type Reader interface {
	ReadFile(ctx context.Context, s scope.Scope, f server.File) (map[string]any, error)
	JobHandlers() map[string]jobs.Handler
	ResumeRules(ctx context.Context) error
	Listen(ctx context.Context) error
}

// Worker works the queue. Bucket is nil when no bucket is configured: then the process that took a dropped file reads
// it, since only that process has it.
type Worker struct {
	Cfg    config.Config
	Core   Reader
	Queue  *jobs.Queue
	Bucket blob.Store
}

// Upload reads a file from the bucket and extracts from it. A file that will never be read is not tried again.
func (w *Worker) Upload(ctx context.Context, j jobs.Job) (json.RawMessage, error) {
	var p uploads.Payload
	if err := json.Unmarshal(j.Payload, &p); err != nil || j.BlobKey == "" {
		return nil, jobs.Fatal(errors.New("an upload needs a file name and a blob key"))
	}
	body, info, err := w.Bucket.Get(ctx, j.BlobKey)
	if errors.Is(err, blob.ErrNotFound) {
		return nil, jobs.Fatal(errors.New("the uploaded object is gone from the bucket"))
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	if info.Size > w.Cfg.MaxUpload() {
		return nil, jobs.Fatal(fmt.Errorf("the file is larger than %d bytes", w.Cfg.MaxUpload()))
	}
	data, err := io.ReadAll(io.LimitReader(body, w.Cfg.MaxUpload()))
	if err != nil {
		return nil, err
	}
	v, err := w.Core.ReadFile(ctx, j.Scope, server.File{Name: p.Filename, Data: data, By: p.By, Modified: p.Modified})
	if errors.Is(err, server.ErrRefused) {
		return nil, jobs.Fatal(err)
	}
	if err != nil {
		return nil, err
	}
	if v["status"] == "failed" {
		return nil, jobs.Fatal(fmt.Errorf("the file could not be read: %v", v["error"]))
	}
	return json.Marshal(map[string]any{"upload_id": v["id"], "status": v["status"], "doc_id": v["doc_id"],
		"facts": v["facts"], "entities": v["entities"], "pending": v["pending"]})
}

// traced runs a handler in a trace span of its own, so that a job's statements and model calls are found under it.
func traced(kind string, run jobs.Handler) jobs.Handler {
	return func(ctx context.Context, j jobs.Job) (json.RawMessage, error) {
		ctx, end := telemetry.Span(ctx, "argus.job", kind, map[string]string{"kind": kind})
		out, err := run(ctx, j)
		end(err)
		return out, err
	}
}

// queueWorker says which jobs this process runs and how.
func (w *Worker) queueWorker() jobs.Worker {
	h := w.Core.JobHandlers()
	if w.Bucket != nil {
		h[uploads.Kind] = w.Upload
	} else {
		delete(h, server.ReadJob)
	}
	for kind, run := range h {
		h[kind] = traced(kind, run)
	}
	return jobs.Worker{Handlers: h, Concurrency: batch, TenantCap: tenantCap,
		Lease: lease, OnFinish: w.finished}
}

// drop deletes the file of an upload that was read. Its text is in the knowledge base by then, and whoever deletes the
// source there must not leave the original behind. The file of a job that was given up stays for another try, until the
// bucket's own rule deletes it.
func (w *Worker) drop(j jobs.Job, outcome string) {
	if w.Bucket == nil || j.Kind != uploads.Kind || j.BlobKey == "" || outcome != "done" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := w.Bucket.Delete(ctx, j.BlobKey); err != nil {
		slog.Error("the file of an upload was not deleted", "job", j.ID, "err", err)
	}
}

// finished reports how a job ended and deletes the file of one that is done.
func (w *Worker) finished(j jobs.Job, outcome string, took time.Duration) {
	w.drop(j, outcome)
	telemetry.Count("argus.jobs.finished", 1, map[string]string{"kind": j.Kind, "outcome": outcome})
	telemetry.Histogram("argus.jobs.duration", took.Seconds(), map[string]string{"kind": j.Kind})
	slog.Info("job finished", "job", j.ID, "kind", j.Kind, "outcome", outcome, "attempt", j.Attempts,
		"duration_ms", took.Milliseconds())
}

// Sweep returns expired leases and gives up on what will never run.
func (w *Worker) Sweep(ctx context.Context) error {
	n, err := w.Queue.Reap(ctx, uploads.PostLasts+time.Hour, keepDone)
	if err != nil {
		return err
	}
	parked, err := w.Queue.ParkUnhandled(ctx, append(slices.Collect(maps.Keys(w.Core.JobHandlers())), uploads.Kind))
	if n > 0 || parked > 0 {
		slog.Info("jobs swept", "reaped", n, "no_handler", parked)
	}
	return err
}

// Sample reports how many jobs are in each state and how old the oldest is.
func (w *Worker) Sample(ctx context.Context) error {
	st, err := w.Queue.Stats(ctx)
	for state, v := range st {
		tags := map[string]string{"state": string(state)}
		telemetry.Gauge("argus.jobs.depth", float64(v.Depth), tags)
		telemetry.Gauge("argus.jobs.oldest_age_seconds", v.OldestAgeSeconds, tags)
	}
	return err
}

// Once sweeps, runs at most one batch and samples. It says how many jobs ran.
func (w *Worker) Once(ctx context.Context) (int, error) {
	if err := w.Sweep(ctx); err != nil {
		return 0, err
	}
	n, err := w.Queue.RunOnce(ctx, w.queueWorker())
	return n, errors.Join(err, w.Sample(ctx))
}

// resume goes on with the rules that a process left when it stopped.
func (w *Worker) resume(ctx context.Context) {
	if err := w.Core.ResumeRules(ctx); err != nil && ctx.Err() == nil {
		slog.Error("could not go on with every rule", "err", err)
	}
}

// Run works the queue and listens to the streams until ctx ends, then waits for running jobs to finish. A stream that
// can never work stops it with an error.
func (w *Worker) Run(ctx context.Context) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	heard := make(chan error, 1)
	go func() {
		err := w.Core.Listen(ctx)
		if err != nil {
			stop()
		}
		heard <- err
	}()
	go w.resume(ctx)
	go repeat(ctx, reapEvery, "sweep the jobs", w.Sweep)
	go repeat(ctx, sampleEvery, "sample the jobs", w.Sample)
	err := w.Queue.Run(ctx, w.queueWorker())
	stop()
	return errors.Join(err, <-heard)
}

// repeat calls fn now and then every interval until ctx ends. A failure is logged and tried again.
func repeat(ctx context.Context, every time.Duration, what string, fn func(context.Context) error) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := fn(ctx); err != nil && ctx.Err() == nil {
			slog.Error("could not "+what, "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
