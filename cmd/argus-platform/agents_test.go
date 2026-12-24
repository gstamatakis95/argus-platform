// Tests of an agent that works for a signed-in person: it manages people and rights through the real access service,
// and everything it does passes the gate and the access service with that person's rights.

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/gstamatakis95/argus-platform/internal/access/authz"
	"github.com/gstamatakis95/argus-platform/internal/access/identity"
	"github.com/gstamatakis95/argus-platform/internal/access/service"
	accessmem "github.com/gstamatakis95/argus-platform/internal/access/store/mem"
)

// signedIn sends what the edge sends for a person.
type signedIn struct{ token, tenant string }

// RoundTrip adds the headers.
func (s signedIn) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("x-argus-edge-auth", "edge")
	r.Header.Set("x-argus-user-token", s.token)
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

// realAccess is the access service itself, in memory, and what signs people in.
func realAccess(t *testing.T) (*service.Service, func(email, tenant string) signedIn) {
	t.Helper()
	stub, err := identity.NewStub("http://stub.test")
	if err != nil {
		t.Fatal(err)
	}
	svc := &service.Service{DB: accessmem.New(), Engine: authz.Including{Engine: authz.Local{}},
		Cfg:      service.Config{Creators: []string{"*"}},
		Verifier: &identity.Verifier{Issuer: stub.Issuer, ClientID: "test", Source: stub}}
	return svc, func(email, tenant string) signedIn {
		token, err := stub.Sign(email, "", "test", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return signedIn{token, tenant}
	}
}

// TestAgentManagesPeople goes from an empty platform to a workspace with a colleague in a role of its own, all over
// MCP, and checks that the colleague's agent can do what the role says and no more.
func TestAgentManagesPeople(t *testing.T) {
	svc, sign := realAccess(t)
	p := launchFor(t, svc)
	first := p.agent(sign("owner@example.org", ""))
	first.does(changes, "create_workspace", map[string]any{"name": "Acme"})
	owner, ann := p.agent(sign("owner@example.org", "acme")), p.agent(sign("ann@example.org", "acme"))

	role := owner.does(changes, "create_role", map[string]any{"name": "Reader",
		"actions": []string{"ontology.read", "ask.query"}})
	team := owner.does(changes, "create_team", map[string]any{"name": "Sales"})
	owner.does(changes, "create_invite", map[string]any{"email": "ann@example.org", "role": role["id"],
		"teamIds": []any{team["id"]}})
	invites, _ := ann.does(reads, "list_my_invites", nil)["invites"].([]any)
	if len(invites) != 1 {
		t.Fatalf("the invites are %v", invites)
	}
	ann.does(changes, "accept_invite", map[string]any{"tenant": "acme", "id": invites[0].(map[string]any)["id"]})
	if s := says(owner.does(reads, "list_workspace_members", nil)); !strings.Contains(s, "ann@example.org") {
		t.Errorf("the members are %s", s)
	}
	if s := says(owner.does(reads, "list_audit", nil)); !strings.Contains(s, "invite.accepted") {
		t.Errorf("the audit log is %s", s)
	}

	class := map[string]any{"ops": []any{map[string]any{"op": "add_class", "label": "Ship"}}}
	owner.does(changes, "edit_ontology", class)
	if s := says(ann.does(reads, "get_ontology_document", nil)); !strings.Contains(s, "Ship") {
		t.Errorf("the ontology is %s", s)
	}
	ann.refused(changes, "edit_ontology", class)
	ann.refused(changes, "create_team", map[string]any{"name": "Mine"})
	ann.refused(changes, "start_file_upload", map[string]any{"filename": "a.md", "content_type": "text/markdown",
		"size": 3})
	if out := ann.call("suggest_fact", map[string]any{}); out["status"] != float64(http.StatusForbidden) {
		t.Errorf("a suggestion without the right: %v", out)
	}
	if out := ann.call("ask_graph", map[string]any{"question": "Who?"}); out["error"] != nil {
		t.Errorf("a question: %v", out)
	}
}

// TestAgentOutsideReachesNothing lets an agent of somebody who is not in the workspace look at the tools and use none.
func TestAgentOutsideReachesNothing(t *testing.T) {
	svc, sign := realAccess(t)
	p := launchFor(t, svc)
	p.agent(sign("owner@example.org", "")).does(changes, "create_workspace", map[string]any{"name": "Acme"})
	eve := p.agent(sign("eve@example.org", "acme"))
	eve.refused(reads, "get_ontology_document", nil)
	eve.refused(reads, "list_workspace_members", nil)
	eve.refused(reads, "check_consistency", nil)
	tools, err := eve.s.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range tools.Tools {
		if strings.HasSuffix(x.Name, "_operations") || strings.HasSuffix(x.Name, "_operation") {
			continue
		}
		if out := eve.call(x.Name, map[string]any{}); out["status"] != float64(http.StatusForbidden) {
			t.Errorf("%s answers somebody from outside: %v", x.Name, out)
		}
	}
}

// TestMachineUploadsAndHasNoPeople checks an agent with the API token: it uploads large files, and is told that people
// and rights need somebody who signed in.
func TestMachineUploadsAndHasNoPeople(t *testing.T) {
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
	out := a.call(reads, map[string]any{"operation": "list_workspace_members"})
	if why, _ := out["error"].(string); !strings.Contains(why, "signed-in person") {
		t.Errorf("a machine lists people: %v", out)
	}
}
