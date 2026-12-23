// Package gate decides which requests reach core, and as whom.
//
// A request needs the edge Worker's shared secret or the API token (health checks need neither). A request made for a
// signed-in person also carries the person's token (x-argus-user-token): the access service (docs/access.md) is
// asked, with that token, whether the person may do this in that workspace and namespace, and answers are kept for a
// few seconds. The tenant a request names (x-argus-tenant) counts only when that question was asked, since whoever
// calls the edge can write the header. Everybody else works in the default tenant.
//
// The access service also says who the person is. That name, and never one the request brings, is the Subject core
// sees and the x-argus-actor header of the request, so a person reaches their own alerts only. A machine says whom it
// acts for, and so does whoever comes through the edge with neither a person's token nor an API token. With
// ARGUS_REQUIRE_SIGN_IN they are a visitor without a name instead.
//
// A request that stays open, such as a stream of alerts, is asked about again while it runs, and ends once the person
// has lost what it was let in for.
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
	"net/url"
	"strings"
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
	edgeHeader      = "X-Argus-Edge-Auth"
	personHeader    = "X-Argus-User-Token"
	tenantHeader    = "X-Argus-Tenant"
	namespaceHeader = "X-Argus-Namespace"
	actorHeader     = "X-Argus-Actor"
	// edgeCallerHeader is edgeMachine when the edge checked its own API token on the request.
	edgeCallerHeader = "X-Argus-Edge-Caller"
	edgeMachine      = "machine"
	rpcTenant        = "Argus-Tenant"
	rpcPrefix        = "/argus."
)

// ErrUnavailable is returned when the access service does not answer.
var ErrUnavailable = errors.New("access service unavailable")

// checker asks the access service about the person a token stands for: whether they may act in a scope, and who they
// are.
type checker interface {
	Check(ctx context.Context, token string, s scope.Scope, action string) (bool, error)
	Name(ctx context.Context, token string) (string, error)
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
	check checker
	again time.Duration
	known cache[bool]
	names cache[string]
}

// caller is who makes a request, as far as the gate could verify it. The name is that of the person of the token.
type caller struct {
	edge    bool
	visitor bool
	token   string
	name    string
	tenant  string
	expired *atomic.Bool
	granted *granted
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

// New makes the gate of a process. Without an access service nobody's person is known.
func New(cfg config.Config) *Gate {
	g := &Gate{cfg: cfg, again: recheck}
	if cfg.AccessURL != "" {
		g.check = remote{accessv1connect.NewAccessServiceClient(&http.Client{Timeout: 5 * time.Second}, cfg.AccessURL)}
	}
	return g
}

// open tells whether a path is a health check, which needs no credentials.
func open(path string) bool {
	return path == "/health" || path == "/healthz" || path == "/readyz"
}

// same compares secrets in constant time. An unset secret matches nothing.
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
		if c.token != "" {
			if r = g.person(w, r, c); r == nil {
				return
			}
			ctx, stop := g.while(r.Context(), c)
			defer stop()
			r = r.WithContext(ctx)
		}
		next.ServeHTTP(w, r)
	})
}

// person admits a request made for a person and puts their name on it, whatever name it came with. It writes the
// refusal and returns nil when the request may not go on. What an RPC may do is asked by Check.
func (g *Gate) person(w http.ResponseWriter, r *http.Request, c caller) *http.Request {
	call := strings.HasPrefix(r.URL.Path, rpcPrefix)
	if !call {
		s, err := g.Scope(r)
		if err != nil {
			Answer(w, http.StatusBadRequest, map[string]string{"detail": err.Error()})
			return nil
		}
		if err := g.admit(r, s); err != nil {
			RefuseError(w, err)
			return nil
		}
	}
	name, err := g.nameOf(r.Context(), c)
	switch {
	case err == nil:
		c.name = name
		r.Header.Set(actorHeader, url.PathEscape(name))
		return r.WithContext(context.WithValue(r.Context(), callerKey{}, c))
	case call:
		refuseCall(w, r, err)
	default:
		RefuseError(w, err)
	}
	return nil
}

// nameOf is the name of the person of a caller's token. A person nobody can name is refused.
func (g *Gate) nameOf(ctx context.Context, c caller) (string, error) {
	key := sha256.Sum256([]byte(c.token))
	if name, ok := g.names.get(key); ok {
		return name, nil
	}
	name, err := g.check.Name(ctx, c.token)
	if err == nil && strings.TrimSpace(name) == "" {
		err = &Denied{Reason: "your account has no name here"}
	}
	if err != nil {
		c.refused(err)
		return "", err
	}
	g.names.put(key, name, g.cfg.AccessCache)
	return name, nil
}

// admit asks whether the person a request is made for may make it. The agent tools open to whoever may edit, and to
// whoever holds all of agentRights.
func (g *Gate) admit(r *http.Request, s scope.Scope) error {
	need := actionFor(r)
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
	c := caller{edge: same(r.Header.Get(edgeHeader), g.cfg.EdgeSecret), tenant: g.cfg.DefaultTenant}
	bearer, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	machine := same(bearer, g.cfg.APIToken)
	if g.cfg.RequireAuth && !c.edge && !machine {
		return c, false
	}
	if g.check != nil {
		c.token = r.Header.Get(personHeader)
	}
	if c.token == "" {
		c.visitor = g.cfg.RequireSignIn && g.check != nil && c.edge && !machine &&
			r.Header.Get(edgeCallerHeader) != edgeMachine
		telemetry.Count("argus.auth.requests", 1, map[string]string{"method": "machine", "outcome": "ok"})
		return c, true
	}
	c.expired, c.granted = &atomic.Bool{}, &granted{}
	if t := r.Header.Get(tenantHeader); t != "" {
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
	allowed, hit := g.known.get(key)
	if !hit {
		var err error
		if allowed, err = g.check.Check(ctx, c.token, s, action); err != nil {
			c.refused(err)
			return err
		}
		g.known.put(key, allowed, g.cfg.AccessCache)
	}
	if !allowed {
		return &Denied{Reason: fmt.Sprintf("you need %s on %s", action, s.Key()), Action: action}
	}
	c.granted.add(right{s, action})
	return nil
}

// Authenticate names the caller to core and binds it to the tenant the gate verified. A visitor is no service, which
// could name whom it acts for, and has no name, so core gives them nobody's alerts.
func (g *Gate) Authenticate(ctx context.Context, _ http.Header) (access.Principal, error) {
	c, ok := ctx.Value(callerKey{}).(caller)
	if !ok {
		return access.Principal{Subject: "platform", Kind: "service", Tenant: g.cfg.DefaultTenant}, nil
	}
	if c.token != "" {
		return access.Principal{Subject: c.name, Kind: "user", Tenant: c.tenant}, nil
	}
	if c.visitor {
		return access.Principal{Kind: "visitor", Tenant: c.tenant}, nil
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

// Name asks who the person of a token is. The service names nobody whose address is not verified.
func (a remote) Name(ctx context.Context, token string) (string, error) {
	req := connect.NewRequest(&accessv1.WhoAmIRequest{})
	req.Header().Set("Authorization", "Bearer "+token)
	res, err := a.c.WhoAmI(ctx, req)
	switch connect.CodeOf(err) {
	case connect.CodeUnauthenticated:
		return "", &Denied{Reason: "sign in again", Expired: true}
	case connect.CodePermissionDenied:
		return "", &Denied{Reason: "your address is not verified"}
	}
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return res.Msg.GetName(), nil
}

// refuseCall answers an RPC with what nameOf returned, in the caller's protocol.
func refuseCall(w http.ResponseWriter, r *http.Request, err error) {
	code, says := connect.CodeUnavailable, ErrUnavailable
	var no *Denied
	if errors.As(err, &no) {
		code, says = connect.CodePermissionDenied, no
	}
	_ = connect.NewErrorWriter().Write(w, r, connect.NewError(code, says))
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
