// Tests of the Datadog sink: what reaches an Agent and the API, what a log line looks like, and which mode is chosen.

package datadog

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DataDog/dd-trace-go/v2/ddtrace/mocktracer"
	"github.com/DataDog/dd-trace-go/v2/ddtrace/tracer"
	"github.com/gstamatakis95/argus-knowledge-base/ports/telemetry"
	"github.com/gstamatakis95/argus-knowledge-base/server"
)

// clean clears Datadog's variables for a test.
func clean(t *testing.T) {
	t.Helper()
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "DD_") {
			t.Setenv(k, "")
		}
	}
}

// TestMode picks how to reach Datadog.
func TestMode(t *testing.T) {
	clean(t)
	for _, c := range []struct{ key, host, want string }{
		{"", "", agent}, {"x", "", agentless}, {"x", "datadog-agent", agent},
	} {
		t.Setenv("DD_API_KEY", c.key)
		t.Setenv("DD_AGENT_HOST", c.host)
		if got := mode(); got != c.want {
			t.Errorf("%+v gives %s", c, got)
		}
	}
}

// TestAgentGetsClosedTags sends metrics through core's port and reads them as an Agent would.
func TestAgentGetsClosedTags(t *testing.T) {
	clean(t)
	l, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	_, port, _ := net.SplitHostPort(l.LocalAddr().String())
	for k, v := range map[string]string{"DD_AGENT_HOST": "localhost", "DD_DOGSTATSD_PORT": port, "DD_ENV": "test",
		"DD_TRACE_ENABLED": "false"} {
		t.Setenv(k, v)
	}
	s := load("argus-api", "1.2.3", "local")
	s.llmobs, s.logs = false, false
	k, err := start(s, slog.LevelInfo, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	telemetry.Use(k)
	defer telemetry.Use(telemetry.Null{})
	defer k.Close()
	telemetry.Count("argus.search.queries", 1, map[string]string{"mode": "hybrid", "query": "never a tag"})
	telemetry.Count("argus.llm.cost_usd", 0.0125, map[string]string{"step": "extract", "model": "m"})
	telemetry.Histogram(context.Background(), "argus.search.latency", 0.25, map[string]string{"mode": "hybrid"})
	_ = l.SetReadDeadline(time.Now().Add(5 * time.Second))
	got, buf := "", make([]byte, 4096)
	for strings.Count(got, "\n") < 3 {
		n, _, err := l.ReadFrom(buf)
		if err != nil {
			t.Fatalf("%v after %q", err, got)
		}
		got += string(buf[:n])
	}
	for _, want := range []string{"argus.search.queries:1|c|#mode:hybrid,env:test,service:argus-api,version:1.2.3",
		"argus.llm.cost_usd:0.0125|c|", "argus.search.latency:0.25|d|"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is missing from %q", want, got)
		}
	}
	if strings.Contains(got, "never a tag") {
		t.Error("a tag outside the catalogue was sent")
	}
}

// TestSmallCountsAddUp checks that the cost of cheap calls is neither lost nor counted twice.
func TestSmallCountsAddUp(t *testing.T) {
	var s small
	sent := 0.0
	for range 25 {
		sent += s.add("cost", []string{"step:ask", "model:m"}, 0.0001)
	}
	if sent < leastCount || sent > 0.0025 {
		t.Errorf("sent %v while counting", sent)
	}
	if got := s.add("cost", []string{"step:other"}, 2); got != 2 {
		t.Errorf("a large count became %v", got)
	}
	s.each(func(name string, tags []string, v float64) {
		if name != "cost" || strings.Join(tags, ",") != "model:m,step:ask" {
			t.Errorf("%s %v is left", name, tags)
		}
		sent += v
	})
	if math.Abs(sent-0.0025) > 1e-9 {
		t.Errorf("sent %v in all", sent)
	}
}

// TestModelCallsUseDatadogsNames reads the record of a model call as an Agent gets it.
func TestModelCallsUseDatadogsNames(t *testing.T) {
	clean(t)
	got := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if b, _ := io.ReadAll(r.Body); strings.HasSuffix(r.URL.Path, "/llmobs") {
			got <- string(b)
		}
		_, _ = io.WriteString(w, `{"endpoints":["/v0.4/traces","/evp_proxy/v2/"]}`)
	}))
	defer srv.Close()
	t.Setenv("DD_TRACE_AGENT_URL", srv.URL)
	t.Setenv("DD_INSTRUMENTATION_TELEMETRY_ENABLED", "false")
	s := load("argus-api", "1", "local")
	s.logs, s.profiling = false, false
	k, err := start(s, slog.LevelInfo, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	k.LLM(context.Background(), telemetry.LLMCall{Step: "answer", Model: "m", Provider: "p", Outcome: "ok",
		InputTokens: 18, OutputTokens: 5, CostUSD: 0.25})
	k.Close()
	select {
	case body := <-got:
		if !strings.Contains(body, `"total_cost":0.25`) || strings.Contains(body, `"argus.`) {
			t.Error(body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no record of the call")
	}
}

// TestAgentThatComesLater starts without an Agent and turns LLM Observability on once one answers.
func TestAgentThatComesLater(t *testing.T) {
	clean(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	for k, v := range map[string]string{"DD_TRACE_AGENT_URL": "http://" + addr,
		"DD_INSTRUMENTATION_TELEMETRY_ENABLED": "false"} {
		t.Setenv(k, v)
	}
	s := load("argus-api", "1", "local")
	s.logs, s.profiling, s.gaugeEvery = false, false, 100*time.Millisecond
	k, err := start(s, slog.LevelInfo, io.Discard)
	if err != nil {
		t.Fatalf("no telemetry at all without an Agent: %v", err)
	}
	defer k.Close()
	if k.observing.Load() {
		t.Fatal("LLM Observability runs without an Agent")
	}
	if l, err = net.Listen("tcp", addr); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"endpoints":["/v0.4/traces","/evp_proxy/v2/"]}`)
	}))
	srv.Listener = l
	srv.Start()
	defer srv.Close()
	for i := 0; !k.observing.Load(); i++ {
		if i == 100 {
			t.Fatal("LLM Observability did not start with the Agent")
		}
		time.Sleep(100 * time.Millisecond)
	}
	for _, name := range []string{"argus.run", "argus.ask", "argus.search", "argus.mcp.tool"} {
		for _, err := range []error{nil, io.ErrUnexpectedEOF} {
			_, end := k.Span(context.Background(), name, "test", nil)
			end(err)
		}
	}
}

// intake keeps what is posted to it.
type intake struct {
	mu   sync.Mutex
	seen map[string]string
}

// ServeHTTP keeps a body by its path.
func (i *intake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	i.mu.Lock()
	defer i.mu.Unlock()
	i.seen[r.URL.Path] = string(b)
	if r.Header.Get("DD-API-KEY") != "key" {
		w.WriteHeader(http.StatusForbidden)
	}
}

// TestAgentless posts metrics and logs to Datadog's API.
func TestAgentless(t *testing.T) {
	in := &intake{seen: map[string]string{}}
	ts := httptest.NewServer(in)
	defer ts.Close()
	a := newAPI(ts.URL, settings{key: "key", env: "test", service: "argus-api", version: "1"})
	a.add("argus.jobs.finished", "count", 1, []string{"kind:upload"})
	a.add("argus.jobs.finished", "count", 2, []string{"kind:upload"})
	a.add("argus.jobs.duration", "histogram", 0.5, nil)
	a.close()
	sh := newShipper(ts.URL+"/logs", "key")
	jsonLogs(sh, slog.LevelInfo, settings{service: "argus-api", env: "test"}).Info("one")
	sh.Close()
	for path, want := range map[string]string{"/api/v1/series": `,3]],"type":"count","interval":10`,
		"/api/v1/distribution_points": `,[0.5]]]`, "/logs": `[{"timestamp":`} {
		if !strings.Contains(in.seen[path], want) {
			t.Errorf("%s got %q, want %q in it", path, in.seen[path], want)
		}
	}
}

// TestLogLineCarriesServiceAndTrace reads a log line written inside a span.
func TestLogLineCarriesServiceAndTrace(t *testing.T) {
	mt := mocktracer.Start()
	defer mt.Stop()
	sp, ctx := tracer.StartSpanFromContext(context.Background(), "http.request")
	var b bytes.Buffer
	jsonLogs(&b, slog.LevelInfo, settings{service: "argus-api", env: "dev", version: "1.2.3"}).WarnContext(ctx, "hello",
		"n", 1)
	sp.Finish()
	var out struct {
		Message, Status, Service, Env, Version string
		DD                                     struct {
			TraceID string `json:"trace_id"`
		}
	}
	if err := json.Unmarshal(b.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Message != "hello" || out.Status != "warn" || out.Service != "argus-api" || out.Env != "dev" ||
		out.Version != "1.2.3" || out.DD.TraceID == "" {
		t.Fatalf("line %s", b.String())
	}
}

// answered traces the request r as core does around a handler, which answers with code.
func answered(r *http.Request, route string, code int, h func(ctx context.Context)) {
	ctx, end := telemetry.Request(r)
	h(ctx)
	end(r.Method, route, code)
}

// TestFailedRequestsAreErrors checks that a 5xx marks its span as failed and that a refusal does not.
func TestFailedRequestsAreErrors(t *testing.T) {
	mt := mocktracer.Start()
	defer mt.Stop()
	telemetry.Use(&sink{s: settings{tracing: true}})
	defer telemetry.Use(telemetry.Null{})
	for _, c := range []struct {
		code   int
		failed bool
	}{{http.StatusServiceUnavailable, true}, {http.StatusForbidden, false}} {
		mt.Reset()
		answered(httptest.NewRequest(http.MethodGet, "/search", nil), "/search", c.code, func(context.Context) {})
		got := mt.FinishedSpans()
		if len(got) != 1 || (got[0].Tag("error.message") != nil) != c.failed {
			t.Errorf("%d made the spans %v", c.code, got)
		}
	}
}

// TestTheRequestLineHasTheTrace asks core as an agent that has a trace, and reads the line about the request. A probe
// makes neither a line nor a span.
func TestTheRequestLineHasTheTrace(t *testing.T) {
	mt := mocktracer.Start()
	defer mt.Stop()
	telemetry.Use(&sink{s: settings{tracing: true}, meter: dropped{}})
	defer telemetry.Use(telemetry.Null{})
	core, err := server.Open(t.Context(), server.Options{DatabaseURL: "memory://line", AccessLog: true})
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	mt.Reset()
	var b bytes.Buffer
	before := slog.Default()
	slog.SetDefault(jsonLogs(&b, slog.LevelInfo, settings{service: "argus-api"}))
	defer slog.SetDefault(before)
	h := core.Handler()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/readyz", nil))
	for _, sp := range mt.FinishedSpans() {
		if sp.OperationName() == "http.request" {
			t.Errorf("a probe has the span %v", sp)
		}
	}
	if b.Len() > 0 {
		t.Errorf("a probe has the line %s", &b)
	}
	r := httptest.NewRequest(http.MethodGet, "/ontology/export", nil)
	r.Header.Set("X-Datadog-Trace-Id", "4711")
	r.Header.Set("X-Datadog-Parent-Id", "12")
	h.ServeHTTP(httptest.NewRecorder(), r)
	if line := b.String(); !strings.Contains(line, `"message":"request"`) ||
		!strings.Contains(line, `"dd":{"trace_id":"4711"`) {
		t.Errorf("the line is %s", line)
	}
}

// dropped is a meter that keeps nothing.
type dropped struct{}

// add drops a value.
func (dropped) add(string, string, float64, []string) {}

// close has nothing to end.
func (dropped) close() {}

// TestInject hands the trace of a request on to another service, and leaves the headers alone without one.
func TestInject(t *testing.T) {
	mt := mocktracer.Start()
	defer mt.Stop()
	k, h := &sink{s: settings{tracing: true}}, http.Header{}
	k.Inject(context.Background(), h)
	if len(h) != 0 {
		t.Fatalf("headers without a trace: %v", h)
	}
	sp, ctx := tracer.StartSpanFromContext(context.Background(), "argus.mcp.tool")
	defer sp.Finish()
	k.Inject(ctx, h)
	if h.Get("X-Datadog-Trace-Id") == "" {
		t.Errorf("no trace in %v", h)
	}
}

// TestLink points a job to the request that asked for it, and what the job does then to nothing.
func TestLink(t *testing.T) {
	mt := mocktracer.Start()
	defer mt.Stop()
	k := &sink{s: settings{tracing: true}}
	telemetry.Use(k)
	defer telemetry.Use(telemetry.Null{})
	request, ctx := tracer.StartSpanFromContext(context.Background(), "http.request")
	mark := telemetry.Mark(ctx)
	request.Finish()
	ctx, end := k.Span(telemetry.Link(context.Background(), mark), "argus.job", "read", nil)
	_, inner := k.Span(ctx, "argus.work", "step", nil)
	inner(nil)
	end(nil)
	got := mt.FinishedSpans()
	if len(got) != 3 {
		t.Fatalf("%d spans", len(got))
	}
	if to := got[2].Links(); len(to) != 1 || to[0].SpanID != got[0].SpanID() {
		t.Errorf("the job points to %v, want %d", to, got[0].SpanID())
	}
	if to := got[1].Links(); len(to) != 0 {
		t.Errorf("a step of the job points to %v", to)
	}
}

// TestContinue has a job go on in the trace of the request that asked for it, and its steps under the job.
func TestContinue(t *testing.T) {
	mt := mocktracer.Start()
	defer mt.Stop()
	k := &sink{s: settings{tracing: true}}
	telemetry.Use(k)
	defer telemetry.Use(telemetry.Null{})
	request, ctx := tracer.StartSpanFromContext(context.Background(), "http.request")
	mark := telemetry.Mark(ctx)
	request.Finish()
	ctx, end := k.Span(telemetry.Continue(context.Background(), mark), "argus.job", "read", nil)
	_, inner := k.Span(ctx, "argus.work", "step", nil)
	inner(nil)
	end(nil)
	got := mt.FinishedSpans()
	if len(got) != 3 {
		t.Fatalf("%d spans", len(got))
	}
	asked, step, job := got[0], got[1], got[2]
	if job.TraceID() != asked.TraceID() || job.ParentID() != asked.SpanID() {
		t.Errorf("the job is in trace %d under %d, want %d under %d", job.TraceID(), job.ParentID(), asked.TraceID(),
			asked.SpanID())
	}
	if step.ParentID() != job.SpanID() {
		t.Errorf("the step is under %d, want the job %d", step.ParentID(), job.SpanID())
	}
}

// TestSpans checks a request is named by its route, SQL sits under it, and SQL alone makes no trace.
func TestSpans(t *testing.T) {
	mt := mocktracer.Start()
	defer mt.Stop()
	k := &sink{s: settings{tracing: true}}
	telemetry.Use(k)
	defer telemetry.Use(telemetry.Null{})
	_, end := telemetry.Span(context.Background(), "postgres.query", "SELECT 1", nil)
	end(nil)
	answered(httptest.NewRequest(http.MethodGet, "/secret-path", nil), "unmatched", http.StatusTeapot,
		func(ctx context.Context) {
			_, end := telemetry.Span(ctx, "postgres.query", "SELECT 2", nil)
			end(nil)
		})
	got := mt.FinishedSpans()
	if len(got) != 2 {
		t.Fatalf("%d spans, want the request and its statement", len(got))
	}
	sql, req := got[0], got[1]
	if sql.Tag("resource.name") != "SELECT 2" || sql.ParentID() != req.SpanID() {
		t.Errorf("statement %v under %d", sql, req.SpanID())
	}
	if req.Tag("resource.name") != "GET unmatched" || req.Tag("http.status_code") != "418" {
		t.Errorf("request %v", req)
	}
}

// Tests that deploy/terraform/datadog stays in step with the metric catalogue: core's and the platform's own.

// terraform is every file of the Datadog stack, joined.
func terraform(t *testing.T) string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", "deploy", "terraform", "datadog", "*.tf"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no Terraform files: %v", err)
	}
	var b strings.Builder
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(src)
		b.WriteByte('\n')
	}
	return b.String()
}

// TestTerraformReadsWhatIsSent looks up every argus.* metric a widget or a monitor asks for.
func TestTerraformReadsWhatIsSent(t *testing.T) {
	query := regexp.MustCompile(`(?:^|[^\w.])(argus\.[a-z_]+(?:\.[a-z_0-9]+)*)\{`)
	used := query.FindAllStringSubmatch(terraform(t), -1)
	if len(used) == 0 {
		t.Fatal("no argus.* queries found")
	}
	for _, m := range used {
		if _, ok := telemetry.Metrics[m[1]]; !ok {
			t.Errorf("Terraform reads %s, which nothing sends", m[1])
		}
	}
}

// TestEveryMetricIsShown checks that each metric has a widget or a monitor.
func TestEveryMetricIsShown(t *testing.T) {
	tf := terraform(t)
	for _, name := range slices.Sorted(maps.Keys(telemetry.Metrics)) {
		if !strings.Contains(tf, name+"{") {
			t.Errorf("%s has no widget and no monitor", name)
		}
	}
}

// TestHistogramsHavePercentiles compares the percentile configuration with the histograms and their tags.
func TestHistogramsHavePercentiles(t *testing.T) {
	block := regexp.MustCompile(`(?s)distributions = \{(.*?)\n  \}`).FindStringSubmatch(terraform(t))
	if block == nil {
		t.Fatal("no distributions in Terraform")
	}
	quoted := regexp.MustCompile(`"(\w+)"`)
	configured := map[string][]string{}
	entry := regexp.MustCompile(`"(argus\.[a-z_.]+)"\s*=\s*\[([^\]]*)\]`)
	for _, m := range entry.FindAllStringSubmatch(block[1], -1) {
		tags := []string{}
		for _, q := range quoted.FindAllStringSubmatch(m[2], -1) {
			tags = append(tags, q[1])
		}
		configured[m[1]] = tags
	}
	want := map[string][]string{}
	for name, m := range telemetry.Metrics {
		if m.Kind == "histogram" {
			want[name] = m.Tags
		}
	}
	for name := range maps.Keys(configured) {
		if _, ok := want[name]; !ok {
			t.Errorf("%s has percentiles but is no histogram", name)
		}
	}
	for name, tags := range want {
		got, ok := configured[name]
		if !ok || !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(tags))) {
			t.Errorf("%s: percentiles over %v, want %v", name, got, tags)
		}
	}
}
