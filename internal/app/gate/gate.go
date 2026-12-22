// Package gate decides which requests reach core, and as whom.
//
// A request needs the edge Worker's shared secret or the API token (health checks need neither). A request made for a
// signed-in person also carries the person's token (x-argus-user-token): the access service (docs/access.md) is
// asked, with that token, whether the person may do this in that workspace and namespace, and answers are kept for a
// few seconds. The tenant a request names (x-argus-tenant) counts only when that question was asked, since whoever
// calls the edge can write the header; everybody else works in the default tenant.
//
// REST and MCP requests are judged by method and path, RPCs by core's own action names, both in the scope the request
// will really work in.
package gate

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"

	"github.com/gstamatakis95/argus-core/ports/access"
	"github.com/gstamatakis95/argus-core/ports/scope"
	"github.com/gstamatakis95/argus-core/ports/telemetry"
	"github.com/gstamatakis95/argus-core/server"

	accessv1 "github.com/gstamatakis95/argus-platform/gen/go/argus/access/v1"
	"github.com/gstamatakis95/argus-platform/gen/go/argus/access/v1/accessv1connect"
	"github.com/gstamatakis95/argus-platform/internal/app/config"
)

// The headers the edge and its callers speak.
const (
	EdgeHeader      = "X-Argus-Edge-Auth"
	PersonHeader    = "X-Argus-User-Token"
	TenantHeader    = "X-Argus-Tenant"
	NamespaceHeader = "X-Argus-Namespace"
	rpcTenant       = "Argus-Tenant"
	rpcPrefix       = "/argus."
)

// ErrUnavailable is returned when the access service does not answer.
var ErrUnavailable = errors.New("access service unavailable")

// keepAnswers is how many answers are kept before they are all forgotten.
const keepAnswers = 10000

// Checker asks whether the person a token stands for may act in a scope.
type Checker interface {
	Check(ctx context.Context, token string, s scope.Scope, action string) (bool, error)
}

// Denied is a refusal, with the action that is missing.
type Denied struct {
	Reason  string
	Action  string
	Expired bool
}

// Error is the reason.
func (d *Denied) Error() string {
	return d.Reason
}

// Gate guards one server.
type Gate struct {
	cfg   config.Config
	check Checker
	mu    sync.Mutex
	known map[[32]byte]answer
}

// answer is a decision kept for a while.
type answer struct {
	ok    bool
	until time.Time
}

// caller is who makes a request, as far as the gate could verify it.
type caller struct {
	edge    bool
	token   string
	tenant  string
	expired *atomic.Bool
}

// refused notes that the access service did not accept the person's token.
func (c caller) refused(err error) {
	var no *Denied
	if c.expired != nil && errors.As(err, &no) && no.Expired {
		c.expired.Store(true)
	}
}

// count reports how the check of a person's token ended, which is known only once the request was answered.
func (c caller) count() {
	if c.token == "" {
		return
	}
	outcome := "ok"
	if c.expired.Load() {
		outcome = "refused"
	}
	telemetry.Count("argus.auth.requests", 1, map[string]string{"method": "person", "outcome": outcome})
}

type callerKey struct{}

// New makes the gate of a process; without an access service nobody's person is known.
func New(cfg config.Config) *Gate {
	g := &Gate{cfg: cfg, known: map[[32]byte]answer{}}
	if cfg.AccessURL != "" {
		g.check = remote{accessv1connect.NewAccessServiceClient(&http.Client{Timeout: 5 * time.Second}, cfg.AccessURL)}
	}
	return g
}

// open tells whether a path is a health check, which needs no credentials.
func open(path string) bool {
	return path == "/health" || path == "/healthz" || path == "/readyz"
}

// same compares secrets in constant time; an unset secret matches nothing.
func same(got, want string) bool {
	a, b := sha256.Sum256([]byte(got)), sha256.Sum256([]byte(want))
	return want != "" && subtle.ConstantTimeCompare(a[:], b[:]) == 1
}

// Wrap puts the gate in front of a handler.
func (g *Gate) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if open(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		c, ok := g.identify(r)
		if !ok {
			telemetry.Count("argus.auth.requests", 1, map[string]string{"method": "none", "outcome": "refused"})
			Answer(w, http.StatusUnauthorized, map[string]string{"detail": "missing or wrong credentials"})
			return
		}
		defer c.count()
		r = r.WithContext(context.WithValue(r.Context(), callerKey{}, c))
		r.Header.Set(rpcTenant, c.tenant)
		if c.token != "" && !strings.HasPrefix(r.URL.Path, rpcPrefix) {
			s, err := g.Scope(r)
			if err != nil {
				Answer(w, http.StatusBadRequest, map[string]string{"detail": err.Error()})
				return
			}
			if err := g.admit(r, s); err != nil {
				RefuseError(w, err)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// admit asks whether the person a request is made for may make it. The agent tools open to whoever may edit, and to
// whoever holds all of agentRights.
func (g *Gate) admit(r *http.Request, s scope.Scope) error {
	need := ActionFor(r.Method, r.URL.Path)
	err := g.Allow(r.Context(), s, need)
	var no *Denied
	if need != access.OntologyEdit || !agentRoute(r.URL.Path) || !errors.As(err, &no) {
		return err
	}
	for _, a := range agentRights {
		if err := g.Allow(r.Context(), s, a); err != nil {
			return err
		}
	}
	return nil
}

// identify checks the credentials and says who is calling.
func (g *Gate) identify(r *http.Request) (caller, bool) {
	c := caller{edge: same(r.Header.Get(EdgeHeader), g.cfg.EdgeSecret), tenant: g.cfg.DefaultTenant}
	bearer, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if g.cfg.RequireAuth && !c.edge && !same(bearer, g.cfg.APIToken) {
		return c, false
	}
	if g.check != nil {
		c.token = r.Header.Get(PersonHeader)
	}
	if c.token == "" {
		telemetry.Count("argus.auth.requests", 1, map[string]string{"method": "machine", "outcome": "ok"})
		return c, true
	}
	c.expired = &atomic.Bool{}
	if t := r.Header.Get(TenantHeader); t != "" {
		c.tenant = t
	}
	return c, true
}

// FromEdge tells whether the edge itself makes a request: it carried the edge's secret and is made for nobody.
func FromEdge(r *http.Request) bool {
	c, _ := r.Context().Value(callerKey{}).(caller)
	return c.edge && c.token == ""
}

// Scope is the tenant the gate verified and the namespace the request names by core's rule: the x-argus-namespace
// header, the workbench's cookie or ?ns=.
func (g *Gate) Scope(r *http.Request) (scope.Scope, error) {
	tenant := g.cfg.DefaultTenant
	if c, ok := r.Context().Value(callerKey{}).(caller); ok {
		tenant = c.tenant
	}
	named, err := server.LabScope(r)
	if err != nil {
		return scope.Scope{}, err
	}
	return scope.New(tenant, named.Namespace)
}

// Allow asks whether the caller of the context may act in a scope: a machine may act in the tenant it was given, a
// person where the access service says so.
func (g *Gate) Allow(ctx context.Context, s scope.Scope, action string) error {
	c, _ := ctx.Value(callerKey{}).(caller)
	if c.token == "" {
		return nil
	}
	key := sha256.Sum256([]byte(c.token + "|" + s.Key() + "|" + action))
	g.mu.Lock()
	a, hit := g.known[key]
	g.mu.Unlock()
	if !hit || time.Now().After(a.until) {
		ok, err := g.check.Check(ctx, c.token, s, action)
		if err != nil {
			c.refused(err)
			return err
		}
		a = answer{ok: ok, until: time.Now().Add(g.cfg.AccessCache)}
		g.mu.Lock()
		if len(g.known) >= keepAnswers {
			clear(g.known)
		}
		g.known[key] = a
		g.mu.Unlock()
	}
	if !a.ok {
		return &Denied{Reason: fmt.Sprintf("you need %s on %s", action, s.Key()), Action: action}
	}
	return nil
}

// Authenticate names the caller of an RPC and binds it to the tenant the gate verified.
func (g *Gate) Authenticate(ctx context.Context, _ http.Header) (access.Principal, error) {
	c, ok := ctx.Value(callerKey{}).(caller)
	if !ok {
		return access.Principal{Subject: "platform", Kind: "service", Tenant: g.cfg.DefaultTenant}, nil
	}
	if c.token != "" {
		return access.Principal{Subject: "person", Kind: "user", Tenant: c.tenant}, nil
	}
	return access.Principal{Subject: "machine", Kind: "service", Tenant: c.tenant}, nil
}

// Check asks for an RPC what Wrap asks for REST. An RPC without a registered action needs the right to edit.
func (g *Gate) Check(ctx context.Context, _ access.Principal, action string, r access.Resource) (bool, string, error) {
	if strings.HasPrefix(action, "/") {
		action = access.OntologyEdit
	}
	err := g.Allow(ctx, scope.Scope{Tenant: r.Tenant, Namespace: r.Namespace}, action)
	var no *Denied
	if errors.As(err, &no) {
		return false, no.Reason, nil
	}
	return err == nil, "", err
}

// remote asks argus-access.
type remote struct {
	c accessv1connect.AccessServiceClient
}

// Check sends the question with the person's own token, which the service verifies too.
func (a remote) Check(ctx context.Context, token string, s scope.Scope, action string) (bool, error) {
	req := connect.NewRequest(&accessv1.CheckRequest{Tenant: s.Tenant, Namespace: s.Namespace, Action: action})
	req.Header().Set("Authorization", "Bearer "+token)
	res, err := a.c.Check(ctx, req)
	switch connect.CodeOf(err) {
	case connect.CodeUnauthenticated:
		return false, &Denied{Reason: "sign in again", Action: action, Expired: true}
	case connect.CodePermissionDenied, connect.CodeNotFound:
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return res.Msg.GetAllowed(), nil
}

// RefuseError answers with what Allow returned.
func RefuseError(w http.ResponseWriter, err error) {
	var no *Denied
	if errors.As(err, &no) {
		Answer(w, http.StatusForbidden, map[string]string{"detail": no.Reason, "action": no.Action})
		return
	}
	Answer(w, http.StatusServiceUnavailable, map[string]string{"detail": ErrUnavailable.Error()})
}

// Answer writes a status and a JSON body.
func Answer(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}
