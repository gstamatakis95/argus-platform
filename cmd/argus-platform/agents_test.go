// Tests of an agent that works for a signed-in person: it manages people and rights, and everything it does passes the
// gate and core's guard with that person's rights.

package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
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
		"teamIds": []any{team["id"]}})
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
