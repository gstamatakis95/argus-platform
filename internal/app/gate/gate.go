// Package gate decides which requests reach core at all, and which of them act for whoever runs Argus. Who a person or
// an agent is and what they may do is core's (docs/pages/access.html).
//
// A request needs the edge Worker's shared secret, the API token or a sign-in of its own, which core checks. Health
// checks need nothing. The holder of the API token runs Argus. While nothing signs people in, so does everybody
// who comes through the edge. Else core asks them to sign in.
package gate

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"net/http"

	"github.com/gstamatakis95/argus-knowledge-base/ports/telemetry"
	"github.com/gstamatakis95/argus-knowledge-base/server"

	"github.com/gstamatakis95/argus-platform/internal/app/config"
	_ "github.com/gstamatakis95/argus-platform/internal/app/metrics" // argus.auth.requests
)

// The headers the edge and its callers speak.
const (
	edgeHeader      = "X-Argus-Edge-Auth"
	tenantHeader    = "Argus-Tenant"
	webTenantHeader = "X-Argus-Tenant"
	// callerHeader is machine when the edge checked its own API token on the request.
	callerHeader = "X-Argus-Edge-Caller"
	machine      = "machine"
	// homeTenant is the workspace of whoever names none.
	homeTenant = "default"
)

// Gate guards one server.
type Gate struct {
	cfg config.Config
	run string
}

// New makes the gate of a process.
func New(cfg config.Config) *Gate {
	g := &Gate{cfg: cfg, run: cfg.APIToken}
	if g.run == "" {
		g.run = rand.Text()
	}
	return g
}

// Token is the token core knows whoever runs Argus by: the API token, or one that never leaves the process.
func (g *Gate) Token() string { return g.run }

// open tells whether a path is a health check, which needs no credentials.
func open(path string) bool {
	return path == "/health" || path == "/healthz" || path == "/readyz"
}

// same compares secrets in constant time. An unset secret matches nothing.
func same(got, want string) bool {
	a, b := sha256.Sum256([]byte(got)), sha256.Sum256([]byte(want))
	return want != "" && subtle.ConstantTimeCompare(a[:], b[:]) == 1
}

// edgeKey is the context key of whether the edge itself makes a request.
type edgeKey struct{}

// FromEdge tells whether the edge itself makes a request: it carried the edge's secret and is made for nobody.
func FromEdge(ctx context.Context) bool {
	is, _ := ctx.Value(edgeKey{}).(bool)
	return is
}

// Wrap puts the gate in front of a handler.
func (g *Gate) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if open(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		signed, edge := server.SignedIn(r.Header), same(r.Header.Get(edgeHeader), g.cfg.EdgeSecret)
		token := same(r.Header.Get("Authorization"), prefixed(g.cfg.APIToken)) ||
			edge && r.Header.Get(callerHeader) == machine
		switch {
		case token:
			count("machine", "ok")
			g.asRunner(r)
		case signed:
		case !edge && !g.cfg.Open:
			count("none", "refused")
			Answer(w, http.StatusUnauthorized, map[string]string{"detail": "missing or wrong credentials"})
			return
		case g.cfg.Cognito.Issuer == "" && fromElsewhere(r):
			count("none", "refused")
			Answer(w, http.StatusForbidden, map[string]string{"detail": "this request came from another site"})
			return
		case g.cfg.Cognito.Issuer == "":
			count("machine", "ok")
			g.asRunner(r)
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), edgeKey{}, edge && !signed && !token)))
	})
}

// fromElsewhere tells whether another site made a browser send a change. The gate asks before it lends its own token,
// because core trusts a request that brings a token.
func fromElsewhere(r *http.Request) bool {
	var own http.CrossOriginProtection
	return own.Check(r) != nil
}

// asRunner makes a request one of whoever runs Argus.
func (g *Gate) asRunner(r *http.Request) {
	r.Header.Set("Authorization", prefixed(g.run))
	if r.Header.Get(tenantHeader)+r.Header.Get(webTenantHeader) == "" {
		r.Header.Set(tenantHeader, homeTenant)
	}
}

// prefixed is a token as the header Authorization has it, "" for none.
func prefixed(token string) string {
	if token == "" {
		return ""
	}
	return "Bearer " + token
}

// count reports how a request was let in. Those with a sign-in are counted where it is checked.
func count(method, outcome string) {
	telemetry.Count("argus.auth.requests", 1, map[string]string{"method": method, "outcome": outcome})
}

// Answer writes a status and a JSON body.
func Answer(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}
