// Tests of the Datadog sink: what reaches an Agent and the API, what a log line looks like, and which mode is chosen.

package datadog

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DataDog/dd-trace-go/v2/ddtrace/mocktracer"
	"github.com/DataDog/dd-trace-go/v2/ddtrace/tracer"

	"github.com/gstamatakis95/argus-core/ports/telemetry"
)

// clean clears Datadog's variables for a test.
func clean(t *testing.T) {
	t.Helper()
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "DD_") || strings.HasPrefix(k, "ARGUS_DD_") {
			t.Setenv(k, "")
		}
	}
}

// TestMode picks how to reach Datadog.
func TestMode(t *testing.T) {
	clean(t)
	for _, c := range []struct{ key, host, set, want string }{
		{"", "", "", agent}, {"x", "", "", agentless}, {"x", "datadog-agent", "", agent},
		{"", "", "agentless", agentless}, {"x", "", "agent", agent},
	} {
		t.Setenv("DD_API_KEY", c.key)
		t.Setenv("DD_AGENT_HOST", c.host)
		t.Setenv("ARGUS_DD_MODE", c.set)
		if got := mode(); got != c.want {
			t.Errorf("%+v gives %s", c, got)
		}
	}
	t.Setenv("DD_API_KEY", "")
	t.Setenv("ARGUS_DD_MODE", "agentless")
	if _, err := load("argus-api", "1"); err == nil {
		t.Error("agentless without a key was accepted")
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
		"DD_TRACE_ENABLED": "false", "ARGUS_DD_LLMOBS": "0", "ARGUS_DD_LOGS": "0"} {
		t.Setenv(k, v)
	}
	s, err := load("argus-api", "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	k, err := start(s, slog.LevelInfo, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	telemetry.Use(k)
	defer telemetry.Use(telemetry.Null{})
	defer k.Close()
	telemetry.Count("argus.search.queries", 1, map[string]string{"mode": "hybrid", "query": "never a tag"})
	telemetry.Count("argus.llm.cost_usd", 0.0125, map[string]string{"step": "extract", "model": "m"})
	telemetry.Histogram("argus.search.latency", 0.25, map[string]string{"mode": "hybrid"})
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

// TestAgentThatComesLater starts without an Agent and turns LLM Observability on once one answers.
func TestAgentThatComesLater(t *testing.T) {
	clean(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	for k, v := range map[string]string{"DD_TRACE_AGENT_URL": "http://" + addr, "ARGUS_DD_LOGS": "0",
		"ARGUS_DD_PROFILING": "0", "ARGUS_DD_GAUGE_INTERVAL_S": "0.1",
		"DD_INSTRUMENTATION_TELEMETRY_ENABLED": "false"} {
		t.Setenv(k, v)
	}
	s, err := load("argus-api", "1")
	if err != nil {
		t.Fatal(err)
	}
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

// TestFailedRequestsAreErrors checks that a 5xx marks its span as failed, that a refusal does not, and that a probe
// makes no span at all.
func TestFailedRequestsAreErrors(t *testing.T) {
	mt := mocktracer.Start()
	defer mt.Stop()
	telemetry.Use(&sink{s: settings{tracing: true}})
	defer telemetry.Use(telemetry.Null{})
	for _, c := range []struct {
		path   string
		code   int
		spans  int
		failed bool
	}{
		{"/search", http.StatusServiceUnavailable, 1, true}, {"/search", http.StatusForbidden, 1, false},
		{"/healthz", http.StatusOK, 0, false}, {"/readyz", http.StatusOK, 0, false},
		{"/health", http.StatusOK, 0, false},
	} {
		mt.Reset()
		h := Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(c.code) }))
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, c.path, nil))
		got := mt.FinishedSpans()
		if len(got) != c.spans {
			t.Fatalf("%s with %d made %d spans, want %d", c.path, c.code, len(got), c.spans)
		}
		if c.spans == 1 && (got[0].Tag("error.message") != nil) != c.failed {
			t.Errorf("%s with %d has the error %v", c.path, c.code, got[0].Tag("error.message"))
		}
	}
}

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

// TestSpans checks a request is named by its route, SQL sits under it, and SQL alone makes no trace.
func TestSpans(t *testing.T) {
	mt := mocktracer.Start()
	defer mt.Stop()
	k := &sink{s: settings{tracing: true}}
	telemetry.Use(k)
	defer telemetry.Use(telemetry.Null{})
	_, end := telemetry.Span(context.Background(), "postgres.query", "SELECT 1", nil)
	end(nil)
	h := Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, end := telemetry.Span(r.Context(), "postgres.query", "SELECT 2", nil)
		end(nil)
		w.WriteHeader(http.StatusTeapot)
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/secret-path", nil))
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
