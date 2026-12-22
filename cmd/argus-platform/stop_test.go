// Tests of how the serving process stops: its jobs end before the database is closed, a failed worker takes the server
// with it, and all of it fits the time Kubernetes gives.

package main

import (
	"context"
	"errors"
	"os"
	"regexp"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// untilStopped serves nothing until ctx ends.
func untilStopped(ctx context.Context) error {
	<-ctx.Done()
	return nil
}

// TestStoppingWaitsForJobs stops a server while a job runs, and one whose job never ends.
func TestStoppingWaitsForJobs(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	stop()
	var finished atomic.Bool
	err := beside(ctx, time.Minute, untilStopped, func(ctx context.Context) error {
		<-ctx.Done()
		time.Sleep(50 * time.Millisecond)
		finished.Store(true)
		return ctx.Err()
	})
	if err != nil || !finished.Load() {
		t.Fatalf("job finished %v, %v", finished.Load(), err)
	}
	stuck := make(chan struct{})
	defer close(stuck)
	start := time.Now()
	if err := beside(ctx, 10*time.Millisecond, untilStopped, func(context.Context) error {
		<-stuck
		return nil
	}); err != nil || time.Since(start) > 10*time.Second {
		t.Fatalf("stuck for %s, %v", time.Since(start), err)
	}
}

// TestAFailedWorkerStopsTheServer checks that a failure of either side ends both and is returned, and that work which
// is simply done leaves the server alone.
func TestAFailedWorkerStopsTheServer(t *testing.T) {
	boom := errors.New("boom")
	fails := func(context.Context) error { return boom }
	if err := beside(context.Background(), time.Minute, untilStopped, fails); !errors.Is(err, boom) {
		t.Fatalf("a failed worker: %v", err)
	}
	if err := beside(context.Background(), time.Minute, fails, untilStopped); !errors.Is(err, boom) {
		t.Fatalf("a server that cannot listen: %v", err)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	if err := beside(ctx, time.Minute, func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			return errors.New("stopped too early")
		case <-time.After(50 * time.Millisecond):
			return nil
		}
	}, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
}

// TestServeStopsCleanly runs the real server, with a worker of its own and without, and stops it.
func TestServeStopsCleanly(t *testing.T) {
	for _, bucket := range []string{"memory", ""} {
		p := launch(t)
		p.cfg.Addr = "127.0.0.1:0"
		if bucket == "" {
			p.a.bucket = nil
		}
		ctx, stop := context.WithCancel(context.Background())
		ended := make(chan error, 1)
		go func() { ended <- p.a.serve(ctx, p.cfg) }()
		time.Sleep(100 * time.Millisecond)
		stop()
		select {
		case err := <-ended:
			if err != nil {
				t.Errorf("bucket %q: %v", bucket, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("bucket %q: still serving", bucket)
		}
	}
}

// TestStoppingFitsTheGracePeriod compares the longest stop with what the chart gives the process. Five seconds stay for
// closing the database and the telemetry.
func TestStoppingFitsTheGracePeriod(t *testing.T) {
	const requests, margin = 8 * time.Second, 5 * time.Second
	b, err := os.ReadFile("../../deploy/charts/argus/templates/app.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^ +terminationGracePeriodSeconds: (\d+)$`).FindSubmatch(b)
	if m == nil {
		t.Fatal("the chart does not say how long the app may take to stop")
	}
	n, err := strconv.Atoi(string(m[1]))
	if grace := time.Duration(n) * time.Second; err != nil || requests+drain+margin > grace {
		t.Errorf("stopping takes up to %s of %s (%v)", requests+drain, grace, err)
	}
}
