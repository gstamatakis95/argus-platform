// Namespace grants, the effective-permissions matrix and Check.

package service

import (
	"context"
	"crypto/subtle"
	"errors"
	"slices"
	"strings"

	"connectrpc.com/connect"

	accessv1 "github.com/gstamatakis95/argus-platform/gen/go/argus/access/v1"
	"github.com/gstamatakis95/argus-platform/internal/access/authz"
	"github.com/gstamatakis95/argus-platform/internal/access/identity"
	"github.com/gstamatakis95/argus-platform/internal/access/policy"
	"github.com/gstamatakis95/argus-platform/internal/access/store"
)

// ListGrants lists a workspace's grants, optionally for one namespace or subject.
func (s *Service) ListGrants(ctx context.Context, req *connect.Request[accessv1.ListGrantsRequest]) (
	*connect.Response[accessv1.ListGrantsResponse], error) {
	c, err := s.authenticate(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	m := req.Msg
	out := &accessv1.ListGrantsResponse{}
	err = s.inTenant(ctx, c, m.GetTenant(), "workspace.read", func(tx store.Tx) error {
		gs, err := tx.Grants(ctx, m.GetTenant())
		for _, g := range gs {
			if m.GetNamespace() != "" && g.Namespace != m.GetNamespace() {
				continue
			}
			if sub := m.GetSubject(); sub != nil && (sub.GetKind() != g.SubjectKind || sub.GetId() != g.SubjectID) {
				continue
			}
			out.Grants = append(out.Grants, grantOut(g))
		}
		return err
	})
	return connect.NewResponse(out), err
}

// Grant gives a member or team a role on one namespace.
func (s *Service) Grant(ctx context.Context, req *connect.Request[accessv1.GrantRequest]) (
	*connect.Response[accessv1.GrantRecord], error) {
	c, err := s.authenticate(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	m := req.Msg
	sub := m.GetSubject()
	if m.GetNamespace() == "" {
		return nil, invalid("name a namespace; workspace roles are changed on the member")
	}
	if sub.GetKind() != policy.SubjectUser && sub.GetKind() != policy.SubjectTeam {
		return nil, invalid("a grant is for a user or a team")
	}
	var out *accessv1.GrantRecord
	err = s.inTenant(ctx, c, m.GetTenant(), "members.manage", func(tx store.Tx) error {
		g, err := s.grant(ctx, tx, c, m.GetTenant(), sub.GetKind(), sub.GetId(), m.GetNamespace(), m.GetRole())
		if err != nil {
			return err
		}
		out = grantOut(g)
		return nil
	})
	return connect.NewResponse(out), err
}

// grant checks and stores one namespace grant with its audit event.
func (s *Service) grant(ctx context.Context, tx store.Tx, c caller, tenant, kind, subject, ns, role string) (
	store.Grant, error) {
	if err := subjectExists(ctx, tx, tenant, kind, subject, ns); err != nil {
		return store.Grant{}, err
	}
	actions, err := s.mayGive(ctx, tx, c, tenant, ns, role)
	if err != nil {
		return store.Grant{}, err
	}
	pg := policy.Grant{Tenant: tenant, SubjectKind: kind, SubjectID: subject, Role: role, Namespace: ns}
	g, err := tx.PutGrant(ctx, tenant, store.Grant{SubjectKind: kind, SubjectID: subject, Role: role,
		Namespace: ns, Cedar: policy.Compile(pg, actions), CreatedBy: c.Subject})
	if err != nil {
		return g, err
	}
	_, rn, _ := roleActions(ctx, tx, tenant, role)
	who := subject
	if kind == policy.SubjectUser {
		who = nameOf(ctx, tx, subject)
	}
	err = tx.Audit(ctx, tenant, store.AuditEvent{ActorID: c.Subject, Action: "grant.created",
		TargetKind: kind, TargetID: subject, Summary: "gave " + who + " " + rn + " on " + ns,
		Details: details(map[string]any{"namespace": ns, "role": role, "grant": g.ID})})
	return g, err
}

// subjectExists checks that a grant's user is a member or its team exists, and that the namespace exists.
func subjectExists(ctx context.Context, tx store.Tx, tenant, kind, subject, ns string) error {
	var ok bool
	var err error
	if kind == policy.SubjectTeam {
		var ts []store.Team
		ts, err = tx.Teams(ctx, tenant)
		ok = slices.ContainsFunc(ts, func(t store.Team) bool { return t.ID == subject })
	} else {
		_, _, err = tx.MembershipOf(ctx, tenant, subject)
		ok = err == nil
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if !ok {
		return invalid("there is no %s %q in this workspace", kind, subject)
	}
	return namespaceExists(ctx, tx, tenant, ns)
}

// Revoke removes a namespace grant.
func (s *Service) Revoke(ctx context.Context, req *connect.Request[accessv1.RevokeRequest]) (
	*connect.Response[accessv1.RevokeResponse], error) {
	c, err := s.authenticate(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	tenant, id := req.Msg.GetTenant(), req.Msg.GetId()
	err = s.inTenant(ctx, c, tenant, "members.manage", func(tx store.Tx) error {
		if err := tx.DeleteNamespaceGrant(ctx, tenant, id); err != nil {
			return err
		}
		return tx.Audit(ctx, tenant, store.AuditEvent{ActorID: c.Subject, Action: "grant.revoked",
			TargetKind: "grant", TargetID: id, Summary: "revoked a namespace grant"})
	})
	return connect.NewResponse(&accessv1.RevokeResponse{}), err
}

// Effective answers every action on the workspace and each namespace for one member.
func (s *Service) Effective(ctx context.Context, req *connect.Request[accessv1.EffectiveRequest]) (
	*connect.Response[accessv1.EffectiveResponse], error) {
	c, err := s.authenticate(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	tenant, user := req.Msg.GetTenant(), req.Msg.GetUserId()
	action := "members.manage"
	if user == c.Subject || user == "" {
		action, user = "workspace.read", c.Subject
	}
	out := &accessv1.EffectiveResponse{}
	err = s.inTenant(ctx, c, tenant, action, func(tx store.Tx) error {
		users, err := tx.Users(ctx, []string{user})
		if err != nil {
			return err
		}
		r, member, err := s.request(ctx, tx, user, users[user].Email, tenant, "", "")
		if err != nil || !member {
			return orNotFound(err)
		}
		out.Cells, err = s.matrix(ctx, r)
		return err
	})
	return connect.NewResponse(out), err
}

// matrix decides every action on the workspace and on each namespace.
func (s *Service) matrix(ctx context.Context, r authz.Request) ([]*accessv1.EffectiveCell, error) {
	var cells []*accessv1.EffectiveCell
	for _, ns := range append([]string{""}, r.Namespaces...) {
		for _, a := range policy.Actions {
			if a.WorkspaceOnly && ns != "" {
				continue
			}
			r.Namespace, r.Action = ns, a.ID
			d, err := s.Engine.Decide(ctx, r)
			if err != nil {
				return nil, err
			}
			cell := &accessv1.EffectiveCell{Namespace: ns, Action: a.ID, Allowed: d.Allowed}
			for _, p := range d.Policies {
				cell.GrantIds = append(cell.GrantIds, strings.TrimPrefix(p, "grant-"))
			}
			cells = append(cells, cell)
		}
	}
	return cells, nil
}

// Check decides one request for a service (with the service token) or for the signed-in person about themselves.
func (s *Service) Check(ctx context.Context, req *connect.Request[accessv1.CheckRequest]) (
	*connect.Response[accessv1.CheckResponse], error) {
	m := req.Msg
	subject, email := m.GetUserId(), ""
	tok := identity.Bearer(req.Header())
	service := s.Cfg.ServiceToken != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(s.Cfg.ServiceToken)) == 1
	if !service {
		c, err := s.authenticate(ctx, req.Header())
		if err != nil {
			return nil, err
		}
		if subject != "" && subject != c.Subject {
			return nil, denied("only services may check for someone else")
		}
		subject, email = c.Subject, c.Email
	}
	if _, ok := policy.ActionByID(m.GetAction()); !ok {
		return nil, invalid("there is no action %q", m.GetAction())
	}
	out := &accessv1.CheckResponse{}
	err := s.DB.Tx(ctx, store.Bind{Tenant: m.GetTenant(), User: subject}, func(tx store.Tx) error {
		if email == "" {
			users, err := tx.Users(ctx, []string{subject})
			if err != nil {
				return err
			}
			email = users[subject].Email
		}
		d, err := s.decide(ctx, tx, subject, email, m.GetTenant(), m.GetNamespace(), m.GetAction())
		out.Allowed, out.PolicyIds, out.Engine = d.Allowed, d.Policies, d.Engine
		return err
	})
	return connect.NewResponse(out), s.internal(err)
}
