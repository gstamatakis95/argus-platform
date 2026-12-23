// Teams of a workspace and the namespaces grants can name.

package service

import (
	"context"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	accessv1 "github.com/gstamatakis95/argus-platform/gen/go/argus/access/v1"
	"github.com/gstamatakis95/argus-platform/internal/access/policy"
	"github.com/gstamatakis95/argus-platform/internal/access/store"
)

// ListTeams lists a workspace's teams.
func (s *Service) ListTeams(ctx context.Context, req *connect.Request[accessv1.ListTeamsRequest]) (
	*connect.Response[accessv1.ListTeamsResponse], error) {
	c, err := s.authenticate(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	out := &accessv1.ListTeamsResponse{}
	err = s.inTenant(ctx, c, req.Msg.GetTenant(), "workspace.read", func(tx store.Tx) error {
		ts, err := tx.Teams(ctx, req.Msg.GetTenant())
		for _, t := range ts {
			out.Teams = append(out.Teams, teamOut(t))
		}
		return err
	})
	return connect.NewResponse(out), err
}

// findTeam reads one team.
func findTeam(ctx context.Context, tx store.Tx, tenant, id string) (*accessv1.Team, error) {
	ts, err := tx.Teams(ctx, tenant)
	if err != nil {
		return nil, err
	}
	for _, t := range ts {
		if t.ID == id {
			return teamOut(t), nil
		}
	}
	return nil, store.ErrNotFound
}

// teamName checks a team name.
func teamName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 60 {
		return "", invalid("a team needs a name of 1 to 60 characters")
	}
	return name, nil
}

// CreateTeam makes a team, optionally with members.
func (s *Service) CreateTeam(ctx context.Context, req *connect.Request[accessv1.CreateTeamRequest]) (
	*connect.Response[accessv1.Team], error) {
	c, err := s.authenticate(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	name, err := teamName(req.Msg.GetName())
	if err != nil {
		return nil, err
	}
	tenant, id := req.Msg.GetTenant(), slug(name)
	if id == "" {
		id = store.NewID()
	}
	var out *accessv1.Team
	err = s.inTenant(ctx, c, tenant, "members.manage", func(tx store.Tx) error {
		err := tx.CreateTeam(ctx, tenant, store.Team{ID: id, Name: name,
			Description: strings.TrimSpace(req.Msg.GetDescription())})
		if err != nil {
			return err
		}
		if err := tx.AddToTeam(ctx, tenant, id, req.Msg.GetMemberIds()); err != nil {
			return err
		}
		err = tx.Audit(ctx, tenant, store.AuditEvent{ActorID: c.Subject, Action: "team.created",
			TargetKind: "team", TargetID: id, Summary: "created the team " + name,
			Details: details(map[string]any{"members": req.Msg.GetMemberIds()})})
		if err != nil {
			return err
		}
		out, err = findTeam(ctx, tx, tenant, id)
		return err
	})
	return connect.NewResponse(out), err
}

// UpdateTeam renames a team or changes its description.
func (s *Service) UpdateTeam(ctx context.Context, req *connect.Request[accessv1.UpdateTeamRequest]) (
	*connect.Response[accessv1.Team], error) {
	c, err := s.authenticate(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	name, err := teamName(req.Msg.GetName())
	if err != nil {
		return nil, err
	}
	tenant, id := req.Msg.GetTenant(), req.Msg.GetId()
	var out *accessv1.Team
	err = s.inTenant(ctx, c, tenant, "members.manage", func(tx store.Tx) error {
		err := tx.UpdateTeam(ctx, tenant, store.Team{ID: id, Name: name,
			Description: strings.TrimSpace(req.Msg.GetDescription())})
		if err != nil {
			return err
		}
		err = tx.Audit(ctx, tenant, store.AuditEvent{ActorID: c.Subject, Action: "team.updated",
			TargetKind: "team", TargetID: id, Summary: "updated the team " + name})
		if err != nil {
			return err
		}
		out, err = findTeam(ctx, tx, tenant, id)
		return err
	})
	return connect.NewResponse(out), err
}

// orNotFound is err, or ErrNotFound when nothing failed but nothing matched.
func orNotFound(err error) error {
	if err != nil {
		return err
	}
	return store.ErrNotFound
}

// DeleteTeam deletes a team and its grants.
func (s *Service) DeleteTeam(ctx context.Context, req *connect.Request[accessv1.DeleteTeamRequest]) (
	*connect.Response[accessv1.DeleteTeamResponse], error) {
	c, err := s.authenticate(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	tenant, id := req.Msg.GetTenant(), req.Msg.GetId()
	err = s.inTenant(ctx, c, tenant, "members.manage", func(tx store.Tx) error {
		t, err := findTeam(ctx, tx, tenant, id)
		if err != nil {
			return err
		}
		if err := tx.DeleteGrantsOf(ctx, tenant, policy.SubjectTeam, id); err != nil {
			return err
		}
		if err := tx.DeleteTeam(ctx, tenant, id); err != nil {
			return err
		}
		return tx.Audit(ctx, tenant, store.AuditEvent{ActorID: c.Subject, Action: "team.deleted",
			TargetKind: "team", TargetID: id, Summary: "deleted the team " + t.Name})
	})
	return connect.NewResponse(&accessv1.DeleteTeamResponse{}), err
}

// mayJoin fails unless the caller holds everything the teams do, since whoever is put in a team gets its rights.
func (s *Service) mayJoin(ctx context.Context, tx store.Tx, c caller, tenant string, teams []string) error {
	if len(teams) == 0 {
		return nil
	}
	grants, err := tx.Grants(ctx, tenant)
	if err != nil {
		return err
	}
	for _, g := range grants {
		if g.SubjectKind != policy.SubjectTeam || !slices.Contains(teams, g.SubjectID) {
			continue
		}
		if _, err := s.mayGive(ctx, tx, c, tenant, g.Namespace, g.Role); err != nil {
			return err
		}
	}
	return nil
}

// SetTeamMembers adds and removes members of a team.
func (s *Service) SetTeamMembers(ctx context.Context, req *connect.Request[accessv1.SetTeamMembersRequest]) (
	*connect.Response[accessv1.Team], error) {
	c, err := s.authenticate(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	tenant, id := req.Msg.GetTenant(), req.Msg.GetId()
	var out *accessv1.Team
	err = s.inTenant(ctx, c, tenant, "members.manage", func(tx store.Tx) error {
		t, err := findTeam(ctx, tx, tenant, id)
		if err != nil {
			return err
		}
		if len(req.Msg.GetAdd()) > 0 {
			if err := s.mayJoin(ctx, tx, c, tenant, []string{id}); err != nil {
				return err
			}
		}
		if err := tx.AddToTeam(ctx, tenant, id, req.Msg.GetAdd()); err != nil {
			return err
		}
		if err := tx.RemoveFromTeam(ctx, tenant, id, req.Msg.GetRemove()); err != nil {
			return err
		}
		err = tx.Audit(ctx, tenant, store.AuditEvent{ActorID: c.Subject, Action: "team.members_changed",
			TargetKind: "team", TargetID: id, Summary: "changed the members of " + t.Name,
			Details: details(map[string]any{"added": req.Msg.GetAdd(), "removed": req.Msg.GetRemove()})})
		if err != nil {
			return err
		}
		out, err = findTeam(ctx, tx, tenant, id)
		return err
	})
	return connect.NewResponse(out), err
}

// ListNamespaces lists a workspace's namespaces.
func (s *Service) ListNamespaces(ctx context.Context, req *connect.Request[accessv1.ListNamespacesRequest]) (
	*connect.Response[accessv1.ListNamespacesResponse], error) {
	c, err := s.authenticate(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	out := &accessv1.ListNamespacesResponse{}
	err = s.inTenant(ctx, c, req.Msg.GetTenant(), "workspace.read", func(tx store.Tx) error {
		ns, err := tx.Namespaces(ctx, req.Msg.GetTenant())
		for _, n := range ns {
			out.Namespaces = append(out.Namespaces, &accessv1.Namespace{Name: n.Name, Description: n.Description,
				CreatedAt: timestamppb.New(n.CreatedAt)})
		}
		return err
	})
	return connect.NewResponse(out), err
}

// CreateNamespace registers a namespace.
func (s *Service) CreateNamespace(ctx context.Context, req *connect.Request[accessv1.CreateNamespaceRequest]) (
	*connect.Response[accessv1.Namespace], error) {
	c, err := s.authenticate(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	tenant, name := req.Msg.GetTenant(), req.Msg.GetName()
	if !keyRe.MatchString(name) {
		return nil, invalid("a namespace name is lower-case letters, digits, - or _")
	}
	out := &accessv1.Namespace{Name: name, Description: strings.TrimSpace(req.Msg.GetDescription())}
	err = s.inTenant(ctx, c, tenant, "settings.manage", func(tx store.Tx) error {
		err := tx.CreateNamespace(ctx, tenant, store.Namespace{Name: name, Description: out.Description})
		if err != nil {
			return err
		}
		out.CreatedAt = timestamppb.New(now())
		return tx.Audit(ctx, tenant, store.AuditEvent{ActorID: c.Subject, Action: "namespace.created",
			TargetKind: "namespace", TargetID: name, Summary: "created the namespace " + name})
	})
	return connect.NewResponse(out), err
}
