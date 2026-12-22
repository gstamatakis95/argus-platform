// Package policy turns what people choose in the access screens into Cedar: the catalogue of actions, the built-in
// roles, the Cedar schema of the Argus namespace, and one static policy per grant. The same policies are evaluated
// by cedar-go locally and stored in Amazon Verified Permissions in the cloud, so both engines decide alike.
package policy

import "slices"

// Action is one thing a person can do in a workspace.
type Action struct {
	ID            string
	Label         string
	Description   string
	Group         string
	WorkspaceOnly bool
}

// Role is a named set of actions.
type Role struct {
	ID          string
	Name        string
	Description string
	Actions     []string
	Builtin     bool
	Rank        int
}

// Built-in role ids, highest first.
const (
	RoleOwner    = "owner"
	RoleAdmin    = "admin"
	RoleEditor   = "editor"
	RoleReviewer = "reviewer"
	RoleViewer   = "viewer"
)

// The right to suggest facts, the right that includes it, and the right to write rules on graph changes.
const (
	Suggest = "facts.suggest"
	Edit    = "ontology.edit"
	Rules   = "rules.manage"
)

// Actions is the catalogue, in the order the Roles screen shows it.
var Actions = []Action{
	{ID: "workspace.read", Label: "Open the workspace", Group: "Knowledge",
		Description: "See the workspace, its namespaces and who is in it"},
	{ID: "ontology.read", Label: "Read the graph", Group: "Knowledge",
		Description: "Browse the ontology, entities, facts, sources and their history"},
	{ID: "ask.query", Label: "Ask the graph", Group: "Knowledge",
		Description: "Ask questions and run searches (may use the workspace's model key)"},
	{ID: Suggest, Label: "Suggest facts", Group: "Knowledge",
		Description: "Send facts and reports of wrong answers for a person to accept, without changing the graph. " +
			"Whoever may edit the ontology has this too"},
	{ID: "export.run", Label: "Export", Group: "Knowledge",
		Description: "Download OWL, SHACL and JSON exports"},
	{ID: "review.decide", Label: "Review", Group: "Curation",
		Description: "Accept, reject and correct what the agents extracted"},
	{ID: "ontology.edit", Label: "Edit the ontology", Group: "Curation",
		Description: "Change classes, relations and instances directly, and approve proposals"},
	{ID: "sources.upload", Label: "Add sources", Group: "Curation",
		Description: "Upload documents and transcripts for extraction"},
	{ID: "sources.delete", Label: "Delete sources", Group: "Curation",
		Description: "Delete a source and everything derived from it"},
	{ID: Rules, Label: "Manage automations", Group: "Curation",
		Description: "Write, publish and pause rules that send messages, ask models or start agents when the graph " +
			"changes, and answer their questions"},
	{ID: "settings.manage", Label: "Manage settings", Group: "Administration",
		Description: "Model keys, spend limits, namespace configuration, and the places that automations may reach"},
	{ID: "members.manage", Label: "Manage people", Group: "Administration", WorkspaceOnly: true,
		Description: "Invite people, change their roles, manage teams and namespace access"},
	{ID: "roles.manage", Label: "Manage roles", Group: "Administration", WorkspaceOnly: true,
		Description: "Create and change custom roles"},
	{ID: "audit.read", Label: "Read the audit log", Group: "Administration", WorkspaceOnly: true,
		Description: "See who changed people, roles, grants and invites"},
	{ID: "workspace.delete", Label: "Delete the workspace", Group: "Administration", WorkspaceOnly: true,
		Description: "Delete the workspace and transfer ownership"},
}

// viewer, reviewer, editor, admin and owner each add to the role below.
var (
	viewer   = []string{"workspace.read", "ontology.read", "ask.query", "export.run"}
	reviewer = append(slices.Clone(viewer), "review.decide")
	editor   = append(slices.Clone(reviewer), "ontology.edit", "sources.upload", "sources.delete", Rules)
	admin    = append(slices.Clone(editor), "settings.manage", "members.manage", "roles.manage", "audit.read")
	owner    = append(slices.Clone(admin), "workspace.delete")
)

// Builtins are the roles every workspace has, highest first.
var Builtins = []Role{
	{ID: RoleOwner, Name: "Owner", Builtin: true, Rank: 5, Actions: owner,
		Description: "Everything, including deleting the workspace. A workspace always keeps one."},
	{ID: RoleAdmin, Name: "Admin", Builtin: true, Rank: 4, Actions: admin,
		Description: "Everything but deleting the workspace: people, roles, settings and all knowledge work"},
	{ID: RoleEditor, Name: "Editor", Builtin: true, Rank: 3, Actions: editor,
		Description: "Add sources, edit the ontology, review and write automations"},
	{ID: RoleReviewer, Name: "Reviewer", Builtin: true, Rank: 2, Actions: reviewer,
		Description: "Review the agents' output and read everything"},
	{ID: RoleViewer, Name: "Viewer", Builtin: true, Rank: 1, Actions: viewer,
		Description: "Read, ask and export"},
}

// ActionByID finds an action of the catalogue.
func ActionByID(id string) (Action, bool) {
	i := slices.IndexFunc(Actions, func(a Action) bool { return a.ID == id })
	if i < 0 {
		return Action{}, false
	}
	return Actions[i], true
}

// Builtin finds a built-in role.
func Builtin(id string) (Role, bool) {
	i := slices.IndexFunc(Builtins, func(r Role) bool { return r.ID == id })
	if i < 0 {
		return Role{}, false
	}
	return Builtins[i], true
}

// ValidActions reports the first id that is not in the catalogue, or "" when all are.
func ValidActions(ids []string) string {
	for _, id := range ids {
		if _, ok := ActionByID(id); !ok {
			return id
		}
	}
	return ""
}

// ScopedActions keeps the actions that mean something on a namespace when the grant is on one.
func ScopedActions(actions []string, onNamespace bool) []string {
	if !onNamespace {
		return slices.Clone(actions)
	}
	out := make([]string, 0, len(actions))
	for _, id := range actions {
		if a, ok := ActionByID(id); ok && !a.WorkspaceOnly {
			out = append(out, id)
		}
	}
	return out
}
