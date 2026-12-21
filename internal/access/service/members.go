// Members of a workspace: listing, changing a workspace role, removing someone or leaving.

package service

import (
	"context"
	"encoding/json"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	accessv1 "github.com/gstamatakis95/argus-platform/gen/go/argus/access/v1"
	"github.com/gstamatakis95/argus-platform/internal/access/policy"
	"github.com/gstamatakis95/argus-platform/internal/access/store"
)

// details encodes audit details.
func details(v map[string]any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// owners counts a workspace's owners.
func owners(ctx context.Context, tx pgx.Tx, tenant string) (int, error) {
	var n int
	err := tx.QueryRow(ctx, `SELECT count(*) FROM members WHERE tenant = $1 AND role = 'owner'`, tenant).Scan(&n)
	return n, err
}

// nameOf is a person's name or address for audit summaries.
func nameOf(ctx context.Context, tx pgx.Tx, user string) string {
	users, err := store.Users(ctx, tx, []string{user})
	u, ok := users[user]
	switch {
	case err != nil || !ok:
		return user
	case u.Name != "":
		return u.Name
	}
	return u.Email
}

// ListMembers lists the people of a workspace.
func (s *Service) ListMembers(ctx context.Context, req *connect.Request[accessv1.ListMembersRequest]) (
	*connect.Response[accessv1.ListMembersResponse], error) {
	c, err := s.authenticate(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	out := &accessv1.ListMembersResponse{}
	err = s.inTenant(ctx, c, req.Msg.GetTenant(), "workspace.read", func(tx pgx.Tx) error {
		ms, err := store.Members(ctx, tx, req.Msg.GetTenant())
		for _, m := range ms {
			out.Members = append(out.Members, memberOut(m))
		}
		return err
	})
	return connect.NewResponse(out), err
}

// guardOwner refuses to change or remove an owner unless the caller is one, and refuses to lose the last owner.
func guardOwner(ctx context.Context, tx pgx.Tx, c caller, tenant, current, next string) error {
	if current != policy.RoleOwner || next == policy.RoleOwner {
		return nil
	}
	mine, _, err := store.MembershipOf(ctx, tx, tenant, c.Subject)
	if err != nil {
		return err
	}
	if mine != policy.RoleOwner {
		return denied("only an owner can change another owner")
	}
	n, err := owners(ctx, tx, tenant)
	if err != nil {
		return err
	}
	if n <= 1 {
		return precondition("a workspace needs an owner: make someone else an owner first")
	}
	return nil
}

// SetMemberRole changes a member's workspace role.
func (s *Service) SetMemberRole(ctx context.Context, req *connect.Request[accessv1.SetMemberRoleRequest]) (
	*connect.Response[accessv1.Member], error) {
	c, err := s.authenticate(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	tenant, user, role := req.Msg.GetTenant(), req.Msg.GetUserId(), req.Msg.GetRole()
	var out *accessv1.Member
	err = s.inTenant(ctx, c, tenant, "members.manage", func(tx pgx.Tx) error {
		current, _, err := store.MembershipOf(ctx, tx, tenant, user)
		if err != nil {
			return err
		}
		if err := guardOwner(ctx, tx, c, tenant, current, role); err != nil {
			return err
		}
		actions, err := s.mayGive(ctx, tx, c, tenant, "", role)
		if err != nil {
			return err
		}
		if err := setWorkspaceRole(ctx, tx, tenant, user, role, c.Subject, actions); err != nil {
			return err
		}
		_, rn, _ := roleActions(ctx, tx, tenant, role)
		err = store.Audit(ctx, tx, tenant, store.AuditEvent{ActorID: c.Subject, Action: "member.role_changed",
			TargetKind: "user", TargetID: user, Summary: "made " + nameOf(ctx, tx, user) + " " + rn,
			Details: details(map[string]any{"from": current, "to": role})})
		if err != nil {
			return err
		}
		out, err = findMember(ctx, tx, tenant, user)
		return err
	})
	return connect.NewResponse(out), err
}

// findMember reads one member.
func findMember(ctx context.Context, tx pgx.Tx, tenant, user string) (*accessv1.Member, error) {
	ms, err := store.Members(ctx, tx, tenant)
	if err != nil {
		return nil, err
	}
	for _, m := range ms {
		if m.User.ID == user {
			return memberOut(m), nil
		}
	}
	return nil, store.ErrNotFound
}

// RemoveMember removes a person (or lets them leave) with their grants and team memberships.
func (s *Service) RemoveMember(ctx context.Context, req *connect.Request[accessv1.RemoveMemberRequest]) (
	*connect.Response[accessv1.RemoveMemberResponse], error) {
	c, err := s.authenticate(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	tenant, user := req.Msg.GetTenant(), req.Msg.GetUserId()
	action, verb := "members.manage", "member.removed"
	if user == c.Subject {
		action, verb = "workspace.read", "member.left"
	}
	err = s.inTenant(ctx, c, tenant, action, func(tx pgx.Tx) error {
		current, _, err := store.MembershipOf(ctx, tx, tenant, user)
		if err != nil {
			return err
		}
		if err := guardOwner(ctx, tx, c, tenant, current, ""); err != nil {
			return err
		}
		who := nameOf(ctx, tx, user)
		_, err = store.DeleteGrants(ctx, tx, tenant, `subject_kind = 'user' AND subject_id = $2`, user)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM members WHERE tenant = $1 AND user_id = $2`, tenant, user); err != nil {
			return err
		}
		summary := "removed " + who
		if verb == "member.left" {
			summary = "left the workspace"
		}
		return store.Audit(ctx, tx, tenant, store.AuditEvent{ActorID: c.Subject, Action: verb, TargetKind: "user",
			TargetID: user, Summary: summary, Details: details(map[string]any{"role": current})})
	})
	return connect.NewResponse(&accessv1.RemoveMemberResponse{}), err
}
