// Logs: one JSON object per line with the service, the environment, the version and the trace it belongs to. The
// Agent collects them from standard output. Without an Agent they are also posted to Datadog's log intake.

package datadog

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/DataDog/dd-trace-go/v2/ddtrace/tracer"
)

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
