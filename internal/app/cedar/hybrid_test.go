// Tests of the engines: Verified Permissions requests carry the right entities, and the hybrid falls back to
// cedar-go when the copy is stale or the service is down, and denies on drift.

package cedar

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	vp "github.com/aws/aws-sdk-go-v2/service/verifiedpermissions"
	"github.com/aws/aws-sdk-go-v2/service/verifiedpermissions/types"

	"github.com/gstamatakis95/argus-knowledge-base/ports/access"
)

// fakeAVP answers IsAuthorized with a fixed decision and records the input.
type fakeAVP struct {
	allow bool
	err   error
	last  *vp.IsAuthorizedInput
}

// IsAuthorized records the request.
func (f *fakeAVP) IsAuthorized(_ context.Context, in *vp.IsAuthorizedInput, _ ...func(*vp.Options)) (
	*vp.IsAuthorizedOutput, error) {
	f.last = in
	d := types.DecisionDeny
	if f.allow {
		d = types.DecisionAllow
	}
	return &vp.IsAuthorizedOutput{Decision: d}, f.err
}

// CreatePolicy returns a fixed id.
func (f *fakeAVP) CreatePolicy(context.Context, *vp.CreatePolicyInput, ...func(*vp.Options)) (
	*vp.CreatePolicyOutput, error) {
	return &vp.CreatePolicyOutput{PolicyId: aws.String("p1")}, nil
}

// UpdatePolicy succeeds.
func (f *fakeAVP) UpdatePolicy(context.Context, *vp.UpdatePolicyInput, ...func(*vp.Options)) (
	*vp.UpdatePolicyOutput, error) {
	return &vp.UpdatePolicyOutput{}, nil
}

// DeletePolicy succeeds.
func (f *fakeAVP) DeletePolicy(context.Context, *vp.DeletePolicyInput, ...func(*vp.Options)) (
	*vp.DeletePolicyOutput, error) {
	return &vp.DeletePolicyOutput{}, nil
}

// question is an editor of calls, through their team, asking to edit calls.
func question(synced bool) access.Question {
	return access.Question{Tenant: "acme", Namespace: "calls", Subject: "ann", Email: "ann@example.org",
		Action: access.OntologyEdit, Teams: []string{"sales"}, Synced: synced,
		Grants: []access.Grant{{ID: "g1", SubjectKind: access.SubjectTeam, SubjectID: "sales", Role: "editor",
			Namespace: "calls", Actions: []string{access.OntologyRead, access.OntologyEdit}}}}
}

// TestAVPRequestShape checks principal, action, resource and the team parent.
func TestAVPRequestShape(t *testing.T) {
	f := &fakeAVP{allow: true}
	d, err := AVP{Client: f, StoreID: "store"}.Decide(context.Background(), question(true))
	if err != nil || !d.Allowed || d.Engine != "verified-permissions" {
		t.Fatalf("decision %v %v", d, err)
	}
	if aws.ToString(f.last.Resource.EntityId) != "acme/calls" || aws.ToString(f.last.Action.ActionId) !=
		"ontology.edit" {
		t.Fatalf("resource or action: %+v", f.last)
	}
	ents := f.last.Entities.(*types.EntitiesDefinitionMemberEntityList).Value
	found := false
	for _, e := range ents {
		if aws.ToString(e.Identifier.EntityId) == "ann" && len(e.Parents) == 1 &&
			aws.ToString(e.Parents[0].EntityId) == "acme/sales" {
			found = true
		}
	}
	if !found {
		t.Fatal("the person is not in their team")
	}
}

// TestHybrid checks the fallbacks and the drift guard.
func TestHybrid(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name    string
		remote  *fakeAVP
		synced  bool
		allowed bool
		engine  string
	}{
		{"stale copy answers locally", &fakeAVP{allow: false}, false, true, "cedar-go"},
		{"synced copy answers remotely", &fakeAVP{allow: true}, true, true, "verified-permissions"},
		{"service down answers locally", &fakeAVP{err: errors.New("down")}, true, true, "cedar-go"},
		{"drift denies", &fakeAVP{allow: false}, true, false, "drift"},
	}
	for _, c := range cases {
		h := Hybrid{Remote: AVP{Client: c.remote, StoreID: "s"}}
		d, err := h.Decide(ctx, question(c.synced))
		if err != nil || d.Allowed != c.allowed || d.Engine != c.engine {
			t.Errorf("%s: %+v %v", c.name, d, err)
		}
	}
}

// TestPut makes a policy once, keeps its id, and makes none for a grant that gives nothing.
func TestPut(t *testing.T) {
	ctx, a := context.Background(), AVP{Client: &fakeAVP{}, StoreID: "s"}
	g := question(true).Grants[0]
	for _, c := range []struct {
		actions        []string
		existing, want string
	}{{g.Actions, "", "p1"}, {g.Actions, "p0", "p0"}, {nil, "p0", nothing}, {g.Actions, nothing, "p1"}} {
		g.Actions = c.actions
		if id, err := a.Put(ctx, "acme", g, c.existing); err != nil || id != c.want {
			t.Errorf("%v over %q: %q %v", c.actions, c.existing, id, err)
		}
	}
}
