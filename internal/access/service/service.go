// Package service implements argus.access.v1.AccessService: who is signed in, the workspaces they are in, the
// people, teams, roles and grants of a workspace, invites, the audit log, and Check. Every change and its audit
// event are one transaction, and every workspace call is authorised with the same Cedar engine Check uses.
package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"

	"github.com/gstamatakis95/argus-platform/gen/go/argus/access/v1/accessv1connect"
	"github.com/gstamatakis95/argus-platform/internal/access/authz"
	"github.com/gstamatakis95/argus-platform/internal/access/identity"
	"github.com/gstamatakis95/argus-platform/internal/access/policy"
	"github.com/gstamatakis95/argus-platform/internal/access/store"
)

// Config holds the service's policy settings.
type Config struct {
	BootstrapOwners []string
	Creators        []string
	ServiceToken    string
}

// Service is the access domain.
type Service struct {
	DB       store.Store
	Verifier *identity.Verifier
	Engine   authz.Engine
	Cfg      Config
	Log      *slog.Logger
}

// caller is the signed-in person of a call.
type caller struct {
	identity.Person
}

// bind is the transaction binding of a caller in a tenant.
func (c caller) bind(tenant string) store.Bind {
	b := store.Bind{Tenant: tenant, User: c.Subject}
	if c.EmailVerified {
		b.Email = c.Email
	}
	return b
}

// authenticate verifies the bearer token of a call and records the sign-in.
func (s *Service) authenticate(ctx context.Context, h http.Header) (caller, error) {
	raw := identity.Bearer(h)
	if raw == "" {
		return caller{}, connect.NewError(connect.CodeUnauthenticated, errors.New("sign in first"))
	}
	p, err := s.Verifier.Verify(ctx, raw)
	if err != nil {
		return caller{}, connect.NewError(connect.CodeUnauthenticated, err)
	}
	c := caller{p}
	err = s.DB.Tx(ctx, c.bind(""), func(tx store.Tx) error {
		return tx.UpsertUser(ctx, store.User{ID: p.Subject, Email: p.Email, Name: p.Name, Picture: p.Picture})
	})
	return c, s.internal(err)
}

// request gathers what an engine needs to decide whether the caller may act on a scope of the bound tenant. A namespace
// nobody registered here, such as a copy made in the workbench, is in the workspace all the same: rights on the whole
// workspace cover it.
func (s *Service) request(ctx context.Context, tx store.Tx, subject, email, tenant, ns, action string) (
	authz.Request, bool, error) {
	r := authz.Request{Tenant: tenant, Namespace: ns, Subject: subject, Email: email, Action: action}
	_, teams, err := tx.MembershipOf(ctx, tenant, subject)
	if errors.Is(err, store.ErrNotFound) {
		return r, false, nil
	}
	if err != nil {
		return r, false, err
	}
	r.Teams = teams
	nss, err := tx.Namespaces(ctx, tenant)
	if err != nil {
		return r, false, err
	}
	for _, n := range nss {
		r.Namespaces = append(r.Namespaces, n.Name)
	}
	if ns != "" && !slices.Contains(r.Namespaces, ns) {
		r.Namespaces = append(r.Namespaces, ns)
	}
	grants, err := tx.Grants(ctx, tenant)
	if err != nil {
		return r, false, err
	}
	for _, g := range grants {
		r.Policies = append(r.Policies, policy.Compiled{ID: policy.ForGrant(g.ID), Cedar: g.Cedar})
	}
	r.Synced, err = tx.Synced(ctx, tenant)
	return r, true, err
}

// decide answers one request inside a transaction bound to the tenant.
func (s *Service) decide(ctx context.Context, tx store.Tx, subject, email, tenant, ns, action string) (
	policy.Decision, error) {
	r, member, err := s.request(ctx, tx, subject, email, tenant, ns, action)
	if err != nil || !member {
		return policy.Decision{}, err
	}
	return s.Engine.Decide(ctx, r)
}

// require fails with permission_denied unless the caller may do action on the scope.
func (s *Service) require(ctx context.Context, tx store.Tx, c caller, tenant, ns, action string) error {
	d, err := s.decide(ctx, tx, c.Subject, c.Email, tenant, ns, action)
	if err != nil {
		return err
	}
	if !d.Allowed {
		a, _ := policy.ActionByID(action)
		return connect.NewError(connect.CodePermissionDenied, fmt.Errorf("you need the permission %q here", a.Label))
	}
	return nil
}

// inTenant runs fn bound to tenant after checking the caller may do action on the whole workspace.
func (s *Service) inTenant(ctx context.Context, c caller, tenant, action string, fn func(store.Tx) error) error {
	if tenant == "" {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("tenant is required"))
	}
	err := s.DB.Tx(ctx, c.bind(tenant), func(tx store.Tx) error {
		if err := s.require(ctx, tx, c, tenant, "", action); err != nil {
			return err
		}
		return fn(tx)
	})
	return s.internal(err)
}

// internal maps storage errors to Connect codes and keeps their details out of responses.
func (s *Service) internal(err error) error {
	var ce *connect.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ce):
		return err
	case errors.Is(err, store.ErrNotFound):
		return connect.NewError(connect.CodeNotFound, errors.New("not found"))
	case errors.Is(err, store.ErrExists):
		return connect.NewError(connect.CodeAlreadyExists, errors.New("that already exists"))
	case errors.Is(err, store.ErrNotAllowed):
		return connect.NewError(connect.CodeInvalidArgument, errors.New("that value is not allowed"))
	}
	s.logger().Error("access call failed", "err", err)
	return connect.NewError(connect.CodeInternal, errors.New("internal error"))
}

// logger is the configured logger or the default.
func (s *Service) logger() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// invalid is an invalid_argument error.
func invalid(format string, args ...any) error {
	return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf(format, args...))
}

// denied is a permission_denied error.
func denied(format string, args ...any) error {
	return connect.NewError(connect.CodePermissionDenied, fmt.Errorf(format, args...))
}

// precondition is a failed_precondition error.
func precondition(format string, args ...any) error {
	return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf(format, args...))
}

// matches reports whether an address is in a list of addresses, "@domain" entries or "*".
func matches(list []string, email string) bool {
	email = strings.ToLower(email)
	return slices.ContainsFunc(list, func(e string) bool {
		e = strings.ToLower(strings.TrimSpace(e))
		return e == "*" || e == email || (strings.HasPrefix(e, "@") && strings.HasSuffix(email, e))
	})
}

// now is the current time, a seam for tests.
var now = time.Now

// The service is the whole Connect handler.
var _ accessv1connect.AccessServiceHandler = (*Service)(nil)
