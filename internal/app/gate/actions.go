// Which right a REST or MCP request needs, from its method and path (the catalogue is internal/access/policy).

package gate

import (
	"net/http"
	"strings"
)

// rule says what reading and writing under a path need.
type rule struct{ part, read, write string }

// rules are tried in order; the first whose part is in the path decides.
var rules = []rule{
	{"/ask", "ask.query", "ask.query"},
	{"/search", "ontology.read", "ask.query"},
	{"/export", "export.run", "export.run"},
	{"/review", "ontology.read", "review.decide"},
	{"/verdict", "ontology.read", "review.decide"},
	{"/upload", "ontology.read", "sources.upload"},
	{"/sparql", "ontology.read", "ontology.read"},
	{"/competency-questions/run", "ontology.read", "ontology.read"},
	{"/settings", "workspace.read", "settings.manage"},
}

// ActionFor is the right a request needs.
func ActionFor(method, path string) string {
	write := method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions
	path = strings.ToLower(path)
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
