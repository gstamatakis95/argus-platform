// Tests that what a person may do is what their role says, on every way in.

package main

import (
	"net/http"
	"testing"
)

// change is a write to the ontology.
func change(label string) map[string]any {
	return map[string]any{"message": "a class", "ops": []any{map[string]any{"op": "add_class", "label": label}}}
}

// TestRolesHoldInCore checks requests that once got around a role, and the same ones by somebody who may.
func TestRolesHoldInCore(t *testing.T) {
	p := launch(t)
	p.invite("ed", "editor")
	member := map[string]any{"tenant": "acme", "name": "Hermes", "role": "viewer", "kind": "agent"}
	call := map[string]any{"context": map[string]any{"runId": "r", "step": "any", "provider": "nobody"}}
	off := `{"llm":{"off":false,"budget_usd":100000}}`
	for _, c := range []struct {
		what, who, method, path string
		body                    any
		headers                 []string
		refused                 bool
	}{
		{"an owner edits", "ada", "POST", "/ontology/ops", change("Thing"), nil, false},
		{"an editor changes the team", "ed", "POST", accessRPC + "AddMember", member, nil, true},
		{"an owner does", "ada", "POST", accessRPC + "AddMember", member, nil, false},
		{"a viewer rebuilds the search", "bob", "POST", "/search/reindex", nil, nil, true},
		{"a viewer deletes a source", "bob", "DELETE", "/documents/ask", nil, nil, true},
		{"a viewer overrides the budget", "bob", "GET", "/ui/settings/effective", nil,
			[]string{"Argus-Settings", off}, true},
		{"an owner may", "ada", "GET", "/ui/settings/effective", nil, []string{"Argus-Settings", off}, false},
		{"a viewer asks a model", "bob", "POST", "/argus.llmgateway.v1.LLMGatewayService/Generate", call, nil, true},
	} {
		h := append(p.through(c.who, "acme"), c.headers...)
		code, got := p.call(c.method, c.path, c.body, h...)
		if (code == http.StatusForbidden) != c.refused || (!c.refused && code >= 300) {
			t.Errorf("%s: %d %v", c.what, code, got)
		}
	}
}
