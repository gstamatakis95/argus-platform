// The trace span of an HTTP request. It joins the browser's or the edge's trace, and is named by the route that
// answered, never by the path.

package datadog

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/DataDog/dd-trace-go/v2/ddtrace/ext"
	"github.com/DataDog/dd-trace-go/v2/ddtrace/tracer"

	"github.com/gstamatakis95/argus-knowledge-base/ports/telemetry"
	"github.com/gstamatakis95/argus-knowledge-base/server"
)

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
