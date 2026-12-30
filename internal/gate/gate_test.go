// Tests for the gate: who gets past it, whom core takes them for, and which requests are the edge's own.

package gate

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	vp "github.com/aws/aws-sdk-go-v2/service/verifiedpermissions"
	"github.com/aws/aws-sdk-go-v2/service/verifiedpermissions/types"
	"github.com/gstamatakis95/argus-knowledge-base/ports/access"
	"github.com/gstamatakis95/argus-knowledge-base/ports/identity"
	"github.com/gstamatakis95/argus-knowledge-base/ports/porttest"

	"github.com/gstamatakis95/argus-platform/internal/config"
)

// ask sends a request with headers given in pairs through a gate, to a handler that says what core would see: whether
// the request is from whoever runs Argus, in which workspace, and whether the edge itself made it.
func ask(g *Gate, path string, headers ...string) (int, string) {
	h := g.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strconv.FormatBool(r.Header.Get("Authorization") == "Bearer "+g.Token()) + " " +
			r.Header.Get(tenantHeader) + r.Header.Get(webTenantHeader) + " " +
			strconv.FormatBool(FromEdge(r.Context()))))
	}))
	r := httptest.NewRequest(http.MethodGet, path, nil)
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		return w.Code, ""
	}
	return w.Code, w.Body.String()
}

// TestGate asks as everybody there is, where people sign in and where nothing signs them in.
func TestGate(t *testing.T) {
	cfg := config.Config{Env: "test", EdgeSecret: "edge", APIToken: "tok"}
	strict := cfg
	strict.Cognito.Issuer = config.StubIssuer
	for _, c := range []struct {
		name            string
		headers         []string
		code            int
		loose, required string
	}{
		{"nobody", nil, 401, "", ""},
		{"a wrong secret", []string{edgeHeader, "wrong"}, 401, "", ""},
		{"an empty secret", []string{edgeHeader, ""}, 401, "", ""},
		{"a visitor", []string{edgeHeader, "edge"}, 200, "true default true", "false  true"},
		{"a visitor who names a workspace", []string{edgeHeader, "edge", webTenantHeader, "acme"}, 200,
			"true acme true", "false acme true"},
		{"the API token", []string{"Authorization", "Bearer tok"}, 200, "true default false", "true default false"},
		{"the API token in a workspace", []string{"Authorization", "Bearer tok", tenantHeader, "acme"}, 200,
			"true acme false", "true acme false"},
		{"a machine at the edge", []string{edgeHeader, "edge", callerHeader, machine}, 200, "true default false",
			"true default false"},
		{"whoever says to be a machine", []string{callerHeader, machine}, 401, "", ""},
		{"a sign-in", []string{edgeHeader, "edge", "Authorization", "Bearer a.b.c", webTenantHeader, "acme"}, 200,
			"false acme false", "false acme false"},
		{"a session", []string{edgeHeader, "edge", "Cookie", "argus_session=x"}, 200, "false  false", "false  false"},
	} {
		for want, g := range map[*string]*Gate{&c.loose: New(cfg), &c.required: New(strict)} {
			if code, got := ask(g, "/ontology/export", c.headers...); code != c.code || got != *want {
				t.Errorf("%s: %d %q, want %d %q", c.name, code, got, c.code, *want)
			}
		}
	}
}

// TestHealthIsOpen asks for the health checks without credentials, and that a missing secret opens nothing.
func TestHealthIsOpen(t *testing.T) {
	g := New(config.Config{Env: "test"})
	for path, want := range map[string]int{"/health": 200, "/healthz": 200, "/readyz": 200, "/ontology/export": 401} {
		if code, _ := ask(g, path, "Authorization", ""); code != want {
			t.Errorf("%s: %d, want %d", path, code, want)
		}
	}
}

// TestAnotherSite sends a change from a page of another site: the gate lends it no token, and one that has its own
// comes through.
func TestAnotherSite(t *testing.T) {
	g := New(config.Config{Env: "test", EdgeSecret: "edge", APIToken: "tok"})
	h := g.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	for _, c := range []struct {
		method, site, token string
		code                int
	}{
		{http.MethodPost, "cross-site", "", http.StatusForbidden},
		{http.MethodPost, "same-origin", "", http.StatusOK},
		{http.MethodPost, "", "", http.StatusOK},
		{http.MethodGet, "cross-site", "", http.StatusOK},
		{http.MethodPost, "cross-site", "Bearer tok", http.StatusOK},
	} {
		r := httptest.NewRequest(c.method, "/entities", nil)
		r.Header.Set(edgeHeader, "edge")
		if c.site != "" {
			r.Header.Set("Sec-Fetch-Site", c.site)
		}
		if c.token != "" {
			r.Header.Set("Authorization", c.token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.code {
			t.Errorf("%s from %q with token %q: %d, want %d", c.method, c.site, c.token, w.Code, c.code)
		}
	}
}

// Tests of signing in: the stub's tokens verify, wrong ones do not, and the flow in a browser ends with a person.

// stub makes a stub and its provider.
func stub(t *testing.T) (*Stub, identity.Browser) {
	t.Helper()
	s, err := NewStub()
	if err != nil {
		t.Fatal(err)
	}
	return s, s.Provider()
}

// token signs a token that is good for ttl.
func token(t *testing.T, s *Stub, client string, ttl time.Duration) http.Header {
	t.Helper()
	raw, err := s.Sign("Ann@Example.org", "Ann", client, ttl)
	if err != nil {
		t.Fatal(err)
	}
	return http.Header{"Authorization": {"Bearer " + raw}}
}

// post sends the stub's form with an address and returns what the browser is told.
func post(s *Stub, form url.Values) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/oauth2/authorize", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

// visit fills in the stub's page as a person does.
func visit(t *testing.T, s *Stub, to string) url.Values {
	t.Helper()
	u, err := url.Parse(to)
	if err != nil {
		t.Fatal(err)
	}
	form := u.Query()
	form.Set("email", "Ann@Example.org")
	form.Set("name", "Ann")
	back, err := url.Parse(post(s, form).Header().Get("Location"))
	if err != nil || back.Query().Get("code") == "" {
		t.Fatalf("no code in %v, %v", back, err)
	}
	return back.Query()
}

// TestProvider runs core's checks of an identity provider, with tokens that are no good.
func TestProvider(t *testing.T) {
	s, p := stub(t)
	other, _ := stub(t)
	good := token(t, s, StubClient, time.Hour)
	who, err := p.Identify(t.Context(), good)
	if err != nil || who.Email != "ann@example.org" || !who.EmailVerified {
		t.Fatalf("%+v %v", who, err)
	}
	porttest.Identity(t, porttest.IdentityCase{Provider: p, Known: good, Want: who, Wrong: map[string]http.Header{
		"an expired token": token(t, s, StubClient, -time.Hour), "another client": token(t, s, "other", time.Hour),
		"another issuer": token(t, other, StubClient, time.Hour), "nonsense": {"Authorization": {"Bearer a.b.c"}}},
		Visit: func(to string) url.Values { return visit(t, s, to) }})
}

// TestCodes tries a code twice and with another verifier, and has the stub send somebody to another site.
func TestCodes(t *testing.T) {
	s, p := stub(t)
	to, keep, err := p.Start(t.Context(), porttest.Callback)
	if err != nil {
		t.Fatal(err)
	}
	refused := func(name string, answer url.Values, keep []byte) {
		t.Helper()
		if _, err := p.Finish(t.Context(), porttest.Callback, answer, keep); !errors.Is(err, identity.ErrRefused) {
			t.Errorf("%s: %v", name, err)
		}
	}
	refused("another verifier", visit(t, s, to), []byte("x"))
	code := visit(t, s, to)
	if _, err := p.Finish(t.Context(), porttest.Callback, code, keep); err != nil {
		t.Fatal(err)
	}
	refused("the same code again", code, keep)
	if w := post(s, url.Values{"email": {"a@b.c"}, "redirect_uri": {"http://evil.test/"}}); w.Code !=
		http.StatusBadRequest {
		t.Errorf("another address to come back to: %d", w.Code)
	}
}

// TestFlexBool reads Cognito's string booleans.
func TestFlexBool(t *testing.T) {
	var b flexBool
	for in, want := range map[string]bool{`true`: true, `"true"`: true, `"false"`: false, `false`: false} {
		if err := b.UnmarshalJSON([]byte(in)); err != nil || bool(b) != want {
			t.Errorf("%s: got %v", in, b)
		}
	}
}

// Tests of Cedar: it answers like core's own engine, and the committed schema is current.

// schemaFile is the schema Terraform gives Verified Permissions.
var schemaFile = filepath.Join("..", "..", "deploy", "terraform", "aws", "access", "schema.cedarschema.json")

// TestSchemaFileIsCurrent fails when the committed schema differs from Schema (UPDATE=1 rewrites it).
func TestSchemaFileIsCurrent(t *testing.T) {
	want, err := Schema()
	if err != nil {
		t.Fatal(err)
	}
	want = append(want, '\n')
	if os.Getenv("UPDATE") == "1" {
		if err := os.WriteFile(schemaFile, want, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(schemaFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is stale: run UPDATE=1 go test ./internal/gate", schemaFile)
	}
}

// TestLocal asks Cedar what every engine has to answer alike.
func TestLocal(t *testing.T) {
	porttest.Access(t, Local{})
}

// Tests of the engines: Verified Permissions requests carry the right entities, and the hybrid falls back to
// cedar-go when the copy is stale or the service is down, and denies on drift.

// fakeAVP answers IsAuthorized with a fixed decision and records the input.
type fakeAVP struct {
	allow bool
	err   error
	last  *vp.IsAuthorizedInput
}

// IsAuthorized records the request.
func (f *fakeAVP) IsAuthorized(_ context.Context, in *vp.IsAuthorizedInput, _ ...func(*vp.Options)) (
	*vp.IsAuthorizedOutput, error) {
	f.last = in
	d := types.DecisionDeny
	if f.allow {
		d = types.DecisionAllow
	}
	return &vp.IsAuthorizedOutput{Decision: d}, f.err
}

// CreatePolicy returns a fixed id.
func (f *fakeAVP) CreatePolicy(context.Context, *vp.CreatePolicyInput, ...func(*vp.Options)) (
	*vp.CreatePolicyOutput, error) {
	return &vp.CreatePolicyOutput{PolicyId: aws.String("p1")}, nil
}

// UpdatePolicy succeeds.
func (f *fakeAVP) UpdatePolicy(context.Context, *vp.UpdatePolicyInput, ...func(*vp.Options)) (
	*vp.UpdatePolicyOutput, error) {
	return &vp.UpdatePolicyOutput{}, nil
}

// DeletePolicy succeeds.
func (f *fakeAVP) DeletePolicy(context.Context, *vp.DeletePolicyInput, ...func(*vp.Options)) (
	*vp.DeletePolicyOutput, error) {
	return &vp.DeletePolicyOutput{}, nil
}

// question is an editor of calls, through their team, asking to edit calls.
func question(synced bool) access.Question {
	return access.Question{Tenant: "acme", Namespace: "calls", Subject: "ann", Email: "ann@example.org",
		Action: access.OntologyEdit, Teams: []string{"sales"}, Synced: synced,
		Grants: []access.Grant{{ID: "g1", SubjectKind: access.SubjectTeam, SubjectID: "sales", Role: "editor",
			Namespace: "calls", Actions: []string{access.OntologyRead, access.OntologyEdit}}}}
}

// TestAVPRequestShape checks principal, action, resource and the team parent.
func TestAVPRequestShape(t *testing.T) {
	f := &fakeAVP{allow: true}
	d, err := AVP{Client: f, StoreID: "store"}.Decide(context.Background(), question(true))
	if err != nil || !d.Allowed || d.Engine != "verified-permissions" {
		t.Fatalf("decision %v %v", d, err)
	}
	if aws.ToString(f.last.Resource.EntityId) != "acme/calls" || aws.ToString(f.last.Action.ActionId) !=
		"ontology.edit" {
		t.Fatalf("resource or action: %+v", f.last)
	}
	ents := f.last.Entities.(*types.EntitiesDefinitionMemberEntityList).Value
	found := false
	for _, e := range ents {
		if aws.ToString(e.Identifier.EntityId) == "ann" && len(e.Parents) == 1 &&
			aws.ToString(e.Parents[0].EntityId) == "acme/sales" {
			found = true
		}
	}
	if !found {
		t.Fatal("the person is not in their team")
	}
}

// TestHybrid checks the fallbacks and the drift guard.
func TestHybrid(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name    string
		remote  *fakeAVP
		synced  bool
		allowed bool
		engine  string
	}{
		{"stale copy answers locally", &fakeAVP{allow: false}, false, true, "cedar-go"},
		{"synced copy answers remotely", &fakeAVP{allow: true}, true, true, "verified-permissions"},
		{"service down answers locally", &fakeAVP{err: errors.New("down")}, true, true, "cedar-go"},
		{"drift denies", &fakeAVP{allow: false}, true, false, "drift"},
	}
	for _, c := range cases {
		h := Hybrid{Remote: AVP{Client: c.remote, StoreID: "s"}}
		d, err := h.Decide(ctx, question(c.synced))
		if err != nil || d.Allowed != c.allowed || d.Engine != c.engine {
			t.Errorf("%s: %+v %v", c.name, d, err)
		}
	}
}

// TestPut makes a policy once, keeps its id, and makes none for a grant that gives nothing.
func TestPut(t *testing.T) {
	ctx, a := context.Background(), AVP{Client: &fakeAVP{}, StoreID: "s"}
	g := question(true).Grants[0]
	for _, c := range []struct {
		actions        []string
		existing, want string
	}{{g.Actions, "", "p1"}, {g.Actions, "p0", "p0"}, {nil, "p0", nothing}, {g.Actions, nothing, "p1"}} {
		g.Actions = c.actions
		if id, err := a.Put(ctx, "acme", g, c.existing); err != nil || id != c.want {
			t.Errorf("%v over %q: %q %v", c.actions, c.existing, id, err)
		}
	}
}
