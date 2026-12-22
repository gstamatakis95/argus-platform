// Tests of the access service on Postgres through its Connect handler: the invite life cycle, the rules that stop
// escalation and orphaned workspaces, the tenancy wall, team and namespace grants, custom roles and Check.

package service

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	accessv1 "github.com/gstamatakis95/argus-platform/gen/go/argus/access/v1"
	"github.com/gstamatakis95/argus-platform/gen/go/argus/access/v1/accessv1connect"
	"github.com/gstamatakis95/argus-platform/internal/access/authz"
	"github.com/gstamatakis95/argus-platform/internal/access/identity"
	"github.com/gstamatakis95/argus-platform/internal/access/store"
)

// harness is a service on a fresh schema with a stub issuer to sign people in.
type harness struct {
	t      *testing.T
	stub   *identity.Stub
	client accessv1connect.AccessServiceClient
	db     *store.DB
}

// newHarness starts the service, skipping without ARGUS_TEST_DATABASE_URL.
func newHarness(t *testing.T) *harness {
	t.Helper()
	url := os.Getenv("ARGUS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("ARGUS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	schema := fmt.Sprintf("t_%x", rand.Uint64())
	db, err := store.Open(ctx, url, schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		db.Close()
	})
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	stub, err := identity.NewStub("http://stub.test")
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{DB: db, Engine: authz.Including{Engine: authz.Local{}},
		Cfg:      Config{Creators: []string{"*"}, ServiceToken: "svc-token"},
		Verifier: &identity.Verifier{Issuer: stub.Issuer, ClientID: "test", Source: stub}}
	mux := http.NewServeMux()
	mux.Handle(accessv1connect.NewAccessServiceHandler(svc))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &harness{t: t, stub: stub, db: db, client: accessv1connect.NewAccessServiceClient(srv.Client(), srv.URL)}
}

// as returns a request signed in as an address.
func as[T any](h *harness, email string, msg *T) *connect.Request[T] {
	h.t.Helper()
	tok, err := h.stub.Sign(email, "", "test", time.Hour)
	if err != nil {
		h.t.Fatal(err)
	}
	r := connect.NewRequest(msg)
	r.Header().Set("Authorization", "Bearer "+tok)
	return r
}

// must returns v, and panics (failing the test) on an error.
func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// code fails unless err carries the Connect code want.
func code(t *testing.T, err error, want connect.Code) {
	t.Helper()
	if connect.CodeOf(err) != want {
		t.Fatalf("got %v, want %v", err, want)
	}
}

// userID signs in an address and returns its subject.
func (h *harness) userID(email string) string {
	ctx := context.Background()
	me := must(h.client.Me(ctx, as(h, email, &accessv1.MeRequest{})))
	return me.Msg.GetUser().GetId()
}

// workspace creates acme owned by owner@example.org with a team and a second namespace.
func (h *harness) workspace() {
	ctx := context.Background()
	must(h.client.CreateWorkspace(ctx, as(h, "owner@example.org", &accessv1.CreateWorkspaceRequest{Name: "Acme"})))
	must(h.client.CreateTeam(ctx, as(h, "owner@example.org", &accessv1.CreateTeamRequest{Tenant: "acme",
		Name: "Sales"})))
	must(h.client.CreateNamespace(ctx, as(h, "owner@example.org", &accessv1.CreateNamespaceRequest{
		Tenant: "acme", Name: "calls"})))
}

// join invites an address with a role and accepts as them.
func (h *harness) join(email, role string, teams ...string) string {
	ctx := context.Background()
	in := must(h.client.CreateInvite(ctx, as(h, "owner@example.org", &accessv1.CreateInviteRequest{
		Tenant: "acme", Email: email, Role: role, TeamIds: teams})))
	must(h.client.AcceptInvite(ctx, as(h, email, &accessv1.InviteRef{Tenant: "acme", Id: in.Msg.GetId()})))
	return h.userID(email)
}

// TestInviteLifeCycle covers pending, accepted, rejected, revoked and expired.
func TestInviteLifeCycle(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.workspace()
	inv := must(h.client.CreateInvite(ctx, as(h, "owner@example.org", &accessv1.CreateInviteRequest{
		Tenant: "acme", Email: "Ann@Example.org", Role: "reviewer", TeamIds: []string{"sales"},
		Grants: []*accessv1.NamespaceGrant{{Namespace: "calls", Role: "editor"}}})))
	if inv.Msg.GetEmail() != "ann@example.org" || inv.Msg.GetTeamNames()[0] != "Sales" {
		t.Fatalf("invite not normalised: %v", inv.Msg)
	}
	_, err := h.client.CreateInvite(ctx, as(h, "owner@example.org", &accessv1.CreateInviteRequest{Tenant: "acme",
		Email: "ann@example.org", Role: "viewer"}))
	code(t, err, connect.CodeAlreadyExists)
	mine := must(h.client.ListMyInvites(ctx, as(h, "ann@example.org", &accessv1.ListMyInvitesRequest{})))
	if len(mine.Msg.GetInvites()) != 1 || mine.Msg.GetInvites()[0].GetWorkspaceName() != "Acme" {
		t.Fatalf("inbox: %v", mine.Msg)
	}
	_, err = h.client.AcceptInvite(ctx, as(h, "bob@example.org", &accessv1.InviteRef{Tenant: "acme",
		Id: inv.Msg.GetId()}))
	code(t, err, connect.CodeNotFound)
	must(h.client.AcceptInvite(ctx, as(h, "ann@example.org", &accessv1.InviteRef{Tenant: "acme",
		Id: inv.Msg.GetId()})))
	ann := h.userID("ann@example.org")
	check := func(ns, action string) bool {
		r := connect.NewRequest(&accessv1.CheckRequest{UserId: ann, Tenant: "acme", Namespace: ns, Action: action})
		r.Header().Set("Authorization", "Bearer svc-token")
		return must(h.client.Check(ctx, r)).Msg.GetAllowed()
	}
	if !check("calls", "ontology.edit") || check("default", "ontology.edit") || !check("default", "review.decide") {
		t.Fatal("accepted invite did not give its role and namespace grant")
	}
	_, err = h.client.AcceptInvite(ctx, as(h, "ann@example.org", &accessv1.InviteRef{Tenant: "acme",
		Id: inv.Msg.GetId()}))
	code(t, err, connect.CodeFailedPrecondition)

	rej := must(h.client.CreateInvite(ctx, as(h, "owner@example.org", &accessv1.CreateInviteRequest{
		Tenant: "acme", Email: "rae@example.org", Role: "viewer"})))
	got := must(h.client.RejectInvite(ctx, as(h, "rae@example.org", &accessv1.InviteRef{Tenant: "acme",
		Id: rej.Msg.GetId()})))
	if got.Msg.GetState() != accessv1.InviteState_INVITE_STATE_REJECTED {
		t.Fatalf("state %v", got.Msg.GetState())
	}
	rev := must(h.client.CreateInvite(ctx, as(h, "owner@example.org", &accessv1.CreateInviteRequest{
		Tenant: "acme", Email: "rex@example.org", Role: "viewer"})))
	must(h.client.RevokeInvite(ctx, as(h, "owner@example.org", &accessv1.InviteRef{Tenant: "acme",
		Id: rev.Msg.GetId()})))
	_, err = h.client.AcceptInvite(ctx, as(h, "rex@example.org", &accessv1.InviteRef{Tenant: "acme",
		Id: rev.Msg.GetId()}))
	code(t, err, connect.CodeFailedPrecondition)

	exp := must(h.client.CreateInvite(ctx, as(h, "owner@example.org", &accessv1.CreateInviteRequest{
		Tenant: "acme", Email: "eve@example.org", Role: "viewer", ExpiresInDays: 1})))
	_, err = h.db.Pool.Exec(ctx, `SELECT set_config('argus.tenant', 'acme', false);
		UPDATE invites SET expires_at = now() - interval '1 minute' WHERE id = '`+exp.Msg.GetId()+`'`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.client.AcceptInvite(ctx, as(h, "eve@example.org", &accessv1.InviteRef{Tenant: "acme",
		Id: exp.Msg.GetId()}))
	code(t, err, connect.CodeFailedPrecondition)
	must(h.client.CreateInvite(ctx, as(h, "owner@example.org", &accessv1.CreateInviteRequest{
		Tenant: "acme", Email: "eve@example.org", Role: "viewer"})))
	audit := must(h.client.ListAudit(ctx, as(h, "owner@example.org", &accessv1.ListAuditRequest{Tenant: "acme",
		ActionPrefix: "invite."})))
	seen := map[string]bool{}
	for _, e := range audit.Msg.GetEvents() {
		seen[e.GetAction()] = true
	}
	for _, a := range []string{"invite.created", "invite.accepted", "invite.rejected", "invite.revoked"} {
		if !seen[a] {
			t.Errorf("audit lacks %s", a)
		}
	}
}

// TestNoEscalationAndOwnersStay covers giving more than you have and losing the last owner.
func TestNoEscalationAndOwnersStay(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.workspace()
	adminID := h.join("adm@example.org", "admin")
	viewerID := h.join("vic@example.org", "viewer")
	_, err := h.client.SetMemberRole(ctx, as(h, "adm@example.org", &accessv1.SetMemberRoleRequest{Tenant: "acme",
		UserId: viewerID, Role: "owner"}))
	code(t, err, connect.CodePermissionDenied)
	_, err = h.client.CreateInvite(ctx, as(h, "vic@example.org", &accessv1.CreateInviteRequest{Tenant: "acme",
		Email: "x@example.org", Role: "viewer"}))
	code(t, err, connect.CodePermissionDenied)
	owner := h.userID("owner@example.org")
	_, err = h.client.RemoveMember(ctx, as(h, "adm@example.org", &accessv1.RemoveMemberRequest{Tenant: "acme",
		UserId: owner}))
	code(t, err, connect.CodePermissionDenied)
	_, err = h.client.SetMemberRole(ctx, as(h, "owner@example.org", &accessv1.SetMemberRoleRequest{Tenant: "acme",
		UserId: owner, Role: "admin"}))
	code(t, err, connect.CodeFailedPrecondition)
	must(h.client.SetMemberRole(ctx, as(h, "adm@example.org", &accessv1.SetMemberRoleRequest{Tenant: "acme",
		UserId: viewerID, Role: "editor"})))
	must(h.client.RemoveMember(ctx, as(h, "vic@example.org", &accessv1.RemoveMemberRequest{Tenant: "acme",
		UserId: viewerID})))
	_, err = h.client.ListMembers(ctx, as(h, "vic@example.org", &accessv1.ListMembersRequest{Tenant: "acme"}))
	code(t, err, connect.CodePermissionDenied)
	_ = adminID
}

// TestTenancyWall checks that a member of one workspace sees nothing of another, even in Postgres.
func TestTenancyWall(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.workspace()
	must(h.client.CreateWorkspace(ctx, as(h, "other@example.org", &accessv1.CreateWorkspaceRequest{
		Name: "Globex"})))
	_, err := h.client.ListMembers(ctx, as(h, "other@example.org", &accessv1.ListMembersRequest{Tenant: "acme"}))
	code(t, err, connect.CodePermissionDenied)
	other := h.userID("other@example.org")
	var n int
	err = h.db.Tx(ctx, store.Bind{Tenant: "globex", User: other}, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM teams) + (SELECT count(*) FROM grants
			WHERE tenant = 'acme') + (SELECT count(*) FROM workspaces WHERE tenant = 'acme')`).Scan(&n)
	})
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("row-level security let %d rows of acme through", n)
	}
	me := must(h.client.Me(ctx, as(h, "other@example.org", &accessv1.MeRequest{})))
	if len(me.Msg.GetWorkspaces()) != 1 || me.Msg.GetWorkspaces()[0].GetId() != "globex" {
		t.Fatalf("workspaces: %v", me.Msg.GetWorkspaces())
	}
}

// TestTeamGrantsAndCustomRoles covers a team's namespace grant, a custom role, its recompile and Effective.
func TestTeamGrantsAndCustomRoles(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.workspace()
	sam := h.join("sam@example.org", "viewer", "sales")
	must(h.client.Grant(ctx, as(h, "owner@example.org", &accessv1.GrantRequest{Tenant: "acme",
		Subject: &accessv1.Subject{Kind: "team", Id: "sales"}, Role: "editor", Namespace: "calls"})))
	role := must(h.client.CreateRole(ctx, as(h, "owner@example.org", &accessv1.CreateRoleRequest{Tenant: "acme",
		Name: "Uploader", Actions: []string{"workspace.read", "sources.upload"}})))
	must(h.client.Grant(ctx, as(h, "owner@example.org", &accessv1.GrantRequest{Tenant: "acme",
		Subject: &accessv1.Subject{Kind: "user", Id: sam}, Role: role.Msg.GetId(), Namespace: "default"})))
	allowed := func() map[string]bool {
		eff := must(h.client.Effective(ctx, as(h, "owner@example.org", &accessv1.EffectiveRequest{
			Tenant: "acme", UserId: sam})))
		out := map[string]bool{}
		for _, c := range eff.Msg.GetCells() {
			out[c.GetNamespace()+"|"+c.GetAction()] = c.GetAllowed()
		}
		return out
	}
	a := allowed()
	if !a["calls|ontology.edit"] || a["default|ontology.edit"] || !a["default|sources.upload"] {
		t.Fatalf("effective: %v", a)
	}
	must(h.client.UpdateRole(ctx, as(h, "owner@example.org", &accessv1.UpdateRoleRequest{Tenant: "acme",
		Id: role.Msg.GetId(), Name: "Uploader", Actions: []string{"workspace.read", "sources.delete"}})))
	a = allowed()
	if a["default|sources.upload"] || !a["default|sources.delete"] {
		t.Fatalf("role change not recompiled: %v", a)
	}
	_, err := h.client.DeleteRole(ctx, as(h, "owner@example.org", &accessv1.DeleteRoleRequest{Tenant: "acme",
		Id: role.Msg.GetId()}))
	code(t, err, connect.CodeFailedPrecondition)
	must(h.client.DeleteTeam(ctx, as(h, "owner@example.org", &accessv1.DeleteTeamRequest{Tenant: "acme",
		Id: "sales"})))
	if allowed()["calls|ontology.edit"] {
		t.Fatal("deleting the team kept its grant")
	}
}

// TestCheckNeedsServiceToken refuses a person checking for someone else.
func TestCheckNeedsServiceToken(t *testing.T) {
	h := newHarness(t)
	h.workspace()
	owner := h.userID("owner@example.org")
	_, err := h.client.Check(context.Background(), as(h, "nobody@example.org", &accessv1.CheckRequest{
		UserId: owner, Tenant: "acme", Action: "ontology.read"}))
	code(t, err, connect.CodePermissionDenied)
	_, err = h.client.Me(context.Background(), connect.NewRequest(&accessv1.MeRequest{}))
	if !errors.Is(err, err) || connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("anonymous Me: %v", err)
	}
}
