// Tests for the gate: credentials, whose tenant counts, what the access service is asked, and RPCs.

package gate

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gstamatakis95/argus-core/ports/access"
	"github.com/gstamatakis95/argus-core/ports/scope"
	"github.com/gstamatakis95/argus-core/ports/telemetry"

	"github.com/gstamatakis95/argus-platform/internal/access/policy"
	"github.com/gstamatakis95/argus-platform/internal/app/config"
)

// asked is one question the fake access service got.
type asked struct{ token, scope, action string }

// fake allows some actions and remembers the questions. The person of a token has the token's name at example.com,
// unless nameErr says why they have none.
type fake struct {
	allow   []string
	seen    []asked
	err     error
	named   int
	nameErr error
}

// Name makes up an address from the token.
func (f *fake) Name(_ context.Context, token string) (string, error) {
	f.named++
	if token == "blank" {
		return " ", f.nameErr
	}
	return token + "@example.com", f.nameErr
}

// Check answers from the list.
func (f *fake) Check(_ context.Context, token string, s scope.Scope, action string) (bool, error) {
	f.seen = append(f.seen, asked{token, s.Key(), action})
	return slices.Contains(f.allow, action), f.err
}

// guarded makes a gate in front of a handler that names the scope it got.
func guarded(f *fake) http.Handler {
	g := New(config.Config{Env: "test", RequireAuth: true, EdgeSecret: "edge", APIToken: "tok",
		DefaultTenant: "default", AccessCache: time.Minute})
	if f != nil {
		g.check = f
	}
	return g.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, err := g.Scope(r)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		p, _ := g.Authenticate(r.Context(), r.Header)
		_, _ = w.Write([]byte(s.Key() + " " + p.Tenant + " " + r.Header.Get("Argus-Tenant")))
	}))
}

// send makes a request with headers given in pairs.
func send(h http.Handler, method, path string, headers ...string) (int, string) {
	r := httptest.NewRequest(method, path, nil)
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

// TestCredentials checks who gets in at all.
func TestCredentials(t *testing.T) {
	h := guarded(nil)
	for _, c := range []struct {
		path    string
		headers []string
		want    int
	}{
		{"/ontology", nil, 401}, {"/healthz", nil, 200}, {"/readyz", nil, 200}, {"/health", nil, 200},
		{"/ontology", []string{EdgeHeader, "wrong"}, 401}, {"/ontology", []string{EdgeHeader, ""}, 401},
		{"/ontology", []string{EdgeHeader, "edge"}, 200}, {"/ontology", []string{"Authorization", "Bearer tok"}, 200},
		{"/ontology", []string{"Authorization", "Bearer edge"}, 401}, {"/mcp", nil, 401},
		{"/argus.search.v1.SearchService/Search", nil, 401},
	} {
		if code, _ := send(h, "GET", c.path, c.headers...); code != c.want {
			t.Errorf("%s %v: %d, want %d", c.path, c.headers, code, c.want)
		}
	}
}

// TestTenantNeedsAPerson checks that nobody picks a tenant by writing a header.
func TestTenantNeedsAPerson(t *testing.T) {
	edge := []string{EdgeHeader, "edge", TenantHeader, "acme", "Argus-Tenant", "acme"}
	if _, got := send(guarded(nil), "GET", "/ontology", edge...); got != "default/default default default" {
		t.Errorf("without an access service: %q", got)
	}
	f := &fake{allow: []string{"ontology.read"}}
	if _, got := send(guarded(f), "GET", "/ontology", edge...); got != "default/default default default" {
		t.Errorf("without a person: %q", got)
	}
	person := append(edge, PersonHeader, "jwt", NamespaceHeader, "calls")
	if _, got := send(guarded(f), "GET", "/ontology", person...); got != "acme/calls acme acme" {
		t.Errorf("a person of acme: %q", got)
	}
	if len(f.seen) != 1 || f.seen[0] != (asked{"jwt", "acme/calls", "ontology.read"}) {
		t.Errorf("asked %v", f.seen)
	}
}

// TestSameScopeIsAskedAndServed checks that every way to name a namespace is the one the access service hears.
func TestSameScopeIsAskedAndServed(t *testing.T) {
	for _, c := range [][]string{{"/ontology", NamespaceHeader, "x"}, {"/ontology", "Cookie", "argus_ns=x"},
		{"/ontology?ns=x"}} {
		f := &fake{allow: []string{"ontology.read"}}
		h := append([]string{EdgeHeader, "edge", PersonHeader, "jwt"}, c[1:]...)
		if _, got := send(guarded(f), "GET", c[0], h...); got != "default/x default default" ||
			f.seen[0].scope != "default/x" {
			t.Errorf("%v: served %q, asked %v", c, got, f.seen)
		}
	}
}

// TestDecisions checks refusals, the cache and an access service that is down.
func TestDecisions(t *testing.T) {
	f := &fake{allow: []string{"ontology.read"}}
	h, who := guarded(f), []string{EdgeHeader, "edge", PersonHeader, "jwt"}
	for range 2 {
		if code, _ := send(h, "GET", "/ontology", who...); code != 200 {
			t.Fatal(code)
		}
	}
	if code, got := send(h, "POST", "/ontology", who...); code != 403 ||
		got != `{"action":"ontology.edit","detail":"you need ontology.edit on default/default"}`+"\n" {
		t.Errorf("%d %s", code, got)
	}
	if len(f.seen) != 2 {
		t.Errorf("asked %d times, want 2", len(f.seen))
	}
	if code, _ := send(guarded(&fake{err: ErrUnavailable}), "GET", "/ontology", who...); code != 503 {
		t.Errorf("a silent access service: %d", code)
	}
	if code, _ := send(h, "GET", "/ontology", append(who, NamespaceHeader, "Not A Name")...); code != 400 {
		t.Errorf("a bad namespace: %d", code)
	}
}

// TestRPC checks that RPCs are asked about by core's action, in the scope core works in.
func TestRPC(t *testing.T) {
	f := &fake{allow: []string{"ontology.read"}}
	g := New(config.Config{DefaultTenant: "default", AccessCache: time.Minute})
	g.check = f
	ctx := context.WithValue(context.Background(), callerKey{}, caller{token: "jwt", tenant: "acme"})
	res := access.Resource{Tenant: "acme", Namespace: "n"}
	if ok, _, err := g.Check(ctx, access.Principal{}, "ontology.read", res); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, why, err := g.Check(ctx, access.Principal{}, "/argus.x.v1.X/Unknown", res); ok || err != nil ||
		why != "you need ontology.edit on acme/n" {
		t.Fatal(ok, why, err)
	}
	if ok, _, _ := g.Check(context.Background(), access.Principal{}, "ontology.edit", res); !ok {
		t.Fatal("a machine is bound by its tenant only")
	}
}

// TestActionFor checks what routes need, and that a name inside a path decides nothing.
func TestActionFor(t *testing.T) {
	for _, c := range [][3]string{{"GET", "/ontology", "ontology.read"}, {"POST", "/ontology/ops", "ontology.edit"},
		{"POST", "/review/items/i1/decision", "review.decide"}, {"GET", "/ask", "ask.query"},
		{"GET", "/ask/suggest", "ask.query"}, {"POST", "/temporal/sparql", "ontology.read"},
		{"POST", "/platform/uploads", "sources.upload"}, {"DELETE", "/documents/42", "sources.delete"},
		{"GET", "/ontology/export", "export.run"}, {"HEAD", "/ontology/export", "export.run"},
		{"PUT", "/ui/settings", "settings.manage"}, {"GET", "/ui/settings/history", "workspace.read"},
		{"GET", "/ui/automations", "ontology.read"}, {"GET", "/ui/automations/runs", "ontology.read"},
		{"POST", "/ui/automations/rules/r1/publish", "rules.manage"},
		{"DELETE", "/ui/automations/rules/sources", "rules.manage"},
		{"PUT", "/ui/automations/connections/ask", "settings.manage"},
		{"POST", "/ui/automations/connections/tools", "settings.manage"},
		{"POST", "/mcp", "ontology.edit"}, {"POST", "/ui/team/pulse", "ontology.read"},
		{"POST", "/ui/team/members", "members.manage"}, {"PATCH", "/ui/team/members/m1", "members.manage"},
		{"POST", "/runs/population", "sources.upload"}, {"POST", "/runs/discovery", "ontology.edit"},
		{"PUT", "/entities/a%2Fask/summary", "review.decide"}, {"PUT", "/entities/x%2Fsparql", "ontology.edit"},
		{"DELETE", "/rules/ask", "ontology.edit"}, {"DELETE", "/rules/x%2Fsource", "ontology.edit"},
		{"POST", "/search/reindex", "ontology.edit"}, {"POST", "/nowhere", "ontology.edit"},
		{"GET", "/nowhere/export", "ontology.read"}} {
		if got := ActionFor(httptest.NewRequest(c[0], c[1], nil)); got != c[2] {
			t.Errorf("%s %s needs %s, want %s", c[0], c[1], got, c[2])
		}
	}
	for a := range routes {
		if _, ok := policy.ActionByID(a); !ok {
			t.Errorf("%s is not a right people can be given", a)
		}
	}
}

// TestEveryWriteOfCoreIsListed checks that no route of the pinned core that changes something falls back to the right
// to edit without anybody having chosen it.
func TestEveryWriteOfCoreIsListed(t *testing.T) {
	dir, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/gstamatakis95/argus-core").Output()
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(strings.TrimSpace(string(dir)), "internal", "rest", "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	route := regexp.MustCompile(`"(POST|PUT|PATCH|DELETE) (/[^"]*)"`)
	param, seen := regexp.MustCompile(`\{[^}]*\}`), 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range route.FindAllStringSubmatch(string(b), -1) {
			seen++
			_, pattern := table.Handler(httptest.NewRequest(m[1], param.ReplaceAllString(m[2], "x"), nil))
			if needs[pattern] == "" {
				t.Errorf("%s %s is in no row of routes", m[1], m[2])
			}
		}
	}
	if seen < 60 {
		t.Errorf("found %d routes in core, the search for them is broken", seen)
	}
}

// TestALostRightEndsAnOpenRequest checks that a request still running ends once its person has lost the right to it,
// and that an access service nobody hears from ends nothing.
func TestALostRightEndsAnOpenRequest(t *testing.T) {
	for _, c := range []struct {
		name string
		then error
		ends bool
	}{{"removed", nil, true}, {"silent", ErrUnavailable, false}} {
		t.Run(c.name, func(t *testing.T) {
			var gone atomic.Bool
			g := New(config.Config{DefaultTenant: "default", EdgeSecret: "edge", RequireAuth: true})
			g.again = 5 * time.Millisecond
			g.check = leaving{gone: &gone, then: c.then}
			ended := false
			h := g.Wrap(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				gone.Store(true)
				select {
				case <-r.Context().Done():
					ended = true
				case <-time.After(300 * time.Millisecond):
				}
			}))
			send(h, "GET", "/ontology", EdgeHeader, "edge", PersonHeader, "jwt")
			if ended != c.ends {
				t.Errorf("ended %v, want %v", ended, c.ends)
			}
		})
	}
}

// leaving allows everything until the person is gone, and then answers no or with an error.
type leaving struct {
	gone *atomic.Bool
	then error
}

// Check answers for a person who may be gone.
func (l leaving) Check(context.Context, string, scope.Scope, string) (bool, error) {
	if l.gone.Load() {
		return false, l.then
	}
	return true, nil
}

// Name names the person.
func (leaving) Name(context.Context, string) (string, error) {
	return "ann@example.com", nil
}

// TestAgentsMaySuggestWithoutEditing checks who reaches the agent tools: whoever may edit, and whoever may read, ask
// and suggest. The right to suggest opens nothing else.
func TestAgentsMaySuggestWithoutEditing(t *testing.T) {
	who := []string{EdgeHeader, "edge", PersonHeader, "jwt"}
	for _, c := range []struct {
		allow []string
		path  string
		code  int
	}{
		{[]string{"ontology.edit"}, "/mcp", 200},
		{agentRights, "/mcp", 200},
		{agentRights, "/ontology", 403},
		{agentRights, "/review/suggestions/sug_1/decision", 403},
		{agentRights, "/mcpx", 403},
		{[]string{"facts.suggest"}, "/mcp", 403},
		{[]string{"ontology.read", "ask.query"}, "/mcp", 403},
	} {
		if code, got := send(guarded(&fake{allow: c.allow}), "POST", c.path, who...); code != c.code {
			t.Errorf("%v on %s: %d %s", c.allow, c.path, code, got)
		}
	}
	for _, a := range agentRights {
		if _, ok := policy.ActionByID(a); !ok {
			t.Errorf("%s is not a right people can be given", a)
		}
	}
}

// TestARefusedPersonIsCounted checks that a token the access service does not accept counts as refused, once, and that
// a person without the right does not.
func TestARefusedPersonIsCounted(t *testing.T) {
	mem := &telemetry.Memory{}
	telemetry.Use(mem)
	defer telemetry.Use(telemetry.Null{})
	person := []string{EdgeHeader, "edge", PersonHeader, "token", TenantHeader, "acme"}
	send(guarded(&fake{err: &Denied{Reason: "sign in again", Expired: true}}), "GET", "/ontology", person...)
	send(guarded(&fake{}), "GET", "/ontology", person...)
	for outcome, want := range map[string]float64{"refused": 1, "ok": 1} {
		if n := mem.Total("argus.auth.requests", map[string]string{"method": "person", "outcome": outcome}); n != want {
			t.Errorf("%s: %v, want %v", outcome, n, want)
		}
	}
}
