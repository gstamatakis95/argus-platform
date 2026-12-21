// Roles: the built-in ones, custom roles made from the catalogue, and recompiling grants when a role changes.

package service

import (
	"context"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	accessv1 "github.com/gstamatakis95/argus-platform/gen/go/argus/access/v1"
	"github.com/gstamatakis95/argus-platform/internal/access/policy"
	"github.com/gstamatakis95/argus-platform/internal/access/store"
)

// ListRoles lists the roles of a workspace and the catalogue.
func (s *Service) ListRoles(ctx context.Context, req *connect.Request[accessv1.ListRolesRequest]) (
	*connect.Response[accessv1.ListRolesResponse], error) {
	c, err := s.authenticate(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	tenant := req.Msg.GetTenant()
	out := &accessv1.ListRolesResponse{}
	for _, a := range policy.Actions {
		out.Actions = append(out.Actions, &accessv1.Action{Id: a.ID, Label: a.Label, Description: a.Description,
			Group: a.Group, WorkspaceOnly: a.WorkspaceOnly})
	}
	err = s.inTenant(ctx, c, tenant, "workspace.read", func(tx pgx.Tx) error {
		usage, err := store.RoleUsage(ctx, tx, tenant)
		if err != nil {
			return err
		}
		for _, r := range policy.Builtins {
			out.Roles = append(out.Roles, &accessv1.Role{Id: r.ID, Name: r.Name, Description: r.Description,
				Actions: r.Actions, Builtin: true, Rank: int32(r.Rank), Usage: int32(usage[r.ID])})
		}
		custom, err := store.Roles(ctx, tx, tenant)
		for _, r := range custom {
			out.Roles = append(out.Roles, &accessv1.Role{Id: r.ID, Name: r.Name, Description: r.Description,
				Actions: r.Actions, Usage: int32(usage[r.ID])})
		}
		return err
	})
	return connect.NewResponse(out), err
}

// roleInput checks a custom role's name and actions.
func roleInput(name string, actions []string) (string, []string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 40 {
		return "", nil, invalid("a role needs a name of 1 to 40 characters")
	}
	if _, ok := policy.Builtin(slug(name)); ok {
		return "", nil, invalid("%q is a built-in role", name)
	}
	if bad := policy.ValidActions(actions); bad != "" {
		return "", nil, invalid("there is no action %q", bad)
	}
	if len(actions) == 0 {
		return "", nil, invalid("a role needs at least one action")
	}
	out := slices.Clone(actions)
	slices.Sort(out)
	return name, slices.Compact(out), nil
}

// holdsAll fails unless the caller holds every action on the whole workspace.
func (s *Service) holdsAll(ctx context.Context, tx pgx.Tx, c caller, tenant string, actions []string) error {
	have, err := s.allowed(ctx, tx, c.Subject, c.Email, tenant, "", actions)
	if err != nil {
		return err
	}
	for _, a := range actions {
		if !have[a] {
			act, _ := policy.ActionByID(a)
			return denied("you cannot put %q in a role: you do not have it yourself", act.Label)
		}
	}
	return nil
}

// CreateRole makes a custom role.
func (s *Service) CreateRole(ctx context.Context, req *connect.Request[accessv1.CreateRoleRequest]) (
	*connect.Response[accessv1.Role], error) {
	c, err := s.authenticate(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	name, actions, err := roleInput(req.Msg.GetName(), req.Msg.GetActions())
	if err != nil {
		return nil, err
	}
	tenant, id := req.Msg.GetTenant(), "custom-"+store.NewID()[:8]
	out := &accessv1.Role{Id: id, Name: name, Description: strings.TrimSpace(req.Msg.GetDescription()),
		Actions: actions}
	err = s.inTenant(ctx, c, tenant, "roles.manage", func(tx pgx.Tx) error {
		if err := s.holdsAll(ctx, tx, c, tenant, actions); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO roles (tenant, id, name, description, actions) VALUES ($1, $2, $3, $4, $5)`,
			tenant, id, name, out.Description, actions)
		if err != nil {
			return err
		}
		return store.Audit(ctx, tx, tenant, store.AuditEvent{ActorID: c.Subject, Action: "role.created",
			TargetKind: "role", TargetID: id, Summary: "created the role " + name,
			Details: details(map[string]any{"actions": actions})})
	})
	return connect.NewResponse(out), err
}

// UpdateRole changes a custom role and recompiles every grant that uses it.
func (s *Service) UpdateRole(ctx context.Context, req *connect.Request[accessv1.UpdateRoleRequest]) (
	*connect.Response[accessv1.Role], error) {
	c, err := s.authenticate(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	name, actions, err := roleInput(req.Msg.GetName(), req.Msg.GetActions())
	if err != nil {
		return nil, err
	}
	tenant, id := req.Msg.GetTenant(), req.Msg.GetId()
	out := &accessv1.Role{Id: id, Name: name, Description: strings.TrimSpace(req.Msg.GetDescription()),
		Actions: actions}
	err = s.inTenant(ctx, c, tenant, "roles.manage", func(tx pgx.Tx) error {
		if err := s.holdsAll(ctx, tx, c, tenant, actions); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE roles SET name = $3, description = $4, actions = $5
			WHERE tenant = $1 AND id = $2`, tenant, id, name, out.Description, actions)
		if err != nil || tag.RowsAffected() == 0 {
			return orNotFound(err)
		}
		if err := recompile(ctx, tx, tenant, id, actions); err != nil {
			return err
		}
		return store.Audit(ctx, tx, tenant, store.AuditEvent{ActorID: c.Subject, Action: "role.updated",
			TargetKind: "role", TargetID: id, Summary: "changed the role " + name,
			Details: details(map[string]any{"actions": actions})})
	})
	return connect.NewResponse(out), err
}

// recompile rewrites the policies of every grant of a role.
func recompile(ctx context.Context, tx pgx.Tx, tenant, role string, actions []string) error {
	grants, err := store.Grants(ctx, tx, tenant)
	if err != nil {
		return err
	}
	for _, g := range grants {
		if g.Role != role {
			continue
		}
		g.Cedar = policy.Compile(policy.Grant{ID: g.ID, Tenant: tenant, SubjectKind: g.SubjectKind,
			SubjectID: g.SubjectID, Role: role, Namespace: g.Namespace}, actions)
		if _, err := store.PutGrant(ctx, tx, tenant, g); err != nil {
			return err
		}
	}
	return nil
}

// DeleteRole deletes a custom role nobody uses.
func (s *Service) DeleteRole(ctx context.Context, req *connect.Request[accessv1.DeleteRoleRequest]) (
	*connect.Response[accessv1.DeleteRoleResponse], error) {
	c, err := s.authenticate(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	tenant, id := req.Msg.GetTenant(), req.Msg.GetId()
	err = s.inTenant(ctx, c, tenant, "roles.manage", func(tx pgx.Tx) error {
		usage, err := store.RoleUsage(ctx, tx, tenant)
		if err != nil {
			return err
		}
		if usage[id] > 0 {
			return precondition("the role is still used by %d grants or invites", usage[id])
		}
		tag, err := tx.Exec(ctx, `DELETE FROM roles WHERE tenant = $1 AND id = $2`, tenant, id)
		if err != nil || tag.RowsAffected() == 0 {
			return orNotFound(err)
		}
		return store.Audit(ctx, tx, tenant, store.AuditEvent{ActorID: c.Subject, Action: "role.deleted",
			TargetKind: "role", TargetID: id, Summary: "deleted a custom role"})
	})
	return connect.NewResponse(&accessv1.DeleteRoleResponse{}), err
}
