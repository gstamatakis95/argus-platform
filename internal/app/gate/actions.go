// Which right a REST or MCP request needs. The table names core's routes and the platform's own, and a request finds
// its row by the rules core's own router matches with, so no part of a path that somebody made up decides anything.
// Every row asks what core's RPC for the same thing asks (the catalogue is internal/access/policy).

package gate

import (
	"net/http"
	"strings"

	"github.com/gstamatakis95/argus-core/ports/access"
)

// routes says what a route needs. A route that is not here needs ontology.read to read and ontology.edit to write.
var routes = map[string][]string{
	access.WorkspaceRead: {"GET /ui/settings", "GET /ui/settings/"},
	access.OntologyRead: {"POST /temporal/sparql", "GET /ui/automations/", "POST /ui/team/pulse",
		"POST /ui/team/notifications/read", "POST /ui/team/alerts/done", "POST /ui/team/alerts/read",
		"POST /ui/team/alerts/scan", "POST /ui/team/alerts/watches", "PATCH /ui/team/alerts/watches/{id}",
		"DELETE /ui/team/alerts/watches/{id}", "POST /ui/team/alerts/{id}/snooze", "POST /ui/team/alerts/{id}/state",
		"PUT /ui/team/alerts/prefs", "POST /ui/team/comments", "POST /ui/team/comments/{id}/resolve",
		"POST /ui/team/proposals", "POST /ui/team/proposals/draft", "POST /ui/team/proposals/{id}/vote",
		"POST /ui/team/views", "DELETE /ui/team/views/{id}"},
	access.AskQuery: {"/ask", "/ask/"},
	access.ExportRun: {"GET /ontology/export", "GET /temporal/export", "GET /ui/align/export",
		"GET /ui/team/export/{what}"},
	access.ReviewDecide: {"POST /review/", "POST /contradictions/{id}/undo", "POST /entities/merge",
		"POST /entities/{id}/retype", "PUT /entities/{id}/summary", "POST /entities/{id}/summary/refresh",
		"POST /entities/{id}/summary/release", "POST /resolution/merges/{id}/undo", "POST /temporal/duplicates/merge",
		"POST /temporal/entities/{id}/validity", "POST /temporal/facts/{id}/validity", "PATCH /ui/entities/{id}",
		"POST /ui/entities/merge", "POST /ui/entities/not-duplicate", "POST /ui/entities/retype",
		"POST /ui/facts/{id}/edit", "POST /ui/team/alerts/{id}/extend", "POST /ui/team/assign",
		"POST /ui/team/assign/{id}/done"},
	access.SourcesUpload: {"POST /documents", "POST /sources/sync", "POST /runs/population", "POST /ui/uploads",
		"POST /ui/entities", "POST /ui/facts", "POST /platform/uploads", "POST /platform/uploads/{id}/complete"},
	access.SourcesDelete: {"DELETE /documents/{id}"},
	access.OntologyEdit: {"POST /ontology/ops", "POST /ontology/pin/{target}", "POST /changesets/{id}/decisions",
		"POST /changesets/{id}/revert", "POST /curator", "POST /curator/{id}/apply", "POST /knowledge/run",
		"POST /rules", "DELETE /rules/{id}", "POST /runs/{kind}", "POST /search/reindex", "POST /ui/align/bulk",
		"POST /ui/align/decide", "POST /ui/align/refresh", "POST /ui/namespaces", "POST /ui/namespaces/clone",
		"POST /ui/samples", "DELETE /ui/samples", "POST /ui/team/proposals/{id}/{action}", "/mcp"},
	access.MembersManage: {"POST /ui/team/members", "PATCH /ui/team/members/{id}", "POST /ui/team/members/{id}/token",
		"POST /ui/team/owners"},
	access.SettingsManage: {"PUT /ui/settings", "POST /ui/automations/connections/", "PUT /ui/automations/connections/",
		"DELETE /ui/automations/connections/"},
	access.RulesManage: {"POST /ui/automations/", "PUT /ui/automations/", "DELETE /ui/automations/"},
}

// table finds the route of a request, and needs is what each route needs.
var table, needs = compile()

// compile registers every route.
func compile() (*http.ServeMux, map[string]string) {
	mux, by := http.NewServeMux(), map[string]string{}
	for action, patterns := range routes {
		for _, p := range patterns {
			mux.HandleFunc(p, http.NotFound)
			by[p] = action
		}
	}
	return mux, by
}

// agentRights are what an agent needs together to use the tools over MCP when it may not edit: it looks things up,
// asks, and suggests. Every tool is covered by one of them.
var agentRights = []string{access.OntologyRead, access.AskQuery, access.FactsSuggest}

// agentRoute tells whether a request goes to the agent tools.
func agentRoute(path string) bool {
	return path == "/mcp" || strings.HasPrefix(path, "/mcp/")
}

// actionFor is the right a request needs.
func actionFor(r *http.Request) string {
	_, pattern := table.Handler(r)
	if action, ok := needs[pattern]; ok {
		return action
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
		return access.OntologyRead
	}
	return access.OntologyEdit
}
