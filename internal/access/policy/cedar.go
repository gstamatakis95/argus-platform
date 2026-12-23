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

// namespace is the Cedar namespace of every Argus entity type and action.
const namespace = "Argus"

// Entity type names.
const (
	TypeUser      = namespace + "::User"
	TypeTeam      = namespace + "::Team"
	TypeWorkspace = namespace + "::Workspace"
	TypeNamespace = namespace + "::Namespace"
	TypeAction    = namespace + "::Action"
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

// userUID is the entity of a person.
func userUID(subject string) cedar.EntityUID {
	return cedar.NewEntityUID(TypeUser, cedar.String(subject))
}

// teamUID is the entity of a team.
func teamUID(tenant, team string) cedar.EntityUID {
	return cedar.NewEntityUID(TypeTeam, cedar.String(tenant+"/"+team))
}

// workspaceUID is the entity of a workspace.
func workspaceUID(tenant string) cedar.EntityUID {
	return cedar.NewEntityUID(TypeWorkspace, cedar.String(tenant))
}

// namespaceUID is the entity of a namespace.
func namespaceUID(tenant, ns string) cedar.EntityUID {
	return cedar.NewEntityUID(TypeNamespace, cedar.String(tenant+"/"+ns))
}

// actionUID is the entity of an action.
func actionUID(id string) cedar.EntityUID {
	return cedar.NewEntityUID(TypeAction, cedar.String(id))
}

// ResourceUID is the workspace when ns is empty, else the namespace.
func ResourceUID(tenant, ns string) cedar.EntityUID {
	if ns == "" {
		return workspaceUID(tenant)
	}
	return namespaceUID(tenant, ns)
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
	principal := userUID(g.SubjectID)
	if g.SubjectKind == SubjectTeam {
		principal = teamUID(g.Tenant, g.SubjectID)
	}
	refs := make([]string, len(actions))
	for i, a := range actions {
		refs[i] = ref(actionUID(a))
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
		uid := teamUID(tenant, t)
		parents = append(parents, uid)
		em[uid] = cedar.Entity{UID: uid}
	}
	user := userUID(subject)
	em[user] = cedar.Entity{UID: user, Parents: cedar.NewEntityUIDSet(parents...),
		Attributes: cedar.NewRecord(cedar.RecordMap{"email": cedar.String(email)})}
	ws := workspaceUID(tenant)
	em[ws] = cedar.Entity{UID: ws}
	for _, n := range namespaces {
		uid := namespaceUID(tenant, n)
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
		Principal: userUID(subject), Action: actionUID(action), Resource: resource, Context: cedar.NewRecord(nil),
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
	doc := map[string]any{namespace: map[string]any{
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
