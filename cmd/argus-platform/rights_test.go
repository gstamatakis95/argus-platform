// Tests for the border between the gate and core: what a person may do is what their role says, on every way in.

package main

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	accessv1 "github.com/gstamatakis95/argus-platform/gen/go/argus/access/v1"
	"github.com/gstamatakis95/argus-platform/gen/go/argus/access/v1/accessv1connect"
	"github.com/gstamatakis95/argus-platform/internal/access/policy"
)

// roles is an access service where a token names a built-in role, which the person holds in acme.
type roles struct {
	accessv1connect.UnimplementedAccessServiceHandler
}

// Check looks the action up in the role.
func (roles) Check(_ context.Context, r *connect.Request[accessv1.CheckRequest]) (
	*connect.Response[accessv1.CheckResponse], error) {
	role := strings.TrimPrefix(r.Header().Get("Authorization"), "Bearer ")
	i := slices.IndexFunc(policy.Builtins, func(b policy.Role) bool { return b.ID == role })
	return connect.NewResponse(&accessv1.CheckResponse{Allowed: i >= 0 && r.Msg.GetTenant() == "acme" &&
		slices.Contains(policy.Builtins[i].Actions, r.Msg.GetAction())}), nil
}

// WhoAmI names the person after the role.
func (roles) WhoAmI(_ context.Context, r *connect.Request[accessv1.WhoAmIRequest]) (
	*connect.Response[accessv1.WhoAmIResponse], error) {
	role := strings.TrimPrefix(r.Header().Get("Authorization"), "Bearer ")
	return connect.NewResponse(&accessv1.WhoAmIResponse{Name: role + "@example.com"}), nil
}

// change is a write to the ontology.
func change(label string) map[string]any {
	return map[string]any{"message": "a class", "ops": []any{map[string]any{"op": "add_class", "label": label}}}
}

// TestRolesHoldInCore checks requests that once got around a role, and the same ones by somebody who may.
func TestRolesHoldInCore(t *testing.T) {
	p := launchFor(t, roles{})
	member := map[string]any{"name": "owner@example.com", "role": "viewer"}
	call := map[string]any{"context": map[string]any{"runId": "r", "step": "any", "provider": "nobody"}}
	off := `{"llm":{"off":false,"budget_usd":100000}}`
	for _, c := range []struct {
		what, role, method, path string
		body                     any
		headers                  []string
		refused                  bool
	}{
		{"an owner edits", "owner", "POST", "/ontology/ops", change("Thing"), nil, false},
		{"an editor changes the team", "editor", "POST", "/ui/team/members", member, nil, true},
		{"an owner does", "owner", "POST", "/ui/team/members", member, nil, false},
		{"the owner, now a viewer there, edits", "owner", "POST", "/ontology/ops", change("Other"), nil, false},
		{"a viewer rebuilds the search", "viewer", "POST", "/search/reindex", nil, nil, true},
		{"a viewer deletes a source", "viewer", "DELETE", "/documents/ask", nil, nil, true},
		{"a viewer overrides the budget", "viewer", "GET", "/ui/settings/effective", nil,
			[]string{"Argus-Settings", off}, true},
		{"an owner may", "owner", "GET", "/ui/settings/effective", nil, []string{"Argus-Settings", off}, false},
		{"a viewer asks a model", "viewer", "POST", "/argus.llmgateway.v1.LLMGatewayService/Generate", call, nil, true},
	} {
		h := append([]string{"x-argus-edge-auth", "edge", "x-argus-user-token", c.role, "x-argus-tenant", "acme",
			"content-type", "application/json"}, c.headers...)
		code, got := p.call(c.method, c.path, c.body, h...)
		if (code == http.StatusForbidden) != c.refused || (!c.refused && code >= 300) {
			t.Errorf("%s: %d %v", c.what, code, got)
		}
	}
}
