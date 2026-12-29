// Package cedar decides about rights with Cedar instead of core's own engine (core's ports/access): each grant that
// core keeps is one static policy. Cedar runs in the process, and in the cloud Amazon Verified Permissions holds a copy
// of every policy and answers too. Entity ids: Argus::Workspace::"<tenant>", Argus::Namespace::"<tenant>/<ns>" (in its
// workspace), Argus::Team::"<tenant>/<team>", Argus::User::"<subject>" (in its teams).
package cedar

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/cedar-policy/cedar-go"

	"github.com/gstamatakis95/argus-knowledge-base/ports/access"
)

// namespace is the Cedar namespace of every Argus entity type and action.
const namespace = "Argus"

// Entity type names.
const (
	typeUser      = namespace + "::User"
	typeTeam      = namespace + "::Team"
	typeWorkspace = namespace + "::Workspace"
	typeNamespace = namespace + "::Namespace"
	typeAction    = namespace + "::Action"
)

// userUID is the entity of a person.
func userUID(subject string) cedar.EntityUID {
	return cedar.NewEntityUID(typeUser, cedar.String(subject))
}

// teamUID is the entity of a team.
func teamUID(tenant, team string) cedar.EntityUID {
	return cedar.NewEntityUID(typeTeam, cedar.String(tenant+"/"+team))
}

// workspaceUID is the entity of a workspace.
func workspaceUID(tenant string) cedar.EntityUID {
	return cedar.NewEntityUID(typeWorkspace, cedar.String(tenant))
}

// namespaceUID is the entity of a namespace.
func namespaceUID(tenant, ns string) cedar.EntityUID {
	return cedar.NewEntityUID(typeNamespace, cedar.String(tenant+"/"+ns))
}

// actionUID is the entity of an action.
func actionUID(id string) cedar.EntityUID {
	return cedar.NewEntityUID(typeAction, cedar.String(id))
}

// resourceUID is the workspace when ns is empty, else the namespace.
func resourceUID(tenant, ns string) cedar.EntityUID {
	if ns == "" {
		return workspaceUID(tenant)
	}
	return namespaceUID(tenant, ns)
}

// ref writes an entity reference in Cedar syntax.
func ref(uid cedar.EntityUID) string {
	return string(uid.Type) + "::" + strconv.Quote(string(uid.ID))
}

// compile writes the static policy of a grant, or "" when it gives nothing.
func compile(tenant string, g access.Grant) string {
	if len(g.Actions) == 0 {
		return ""
	}
	principal := userUID(g.SubjectID)
	if g.SubjectKind == access.SubjectTeam {
		principal = teamUID(tenant, g.SubjectID)
	}
	refs := make([]string, len(g.Actions))
	for i, a := range slices.Sorted(slices.Values(g.Actions)) {
		refs[i] = ref(actionUID(a))
	}
	return fmt.Sprintf("permit (\n  principal in %s,\n  action in [%s],\n  resource in %s\n);\n",
		ref(principal), strings.Join(refs, ", "), ref(resourceUID(tenant, g.Namespace)))
}

// Local decides in the process.
type Local struct{}

// Decide evaluates the policies of the workspace's grants. The policies that permit it are the grants to name.
func (Local) Decide(_ context.Context, q access.Question) (access.Decision, error) {
	ps := cedar.NewPolicySet()
	for _, g := range q.Grants {
		text := compile(q.Tenant, g)
		if text == "" {
			continue
		}
		var p cedar.Policy
		if err := p.UnmarshalCedar([]byte(text)); err != nil {
			return access.Decision{}, fmt.Errorf("the policy of grant %s: %w", g.ID, err)
		}
		ps.Add(cedar.PolicyID(g.ID), &p)
	}
	ok, diag := cedar.Authorize(ps, entities(q), cedar.Request{Principal: userUID(q.Subject),
		Action: actionUID(q.Action), Resource: resourceUID(q.Tenant, q.Namespace), Context: cedar.NewRecord(nil)})
	d := access.Decision{Allowed: ok == cedar.Allow, Engine: "cedar-go"}
	for _, r := range diag.Reasons {
		d.Grants = append(d.Grants, string(r.PolicyID))
	}
	slices.Sort(d.Grants)
	return d, nil
}

// entities are what a question is about: the person in their teams, and the namespace in its workspace.
func entities(q access.Question) cedar.EntityMap {
	em := cedar.EntityMap{}
	parents := make([]cedar.EntityUID, 0, len(q.Teams))
	for _, t := range q.Teams {
		uid := teamUID(q.Tenant, t)
		parents = append(parents, uid)
		em[uid] = cedar.Entity{UID: uid}
	}
	user, ws := userUID(q.Subject), workspaceUID(q.Tenant)
	em[user] = cedar.Entity{UID: user, Parents: cedar.NewEntityUIDSet(parents...),
		Attributes: cedar.NewRecord(cedar.RecordMap{"email": cedar.String(q.Email)})}
	em[ws] = cedar.Entity{UID: ws}
	if q.Namespace != "" {
		uid := namespaceUID(q.Tenant, q.Namespace)
		em[uid] = cedar.Entity{UID: uid, Parents: cedar.NewEntityUIDSet(ws)}
	}
	return em
}

// Schema is the Cedar schema of the Argus namespace in the JSON form Verified Permissions takes.
func Schema() ([]byte, error) {
	resources := []string{"Workspace", "Namespace"}
	actions := map[string]any{}
	for _, a := range access.Catalogue() {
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
