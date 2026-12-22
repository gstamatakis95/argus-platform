// Me, workspaces and the role helpers every other call uses.

package service

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	accessv1 "github.com/gstamatakis95/argus-platform/gen/go/argus/access/v1"
	"github.com/gstamatakis95/argus-platform/internal/access/policy"
	"github.com/gstamatakis95/argus-platform/internal/access/store"
)

// keyRe is the shape of tenant and namespace keys.
var keyRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// slug derives a key from a display name.
func slug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if ok {
			b.WriteRune(r)
		} else if b.Len() > 0 && !dash {
			b.WriteByte('-')
		}
		dash = !ok
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 40 {
		out = out[:40]
	}
	return out
}

// roleActions returns a role's actions, built-in or custom.
func roleActions(ctx context.Context, tx store.Tx, tenant, role string) ([]string, string, error) {
	if b, ok := policy.Builtin(role); ok {
		return b.Actions, b.Name, nil
	}
	roles, err := tx.Roles(ctx, tenant)
	if err != nil {
		return nil, "", err
	}
	for _, r := range roles {
		if r.ID == role {
			return r.Actions, r.Name, nil
		}
	}
	return nil, "", invalid("there is no role %q", role)
}

// allowed answers many actions on one scope for one person with a single read of the tenant's policies.
func (s *Service) allowed(ctx context.Context, tx store.Tx, subject, email, tenant, ns string, actions []string) (
	map[string]bool, error) {
	out := map[string]bool{}
	r, member, err := s.request(ctx, tx, subject, email, tenant, ns, "")
	if err != nil || !member {
		return out, err
	}
	for _, a := range actions {
		r.Action = a
		d, err := s.Engine.Decide(ctx, r)
		if err != nil {
			return nil, err
		}
		out[a] = d.Allowed
	}
	return out, nil
}

// mayGive fails unless the caller holds every action of role on the scope, so nobody hands out more than they
// have, and only owners make owners.
func (s *Service) mayGive(ctx context.Context, tx store.Tx, c caller, tenant, ns, role string) ([]string, error) {
	actions, _, err := roleActions(ctx, tx, tenant, role)
	if err != nil {
		return nil, err
	}
	if role == policy.RoleOwner {
		myRole, _, err := tx.MembershipOf(ctx, tenant, c.Subject)
		if err != nil || myRole != policy.RoleOwner {
			return nil, denied("only an owner can make someone an owner")
		}
	}
	scoped := policy.ScopedActions(actions, ns != "")
	have, err := s.allowed(ctx, tx, c.Subject, c.Email, tenant, ns, scoped)
	if err != nil {
		return nil, err
	}
	for _, a := range scoped {
		if !have[a] {
			act, _ := policy.ActionByID(a)
			return nil, denied("you cannot give a role with %q: you do not have it yourself", act.Label)
		}
	}
	return actions, nil
}

// setWorkspaceRole makes role a person's workspace role: the member row and its grant on the workspace.
func setWorkspaceRole(ctx context.Context, tx store.Tx, tenant, user, role, by string, actions []string) error {
	err := tx.SetMemberRole(ctx, tenant, user, role)
	if err != nil {
		return err
	}
	g := policy.Grant{Tenant: tenant, SubjectKind: policy.SubjectUser, SubjectID: user, Role: role}
	_, err = tx.PutGrant(ctx, tenant, store.Grant{SubjectKind: g.SubjectKind, SubjectID: user, Role: role,
		Cedar: policy.Compile(g, actions), CreatedBy: by})
	return err
}

// addMember puts a person in a workspace with a role.
func addMember(ctx context.Context, tx store.Tx, tenant, user, role, by string, actions []string) error {
	if err := tx.AddMember(ctx, tenant, user, role, by); err != nil {
		return err
	}
	return setWorkspaceRole(ctx, tx, tenant, user, role, by, actions)
}

// Me returns the caller, their workspaces with what they may do in each, and their pending invites.
func (s *Service) Me(ctx context.Context, req *connect.Request[accessv1.MeRequest]) (
	*connect.Response[accessv1.MeResponse], error) {
	c, err := s.authenticate(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	if err := s.bootstrap(ctx, c); err != nil {
		return nil, s.internal(err)
	}
	out := &accessv1.MeResponse{User: &accessv1.User{Id: c.Subject, Email: c.Email, Name: c.Name,
		Picture: c.Picture}, CanCreateWorkspace: c.EmailVerified && matches(s.Cfg.Creators, c.Email)}
	err = s.DB.Tx(ctx, c.bind(""), func(tx store.Tx) error {
		ws, err := tx.MyWorkspaces(ctx, c.Subject)
		if err != nil {
			return err
		}
		for _, w := range ws {
			pw, err := s.workspaceOut(ctx, tx, c, w)
			if err != nil {
				return err
			}
			out.Workspaces = append(out.Workspaces, pw)
		}
		if !c.EmailVerified {
			return nil
		}
		inbox, err := tx.InboxInvites(ctx, c.Email)
		for _, in := range inbox {
			if in.State == "pending" {
				out.PendingInvites++
			}
		}
		return err
	})
	return connect.NewResponse(out), s.internal(err)
}

// WhoAmI is the name of the signed-in person: their address, which no two people of a workspace share and which only
// the issuer can change. An address the issuer has not verified could be anybody's, so it names nobody.
func (s *Service) WhoAmI(ctx context.Context, req *connect.Request[accessv1.WhoAmIRequest]) (
	*connect.Response[accessv1.WhoAmIResponse], error) {
	c, err := s.authenticate(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	if !c.EmailVerified || c.Email == "" {
		return nil, denied("your address is not verified")
	}
	return connect.NewResponse(&accessv1.WhoAmIResponse{Name: c.Email}), nil
}

// workspaceOut converts a workspace with the caller's workspace-level actions.
func (s *Service) workspaceOut(ctx context.Context, tx store.Tx, c caller, w store.Workspace) (
	*accessv1.Workspace, error) {
	if err := tx.Enter(ctx, w.Tenant); err != nil {
		return nil, err
	}
	var err error
	w.Members, err = tx.CountMembers(ctx, w.Tenant, "")
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(policy.Actions))
	for i, a := range policy.Actions {
		ids[i] = a.ID
	}
	have, err := s.allowed(ctx, tx, c.Subject, c.Email, w.Tenant, "", ids)
	if err != nil {
		return nil, err
	}
	pw := &accessv1.Workspace{Id: w.Tenant, Name: w.Name, MyRole: w.MyRole, MemberCount: int32(w.Members),
		CreatedAt: timestamppb.New(w.CreatedAt)}
	for _, id := range ids {
		if have[id] {
			pw.MyActions = append(pw.MyActions, id)
		}
	}
	return pw, nil
}

// bootstrap makes the default workspace, owned by a bootstrap owner, the first time one signs in.
func (s *Service) bootstrap(ctx context.Context, c caller) error {
	if !c.EmailVerified || !matches(s.Cfg.BootstrapOwners, c.Email) {
		return nil
	}
	return s.DB.Tx(ctx, c.bind("default"), func(tx store.Tx) error {
		exists, err := tx.WorkspaceExists(ctx, "default")
		if err != nil || exists {
			return err
		}
		return createWorkspace(ctx, tx, c, "default", "Default")
	})
}

// createWorkspace makes a workspace with its default namespace and the caller as owner.
func createWorkspace(ctx context.Context, tx store.Tx, c caller, tenant, name string) error {
	if err := tx.CreateWorkspace(ctx, tenant, name, c.Subject); err != nil {
		return err
	}
	err := tx.CreateNamespace(ctx, tenant, store.Namespace{Name: "default",
		Description: "The namespace every workspace starts with"})
	if err != nil {
		return err
	}
	owner, _ := policy.Builtin(policy.RoleOwner)
	if err := addMember(ctx, tx, tenant, c.Subject, policy.RoleOwner, c.Subject, owner.Actions); err != nil {
		return err
	}
	return tx.Audit(ctx, tenant, store.AuditEvent{ActorID: c.Subject, Action: "workspace.created",
		TargetKind: "workspace", TargetID: tenant, Summary: "created the workspace " + name})
}

// CreateWorkspace makes a workspace owned by the caller.
func (s *Service) CreateWorkspace(ctx context.Context, req *connect.Request[accessv1.CreateWorkspaceRequest]) (
	*connect.Response[accessv1.Workspace], error) {
	c, err := s.authenticate(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(req.Msg.GetName())
	tenant := req.Msg.GetId()
	if tenant == "" {
		tenant = slug(name)
	}
	switch {
	case !c.EmailVerified || !matches(s.Cfg.Creators, c.Email):
		return nil, denied("this account cannot create workspaces")
	case name == "" || len(name) > 80:
		return nil, invalid("a workspace needs a name of 1 to 80 characters")
	case !keyRe.MatchString(tenant):
		return nil, invalid("the workspace key must be lower-case letters, digits, - or _")
	}
	var out *accessv1.Workspace
	err = s.DB.Tx(ctx, c.bind(tenant), func(tx store.Tx) error {
		if exists, err := tx.WorkspaceExists(ctx, tenant); err != nil || exists {
			return errors.Join(err, connect.NewError(connect.CodeAlreadyExists,
				errors.New("that workspace key is taken")))
		}
		if err := createWorkspace(ctx, tx, c, tenant, name); err != nil {
			return err
		}
		w, err := tx.WorkspaceByID(ctx, tenant)
		w.MyRole = policy.RoleOwner
		if err == nil {
			out, err = s.workspaceOut(ctx, tx, c, w)
		}
		return err
	})
	return connect.NewResponse(out), s.internal(err)
}

// RenameWorkspace changes a workspace's name.
func (s *Service) RenameWorkspace(ctx context.Context, req *connect.Request[accessv1.RenameWorkspaceRequest]) (
	*connect.Response[accessv1.Workspace], error) {
	c, err := s.authenticate(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(req.Msg.GetName())
	if name == "" || len(name) > 80 {
		return nil, invalid("a workspace needs a name of 1 to 80 characters")
	}
	tenant := req.Msg.GetTenant()
	var out *accessv1.Workspace
	err = s.inTenant(ctx, c, tenant, "settings.manage", func(tx store.Tx) error {
		if err := tx.RenameWorkspace(ctx, tenant, name); err != nil {
			return err
		}
		if err := tx.Audit(ctx, tenant, store.AuditEvent{ActorID: c.Subject, Action: "workspace.renamed",
			TargetKind: "workspace", TargetID: tenant, Summary: "renamed the workspace to " + name}); err != nil {
			return err
		}
		w, err := tx.WorkspaceByID(ctx, tenant)
		if err == nil {
			w.MyRole, _, err = tx.MembershipOf(ctx, tenant, c.Subject)
		}
		if err == nil {
			out, err = s.workspaceOut(ctx, tx, c, w)
		}
		return err
	})
	return connect.NewResponse(out), s.internal(err)
}
