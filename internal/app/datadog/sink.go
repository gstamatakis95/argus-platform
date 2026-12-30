// The sink itself: what core reports becomes metrics, trace spans and LLM Observability spans.

package datadog

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"github.com/DataDog/dd-trace-go/v2/ddtrace/ext"
	"github.com/DataDog/dd-trace-go/v2/ddtrace/tracer"
	"github.com/DataDog/dd-trace-go/v2/llmobs"
	"github.com/DataDog/dd-trace-go/v2/profiler"

	"github.com/gstamatakis95/argus-knowledge-base/ports/telemetry"
)

// sink sends to Datadog.
type sink struct {
	s     settings
	meter meter
	small small
	ship  *shipper
	stop  chan struct{}
	// observing tells whether LLM Observability is running.
	observing atomic.Bool
}

// Register makes the sink available as "datadog" for a process of this name, version and environment.
func Register(service, version, env string, level slog.Leveler) {
	telemetry.Register("datadog", func() (telemetry.Sink, error) {
		return start(load(service, version, env), level, os.Stdout)
	})
}

// start turns on what the settings ask for.
func start(s settings, level slog.Leveler, out io.Writer) (*sink, error) {
	k := &sink{s: s, stop: make(chan struct{})}
	if s.mode == agentless {
		k.meter = newAPI("https://api."+s.site, s)
	} else {
		m, err := newDogstatsd(s)
		if err != nil {
			return nil, err
		}
		k.meter = m
	}
	if s.logs {
		if s.mode == agentless {
			k.ship = newShipper("https://http-intake.logs."+s.site+"/api/v2/logs", s.key)
			out = io.MultiWriter(out, k.ship)
		}
		slog.SetDefault(jsonLogs(out, level, s))
	}
	if err := k.trace(); err != nil {
		return nil, err
	}
	go k.poll()
	slog.Info("datadog telemetry is on", "mode", s.mode, "site", s.site, "apm", s.tracing,
		"llmobs", k.observing.Load())
	return k, nil
}

// trace starts the tracer, which LLM Observability needs too, and the profiler. LLM Observability asks the Agent
// first whether it takes its data: while there is none, everything else starts without it and poll tries again.
func (k *sink) trace() error {
	if !k.s.tracing && !k.s.llmobs {
		return nil
	}
	if k.s.key != "" {
		_ = os.Setenv("DD_SITE", k.s.site)
	}
	if err := k.observe(); err != nil {
		if err := tracer.Start(k.options(false)...); err != nil {
			return err
		}
		slog.Warn("LLM Observability waits for a Datadog Agent", "err", err)
	}
	if !k.s.tracing || !k.s.profiling {
		return nil
	}
	return profiler.Start(profiler.WithEnv(k.s.env), profiler.WithService(k.s.service),
		profiler.WithVersion(k.s.version), profiler.WithLogStartup(false),
		profiler.WithProfileTypes(profiler.CPUProfile, profiler.HeapProfile, profiler.GoroutineProfile,
			profiler.MutexProfile, profiler.MetricsProfile))
}

// options are how the tracer runs. Agentless, nothing takes traces, so none are kept.
func (k *sink) options(llm bool) []tracer.StartOption {
	o := []tracer.StartOption{tracer.WithEnv(k.s.env), tracer.WithService(k.s.service),
		tracer.WithServiceVersion(k.s.version), tracer.WithLogStartup(false), tracer.WithLLMObsEnabled(llm),
		tracer.WithLLMObsMLApp(k.s.mlApp), tracer.WithLLMObsAgentlessEnabled(k.s.mode == agentless)}
	if !k.s.tracing {
		o = append(o, tracer.WithSamplerRate(0))
	}
	if k.s.tracing && k.s.runtimeMetrics {
		o = append(o, tracer.WithRuntimeMetrics())
	}
	return o
}

// observe starts the tracer, with LLM Observability when it is wanted.
func (k *sink) observe() error {
	err := tracer.Start(k.options(k.s.llmobs)...)
	k.observing.Store(err == nil && k.s.llmobs)
	return err
}

// poll asks core for its gauges once per interval, and the Agent again when it was not there for LLM Observability.
func (k *sink) poll() {
	t := time.NewTicker(k.s.gaugeEvery)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			telemetry.PollGauges()
			if k.s.llmobs && !k.observing.Load() && k.observe() == nil {
				slog.Info("LLM Observability is on")
			}
		case <-k.stop:
			return
		}
	}
}

// Metric sends one value. Very small counts wait until they add up to something.
func (k *sink) Metric(name, kind string, value float64, tags map[string]string) {
	list := make([]string, 0, len(tags))
	for t, v := range tags {
		list = append(list, t+":"+v)
	}
	if kind == "count" {
		if value = k.small.add(name, list, value); value == 0 {
			return
		}
	}
	k.meter.add(name, kind, value, list)
}

// Span opens a trace span and, for runs, answers and searches, their LLM Observability span.
func (k *sink) Span(ctx context.Context, name, resource string, tags map[string]string) (context.Context, func(error)) {
	var ends []func(error)
	if k.s.tracing && traced(ctx, name) {
		o := []tracer.StartSpanOption{tracer.ResourceName(resource)}
		if name == "postgres.query" {
			o = append(o, tracer.SpanType(ext.SpanTypeSQL), tracer.Tag(ext.SpanKind, ext.SpanKindClient),
				tracer.Tag(ext.DBSystem, "postgresql"))
		}
		if name == "argus.outbound" {
			o = append(o, tracer.SpanType(ext.SpanTypeHTTP), tracer.Tag(ext.SpanKind, ext.SpanKindClient))
		}
		if to, ok := ctx.Value(linked{}).(tracer.SpanLink); ok {
			o, ctx = append(o, tracer.WithSpanLinks([]tracer.SpanLink{to})), context.WithValue(ctx, linked{}, nil)
		}
		for t, v := range tags {
			o = append(o, tracer.Tag("argus."+t, v))
		}
		var sp *tracer.Span
		sp, ctx = tracer.StartSpanFromContext(ctx, name, o...)
		ends = append(ends, func(err error) { sp.Finish(tracer.WithError(err)) })
	}
	if k.observing.Load() {
		var end func(error)
		if ctx, end = observed(ctx, name, resource, tags); end != nil {
			ends = append(ends, end)
		}
	}
	return ctx, func(err error) {
		for i := len(ends) - 1; i >= 0; i-- {
			ends[i](err)
		}
	}
}

// traced tells whether something is worth a trace span: SQL and calls to other services only as part of a request, a
// job or a run, since the relay and the workers ask every second whether there is something to do.
func traced(ctx context.Context, name string) bool {
	_, within := tracer.SpanFromContext(ctx)
	return within || name != "postgres.query" && name != "argus.outbound"
}

// linked is the key of the span that the next span of a context points to.
type linked struct{}

// Link has the next span of a context point to the one whose headers these are, such as a job to the request that
// asked for it.
func (k *sink) Link(ctx context.Context, h http.Header) context.Context {
	to, err := tracer.Extract(tracer.HTTPHeadersCarrier(h))
	if err != nil {
		return ctx
	}
	return context.WithValue(ctx, linked{}, tracer.SpanLink{TraceID: to.TraceIDLower(), TraceIDHigh: to.TraceIDUpper(),
		SpanID: to.SpanID()})
}

// Inject writes the trace of a context into the headers of a request to another service, which goes on with it.
func (k *sink) Inject(ctx context.Context, h http.Header) {
	if !k.s.tracing {
		return
	}
	if sp, ok := tracer.SpanFromContext(ctx); ok {
		_ = tracer.Inject(sp.Context(), tracer.HTTPHeadersCarrier(h))
	}
}

// observed opens the LLM Observability span of a run, an answer, a search or a tool an agent calls. Anything else has
// none.
func observed(ctx context.Context, name, resource string, tags map[string]string) (context.Context, func(error)) {
	title := name + "." + resource
	switch name {
	case "argus.run", "argus.ask":
		sp, ctx := llmobs.StartWorkflowSpan(ctx, title)
		sp.Annotate(llmobs.WithAnnotatedTags(tags))
		return ctx, func(err error) { sp.Finish(failure(err)...) }
	case "argus.mcp.tool":
		sp, ctx := llmobs.StartToolSpan(ctx, resource)
		sp.Annotate(llmobs.WithAnnotatedTags(tags))
		return ctx, func(err error) { sp.Finish(failure(err)...) }
	case "argus.search":
		sp, ctx := llmobs.StartRetrievalSpan(ctx, title)
		sp.Annotate(llmobs.WithAnnotatedTags(tags))
		return ctx, func(err error) { sp.Finish(failure(err)...) }
	}
	return ctx, nil
}

// failure is the option that marks a span as failed, and none without an error: dd-trace-go 2.12 wraps a nil error in a
// pointer that is not nil and then crashes on it.
func failure(err error) []llmobs.FinishSpanOption {
	if err == nil {
		return nil
	}
	return []llmobs.FinishSpanOption{llmobs.WithError(err)}
}

// LLM records a model call that just ended, under the run or the answer that made it. It carries the numbers, never
// the prompt or the answer. The names of the numbers are Datadog's own.
func (k *sink) LLM(ctx context.Context, c telemetry.LLMCall) {
	if !k.observing.Load() {
		return
	}
	took := time.Duration(c.LatencyS * float64(time.Second))
	sp, _ := llmobs.StartLLMSpan(ctx, c.Step, llmobs.WithStartTime(time.Now().Add(-took)),
		llmobs.WithModelName(c.Model), llmobs.WithModelProvider(c.Provider))
	tags := map[string]string{"step": c.Step, "outcome": c.Outcome}
	if c.Tenant != "" {
		tags["tenant"] = c.Tenant
	}
	input := c.InputTokens + c.CacheReadTokens + c.CacheWriteTokens
	sp.Annotate(llmobs.WithAnnotatedTags(tags), llmobs.WithAnnotatedMetrics(map[string]float64{
		"input_tokens": float64(input), "output_tokens": float64(c.OutputTokens),
		"total_tokens":            float64(input + c.OutputTokens),
		"cache_read_input_tokens": float64(c.CacheReadTokens), "cache_write_input_tokens": float64(c.CacheWriteTokens),
		"total_cost": c.CostUSD}))
	sp.Finish()
}

// Close sends what is left and stops.
func (k *sink) Close() {
	close(k.stop)
	profiler.Stop()
	if k.s.tracing || k.s.llmobs {
		tracer.Stop()
	}
	k.small.each(func(name string, tags []string, value float64) { k.meter.add(name, "count", value, tags) })
	k.meter.close()
	if k.ship != nil {
		k.ship.Close()
	}
}
