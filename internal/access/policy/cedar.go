// Cedar text, entities and decisions. Entity ids: Argus::Workspace::"<tenant>", Argus::Namespace::"<tenant>/<ns>"
// (in its workspace), Argus::Team::"<tenant>/<team>", Argus::User::"<subject>" (in its teams).

package policy

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/cedar-policy/cedar-go"
)

// Namespace is the Cedar namespace of every Argus entity type and action.
const Namespace = "Argus"

// Entity type names.
const (
	TypeUser      = Namespace + "::User"
	TypeTeam      = Namespace + "::Team"
	TypeWorkspace = Namespace + "::Workspace"
	TypeNamespace = Namespace + "::Namespace"
	TypeAction    = Namespace + "::Action"
)

// Subject kinds.
const (
	SubjectUser = "user"
	SubjectTeam = "team"
)

// Grant is a role held by a user or team on a namespace, or on the workspace when Namespace is empty.
type Grant struct {
	ID          string
	Tenant      string
	SubjectKind string
	SubjectID   string
	Role        string
	Namespace   string
}

// UserUID is the entity of a person.
func UserUID(subject string) cedar.EntityUID {
	return cedar.NewEntityUID(TypeUser, cedar.String(subject))
}

// TeamUID is the entity of a team.
func TeamUID(tenant, team string) cedar.EntityUID {
	return cedar.NewEntityUID(TypeTeam, cedar.String(tenant+"/"+team))
}

// WorkspaceUID is the entity of a workspace.
func WorkspaceUID(tenant string) cedar.EntityUID {
	return cedar.NewEntityUID(TypeWorkspace, cedar.String(tenant))
}

// NamespaceUID is the entity of a namespace.
func NamespaceUID(tenant, ns string) cedar.EntityUID {
	return cedar.NewEntityUID(TypeNamespace, cedar.String(tenant+"/"+ns))
}

// ActionUID is the entity of an action.
func ActionUID(id string) cedar.EntityUID {
	return cedar.NewEntityUID(TypeAction, cedar.String(id))
}

// ResourceUID is the workspace when ns is empty, else the namespace.
func ResourceUID(tenant, ns string) cedar.EntityUID {
	if ns == "" {
		return WorkspaceUID(tenant)
	}
	return NamespaceUID(tenant, ns)
}

// ref writes an entity reference in Cedar syntax.
func ref(uid cedar.EntityUID) string {
	return string(uid.Type) + "::" + strconv.Quote(string(uid.ID))
}

// ForGrant is the id of a grant's policy in a policy set.
func ForGrant(grantID string) string {
	return "grant-" + grantID
}

// Compile writes the static Cedar policy of a grant with the role's actions, or "" when the role gives nothing on
// that scope (a namespace grant of a role made only of workspace actions).
func Compile(g Grant, roleActions []string) string {
	actions := ScopedActions(roleActions, g.Namespace != "")
	if len(actions) == 0 {
		return ""
	}
	sort.Strings(actions)
	principal := UserUID(g.SubjectID)
	if g.SubjectKind == SubjectTeam {
		principal = TeamUID(g.Tenant, g.SubjectID)
	}
	refs := make([]string, len(actions))
	for i, a := range actions {
		refs[i] = ref(ActionUID(a))
	}
	return fmt.Sprintf("permit (\n  principal in %s,\n  action in [%s],\n  resource in %s\n);\n",
		ref(principal), strings.Join(refs, ", "), ref(ResourceUID(g.Tenant, g.Namespace)))
}

// Compiled is one grant's policy text, keyed by PolicyID.
type Compiled struct {
	ID    string
	Cedar string
}

// Set parses compiled policies into a policy set.
func Set(policies []Compiled) (*cedar.PolicySet, error) {
	ps := cedar.NewPolicySet()
	for _, c := range policies {
		if c.Cedar == "" {
			continue
		}
		var p cedar.Policy
		if err := p.UnmarshalCedar([]byte(c.Cedar)); err != nil {
			return nil, fmt.Errorf("policy %s: %w", c.ID, err)
		}
		ps.Add(cedar.PolicyID(c.ID), &p)
	}
	return ps, nil
}

// Entities is the request-time entity data: the person in their teams, the namespaces in their workspace.
func Entities(tenant, subject, email string, teams, namespaces []string) cedar.EntityMap {
	em := cedar.EntityMap{}
	parents := make([]cedar.EntityUID, 0, len(teams))
	for _, t := range teams {
		uid := TeamUID(tenant, t)
		parents = append(parents, uid)
		em[uid] = cedar.Entity{UID: uid}
	}
	user := UserUID(subject)
	em[user] = cedar.Entity{UID: user, Parents: cedar.NewEntityUIDSet(parents...),
		Attributes: cedar.NewRecord(cedar.RecordMap{"email": cedar.String(email)})}
	ws := WorkspaceUID(tenant)
	em[ws] = cedar.Entity{UID: ws}
	for _, n := range namespaces {
		uid := NamespaceUID(tenant, n)
		em[uid] = cedar.Entity{UID: uid, Parents: cedar.NewEntityUIDSet(ws)}
	}
	return em
}

// Decision is the answer to one request with the policies that permitted it.
type Decision struct {
	Allowed  bool
	Policies []string
	Engine   string
}

// Decide evaluates one request with cedar-go.
func Decide(ps *cedar.PolicySet, em cedar.EntityMap, subject, action string, resource cedar.EntityUID) Decision {
	ok, diag := cedar.Authorize(ps, em, cedar.Request{
		Principal: UserUID(subject), Action: ActionUID(action), Resource: resource, Context: cedar.NewRecord(nil),
	})
	d := Decision{Allowed: ok == cedar.Allow, Engine: "cedar-go"}
	for _, r := range diag.Reasons {
		d.Policies = append(d.Policies, string(r.PolicyID))
	}
	sort.Strings(d.Policies)
	return d
}

// Schema is the Cedar schema of the Argus namespace in the JSON form Verified Permissions takes.
func Schema() ([]byte, error) {
	resources := []string{"Workspace", "Namespace"}
	actions := map[string]any{}
	for _, a := range Actions {
		res := resources
		if a.WorkspaceOnly {
			res = []string{"Workspace"}
		}
		actions[a.ID] = map[string]any{"appliesTo": map[string]any{
			"principalTypes": []string{"User"}, "resourceTypes": res,
			"context": map[string]any{"type": "Record", "attributes": map[string]any{}},
		}}
	}
	email := map[string]any{"type": "String", "required": false}
	doc := map[string]any{Namespace: map[string]any{
		"entityTypes": map[string]any{
			"User": map[string]any{"memberOfTypes": []string{"Team"}, "shape": map[string]any{
				"type": "Record", "attributes": map[string]any{"email": email}}},
			"Team":      map[string]any{},
			"Workspace": map[string]any{},
			"Namespace": map[string]any{"memberOfTypes": []string{"Workspace"}},
		},
		"actions": actions,
	}}
	return json.MarshalIndent(doc, "", "  ")
}
