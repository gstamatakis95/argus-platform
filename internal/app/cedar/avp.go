// Verified Permissions: asking it, and the copy of every grant's policy there, which core keeps up to date.

package cedar

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	vp "github.com/aws/aws-sdk-go-v2/service/verifiedpermissions"
	"github.com/aws/aws-sdk-go-v2/service/verifiedpermissions/types"

	"github.com/gstamatakis95/argus-knowledge-base/ports/access"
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

// AVP decides with Verified Permissions (access.Engine) and keeps its copy of the grants (access.Follower).
type AVP struct {
	Client  AVPClient
	StoreID string
}

// eid writes an entity identifier.
func eid(typ, id string) *types.EntityIdentifier {
	return &types.EntityIdentifier{EntityType: aws.String(typ), EntityId: aws.String(id)}
}

// Decide calls IsAuthorized with the person in their teams and the namespace in its workspace.
func (a AVP) Decide(ctx context.Context, r access.Question) (access.Decision, error) {
	items := make([]types.EntityItem, 0, len(r.Teams)+3)
	parents := make([]types.EntityIdentifier, 0, len(r.Teams))
	for _, t := range r.Teams {
		parents = append(parents, *eid(typeTeam, r.Tenant+"/"+t))
		items = append(items, types.EntityItem{Identifier: eid(typeTeam, r.Tenant+"/"+t)})
	}
	items = append(items, types.EntityItem{Identifier: eid(typeUser, r.Subject), Parents: parents,
		Attributes: map[string]types.AttributeValue{"email": &types.AttributeValueMemberString{Value: r.Email}}},
		types.EntityItem{Identifier: eid(typeWorkspace, r.Tenant)})
	if r.Namespace != "" {
		items = append(items, types.EntityItem{Identifier: eid(typeNamespace, r.Tenant+"/"+r.Namespace),
			Parents: []types.EntityIdentifier{*eid(typeWorkspace, r.Tenant)}})
	}
	res := resourceUID(r.Tenant, r.Namespace)
	out, err := a.Client.IsAuthorized(ctx, &vp.IsAuthorizedInput{
		PolicyStoreId: aws.String(a.StoreID),
		Principal:     eid(typeUser, r.Subject),
		Action: &types.ActionIdentifier{ActionType: aws.String(typeAction),
			ActionId: aws.String(r.Action)},
		Resource: eid(string(res.Type), string(res.ID)),
		Entities: &types.EntitiesDefinitionMemberEntityList{Value: items},
	})
	if err != nil {
		return access.Decision{}, err
	}
	return access.Decision{Allowed: out.Decision == types.DecisionAllow, Engine: "verified-permissions"}, nil
}

// nothing is the id of a grant that gives nothing and so has no policy.
const nothing = "-"

// Put creates or replaces a grant's policy and returns its policy id.
func (a AVP) Put(ctx context.Context, tenant string, g access.Grant, existing string) (string, error) {
	cedar := compile(tenant, g)
	if cedar == "" {
		return nothing, a.Delete(ctx, existing)
	}
	if existing != "" && existing != nothing {
		_, err := a.Client.UpdatePolicy(ctx, &vp.UpdatePolicyInput{PolicyStoreId: aws.String(a.StoreID),
			PolicyId: aws.String(existing),
			Definition: &types.UpdatePolicyDefinitionMemberStatic{Value: types.UpdateStaticPolicyDefinition{
				Statement: aws.String(cedar)}}})
		if err == nil || !notFound(err) {
			return existing, err
		}
	}
	out, err := a.Client.CreatePolicy(ctx, &vp.CreatePolicyInput{PolicyStoreId: aws.String(a.StoreID),
		ClientToken: aws.String(clientToken(tenant, g.ID, cedar)),
		Definition: &types.PolicyDefinitionMemberStatic{Value: types.StaticPolicyDefinition{
			Statement: aws.String(cedar), Description: aws.String(fmt.Sprintf("grant %s/%s", tenant, g.ID))}}})
	if err != nil {
		return "", err
	}
	return aws.ToString(out.PolicyId), nil
}

// Delete removes a policy. One already gone counts as removed.
func (a AVP) Delete(ctx context.Context, policyID string) error {
	if policyID == "" || policyID == nothing {
		return nil
	}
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
