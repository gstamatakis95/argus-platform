// The Verified Permissions engine and the relay that copies each grant's policy into the policy store.

package authz

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	vp "github.com/aws/aws-sdk-go-v2/service/verifiedpermissions"
	"github.com/aws/aws-sdk-go-v2/service/verifiedpermissions/types"

	"github.com/gstamatakis95/argus-platform/internal/access/policy"
)

// AVPClient is the part of the Verified Permissions API Argus uses.
type AVPClient interface {
	IsAuthorized(ctx context.Context, in *vp.IsAuthorizedInput, opts ...func(*vp.Options)) (*vp.IsAuthorizedOutput,
		error)
	CreatePolicy(ctx context.Context, in *vp.CreatePolicyInput, opts ...func(*vp.Options)) (*vp.CreatePolicyOutput,
		error)
	UpdatePolicy(ctx context.Context, in *vp.UpdatePolicyInput, opts ...func(*vp.Options)) (*vp.UpdatePolicyOutput,
		error)
	DeletePolicy(ctx context.Context, in *vp.DeletePolicyInput, opts ...func(*vp.Options)) (*vp.DeletePolicyOutput,
		error)
}

// AVP decides with Verified Permissions.
type AVP struct {
	Client  AVPClient
	StoreID string
}

// eid writes an entity identifier.
func eid(typ, id string) *types.EntityIdentifier {
	return &types.EntityIdentifier{EntityType: aws.String(typ), EntityId: aws.String(id)}
}

// Decide calls IsAuthorized with the person in their teams and the namespaces in their workspace.
func (a AVP) Decide(ctx context.Context, r Request) (policy.Decision, error) {
	items := make([]types.EntityItem, 0, len(r.Teams)+len(r.Namespaces)+2)
	parents := make([]types.EntityIdentifier, 0, len(r.Teams))
	for _, t := range r.Teams {
		parents = append(parents, *eid(policy.TypeTeam, r.Tenant+"/"+t))
		items = append(items, types.EntityItem{Identifier: eid(policy.TypeTeam, r.Tenant+"/"+t)})
	}
	items = append(items, types.EntityItem{Identifier: eid(policy.TypeUser, r.Subject), Parents: parents,
		Attributes: map[string]types.AttributeValue{"email": &types.AttributeValueMemberString{Value: r.Email}}},
		types.EntityItem{Identifier: eid(policy.TypeWorkspace, r.Tenant)})
	for _, n := range r.Namespaces {
		items = append(items, types.EntityItem{Identifier: eid(policy.TypeNamespace, r.Tenant+"/"+n),
			Parents: []types.EntityIdentifier{*eid(policy.TypeWorkspace, r.Tenant)}})
	}
	res := policy.ResourceUID(r.Tenant, r.Namespace)
	out, err := a.Client.IsAuthorized(ctx, &vp.IsAuthorizedInput{
		PolicyStoreId: aws.String(a.StoreID),
		Principal:     eid(policy.TypeUser, r.Subject),
		Action: &types.ActionIdentifier{ActionType: aws.String(policy.TypeAction),
			ActionId: aws.String(r.Action)},
		Resource: eid(string(res.Type), string(res.ID)),
		Entities: &types.EntitiesDefinitionMemberEntityList{Value: items},
	})
	if err != nil {
		return policy.Decision{}, err
	}
	d := policy.Decision{Allowed: out.Decision == types.DecisionAllow, Engine: "verified-permissions"}
	for _, p := range out.DeterminingPolicies {
		d.Policies = append(d.Policies, aws.ToString(p.PolicyId))
	}
	return d, nil
}

// Put creates or replaces a grant's policy and returns its policy id.
func (a AVP) Put(ctx context.Context, tenant, grantID, existing, cedar string) (string, error) {
	if existing != "" {
		_, err := a.Client.UpdatePolicy(ctx, &vp.UpdatePolicyInput{PolicyStoreId: aws.String(a.StoreID),
			PolicyId: aws.String(existing),
			Definition: &types.UpdatePolicyDefinitionMemberStatic{Value: types.UpdateStaticPolicyDefinition{
				Statement: aws.String(cedar)}}})
		if err == nil || !notFound(err) {
			return existing, err
		}
	}
	out, err := a.Client.CreatePolicy(ctx, &vp.CreatePolicyInput{PolicyStoreId: aws.String(a.StoreID),
		ClientToken: aws.String(clientToken(tenant, grantID, cedar)),
		Definition: &types.PolicyDefinitionMemberStatic{Value: types.StaticPolicyDefinition{
			Statement: aws.String(cedar), Description: aws.String(fmt.Sprintf("grant %s/%s", tenant, grantID))}}})
	if err != nil {
		return "", err
	}
	return aws.ToString(out.PolicyId), nil
}

// Delete removes a policy; one already gone counts as removed.
func (a AVP) Delete(ctx context.Context, policyID string) error {
	_, err := a.Client.DeletePolicy(ctx, &vp.DeletePolicyInput{PolicyStoreId: aws.String(a.StoreID),
		PolicyId: aws.String(policyID)})
	if err != nil && notFound(err) {
		return nil
	}
	return err
}

// notFound reports a missing policy.
func notFound(err error) bool {
	var nf *types.ResourceNotFoundException
	return errors.As(err, &nf)
}

// clientToken makes CreatePolicy idempotent for one grant's text (the API allows 64 characters).
func clientToken(tenant, grantID, cedar string) string {
	t := fmt.Sprintf("%s-%s-%x", tenant, grantID, len(cedar))
	t = strings.NewReplacer("/", "-", "_", "-").Replace(t)
	if len(t) > 64 {
		t = t[len(t)-64:]
	}
	return t
}
