// Package datadog is the Datadog sink of core's telemetry port, on by default (docs/pages/observability.html).
//
// It sends traces (requests, SQL, runs, searches, answers) with runtime metrics and the profiler, LLM Observability
// (runs and answers are workflows, searches are retrievals, model calls sit under them), the argus.* metrics and JSON
// logs that carry the trace. With a Datadog Agent everything goes through it. With a key (DD_API_KEY) and no address of
// an Agent, metrics, logs and LLM Observability go straight to Datadog, without traces and profiles. Only Datadog's own
// variables, which its Agent and tracer read too, are read here.
package datadog

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/DataDog/dd-trace-go/v2/ddtrace/ext"
	"github.com/DataDog/dd-trace-go/v2/ddtrace/tracer"
	"github.com/DataDog/dd-trace-go/v2/llmobs"
	"github.com/DataDog/dd-trace-go/v2/profiler"
	"github.com/gstamatakis95/argus-knowledge-base/ports/telemetry"
	"github.com/gstamatakis95/argus-knowledge-base/server"
)

// settings are how the sink works.
type settings struct {
	mode, site, key, env, service, version, mlApp, statsd string
	tracing, llmobs, logs, profiling, runtimeMetrics      bool
	gaugeEvery                                            time.Duration
}

// The two ways to reach Datadog.
const (
	agent     = "agent"
	agentless = "agentless"
)

// text reads a variable with a default.
func text(name, def string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return def
}

// on reads a switch that is on unless it says otherwise.
func on(name string) bool {
	return !slices.Contains([]string{"0", "false", "no", "off"}, strings.ToLower(text(name, "1")))
}

// mode is how to reach Datadog, from what the environment offers.
func mode() string {
	has := text("DD_AGENT_HOST", "") != "" || text("DD_TRACE_AGENT_URL", "") != "" || text("DD_DOGSTATSD_URL", "") != ""
	if text("DD_API_KEY", "") != "" && !has {
		return agentless
	}
	return agent
}

// load reads the settings. The arguments name the process when DD_SERVICE, DD_VERSION and DD_ENV do not.
func load(service, version, env string) settings {
	s := settings{mode: mode(), site: text("DD_SITE", "datadoghq.eu"), key: text("DD_API_KEY", ""),
		env: text("DD_ENV", env), service: text("DD_SERVICE", service),
		version: text("DD_VERSION", version), mlApp: text("DD_LLMOBS_ML_APP", "argus"),
		statsd: text("DD_DOGSTATSD_URL", net.JoinHostPort(text("DD_AGENT_HOST", "localhost"),
			text("DD_DOGSTATSD_PORT", "8125"))),
		llmobs: true, logs: true, profiling: true, runtimeMetrics: on("DD_RUNTIME_METRICS_ENABLED"),
		gaugeEvery: time.Minute}
	s.tracing = s.mode == agent && on("DD_TRACE_ENABLED")
	return s
}

// tags are the tags of everything the process sends.
func (s settings) tags() []string {
	return []string{"env:" + s.env, "service:" + s.service, "version:" + s.version}
}

// The trace span of an HTTP request. It joins the browser's or the edge's trace, and is named by the route that
// answered, never by the path.

// status remembers the status of an answer and lets streams through.
type status struct {
	http.ResponseWriter
	code int
}

// WriteHeader records the status.
func (s *status) WriteHeader(code int) {
	s.code = code
	s.ResponseWriter.WriteHeader(code)
}

// Flush sends what is buffered.
func (s *status) Flush() {
	_ = http.NewResponseController(s.ResponseWriter).Flush()
}

// Unwrap gives http.ResponseController the writer underneath.
func (s *status) Unwrap() http.ResponseWriter {
	return s.ResponseWriter
}

// probe tells whether a machine asks every few seconds if the process is well. Traces of those would bury the rest.
// The metrics count them, and the log has the ones that failed.
func probe(path string) bool {
	return path == "/healthz" || path == "/readyz" || path == "/health"
}

// Wrap traces every request of next but the probes, when the Datadog sink is in use and traces.
func Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k, ok := telemetry.Current().(*sink)
		if !ok || !k.s.tracing || probe(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		o := []tracer.StartSpanOption{tracer.SpanType(ext.SpanTypeWeb), tracer.Tag(ext.SpanKind, ext.SpanKindServer),
			tracer.Tag(ext.HTTPMethod, r.Method)}
		if parent, err := tracer.Extract(tracer.HTTPHeadersCarrier(r.Header)); err == nil {
			o = append(o, func(c *tracer.StartSpanConfig) { c.Parent = parent })
		}
		sp, ctx := tracer.StartSpanFromContext(r.Context(), "http.request", o...)
		rec := &status{ResponseWriter: w, code: http.StatusOK}
		defer func() {
			route := server.Route(ctx)
			sp.SetTag(ext.ResourceName, r.Method+" "+route)
			sp.SetTag(ext.HTTPRoute, route)
			sp.SetTag("request_id", w.Header().Get(server.RequestID))
			sp.SetTag(ext.HTTPCode, strconv.Itoa(rec.code))
			if rec.code >= http.StatusInternalServerError {
				sp.SetTag(ext.ErrorNoStackTrace, fmt.Errorf("%d %s", rec.code, http.StatusText(rec.code)))
			}
			sp.Finish()
		}()
		next.ServeHTTP(rec, r.WithContext(ctx))
	})
}

// Logs: one JSON object per line with the service, the environment, the version and the trace it belongs to. The
// Agent collects them from standard output. Without an Agent they are also posted to Datadog's log intake.

// Shipping logs: how many wait at most, how many go at once and how long a batch waits to fill.
const (
	logQueue = 10000
	logBatch = 500
	logWait  = 2 * time.Second
)

// handler adds the trace of the context to every record.
type handler struct{ slog.Handler }

// Handle writes a record with its trace and span.
func (h handler) Handle(ctx context.Context, r slog.Record) error {
	if sp, ok := tracer.SpanFromContext(ctx); ok {
		c := sp.Context()
		r.AddAttrs(slog.Group("dd", slog.String("trace_id", strconv.FormatUint(c.TraceIDLower(), 10)),
			slog.String("span_id", strconv.FormatUint(c.SpanID(), 10))))
	}
	return h.Handler.Handle(ctx, r)
}

// WithAttrs keeps the trace on derived loggers.
func (h handler) WithAttrs(a []slog.Attr) slog.Handler {
	return handler{h.Handler.WithAttrs(a)}
}

// WithGroup keeps the trace on derived loggers.
func (h handler) WithGroup(name string) slog.Handler {
	return handler{h.Handler.WithGroup(name)}
}

// rename gives slog's own fields the names Datadog reads.
func rename(groups []string, a slog.Attr) slog.Attr {
	if len(groups) > 0 {
		return a
	}
	switch a.Key {
	case slog.TimeKey:
		return slog.String("timestamp", a.Value.Time().UTC().Format(time.RFC3339Nano))
	case slog.LevelKey:
		return slog.String("status", strings.ToLower(a.Value.String()))
	case slog.MessageKey:
		a.Key = "message"
	}
	return a
}

// jsonLogs makes the logger of a process.
func jsonLogs(w io.Writer, level slog.Leveler, s settings) *slog.Logger {
	host, _ := os.Hostname()
	h := slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level, ReplaceAttr: rename})
	return slog.New(handler{h.WithAttrs([]slog.Attr{slog.String("service", s.service), slog.String("env", s.env),
		slog.String("version", s.version), slog.String("host", host)})})
}

// shipper posts lines to the log intake from the background, lines it has no room for are dropped.
type shipper struct {
	url, key string
	lines    chan []byte
	done     chan struct{}
}

// newShipper starts a shipper.
func newShipper(url, key string) *shipper {
	s := &shipper{url: url, key: key, lines: make(chan []byte, logQueue), done: make(chan struct{})}
	go s.run()
	return s
}

// Write takes one line.
func (s *shipper) Write(p []byte) (int, error) {
	select {
	case s.lines <- bytes.Clone(bytes.TrimSpace(p)):
	default:
	}
	return len(p), nil
}

// run sends batches until the lines end.
func (s *shipper) run() {
	defer close(s.done)
	for first := range s.lines {
		batch := []json.RawMessage{first}
		full := time.After(logWait)
		for more := true; more && len(batch) < logBatch; {
			select {
			case l, ok := <-s.lines:
				if more = ok; ok {
					batch = append(batch, l)
				}
			case <-full:
				more = false
			}
		}
		_ = post(s.url, s.key, batch)
	}
}

// Close sends what is left.
func (s *shipper) Close() {
	close(s.lines)
	select {
	case <-s.done:
	case <-time.After(5 * time.Second):
	}
}

var client = &http.Client{Timeout: 10 * time.Second}

// post sends JSON to Datadog's API.
func post(url, key string, body any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("DD-API-KEY", key)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// Metrics: DogStatsD to the Agent, or gathered for ten seconds and sent to Datadog's API. Histograms are
// distributions, so a dashboard can ask for any percentile.

// flushEvery is how long points are gathered before they are sent.
const flushEvery = 10 * time.Second

// meter takes metric values.
type meter interface {
	add(name, kind string, value float64, tags []string)
	close()
}

// dogstatsd sends to the Agent, a datagram a value. Datadog's own client takes whole numbers only for counts, and the
// cost of a model call is a fraction of a dollar.
type dogstatsd struct {
	c      net.Conn
	base   []string
	socket bool
}

// socketWait is how long a value may wait for a full Unix socket before it is dropped. UDP never waits.
const socketWait = 5 * time.Millisecond

// newDogstatsd makes the client, which never waits for an Agent. Of a name's addresses it takes the IPv4 one if there
// is one, because an Agent may not listen on ::1 and UDP does not tell.
func newDogstatsd(s settings) (dogstatsd, error) {
	network, addr := "udp", strings.TrimPrefix(s.statsd, "udp://")
	if p, ok := strings.CutPrefix(s.statsd, "unix://"); ok {
		network, addr = "unixgram", p
	} else if a, err := net.ResolveUDPAddr("udp", addr); err == nil {
		addr = a.String()
	}
	c, err := net.Dial(network, addr)
	return dogstatsd{c: c, base: s.tags(), socket: network == "unixgram"}, err
}

// types are the letters DogStatsD has for the kinds of the catalogue.
var types = map[string]string{"count": "c", "gauge": "g", "histogram": "d"}

// add sends a value. One that nobody receives is lost.
func (d dogstatsd) add(name, kind string, value float64, tags []string) {
	if d.socket {
		_ = d.c.SetWriteDeadline(time.Now().Add(socketWait))
	}
	_, _ = fmt.Fprintf(d.c, "%s:%s|%s|#%s\n", name, strconv.FormatFloat(value, 'f', -1, 64), types[kind],
		strings.Join(append(tags, d.base...), ","))
}

// close closes the socket.
func (d dogstatsd) close() {
	_ = d.c.Close()
}

// leastCount is the smallest count that is sent. Datadog showed 0 for counts below about 0.0001, and a call to a small
// model costs less than that in dollars.
const leastCount = 0.001

// small keeps counts that are too small to send, each until it reaches leastCount.
type small struct {
	mu   sync.Mutex
	held map[series]float64
}

// add takes a count and returns what to send now: 0 while it is too small, else everything held.
func (s *small) add(name string, tags []string, value float64) float64 {
	slices.Sort(tags)
	k := series{name, strings.Join(tags, ",")}
	s.mu.Lock()
	defer s.mu.Unlock()
	if value += s.held[k]; value >= leastCount {
		delete(s.held, k)
		return value
	}
	if s.held == nil {
		s.held = map[series]float64{}
	}
	s.held[k] = value
	return 0
}

// each hands over what is still held, once.
func (s *small) each(send func(name string, tags []string, value float64)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.held {
		if v > 0 {
			send(k.name, strings.Split(k.tags, ","), v)
		}
	}
	s.held = nil
}

// series is a metric with one set of tags.
type series struct{ name, tags string }

// api gathers points for Datadog's API.
type api struct {
	host, key string
	base      []string
	stop      chan struct{}
	mu        sync.Mutex
	counts    map[series]float64
	gauges    map[series]float64
	dists     map[series][]float64
}

// newAPI starts gathering.
func newAPI(host string, s settings) *api {
	a := &api{host: host, key: s.key, base: s.tags(), stop: make(chan struct{}), counts: map[series]float64{},
		gauges: map[series]float64{}, dists: map[series][]float64{}}
	go a.run()
	return a
}

// add gathers a value.
func (a *api) add(name, kind string, value float64, tags []string) {
	slices.Sort(tags)
	k := series{name, strings.Join(tags, ",")}
	a.mu.Lock()
	defer a.mu.Unlock()
	switch kind {
	case "count":
		a.counts[k] += value
	case "gauge":
		a.gauges[k] = value
	default:
		a.dists[k] = append(a.dists[k], value)
	}
}

// run sends every ten seconds until close.
func (a *api) run() {
	t := time.NewTicker(flushEvery)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			a.flush()
		case <-a.stop:
			return
		}
	}
}

// point is one series as Datadog's API takes it: points are [time, value] pairs, a distribution's value is a list.
type point struct {
	Metric   string   `json:"metric"`
	Points   [][2]any `json:"points"`
	Type     string   `json:"type,omitempty"`
	Interval int      `json:"interval,omitempty"`
	Tags     []string `json:"tags"`
}

// point makes the entry of a series.
func (a *api) point(k series, value any) point {
	tags := slices.Clone(a.base)
	if k.tags != "" {
		tags = append(tags, strings.Split(k.tags, ",")...)
	}
	return point{Metric: k.name, Points: [][2]any{{time.Now().Unix(), value}}, Tags: tags}
}

// flush sends what was gathered. What cannot be sent is lost.
func (a *api) flush() {
	a.mu.Lock()
	counts, gauges, dists := a.counts, a.gauges, a.dists
	a.counts, a.gauges, a.dists = map[series]float64{}, map[series]float64{}, map[series][]float64{}
	a.mu.Unlock()
	var plain, distributions []point
	for k, v := range counts {
		p := a.point(k, v)
		p.Type, p.Interval = "count", int(flushEvery.Seconds())
		plain = append(plain, p)
	}
	for k, v := range gauges {
		p := a.point(k, v)
		p.Type = "gauge"
		plain = append(plain, p)
	}
	for k, v := range dists {
		distributions = append(distributions, a.point(k, v))
	}
	if len(plain) > 0 {
		_ = post(a.host+"/api/v1/series", a.key, map[string]any{"series": plain})
	}
	if len(distributions) > 0 {
		_ = post(a.host+"/api/v1/distribution_points", a.key, map[string]any{"series": distributions})
	}
}

// close sends what is left.
func (a *api) close() {
	close(a.stop)
	a.flush()
}

// The sink itself: what core reports becomes metrics, trace spans and LLM Observability spans.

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
func (k *sink) Metric(_ context.Context, name, kind string, value float64, tags map[string]string) {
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
		if from, ok := ctx.Value(continued{}).(*tracer.SpanContext); ok {
			o = append(o, func(c *tracer.StartSpanConfig) { c.Parent = from })
			ctx = context.WithValue(ctx, continued{}, nil)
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

// continued is the key of the span of before that the next span of a context goes on from.
type continued struct{}

// Continue has the next span of a context belong to the trace of the one whose headers these are, such as a job to the
// trace of the request that asked for it.
func (k *sink) Continue(ctx context.Context, h http.Header) context.Context {
	from, err := tracer.Extract(tracer.HTTPHeadersCarrier(h))
	if err != nil {
		return ctx
	}
	return context.WithValue(ctx, continued{}, from)
}

// Link has the next span of a context point to the one whose headers these are, and stay in a trace of its own. A job
// that is planned for later points to the request that asked for it.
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

// Metrics adds the platform's own metrics to core's closed catalogue. Each one has a widget or a monitor in
// deploy/terraform/datadog, which a test checks. A metric never carries query text, titles or user data, and a tenant
// only where it is about spend: a thousand tenants would be a thousand series per metric.

// platform are the metrics only the platform sends.
var platform = map[string]telemetry.Metric{
	"argus.uploads.completions": {Kind: "count", Unit: "upload", Tags: []string{"outcome"},
		Description: "Upload completions the API checked against S3"},
	"argus.auth.requests": {Kind: "count", Unit: "request", Tags: []string{"method", "outcome"},
		Description: "Requests checked for a sign-in or machine token"},
	"argus.edge.rate_limited": {Kind: "count", Unit: "request", Tags: []string{"route"},
		Description: "Requests the edge Worker refused for rate limit"},
	"argus.tap.last_event_age_seconds": {Kind: "gauge", Unit: "second", Tags: []string{},
		Description: "Age of the last change event the tap received"},
	"argus.edge.origin_up": {Kind: "gauge", Unit: "", Tags: []string{"target"},
		Description: "1 when the edge got an answer from the app through the tunnel, else 0"},
	"argus.edge.origin_seconds": {Kind: "gauge", Unit: "second", Tags: []string{"target"},
		Description: "Time that answer took, from the edge and back"},
	"argus.access.engine_errors": {Kind: "count", Unit: "error", Tags: []string{},
		Description: "Decisions Verified Permissions could not make, answered with cedar-go"},
}

// init adds them to the catalogue.
func init() {
	maps.Copy(telemetry.Metrics, platform)
}
