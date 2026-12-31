// Tests of an agent that works for a signed-in person: it manages people and rights, and everything it does passes the
// gate and core's guard with that person's rights.

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gstamatakis95/argus-knowledge-base/ports/blob"
	"github.com/gstamatakis95/argus-knowledge-base/ports/identity"
	"github.com/gstamatakis95/argus-knowledge-base/server"
	"github.com/jackc/pgx/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/gstamatakis95/argus-platform/internal/config"
	"github.com/gstamatakis95/argus-platform/internal/gate"
	"github.com/gstamatakis95/argus-platform/internal/storage"
	"github.com/gstamatakis95/argus-platform/internal/work"
)

// signedIn sends what the edge sends for a person.
type signedIn struct{ token, tenant string }

// RoundTrip adds the headers.
func (s signedIn) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("x-argus-edge-auth", "edge")
	r.Header.Set("Authorization", "Bearer "+s.token)
	r.Header.Set("x-argus-tenant", s.tenant)
	return http.DefaultTransport.RoundTrip(r)
}

// agent is a session over MCP.
type agent struct {
	t *testing.T
	s *mcp.ClientSession
}

// agent connects an agent with some credentials.
func (p *platform) agent(rt http.RoundTripper) agent {
	p.t.Helper()
	s, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(p.t.Context(),
		&mcp.StreamableClientTransport{Endpoint: p.url + "/mcp", DisableStandaloneSSE: true,
			HTTPClient: &http.Client{Transport: rt}}, nil)
	if err != nil {
		p.t.Fatal(err)
	}
	p.t.Cleanup(func() { _ = s.Close() })
	return agent{p.t, s}
}

// call runs a tool and returns its answer.
func (a agent) call(tool string, args map[string]any) map[string]any {
	a.t.Helper()
	res, err := a.s.CallTool(a.t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		a.t.Fatalf("%s %v: %v", tool, args, err)
	}
	out := map[string]any{}
	if err := json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &out); err != nil {
		a.t.Fatal(err)
	}
	return out
}

// does runs an operation that must work and returns its result.
func (a agent) does(tool, operation string, args map[string]any) map[string]any {
	a.t.Helper()
	out := a.call(tool, map[string]any{"operation": operation, "arguments": args})
	if out["error"] != nil {
		a.t.Fatalf("%s: %v", operation, out)
	}
	res, _ := out["result"].(map[string]any)
	return res
}

// refused runs an operation that the caller has no right to.
func (a agent) refused(tool, operation string, args map[string]any) {
	a.t.Helper()
	out := a.call(tool, map[string]any{"operation": operation, "arguments": args})
	if out["status"] != float64(http.StatusForbidden) {
		a.t.Errorf("%s was not refused: %v", operation, out)
	}
}

// says is a value as JSON.
func says(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

const (
	reads   = "read_operation"
	changes = "change_operation"
)

// sign is somebody at example.org in a workspace.
func (p *platform) sign(who, tenant string) signedIn {
	p.t.Helper()
	return signedIn{p.token(who), tenant}
}

// TestAgentManagesPeople goes from an empty platform to a workspace with a colleague in a role of its own, all over
// MCP, and checks that the colleague's agent can do what the role says and no more.
func TestAgentManagesPeople(t *testing.T) {
	p := start(t)
	p.must("owner", "CreateWorkspace", map[string]any{"name": "Acme"})
	owner := p.agent(p.sign("owner", "acme"))

	role := owner.does(changes, "create_role", map[string]any{"tenant": "acme", "name": "Reader",
		"actions": []string{"ontology.read", "ask.query"}})
	team := owner.does(changes, "create_team", map[string]any{"tenant": "acme", "name": "Sales"})
	owner.does(changes, "invite_person", map[string]any{
		"tenant": "acme", "email": "ann@example.org", "role": role["id"],
		"team_ids": []any{team["id"]}})
	invites, _ := p.must("ann", "ListMyInvites", map[string]any{})["invites"].([]any)
	if len(invites) != 1 {
		t.Fatalf("the invites are %v", invites)
	}
	p.must("ann", "AcceptInvite", map[string]any{"tenant": "acme", "id": invites[0].(map[string]any)["id"]})
	ann := p.agent(p.sign("ann", "acme"))
	acme := map[string]any{"tenant": "acme"}
	if s := says(owner.does(reads, "list_people", acme)); !strings.Contains(s, "ann@example.org") {
		t.Errorf("the members are %s", s)
	}
	if s := says(owner.does(reads, "read_access_log", acme)); !strings.Contains(s, "invite.accepted") {
		t.Errorf("the audit log is %s", s)
	}

	class := map[string]any{"ops": []any{map[string]any{"op": "add_class", "label": "Ship"}}}
	owner.does(changes, "edit_ontology", class)
	if s := says(ann.does(reads, "get_ontology_document", nil)); !strings.Contains(s, "Ship") {
		t.Errorf("the ontology is %s", s)
	}
	ann.refused(changes, "edit_ontology", class)
	ann.refused(changes, "create_team", map[string]any{"tenant": "acme", "name": "Mine"})
	ann.refused(changes, "start_file_upload", map[string]any{"filename": "a.md", "content_type": "text/markdown",
		"size": 3})
	if out := ann.call("suggest_fact", map[string]any{}); out["status"] != float64(http.StatusForbidden) {
		t.Errorf("a suggestion without the right: %v", out)
	}
	if out := ann.call("ask_graph", map[string]any{"question": "Who?"}); out["error"] != nil {
		t.Errorf("a question: %v", out)
	}
}

// TestMachineRunsArgus checks an agent with the API token: it uploads large files and manages people.
func TestMachineRunsArgus(t *testing.T) {
	p := launch(t)
	a := p.agent(bearer{})
	up := a.does(changes, "start_file_upload", map[string]any{"filename": "a.md", "content_type": "text/markdown",
		"size": 3})
	id := up["job"].(map[string]any)["id"]
	if up["upload"] == nil {
		t.Errorf("no form came back: %v", up)
	}
	if got := a.does(reads, "get_job", map[string]any{"id": id}); !strings.Contains(says(got), "waiting") {
		t.Errorf("the job is %v", got)
	}
	a.does(changes, "add_person_or_agent", map[string]any{"tenant": "default", "name": "Hermes", "role": "viewer",
		"kind": "agent"})
	if got := a.does(reads, "list_people", map[string]any{"tenant": "default"}); !strings.Contains(says(got),
		"Hermes") {
		t.Errorf("the people are %v", got)
	}
}

// Tests of whose alerts a request reaches through the whole platform: a person has their own box and nobody
// else's, and a machine says whom it acts for. A visitor has none once people must be signed in.

const (
	alertsRPC = "/argus.alerts.v1.AlertsService/"
	teamRPC   = "/argus.review.v1.TeamService/"
)

// Two people of one workspace.
const ada, bob = "ada@example.org", "bob@example.org"

// asActor is the sign-in of a person of the workspace acme who says to be somebody.
func (p *platform) asActor(who, actor string) []string {
	name, _, _ := strings.Cut(who, "@")
	return append(p.through(name, "acme"), "x-argus-actor", url.PathEscape(actor))
}

// TestPeopleReachTheirOwnAlerts lets two people of one workspace set preferences, and refuses who names the other.
func TestPeopleReachTheirOwnAlerts(t *testing.T) {
	p := launch(t)
	as := p.asActor
	if code, got := p.call("POST", alertsRPC+"PutPrefs", map[string]any{"soon_days": 9}, as(ada, ada)...); code !=
		http.StatusOK {
		t.Fatalf("ada: %d %v", code, got)
	}
	for who, other := range map[string]string{ada: bob, bob: ada} {
		for _, actor := range []string{who, ""} {
			code, got := p.call("POST", alertsRPC+"GetPrefs", none, as(who, actor)...)
			if code != http.StatusOK || (got["soon_days"] == 9.0) != (who == ada) {
				t.Errorf("%s as %q: %d %v", who, actor, code, got)
			}
		}
		for _, actor := range []string{other, "Vera"} {
			if code, got := p.call("POST", alertsRPC+"GetPrefs", none,
				as(who, actor)...); code != http.StatusForbidden {
				t.Errorf("%s as %q: %d %v", who, actor, code, got)
			}
		}
		code, got := p.call("POST", teamRPC+"GetMe", none, as(who, "Vera")...)
		if code != http.StatusOK || got["name"] != who {
			t.Errorf("%s is shown as %v: %d", who, got["name"], code)
		}
		if code, got = p.call("POST", teamRPC+"Pulse", map[string]any{"route": "#/inbox"}, as(who, "")...); code !=
			http.StatusOK {
			t.Errorf("the bell of %s: %d %v", who, code, got)
		}
	}
}

// TestPeopleReachTheirOwnAlertsOverRPC does the same over RPC, where a request can name a member.
func TestPeopleReachTheirOwnAlertsOverRPC(t *testing.T) {
	p := launch(t)
	if code, got := p.call("POST", alertsRPC+"PutPrefs", map[string]any{"soon_days": 9},
		p.asActor(ada, ada)...); code !=
		http.StatusOK {
		t.Fatalf("ada: %d %v", code, got)
	}
	for _, c := range []struct {
		who, member string
		want        int
	}{
		{bob, "", 200}, {bob, "Bob@Example.org", 200}, {bob, ada, 403}, {bob, "Vera", 403},
		{ada, bob, 403},
	} {
		code, got := p.call("POST", alertsRPC+"GetPrefs", map[string]any{"member": c.member}, p.asActor(c.who, "")...)
		if code != c.want || c.want == 200 && got["soon_days"] == 9.0 {
			t.Errorf("%s asks for %q over RPC: %d %v, want %d", c.who, c.member, code, got, c.want)
		}
	}
}

// TestVisitorsAndMachines asks for the alerts of Vera with the edge's secret alone, and as a machine that proves it is
// one, where people sign in.
func TestVisitorsAndMachines(t *testing.T) {
	p := start(t)
	asked := []string{"x-argus-actor", "Vera"}
	for name, c := range map[string]struct {
		headers []string
		want    int
	}{
		"a visitor":                 {[]string{"x-argus-edge-auth", "edge"}, 401},
		"a visitor with some token": {[]string{"x-argus-edge-auth", "edge", "authorization", "Bearer no"}, 401},
		"a machine at the edge":     {[]string{"x-argus-edge-auth", "edge", "x-argus-edge-caller", "machine"}, 200},
		"a machine":                 {[]string{"authorization", "Bearer tok"}, 200},
	} {
		h := append(c.headers, asked...)
		for _, path := range []string{alertsRPC + "GetPrefs", alertsRPC + "ListAlerts", teamRPC + "GetInbox"} {
			if code, got := p.call("POST", path, none, h...); code != c.want {
				t.Errorf("%s on %s: %d %v, want %d", name, path, code, got, c.want)
			}
		}
		for _, body := range []map[string]any{{"member": "Vera"}, {}} {
			if code, got := p.call("POST", alertsRPC+"GetPrefs", body, h...); code != c.want {
				t.Errorf("%s over RPC with %v: %d %v, want %d", name, body, code, got, c.want)
			}
		}
		code, got := p.call("POST", teamRPC+"GetMe", none, h...)
		if code != c.want || code == 200 && got["name"] != "Vera" {
			t.Errorf("%s: %d %v", name, code, got)
		}
	}
}

// TestAlertsWithoutSignIn reads and changes the alerts of whom the workbench names, with the edge's secret
// alone, while nothing signs people in.
func TestAlertsWithoutSignIn(t *testing.T) {
	p := start(t, "cognito", "{}")
	for who, days := range map[string]float64{"Vera": 11, "Ann": 12} {
		h := []string{"x-argus-edge-auth", "edge", "x-argus-actor", who}
		if code, got := p.call("POST", alertsRPC+"PutPrefs", map[string]any{"soon_days": days},
			h...); code != http.StatusOK {
			t.Fatalf("%s: %d %v", who, code, got)
		}
		if code, got := p.call("POST", alertsRPC+"GetPrefs", none, h...); code != http.StatusOK ||
			got["soon_days"] != days {
			t.Errorf("%s has %d %v", who, code, got)
		}
		if code, got := p.call("POST", teamRPC+"Pulse", map[string]any{}, h...); code != http.StatusOK {
			t.Errorf("the bell of %s: %d %v", who, code, got)
		}
		code, got := p.call("POST", alertsRPC+"GetPrefs", map[string]any{"member": who}, h...)
		if code != http.StatusOK || got["soon_days"] != days {
			t.Errorf("%s over RPC: %d %v", who, code, got)
		}
	}
}

// TestAPlugInSignsPeopleIn has a provider in another process say who somebody is. Whoever only gets past the edge is
// asked to sign in and is not the owner, and the worker goes on without the provider.
func TestAPlugInSignsPeopleIn(t *testing.T) {
	stub, err := gate.NewStub()
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle(identity.Handler(stub.Provider()))
	other := httptest.NewServer(mux)
	defer other.Close()
	p := start(t, "cognito", "{}", "sign_in", "{owners: [ann@example.org], plugins: ['"+other.URL+"']}")
	edge := []string{"x-argus-edge-auth", "edge"}
	for _, method := range []string{"Me", "AddMember"} {
		if code, got := p.call("POST", accessRPC+method, none, edge...); code != http.StatusUnauthorized {
			t.Errorf("%s without a sign-in: %d %v", method, code, got)
		}
	}
	if _, got := p.call("GET", "/sign-in", nil, edge...); !strings.Contains(says(got), `"name":"stub"`) {
		t.Errorf("the ways to sign in are %v", got)
	}
	token, err := stub.Sign("ann@example.org", "Ann", gate.StubClient, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	code, got := p.call("POST", accessRPC+"Me", none, append(edge, "authorization", "Bearer "+token)...)
	if code != http.StatusOK || !strings.Contains(says(got), "ann@example.org") ||
		!strings.Contains(says(got), `"my_role":"owner"`) {
		t.Errorf("Ann is %d %v", code, got)
	}
	other.Close()
	if err := run(t.Context(), []string{"worker", "--once"}, io.Discard); err != nil {
		t.Errorf("the worker needs the provider: %v", err)
	}
	if err := run(t.Context(), []string{"check"}, io.Discard); err == nil ||
		!strings.Contains(err.Error(), "sign_in.plugins") {
		t.Errorf("check does not miss the provider: %v", err)
	}
}

// TestTheEdgeKnowsThePagesPolicy compares the headers of the page here with those that the edge gives it.
func TestTheEdgeKnowsThePagesPolicy(t *testing.T) {
	src, err := os.ReadFile("../../edge/src/http.ts")
	if err != nil {
		t.Fatal(err)
	}
	p := start(t)
	resp, err := http.DefaultClient.Do(signed(t, p.url+"/"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	policy, own := strings.CutSuffix(resp.Header.Get("Content-Security-Policy"), "; script-src 'self'")
	for _, want := range []string{`PAGE_POLICY = "` + policy + `"`,
		`"referrer-policy": "` + resp.Header.Get("Referrer-Policy") + `"`,
		`"x-content-type-options": "` + resp.Header.Get("X-Content-Type-Options") + `"`} {
		if !own || !strings.Contains(string(src), want) {
			t.Errorf("edge/src/http.ts lacks %s", want)
		}
	}
}

// signed asks for a page as the edge does.
func signed(t *testing.T, url string) *http.Request {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("x-argus-edge-auth", "edge")
	return r
}

// A test of Bedrock in the platform: a model call through core's gateway reaches the address in the settings.

// TestBedrockAnswers sends a model call along a route that names bedrock, to a stand-in for AWS.
func TestBedrockAnswers(t *testing.T) {
	var path, signed string
	aws := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, signed = r.URL.Path, r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"output":{"message":{"role":"assistant","content":[{"text":"Hello"}]}},
			"stopReason":"end_turn","usage":{"inputTokens":100000,"outputTokens":0,"totalTokens":100000}}`)
	}))
	t.Cleanup(aws.Close)
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIDEXAMPLE")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "secret")
	p := launch(t, "bedrock", "{region: eu-central-1, model_prefix: eu.anthropic., url: \""+aws.URL+"\"}",
		"models", "{routes: {generate: [bedrock]}, prices: {claude-haiku-5-5: [30, 50]}}")
	code, got := p.as("ada", "POST", "/argus.llmgateway.v1.LLMGatewayService/Generate", map[string]any{
		"model": map[string]any{"model": "fast"}, "max_tokens": 100,
		"messages": []any{map[string]any{"role": "user", "content": []any{map[string]any{"text": "Hi"}}}}})
	usage, _ := got["usage"].(map[string]any)
	if code != http.StatusOK || got["provider"] != "bedrock" || usage["cost_usd"] != 3.0 {
		t.Fatalf("%d %v", code, got)
	}
	if path != "/model/eu.anthropic.claude-haiku-5-5/converse" || !strings.Contains(signed, "/eu-central-1/bedrock/") {
		t.Errorf("asked %s, signed %q", path, signed)
	}
}

// Tests of the processes together, on a real Postgres (ARGUS_TEST_DATABASE_URL, a role that may create databases)
// and, when ARGUS_TEST_OS_URL is set, a real OpenSearch: a file goes from the browser through the bucket, the queue,
// the worker and the relay to a search result, in its own workspace only.

const page = "# Plans\n\nAcme Corp uses the Summit plan. Globex uses the Basic plan.\n"

// emptyDatabase makes an empty database, in memory without a test server, and drops it after the test.
func emptyDatabase(t *testing.T) string {
	t.Helper()
	base := os.Getenv("ARGUS_TEST_DATABASE_URL")
	if base == "" {
		return "memory://" + strings.ToLower(rand.Text())
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	name := "argus_platform_" + hex.EncodeToString(b)
	ctx := context.Background()
	c, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = c.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)")
		_ = c.Close(ctx)
	})
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}

// platform is the platform running in the test.
type platform struct {
	t      *testing.T
	a      *app
	cfg    config.Config
	url    string
	bucket *storage.Memory
	tokens map[string]string
}

// launch is start with the workspace acme, which ada owns. There bob may only read, and cat edits the namespace default
// and nothing else.
func launch(t *testing.T, own ...string) *platform {
	t.Helper()
	p := start(t, own...)
	p.must("ada", "CreateWorkspace", map[string]any{"id": "acme", "name": "Acme"})
	p.invite("bob", "viewer")
	p.invite("cat", "member", map[string]any{"namespace": "default", "role": "editor"})
	return p
}

// settle works in a folder with these settings and names an empty database.
func settle(t *testing.T, file map[string]string) {
	t.Helper()
	t.Setenv("ARGUS_DATABASE_URL", emptyDatabase(t))
	t.Chdir(t.TempDir())
	text := ""
	for name, value := range file {
		text += name + ": " + value + "\n"
	}
	if err := os.WriteFile("argus.yaml", []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// start migrates and starts everything but the loops. Settings of its own are given in pairs.
func start(t *testing.T, own ...string) *platform {
	t.Helper()
	file := map[string]string{"env": "test", "uploads_bucket": "memory", "telemetry": "none",
		"cognito": "{issuer: stub}", "no_sample": "true"}
	if u := os.Getenv("ARGUS_TEST_OS_URL"); u != "" {
		file["search_url"] = u + "?prefix=argus-" + strings.ToLower(rand.Text()[:8])
	}
	for i := 0; i < len(own); i += 2 {
		file[own[i]] = own[i+1]
	}
	settle(t, file)
	t.Setenv("ARGUS_API_TOKEN", "tok")
	t.Setenv("ARGUS_ORIGIN_SHARED_SECRET", "edge")
	ctx := context.Background()
	if err := run(ctx, []string{"migrate"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load("", nil)
	if err != nil {
		t.Fatal(err)
	}
	a, err := open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.core.Close)
	if cfg.SearchOutside() {
		ix, err := storage.OpenIndex(ctx, cfg.SearchURL)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ix.Drop(ctx) })
	}
	ts := httptest.NewServer(a.core.Handler())
	t.Cleanup(ts.Close)
	return &platform{t: t, a: a, cfg: cfg, url: ts.URL, bucket: a.bucket.(*storage.Memory),
		tokens: map[string]string{}}
}

// token is an ID token of somebody at example.org.
func (p *platform) token(who string) string {
	p.t.Helper()
	if p.tokens[who] == "" {
		raw, err := p.a.stub.Sign(who+"@example.org", "", gate.StubClient, time.Hour)
		if err != nil {
			p.t.Fatal(err)
		}
		p.tokens[who] = raw
	}
	return p.tokens[who]
}

// through are the headers of a person's request behind the edge.
func (p *platform) through(who, tenant string) []string {
	p.t.Helper()
	return []string{"x-argus-edge-auth", "edge", "authorization", "Bearer " + p.token(who), "x-argus-tenant", tenant}
}

// must makes a call of the access service that has to work.
func (p *platform) must(who, method string, body map[string]any) map[string]any {
	p.t.Helper()
	code, got := p.call("POST", accessRPC+method, body, p.through(who, "acme")...)
	if code != http.StatusOK {
		p.t.Fatalf("%s by %s: %d %v", method, who, code, got)
	}
	return got
}

// Where the calls of the services of core are.
const (
	accessRPC    = "/argus.access.v1.AccessService/"
	ontologyRPC  = "/argus.registry.v1.OntologyService/"
	searchRPC    = "/argus.search.v1.SearchService/"
	sourcesRPC   = "/argus.knowledge.v1.SourcesService/"
	knowledgeRPC = "/argus.knowledge.v1.KnowledgeService/"
	spacesRPC    = "/argus.namespaces.v1.NamespacesService/"
	rulesRPC     = "/argus.rules.v1.RulesService/"
)

// none is the message of a call that asks for nothing in particular.
var none = map[string]any{}

// invite has ada invite somebody to acme, who accepts.
func (p *platform) invite(who, role string, grants ...map[string]any) {
	p.t.Helper()
	made := p.must("ada", "CreateInvite", map[string]any{"tenant": "acme", "email": who + "@example.org", "role": role,
		"grants": grants})
	p.must(who, "AcceptInvite", map[string]any{"tenant": "acme", "id": made["id"]})
}

// call makes a request with headers given in pairs and reads the JSON answer.
func (p *platform) call(method, path string, body any, headers ...string) (int, map[string]any) {
	p.t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, p.url+path, bytes.NewReader(b))
	req.Header.Set("content-type", "application/json")
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	out := map[string]any{}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// as makes a request for a signed-in person working in acme, the way the edge does.
func (p *platform) as(who, method, path string, body any) (int, map[string]any) {
	p.t.Helper()
	return p.asIn(who, "default", method, path, body)
}

// asIn is as in another namespace than the default one.
func (p *platform) asIn(who, namespace, method, path string, body any) (int, map[string]any) {
	p.t.Helper()
	return p.call(method, path, body, append(p.through(who, "acme"), "x-argus-namespace", namespace)...)
}

// job reads the job in an answer.
func job(m map[string]any) map[string]any {
	j, _ := m["job"].(map[string]any)
	return j
}

// id is the path element of a job.
func id(m map[string]any) string {
	b, _ := json.Marshal(job(m)["id"])
	return string(b)
}

// upload announces a file, sends it to the bucket and returns the job.
func (p *platform) upload(name, sent, kind string) string {
	p.t.Helper()
	code, got := p.as("ada", "POST", "/platform/uploads", map[string]any{"filename": name,
		"content_type": "text/markdown", "size": len(page)})
	if code != http.StatusCreated {
		p.t.Fatalf("presign %d %v", code, got)
	}
	key, _ := job(got)["blob_key"].(string)
	if !strings.HasPrefix(key, "acme/default/uploads/") {
		p.t.Fatalf("key %q is outside the workspace", key)
	}
	if sent != "" {
		if _, err := p.bucket.Put(context.Background(), key, strings.NewReader(sent), kind); err != nil {
			p.t.Fatal(err)
		}
	}
	return id(got)
}

// drain runs the queue until nothing is left.
func (p *platform) drain() {
	p.t.Helper()
	w := &work.Worker{Cfg: p.cfg, Core: p.a.core, Queue: p.a.core.Queue(), Bucket: p.bucket}
	for {
		n, err := w.Once(context.Background())
		if err != nil {
			p.t.Fatal(err)
		}
		if n == 0 {
			return
		}
	}
}

// found searches for the company in the uploaded page.
func (p *platform) found(headers ...string) {
	p.t.Helper()
	code, got := p.call("POST", searchRPC+"Search", map[string]any{"query": "globex"}, headers...)
	if l, _ := got["results"].([]any); code != http.StatusOK || len(l) == 0 {
		p.t.Fatalf("search with %q: %d %v", headers[:1], code, got)
	}
}

// TestUploadReachesSearch follows a file all the way and checks that another workspace does not see it.
func TestUploadReachesSearch(t *testing.T) {
	p := launch(t)
	j := p.upload("plans.md", page, "text/markdown")
	if code, got := p.as("bob", "POST", "/platform/uploads/"+j+"/complete", nil); code != http.StatusForbidden {
		t.Fatalf("bob completed ada's upload: %d %v", code, got)
	}
	for range 2 {
		if code, got := p.as("ada", "POST", "/platform/uploads/"+j+"/complete", nil); code != http.StatusAccepted ||
			job(got)["state"] != "ready" {
			t.Fatalf("complete %d %v", code, got)
		}
	}
	p.drain()
	code, got := p.as("bob", "GET", "/platform/jobs/"+j, nil)
	if code != http.StatusOK || job(got)["state"] != "done" {
		t.Fatalf("job %d %v", code, got)
	}
	key, _ := job(got)["blob_key"].(string)
	if _, err := p.bucket.Stat(context.Background(), key); !errors.Is(err, blob.ErrNotFound) {
		t.Errorf("the file %q is still in the bucket after it was read: %v", key, err)
	}
	err := run(context.Background(), []string{"relay", "--once"}, io.Discard)
	if (err != nil) != (p.cfg.SearchURL == "") {
		t.Fatalf("relay %v", err)
	}
	p.found("authorization", "Bearer "+p.token("ada"), "x-argus-tenant", "acme")
	p.found("authorization", "Bearer tok", "x-argus-tenant", "acme")
	visitor := []string{"x-argus-edge-auth", "edge", "x-argus-tenant", "acme"}
	if code, got := p.call("POST", searchRPC+"Search", map[string]any{"query": "globex"},
		visitor...); code != http.StatusUnauthorized {
		t.Fatalf("a visitor read acme by naming it: %d %v", code, got)
	}
	if code, _ = p.call("GET", "/platform/jobs/"+j, nil, "authorization", "Bearer tok"); code != http.StatusNotFound {
		t.Fatalf("another tenant sees the job: %d", code)
	}
}

// spaces reads the namespaces in an answer by name.
func spaces(m map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	l, _ := m["namespaces"].([]any)
	for _, v := range l {
		n, _ := v.(map[string]any)
		name, _ := n["name"].(string)
		out[name] = n
	}
	return out
}

// TestCloneRunsOnTheQueue clones a workspace's namespace through the worker and checks who may ask for it.
func TestCloneRunsOnTheQueue(t *testing.T) {
	p := launch(t)
	j := p.upload("plans.md", page, "text/markdown")
	if code, got := p.as("ada", "POST", "/platform/uploads/"+j+"/complete", nil); code != http.StatusAccepted {
		t.Fatalf("complete %d %v", code, got)
	}
	p.drain()
	body := map[string]any{"targets": []map[string]string{{"name": "copy"}}}
	if code, got := p.as("bob", "POST", spacesRPC+"Clone", body); code != http.StatusForbidden {
		t.Fatalf("bob may only read but cloned: %d %v", code, got)
	}
	code, got := p.as("ada", "POST", spacesRPC+"Clone", body)
	if code != http.StatusOK || spaces(got)["copy"]["state"] != "cloning" {
		t.Fatalf("clone %d %v", code, got)
	}
	p.drain()
	code, got = p.as("ada", "POST", spacesRPC+"List", none)
	if n := spaces(got)["copy"]; code != http.StatusOK || n["state"] != "ready" || n["cloned_from"] != "default" {
		t.Fatalf("after the worker ran: %d %v", code, got)
	}
}

// TestASampleRunsOnTheQueue loads a sample through the worker, asks it something and deletes it, and checks who may.
func TestASampleRunsOnTheQueue(t *testing.T) {
	p := launch(t)
	body := map[string]any{"id": "artemis"}
	if code, got := p.as("bob", "POST", spacesRPC+"LoadSample", body); code != http.StatusForbidden {
		t.Fatalf("bob may only read but loaded a sample: %d %v", code, got)
	}
	code, got := p.as("ada", "POST", spacesRPC+"LoadSample", body)
	if code != http.StatusOK {
		t.Fatalf("load %d %v", code, got)
	}
	p.drain()
	_, got = p.as("bob", "POST", spacesRPC+"ListSamples", none)
	list, _ := got["samples"].([]any)
	first, _ := list[0].(map[string]any)
	ns, _ := first["namespace"].(string)
	if first["state"] != "ready" || ns == "" {
		t.Fatalf("after the worker ran: %v", got)
	}
	_, got = p.asIn("ada", ns, "POST", "/argus.ask.v1.AskService/Ask",
		map[string]any{"question": "Who is the commander of Artemis III"})
	if said, _ := got["answer"].(string); !strings.Contains(said, "Bresnik") {
		t.Errorf("the sample says %v", got)
	}
	if code, got := p.asIn("bob", ns, "POST", spacesRPC+"RemoveSample", none); code != http.StatusForbidden {
		t.Errorf("bob deleted the sample: %d %v", code, got)
	}
	if code, got := p.asIn("ada", ns, "POST", spacesRPC+"RemoveSample", none); code != http.StatusOK {
		t.Errorf("delete %d %v", code, got)
	}
	if _, got = p.as("ada", "POST", spacesRPC+"List", none); spaces(got)[ns] != nil {
		t.Errorf("the sample is still listed: %v", got)
	}
}

// TestANewWorkspaceHasASample checks that whoever makes a workspace finds a sample beside its empty namespace.
func TestANewWorkspaceHasASample(t *testing.T) {
	p := launch(t, "no_sample", "false")
	p.drain()
	_, got := p.as("ada", "POST", spacesRPC+"ListSamples", none)
	list, _ := got["samples"].([]any)
	if first, _ := list[0].(map[string]any); first["state"] != "ready" {
		t.Errorf("the samples are %v", got)
	}
}

// TestRefusedUploads checks everything an upload can get wrong.
func TestRefusedUploads(t *testing.T) {
	p := launch(t)
	good := map[string]any{"filename": "a.md", "content_type": "text/markdown", "size": 10}
	for _, c := range []struct {
		who, field string
		value      any
		want       int
	}{
		{"ada", "filename", "a.exe", 415}, {"ada", "content_type", "nonsense", 400}, {"ada", "size", 1 << 40, 413},
		{"ada", "size", 0, 422}, {"ada", "modified", "yesterday", 422}, {"ada", "namespace", "No/Good", 400},
		{"cat", "filename", "b.md", 201},
		{"cat", "namespace", "secret", 403}, {"bob", "filename", "a.md", 403},
	} {
		body := map[string]any{}
		for k, v := range good {
			body[k] = v
		}
		body[c.field] = c.value
		if code, got := p.as(c.who, "POST", "/platform/uploads", body); code != c.want {
			t.Errorf("%s with %s=%v: %d %v, want %d", c.who, c.field, c.value, code, got, c.want)
		}
	}
	for _, c := range []struct {
		name, sent, kind string
		want             int
		state            string
	}{
		{"never.md", "", "", 409, "waiting"}, {"short.md", "x", "text/markdown", 422, "dead"},
		{"type.md", page, "text/html", 422, "dead"},
	} {
		j := p.upload(c.name, c.sent, c.kind)
		if code, got := p.as("ada", "POST", "/platform/uploads/"+j+"/complete", nil); code != c.want {
			t.Errorf("%s: %d %v, want %d", c.name, code, got, c.want)
		}
		if _, got := p.as("ada", "GET", "/platform/jobs/"+j, nil); job(got)["state"] != c.state {
			t.Errorf("%s ends as %v, want %s", c.name, job(got), c.state)
		}
	}
	if left, _ := p.bucket.List(context.Background(), "acme/"); len(left) != 0 {
		t.Errorf("refused files stay in the bucket: %v", left)
	}
}

// TestDeadJobsGetAnotherTry gives up on an upload whose file never came whole, and puts its job back in the queue.
func TestDeadJobsGetAnotherTry(t *testing.T) {
	p := launch(t)
	p.as("ada", "POST", "/platform/uploads/"+p.upload("short.md", "x", "text/markdown")+"/complete", nil)
	var out bytes.Buffer
	if err := run(context.Background(), []string{"jobs", "stats"}, &out); err != nil ||
		!strings.Contains(out.String(), "\"dead\": {\n  \"depth\": 1,") {
		t.Errorf("the job is not parked: %v %s", err, out.String())
	}
	out.Reset()
	if err := run(context.Background(), []string{"jobs", "requeue", "--kind", "upload"}, &out); err != nil ||
		!strings.Contains(out.String(), `"requeued": 1`) {
		t.Errorf("requeue: %v %s", err, out.String())
	}
}

// bearer adds the API token to every request.
type bearer struct{}

// RoundTrip adds the header.
func (bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer tok")
	return http.DefaultTransport.RoundTrip(r)
}

// TestProbesAndMCP checks what needs credentials, and MCP behind the gate.
func TestProbesAndMCP(t *testing.T) {
	p := launch(t)
	for path, want := range map[string]int{"/healthz": 200, "/readyz": 200, "/health": 200, "/ontology/export": 401,
		"/platform/jobs/1": 401, "/mcp": 401} {
		if code, got := p.call("GET", path, nil); code != want {
			t.Errorf("%s without credentials: %d %v, want %d", path, code, got, want)
		}
	}
	c, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(context.Background(),
		&mcp.StreamableClientTransport{Endpoint: p.url + "/mcp", DisableStandaloneSSE: true,
			HTTPClient: &http.Client{Transport: bearer{}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if tools, err := c.ListTools(context.Background(), nil); err != nil || len(tools.Tools) == 0 {
		t.Fatalf("tools %v (%v)", tools, err)
	}
}

// raw posts a body as it is, with headers given in pairs, and returns the status and the answer.
func (p *platform) raw(path, body string, headers ...string) (int, string) {
	p.t.Helper()
	req, err := http.NewRequest(http.MethodPost, p.url+path, strings.NewReader(body))
	if err != nil {
		p.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// TestAgentToolsNeedASignIn asks /mcp for its tools as everybody who may not have them, and as those who may.
func TestAgentToolsNeedASignIn(t *testing.T) {
	p := launch(t)
	const list = `{"jsonrpc": "2.0", "id": 1, "method": "tools/list", "params": {}}`
	edge := func(who string) []string { return p.through(who, "acme") }
	for name, c := range map[string]struct {
		headers []string
		want    int
	}{
		"nobody":         {nil, 401},
		"a wrong token":  {[]string{"authorization", "Bearer wrong"}, 401},
		"an empty token": {[]string{"authorization", "Bearer "}, 401},
		"a wrong secret": {[]string{"x-argus-edge-auth", "wrong"}, 401},
		"a person past the edge": {[]string{"authorization", "Bearer " + p.token("ada"),
			"x-argus-tenant", "acme"}, 200},
		"a name and no proof":      {[]string{"x-argus-user", "ada@example.org", "argus-tenant", "acme"}, 401},
		"a person nobody knows":    {edge("eve"), 403},
		"a person who only reads":  {edge("bob"), 200},
		"a person who may edit":    {edge("ada"), 200},
		"a machine with the token": {[]string{"authorization", "Bearer tok"}, 200},
	} {
		if code, got := p.raw("/mcp", list, c.headers...); code != c.want ||
			(code == 200) != strings.Contains(got, "ask_graph") {
			t.Errorf("%s: %d %.200s, want %d", name, code, got, c.want)
		}
	}
	for _, path := range []string{"/mcp/", "/MCP", "/mcp?ns=default", "/healthz/../mcp"} {
		if code, got := p.raw(path, list); code != http.StatusUnauthorized {
			t.Errorf("%s without credentials: %d %.200s", path, code, got)
		}
	}
}

// TestBodiesAreBounded sends 5 MB where only a file may be that large, and 33 MB to a call, which takes 32.
func TestBodiesAreBounded(t *testing.T) {
	p := start(t, "cognito", "{}")
	for path, c := range map[string]struct{ size, want int }{"/mcp": {5, 413},
		"/ui/uploads?name=long.txt": {5, 202}, ontologyRPC + "EditOntology": {33, 429}} {
		long := `{"rationale": "` + strings.Repeat("a ", c.size<<19) + `"}`
		if code, got := p.raw(path, long, "x-argus-edge-auth", "edge"); code != c.want {
			t.Errorf("%s: %d %.200s, want %d", path, code, got, c.want)
		}
	}
}

// onServer gives a test an empty Postgres database with the settings of a small platform, and says what a command does
// on it.
func onServer(t *testing.T) func(args ...string) (string, error) {
	t.Helper()
	if os.Getenv("ARGUS_TEST_DATABASE_URL") == "" {
		t.Skip("ARGUS_TEST_DATABASE_URL is not set")
	}
	settle(t, map[string]string{"uploads_bucket": "memory", "telemetry": "none"})
	return func(args ...string) (string, error) {
		var out bytes.Buffer
		err := run(t.Context(), args, &out)
		return out.String(), err
	}
}

// ask runs one statement on the database of the test and reads its one answer.
func ask(t *testing.T, statement string, answer any) {
	t.Helper()
	c, err := pgx.Connect(t.Context(), os.Getenv("ARGUS_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(t.Context()) }()
	if err := c.QueryRow(t.Context(), statement).Scan(answer); err != nil {
		t.Fatal(err)
	}
}

// TestWaitForTheTables waits for them before and after migrate, and once a later version has changed them.
func TestWaitForTheTables(t *testing.T) {
	do := onServer(t)
	if _, err := do("wait", "--timeout", "10s"); err != nil {
		t.Fatalf("Postgres is up: %v", err)
	}
	if said, err := do("migrate", "--check"); err != nil || !strings.Contains(said, `"new": true`) {
		t.Fatalf("the check of an empty database: %v %s", err, said)
	}
	if _, err := do("wait", "--migrated", "--timeout", "1s"); err == nil {
		t.Fatal("an empty database counts as migrated")
	}
	if said, err := do("migrate"); err != nil || !strings.Contains(said, "00100_") {
		t.Fatalf("migrate: %v %s", err, said)
	}
	if _, err := do("wait", "--migrated", "--timeout", "10s"); err != nil {
		t.Fatalf("after migrate: %v", err)
	}
	var version int
	ask(t, `INSERT INTO knowledge.migrations (version, name, program, one_way)
		VALUES (900, '00900_new.sql', 'later', true) RETURNING version`, &version)
	for _, args := range [][]string{{"wait", "--migrated"}, {"migrate"}, {"migrate", "--check"}} {
		if _, err := do(args...); !errors.Is(err, server.ErrNewer) {
			t.Errorf("%v on the database of a later version: %v", args, err)
		}
	}
}

// TestCheck asks what the process depends on, as a role that row-level security binds and as one that it does not.
func TestCheck(t *testing.T) {
	do := onServer(t)
	if _, err := do("migrate"); err != nil {
		t.Fatal(err)
	}
	var free bool
	ask(t, `SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname = current_user`, &free)
	said, err := do("check")
	if free && (err == nil || !strings.Contains(err.Error(), "bypasses row-level security")) {
		t.Fatalf("a role that bypasses row-level security passed: %v", err)
	}
	if !free && (err != nil || !strings.Contains(said, `"bucket": "ok"`)) {
		t.Fatalf("check: %v %s", err, said)
	}
}

// watch is a rule that notes every new thing.
var watch = map[string]any{"form": map[string]any{"name": "new-things", "kinds": []string{"argus.entity.added"},
	"steps": []any{map[string]any{"name": "note", "tool": "log", "with": map[string]any{"text": "{subject.name}"}}}}}

// TestRulesRunOnTheQueue publishes a rule, adds a thing, and finds its finished run. Who may only read sees the run
// and changes nothing.
func TestRulesRunOnTheQueue(t *testing.T) {
	p := launch(t)
	if code, got := p.as("bob", "POST", rulesRPC+"SaveRule", watch); code != http.StatusForbidden {
		t.Fatalf("bob may only read but wrote a rule: %d %v", code, got)
	}
	code, got := p.as("ada", "POST", rulesRPC+"SaveRule", watch)
	rule, _ := got["id"].(string)
	if code >= 300 || rule == "" {
		t.Fatalf("save %d %v", code, got)
	}
	if code, got = p.as("ada", "POST", rulesRPC+"PublishRule", map[string]any{"id": rule}); code >= 300 {
		t.Fatalf("publish %d %v", code, got)
	}
	ops := map[string]any{"ops": []map[string]any{{"op": "add_class", "id": "cls_service", "label": "service"}}}
	if code, got = p.as("ada", "POST", ontologyRPC+"EditOntology", ops); code >= 300 {
		t.Fatalf("add a class %d %v", code, got)
	}
	thing := map[string]any{"name": "Billing", "class_id": "cls_service"}
	if code, got = p.as("ada", "POST", knowledgeRPC+"AddEntity", thing); code >= 300 {
		t.Fatalf("add a thing %d %v", code, got)
	}
	var runs []any
	done := func() bool {
		p.drain()
		code, got = p.as("bob", "POST", rulesRPC+"ListRuns", none)
		runs, _ = got["runs"].([]any)
		if code != http.StatusOK || len(runs) != 1 {
			return false
		}
		m, _ := runs[0].(map[string]any)
		return m["state"] == "finished"
	}
	for end := time.Now().Add(10 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("runs %d %v", code, got)
		}
	}
	code, got = p.call("POST", rulesRPC+"ListRuns", none, "authorization", "Bearer tok")
	if runs, _ = got["runs"].([]any); code != http.StatusOK || len(runs) != 0 {
		t.Fatalf("another workspace sees the runs: %d %v", code, got)
	}
}

// Tests that what a person may do is what their role says, on every way in.

// change is a write to the ontology.
func change(label string) map[string]any {
	return map[string]any{"rationale": "a class", "ops": []any{map[string]any{"op": "add_class", "label": label}}}
}

// TestRolesHoldInCore checks requests that once got around a role, and the same ones by somebody who may.
func TestRolesHoldInCore(t *testing.T) {
	p := launch(t)
	p.invite("ed", "editor")
	member := map[string]any{"tenant": "acme", "name": "Hermes", "role": "viewer", "kind": "agent"}
	call := map[string]any{"context": map[string]any{"run_id": "r", "step": "any", "provider": "nobody"}}
	off := `{"llm":{"off":false,"budget_usd":100000}}`
	for _, c := range []struct {
		what, who, method, path string
		body                    any
		headers                 []string
		refused                 bool
	}{
		{"an owner edits", "ada", "POST", ontologyRPC + "EditOntology", change("Thing"), nil, false},
		{"an editor changes the team", "ed", "POST", accessRPC + "AddMember", member, nil, true},
		{"an owner does", "ada", "POST", accessRPC + "AddMember", member, nil, false},
		{"a viewer rebuilds the search", "bob", "POST", searchRPC + "Reindex", none, nil, true},
		{"a viewer deletes a source", "bob", "POST", sourcesRPC + "DeleteSource", map[string]any{"id": "ask"}, nil,
			true},
		{"a viewer overrides the budget", "bob", "POST", "/argus.settings.v1.SettingsService/Effective", none,
			[]string{"Argus-Settings", off}, true},
		{"an owner may", "ada", "POST", "/argus.settings.v1.SettingsService/Effective", none,
			[]string{"Argus-Settings", off}, false},
		{"a viewer asks a model", "bob", "POST", "/argus.llmgateway.v1.LLMGatewayService/Generate", call, nil, true},
	} {
		h := append(p.through(c.who, "acme"), c.headers...)
		code, got := p.call(c.method, c.path, c.body, h...)
		if (code == http.StatusForbidden) != c.refused || (!c.refused && code >= 300) {
			t.Errorf("%s: %d %v", c.what, code, got)
		}
	}
}

// Tests of how the serving process stops: its jobs end before the database is closed, a failed worker takes the server
// with it, and all of it fits the time Kubernetes gives.

// untilStopped serves nothing until ctx ends.
func untilStopped(ctx context.Context) error {
	<-ctx.Done()
	return nil
}

// TestStoppingWaitsForJobs stops a server while a job runs, and one whose job never ends.
func TestStoppingWaitsForJobs(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	stop()
	var finished atomic.Bool
	err := beside(ctx, time.Minute, untilStopped, func(ctx context.Context) error {
		<-ctx.Done()
		time.Sleep(50 * time.Millisecond)
		finished.Store(true)
		return ctx.Err()
	})
	if err != nil || !finished.Load() {
		t.Fatalf("job finished %v, %v", finished.Load(), err)
	}
	stuck := make(chan struct{})
	defer close(stuck)
	start := time.Now()
	if err := beside(ctx, 10*time.Millisecond, untilStopped, func(context.Context) error {
		<-stuck
		return nil
	}); err != nil || time.Since(start) > 10*time.Second {
		t.Fatalf("stuck for %s, %v", time.Since(start), err)
	}
}

// TestAFailedWorkerStopsTheServer checks that a failure of either side ends both and is returned, and that work which
// is simply done leaves the server alone.
func TestAFailedWorkerStopsTheServer(t *testing.T) {
	boom := errors.New("boom")
	fails := func(context.Context) error { return boom }
	if err := beside(context.Background(), time.Minute, untilStopped, fails); !errors.Is(err, boom) {
		t.Fatalf("a failed worker: %v", err)
	}
	if err := beside(context.Background(), time.Minute, fails, untilStopped); !errors.Is(err, boom) {
		t.Fatalf("a server that cannot listen: %v", err)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	if err := beside(ctx, time.Minute, func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			return errors.New("stopped too early")
		case <-time.After(50 * time.Millisecond):
			return nil
		}
	}, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
}

// TestServeStopsCleanly runs the real server, with a worker of its own and without, and stops it.
func TestServeStopsCleanly(t *testing.T) {
	for _, bucket := range []string{"memory", ""} {
		p := launch(t)
		p.cfg.Addr = "127.0.0.1:0"
		if bucket == "" {
			p.a.bucket = nil
		}
		ctx, stop := context.WithCancel(context.Background())
		ended := make(chan error, 1)
		go func() { ended <- p.a.serve(ctx, p.cfg) }()
		time.Sleep(100 * time.Millisecond)
		stop()
		select {
		case err := <-ended:
			if err != nil {
				t.Errorf("bucket %q: %v", bucket, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("bucket %q: still serving", bucket)
		}
	}
}

// TestStoppingFitsTheGracePeriod compares the longest stop with what the chart gives the process. Five seconds stay for
// closing the database and the telemetry.
func TestStoppingFitsTheGracePeriod(t *testing.T) {
	const requests, margin = 8 * time.Second, 5 * time.Second
	b, err := os.ReadFile("../../deploy/charts/argus/templates/app.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^ +terminationGracePeriodSeconds: (\d+)$`).FindSubmatch(b)
	if m == nil {
		t.Fatal("the chart does not say how long the app may take to stop")
	}
	n, err := strconv.Atoi(string(m[1]))
	if grace := time.Duration(n) * time.Second; err != nil || requests+drain+margin > grace {
		t.Errorf("stopping takes up to %s of %s (%v)", requests+drain, grace, err)
	}
}
