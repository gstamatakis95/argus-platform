// Tests of the engines: Verified Permissions requests carry the right entities, and the hybrid falls back to
// cedar-go when the copy is stale or the service is down, and denies on drift.

package authz

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	vp "github.com/aws/aws-sdk-go-v2/service/verifiedpermissions"
	"github.com/aws/aws-sdk-go-v2/service/verifiedpermissions/types"

	"github.com/gstamatakis95/argus-platform/internal/access/policy"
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

// request is an editor on calls asking to edit calls.
func request(synced bool) Request {
	editor, _ := policy.Builtin(policy.RoleEditor)
	g := policy.Grant{ID: "g1", Tenant: "acme", SubjectKind: policy.SubjectTeam, SubjectID: "sales",
		Role: policy.RoleEditor, Namespace: "calls"}
	return Request{Tenant: "acme", Namespace: "calls", Subject: "ann", Email: "ann@example.org",
		Action: "ontology.edit", Teams: []string{"sales"}, Namespaces: []string{"calls"}, Synced: synced,
		Policies: []policy.Compiled{{ID: policy.ForGrant("g1"), Cedar: policy.Compile(g, editor.Actions)}}}
}

// TestAVPRequestShape checks principal, action, resource and the team parent.
func TestAVPRequestShape(t *testing.T) {
	f := &fakeAVP{allow: true}
	d, err := AVP{Client: f, StoreID: "store"}.Decide(context.Background(), request(true))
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
		d, err := h.Decide(ctx, request(c.synced))
		if err != nil || d.Allowed != c.allowed || d.Engine != c.engine {
			t.Errorf("%s: %+v %v", c.name, d, err)
		}
	}
}

// TestEditingIncludesSuggesting checks that an editor may suggest, that a viewer may not, and that a role made of the
// right to suggest does not open editing.
func TestEditingIncludesSuggesting(t *testing.T) {
	for _, c := range []struct {
		have, ask string
		want      bool
	}{{policy.Edit, policy.Suggest, true}, {"ontology.read", policy.Suggest, false},
		{policy.Suggest, policy.Suggest, true}, {policy.Suggest, policy.Edit, false}} {
		r := request(false)
		g := policy.Grant{ID: "g1", Tenant: "acme", SubjectKind: policy.SubjectTeam, SubjectID: "sales", Role: "own",
			Namespace: "calls"}
		r.Action, r.Policies = c.ask, []policy.Compiled{{ID: "g1", Cedar: policy.Compile(g, []string{c.have})}}
		if d, err := (Including{Engine: Local{}}).Decide(context.Background(), r); err != nil || d.Allowed != c.want {
			t.Errorf("%s asked for %s: %v %v", c.have, c.ask, d, err)
		}
	}
}
