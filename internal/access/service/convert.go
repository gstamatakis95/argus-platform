// Conversions from store rows to protobuf messages.

package service

import (
	"context"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	accessv1 "github.com/gstamatakis95/argus-platform/gen/go/argus/access/v1"
	"github.com/gstamatakis95/argus-platform/internal/access/store"
)

// userOut converts a person.
func userOut(u store.User) *accessv1.User {
	return &accessv1.User{Id: u.ID, Email: u.Email, Name: u.Name, Picture: u.Picture}
}

// memberOut converts a member.
func memberOut(m store.Member) *accessv1.Member {
	return &accessv1.Member{User: userOut(m.User), Role: m.Role, TeamIds: m.Teams, InvitedBy: m.InvitedBy,
		JoinedAt: timestamppb.New(m.JoinedAt), LastSeenAt: timestamppb.New(m.User.LastSeen)}
}

// teamOut converts a team.
func teamOut(t store.Team) *accessv1.Team {
	return &accessv1.Team{Id: t.ID, Name: t.Name, Description: t.Description, MemberIds: t.Members,
		CreatedAt: timestamppb.New(t.CreatedAt)}
}

// grantOut converts a grant.
func grantOut(g store.Grant) *accessv1.GrantRecord {
	ns := g.Namespace
	return &accessv1.GrantRecord{Id: g.ID, Subject: &accessv1.Subject{Kind: g.SubjectKind, Id: g.SubjectID},
		Role: g.Role, Namespace: ns, CreatedAt: timestamppb.New(g.CreatedAt), CreatedBy: g.CreatedBy, Cedar: g.Cedar}
}

// states maps stored invite states to the enum.
var states = map[string]accessv1.InviteState{
	"pending": accessv1.InviteState_INVITE_STATE_PENDING, "accepted": accessv1.InviteState_INVITE_STATE_ACCEPTED,
	"rejected": accessv1.InviteState_INVITE_STATE_REJECTED, "revoked": accessv1.InviteState_INVITE_STATE_REVOKED,
	"expired": accessv1.InviteState_INVITE_STATE_EXPIRED,
}

// inviteOut converts an invite, naming its inviter, role and teams.
func inviteOut(ctx context.Context, tx pgx.Tx, in store.Invite) (*accessv1.Invite, error) {
	out := &accessv1.Invite{Id: in.ID, Tenant: in.Tenant, WorkspaceName: in.WorkspaceName, Email: in.Email,
		Role: in.Role, TeamIds: in.Teams, Message: in.Message, State: states[in.State], DecidedBy: in.DecidedBy,
		CreatedAt: timestamppb.New(in.CreatedAt), ExpiresAt: timestamppb.New(in.ExpiresAt)}
	if in.DecidedAt != nil {
		out.DecidedAt = timestamppb.New(*in.DecidedAt)
	}
	for _, g := range in.Grants {
		out.Grants = append(out.Grants, &accessv1.NamespaceGrant{Namespace: g.Namespace, Role: g.Role})
	}
	users, err := store.Users(ctx, tx, []string{in.InvitedBy})
	if err != nil {
		return nil, err
	}
	out.InvitedBy = userOut(users[in.InvitedBy])
	out.RoleName, out.TeamNames = in.RoleName, in.TeamNames
	return out, nil
}

// auditOut converts audit events with their actors.
func auditOut(ctx context.Context, tx pgx.Tx, evs []store.AuditEvent) ([]*accessv1.AuditEvent, error) {
	ids := make([]string, len(evs))
	for i, e := range evs {
		ids[i] = e.ActorID
	}
	users, err := store.Users(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]*accessv1.AuditEvent, len(evs))
	for i, e := range evs {
		actor := users[e.ActorID]
		actor.ID = e.ActorID
		out[i] = &accessv1.AuditEvent{Id: e.ID, At: timestamppb.New(e.At), Actor: userOut(actor), Action: e.Action,
			TargetKind: e.TargetKind, TargetId: e.TargetID, Summary: e.Summary, DetailsJson: string(e.Details)}
	}
	return out, nil
}
