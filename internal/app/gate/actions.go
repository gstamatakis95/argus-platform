// Which right a REST or MCP request needs, from its method and path (the catalogue is internal/access/policy).

package gate

import (
	"net/http"
	"strings"
)

// rule says what reading and writing under a path need.
type rule struct{ part, read, write string }

// rules are tried in order. The first whose part is in the path decides. The bell writes only what belongs to the
// person who asks, so whoever may read has it.
var rules = []rule{
	{"/ask", "ask.query", "ask.query"},
	{"/search", "ontology.read", "ask.query"},
	{"/export", "export.run", "export.run"},
	{"/review", "ontology.read", "review.decide"},
	{"/verdict", "ontology.read", "review.decide"},
	{"/upload", "ontology.read", "sources.upload"},
	{"/sparql", "ontology.read", "ontology.read"},
	{"/settings", "workspace.read", "settings.manage"},
	{"/ui/team/pulse", "ontology.read", "ontology.read"},
	{"/ui/team/notifications", "ontology.read", "ontology.read"},
}

// agentRights are what an agent needs together to use the tools over MCP when it may not edit: it looks things up,
// asks, and suggests. Every tool is covered by one of them.
var agentRights = []string{"ontology.read", "ask.query", "facts.suggest"}

// agentRoute tells whether a request goes to the agent tools.
func agentRoute(path string) bool {
	return path == "/mcp" || strings.HasPrefix(path, "/mcp/")
}

// automations is where rules on graph changes live. What follows it is named by people, so it is looked at first.
const automations = "/ui/automations"

// automationRight is the right a request below automations needs. Connections hold keys and decide where the graph's
// knowledge may go, so they need the right to manage settings.
func automationRight(below string, write bool) string {
	switch {
	case !write:
		return "ontology.read"
	case strings.HasPrefix(below, "/connections"):
		return "settings.manage"
	default:
		return "rules.manage"
	}
}

// ActionFor is the right a request needs.
func ActionFor(method, path string) string {
	write := method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions
	path = strings.ToLower(path)
	if below, ok := strings.CutPrefix(path, automations); ok {
		return automationRight(below, write)
	}
	if method == http.MethodDelete && strings.Contains(path, "/source") {
		return "sources.delete"
	}
	for _, r := range rules {
		if !strings.Contains(path, r.part) {
			continue
		}
		if write {
			return r.write
		}
		return r.read
	}
	if write {
		return "ontology.edit"
	}
	return "ontology.read"
}
