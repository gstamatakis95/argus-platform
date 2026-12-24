// Package agents says what agents can do over MCP with the platform's own services, besides everything in core: people,
// teams, invites, roles and the audit log of the access service, and files too large for a tool call. How operations
// work is in core's docs/agents.md. This package has no rules of its own: the access service decides with the person's
// token, and the routes go through the gate.
package agents

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/gstamatakis95/argus-core/ports/operations"

	_ "github.com/gstamatakis95/argus-platform/gen/go/argus/access/v1" // the calls that access.json names
	"github.com/gstamatakis95/argus-platform/internal/app/gate"
)

//go:embed access.json
var accessJSON []byte

//go:embed uploads.json
var uploadsJSON []byte

// maxAnswer is the most the access service may answer.
const maxAnswer = 8 << 20

// tenantHeader is where core puts the workspace that an agent works in.
const tenantHeader = "Argus-Tenant"

// Operations are the catalogues of the platform. The access service answers at accessURL. When that is empty nobody
// signs in, and its operations say so.
func Operations(accessURL string) []*operations.Catalogue {
	h := &access{url: accessURL, client: &http.Client{Timeout: 15 * time.Second}}
	return []*operations.Catalogue{operations.MustLoad(accessJSON, nil).HandledBy(h),
		operations.MustLoad(uploadsJSON, nil)}
}

// access passes a call on to the access service with the token of the person the agent works for.
type access struct {
	url    string
	client *http.Client
}

// ServeHTTP makes the call. Of the request only the token, the workspace and the message go along.
func (a *access) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token := r.Header.Get(gate.PersonHeader)
	if a.url == "" || token == "" {
		gate.Answer(w, http.StatusUnauthorized, map[string]string{
			"detail": "people and their rights need an agent that works for a signed-in person"})
		return
	}
	body, err := message(r)
	if err != nil {
		gate.Answer(w, http.StatusBadRequest, map[string]string{"detail": err.Error()})
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, a.url+r.URL.Path, bytes.NewReader(body))
	if err != nil {
		gate.RefuseError(w, err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := a.client.Do(req)
	if err != nil {
		slog.Error("the access service does not answer an agent", "err", err)
		gate.RefuseError(w, gate.ErrUnavailable)
		return
	}
	defer func() { _ = res.Body.Close() }()
	w.WriteHeader(res.StatusCode)
	if _, err := io.Copy(w, io.LimitReader(res.Body, maxAnswer)); err != nil {
		slog.Warn("an answer of the access service was cut", "err", err)
	}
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
