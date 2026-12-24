// Package agents says what agents can do over MCP with the platform's own services, besides everything in core: people,
// teams, invites, roles and the audit log of the access service, and files too large for a tool call. How operations
// work is in core's docs/agents.md. This package has no rules of its own: the access service decides with the person's
// token, and the routes go through the gate.
package agents

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"

	"github.com/gstamatakis95/argus-core/ports/operations"

	_ "github.com/gstamatakis95/argus-platform/gen/go/argus/access/v1" // the calls that access.json names
	"github.com/gstamatakis95/argus-platform/internal/app/gate"
)

//go:embed access.json
var accessJSON []byte

//go:embed uploads.json
var uploadsJSON []byte

// patience is how long the access service may take.
const patience = 15 * time.Second

// tenantHeader is where core puts the workspace that an agent works in.
const tenantHeader = "Argus-Tenant"

// Operations are the catalogues of the platform. The access service answers at accessURL. When that is empty nobody
// signs in, and its operations say so.
func Operations(accessURL string) []*operations.Catalogue {
	a := &access{}
	if u, err := url.Parse(accessURL); err == nil && u.Host != "" {
		a.proxy = &httputil.ReverseProxy{Rewrite: rewrite(u), ErrorHandler: silent}
	}
	return []*operations.Catalogue{operations.MustLoad(accessJSON, nil).HandledBy(a),
		operations.MustLoad(uploadsJSON, nil)}
}

// access passes a call on to the access service with the token of the person the agent works for. The proxy is nil
// without an access service.
type access struct {
	proxy *httputil.ReverseProxy
}

// ServeHTTP makes the call.
func (a *access) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if a.proxy == nil || r.Header.Get(gate.PersonHeader) == "" {
		gate.Answer(w, http.StatusUnauthorized, map[string]string{
			"detail": "people and their rights need an agent that works for a signed-in person"})
		return
	}
	body, err := message(r)
	if err != nil {
		gate.Answer(w, http.StatusBadRequest, map[string]string{"detail": err.Error()})
		return
	}
	ctx, stop := context.WithTimeout(r.Context(), patience)
	defer stop()
	r = r.WithContext(ctx)
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
	a.proxy.ServeHTTP(w, r)
}

// rewrite sends a request to the access service. Of its headers only the person's token goes along.
func rewrite(to *url.URL) func(*httputil.ProxyRequest) {
	return func(p *httputil.ProxyRequest) {
		p.SetURL(to)
		p.Out.Header = http.Header{"Content-Type": {"application/json"},
			"Authorization": {"Bearer " + p.In.Header.Get(gate.PersonHeader)}}
	}
}

// silent answers when the access service does not.
func silent(w http.ResponseWriter, _ *http.Request, err error) {
	slog.Error("the access service does not answer an agent", "err", err)
	gate.RefuseError(w, gate.ErrUnavailable)
}

// message is the body of a call, in the workspace the agent works in unless it names one.
func message(r *http.Request) ([]byte, error) {
	in := map[string]any{}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return nil, err
	}
	if tenant := r.Header.Get(tenantHeader); in["tenant"] == nil && tenant != "" {
		in["tenant"] = tenant
	}
	return json.Marshal(in)
}
