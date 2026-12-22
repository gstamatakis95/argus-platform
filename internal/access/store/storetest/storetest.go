// Package storetest is the suite every adapter of the access store has to pass, and opens the adapters for the tests of
// what is built on them: always the one in memory, and Postgres when ARGUS_TEST_DATABASE_URL names a server.
package storetest

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/gstamatakis95/argus-platform/internal/access/store"
	"github.com/gstamatakis95/argus-platform/internal/access/store/mem"
	"github.com/gstamatakis95/argus-platform/internal/access/store/pg"
)

// Each runs a test on an empty store of every adapter.
func Each(t *testing.T, fn func(t *testing.T, db store.Store)) {
	t.Helper()
	t.Run("memory", func(t *testing.T) { fn(t, mem.New()) })
	t.Run("postgres", func(t *testing.T) { fn(t, postgres(t)) })
}

// postgres opens a migrated schema of its own, skipping without a test server.
func postgres(t *testing.T) store.Store {
	t.Helper()
	url := os.Getenv("ARGUS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("ARGUS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	schema := fmt.Sprintf("t_%x", rand.Uint64())
	db, err := pg.Open(ctx, url, schema)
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
	return db
}

// In runs fn in a transaction that must succeed.
func In(t *testing.T, db store.Store, b store.Bind, fn func(context.Context, store.Tx) error) {
	t.Helper()
	ctx := context.Background()
	if err := db.Tx(ctx, b, func(tx store.Tx) error { return fn(ctx, tx) }); err != nil {
		t.Fatal(err)
	}
}

// fails runs fn in a transaction that must fail with want.
func fails(t *testing.T, db store.Store, b store.Bind, want error, fn func(context.Context, store.Tx) error) {
	t.Helper()
	ctx := context.Background()
	if err := db.Tx(ctx, b, func(tx store.Tx) error { return fn(ctx, tx) }); !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
}

// Workspace makes a workspace whose owner is the user "ann".
func Workspace(t *testing.T, db store.Store, tenant string) {
	t.Helper()
	In(t, db, store.Bind{Tenant: tenant}, func(ctx context.Context, tx store.Tx) error {
		return errors.Join(tx.UpsertUser(ctx, store.User{ID: "ann", Email: "Ann@example.org", Name: "Ann"}),
			tx.CreateWorkspace(ctx, tenant, "The "+tenant, "ann"),
			tx.CreateNamespace(ctx, tenant, store.Namespace{Name: "default"}),
			tx.AddMember(ctx, tenant, "ann", "owner", ""))
	})
}

// Run checks an adapter that open gives empty.
func Run(t *testing.T, open func(t *testing.T) store.Store) {
	for name, fn := range map[string]func(*testing.T, store.Store){"undo": undo, "rules": rules, "teams": teams,
		"wall": wall, "grants": grants, "invites": invites, "audit": audit, "outbox": outbox} {
		t.Run(name, func(t *testing.T) { fn(t, open(t)) })
	}
}

// undo checks a failed transaction leaves nothing.
func undo(t *testing.T, db store.Store) {
	Workspace(t, db, "acme")
	b, oops := store.Bind{Tenant: "acme"}, errors.New("oops")
	fails(t, db, b, oops, func(ctx context.Context, tx store.Tx) error {
		_, err := tx.PutGrant(ctx, "acme", store.Grant{SubjectKind: "user", SubjectID: "ann", Cedar: "x"})
		return errors.Join(err, tx.RenameWorkspace(ctx, "acme", "Gone"), tx.SetMemberRole(ctx, "acme", "ann", "viewer"),
			tx.Audit(ctx, "acme", store.AuditEvent{Action: "a"}), oops)
	})
	In(t, db, b, func(ctx context.Context, tx store.Tx) error {
		w, err := tx.WorkspaceByID(ctx, "acme")
		role, _, err2 := tx.MembershipOf(ctx, "acme", "ann")
		gs, err3 := tx.Grants(ctx, "acme")
		evs, err4 := tx.AuditPage(ctx, "acme", 0, 10, "", "")
		ok, err5 := tx.Synced(ctx, "acme")
		if w.Name != "The acme" || w.Members != 1 || role != "owner" || len(gs) != 0 || len(evs) != 0 || !ok {
			t.Errorf("a failed transaction left %v %s %v %v synced %v", w, role, gs, evs, ok)
		}
		return errors.Join(err, err2, err3, err4, err5)
	})
}

// rules checks which writes are refused and how.
func rules(t *testing.T, db store.Store) {
	Workspace(t, db, "acme")
	b := store.Bind{Tenant: "acme"}
	In(t, db, b, func(ctx context.Context, tx store.Tx) error {
		return errors.Join(tx.CreateTeam(ctx, "acme", store.Team{ID: "sales", Name: "Sales"}),
			tx.CreateTeam(ctx, "acme", store.Team{ID: "ops", Name: "Ops"}),
			tx.CreateRole(ctx, "acme", store.Role{ID: "r1", Name: "Uploader", Actions: []string{"a", "b"}}))
	})
	for name, c := range map[string]struct {
		want error
		do   func(context.Context, store.Tx) error
	}{
		"workspace twice": {store.ErrExists, func(ctx context.Context, tx store.Tx) error {
			return tx.CreateWorkspace(ctx, "acme", "Again", "ann")
		}},
		"namespace twice": {store.ErrExists, func(ctx context.Context, tx store.Tx) error {
			return tx.CreateNamespace(ctx, "acme", store.Namespace{Name: "default"})
		}},
		"namespace key": {store.ErrNotAllowed, func(ctx context.Context, tx store.Tx) error {
			return tx.CreateNamespace(ctx, "acme", store.Namespace{Name: "Bad Key"})
		}},
		"member twice": {store.ErrExists, func(ctx context.Context, tx store.Tx) error {
			return tx.AddMember(ctx, "acme", "ann", "viewer", "")
		}},
		"unknown person": {store.ErrNotAllowed, func(ctx context.Context, tx store.Tx) error {
			return tx.AddMember(ctx, "acme", "nobody", "viewer", "")
		}},
		"role of a stranger": {store.ErrNotFound, func(ctx context.Context, tx store.Tx) error {
			return tx.SetMemberRole(ctx, "acme", "nobody", "viewer")
		}},
		"team name taken": {store.ErrExists, func(ctx context.Context, tx store.Tx) error {
			return tx.CreateTeam(ctx, "acme", store.Team{ID: "s2", Name: "SALES"})
		}},
		"rename to a taken name": {store.ErrExists, func(ctx context.Context, tx store.Tx) error {
			return tx.UpdateTeam(ctx, "acme", store.Team{ID: "ops", Name: "sales"})
		}},
		"team not there": {store.ErrNotFound, func(ctx context.Context, tx store.Tx) error {
			return tx.UpdateTeam(ctx, "acme", store.Team{ID: "none", Name: "None"})
		}},
		"delete no team": {store.ErrNotFound, func(ctx context.Context, tx store.Tx) error {
			return tx.DeleteTeam(ctx, "acme", "none")
		}},
		"stranger in a team": {store.ErrNotAllowed, func(ctx context.Context, tx store.Tx) error {
			return tx.AddToTeam(ctx, "acme", "sales", []string{"nobody"})
		}},
		"role name taken": {store.ErrExists, func(ctx context.Context, tx store.Tx) error {
			return tx.CreateRole(ctx, "acme", store.Role{ID: "r2", Name: "uploader", Actions: []string{}})
		}},
		"update no role": {store.ErrNotFound, func(ctx context.Context, tx store.Tx) error {
			return tx.UpdateRole(ctx, "acme", store.Role{ID: "r9", Name: "Nine", Actions: []string{}})
		}},
		"delete no role": {store.ErrNotFound, func(ctx context.Context, tx store.Tx) error {
			return tx.DeleteRole(ctx, "acme", "r9")
		}},
		"grant to a thing": {store.ErrNotAllowed, func(ctx context.Context, tx store.Tx) error {
			_, err := tx.PutGrant(ctx, "acme", store.Grant{SubjectKind: "thing", SubjectID: "x", Role: "viewer"})
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) { fails(t, db, b, c.want, c.do) })
	}
}

// teams checks who is in a team, also after they leave the workspace.
func teams(t *testing.T, db store.Store) {
	Workspace(t, db, "acme")
	b := store.Bind{Tenant: "acme"}
	In(t, db, b, func(ctx context.Context, tx store.Tx) error {
		return errors.Join(tx.UpsertUser(ctx, store.User{ID: "bob", Email: "bob@example.org", Name: "bob"}),
			tx.AddMember(ctx, "acme", "bob", "viewer", "ann"),
			tx.CreateTeam(ctx, "acme", store.Team{ID: "sales", Name: "Sales"}),
			tx.AddToTeam(ctx, "acme", "sales", nil),
			tx.AddToTeam(ctx, "acme", "sales", []string{"bob", "ann"}),
			tx.AddToTeam(ctx, "acme", "sales", []string{"bob"}))
	})
	in := func(want ...string) {
		t.Helper()
		In(t, db, b, func(ctx context.Context, tx store.Tx) error {
			ts, err := tx.Teams(ctx, "acme")
			if err != nil || len(ts) != 1 || !slices.Equal(ts[0].Members, want) {
				t.Errorf("teams %v, want members %v, err %v", ts, want, err)
			}
			return err
		})
	}
	in("ann", "bob")
	In(t, db, b, func(ctx context.Context, tx store.Tx) error {
		ms, err := tx.Members(ctx, "acme")
		if len(ms) != 2 || ms[0].User.Name != "Ann" ||
			!slices.Equal(ms[1].Teams, []string{"sales"}) || ms[1].InvitedBy != "ann" {
			t.Errorf("members %v", ms)
		}
		id, err2 := tx.MemberByEmail(ctx, "acme", "ann@example.org")
		n, err3 := tx.CountMembers(ctx, "acme", "owner")
		if id != "ann" || n != 1 {
			t.Errorf("member by address %q, owners %d", id, n)
		}
		return errors.Join(err, err2, err3, tx.RemoveMember(ctx, "acme", "bob"))
	})
	in("ann")
	In(t, db, b, func(ctx context.Context, tx store.Tx) error {
		return tx.RemoveFromTeam(ctx, "acme", "sales", []string{"ann", "nobody"})
	})
	in()
}

// wall checks a transaction bound to one tenant neither sees nor writes another's rows.
func wall(t *testing.T, db store.Store) {
	Workspace(t, db, "acme")
	Workspace(t, db, "globex")
	In(t, db, store.Bind{Tenant: "acme"}, func(ctx context.Context, tx store.Tx) error {
		return errors.Join(tx.UpsertUser(ctx, store.User{ID: "bob", Email: "bob@example.org"}),
			tx.CreateTeam(ctx, "acme", store.Team{ID: "sales", Name: "Sales"}))
	})
	b := store.Bind{Tenant: "globex", User: "bob"}
	In(t, db, b, func(ctx context.Context, tx store.Tx) error {
		ts, err := tx.Teams(ctx, "acme")
		ms, err2 := tx.Members(ctx, "acme")
		nss, err3 := tx.Namespaces(ctx, "acme")
		ws, err4 := tx.MyWorkspaces(ctx, "bob")
		if len(ts)+len(ms)+len(nss)+len(ws) != 0 {
			t.Errorf("rows of another tenant: %v %v %v %v", ts, ms, nss, ws)
		}
		if _, err := tx.WorkspaceByID(ctx, "acme"); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("another tenant's workspace: %v", err)
		}
		return errors.Join(err, err2, err3, err4)
	})
	fails(t, db, b, store.ErrNotFound, func(ctx context.Context, tx store.Tx) error {
		return tx.RenameWorkspace(ctx, "acme", "Taken over")
	})
	fails(t, db, b, store.ErrNotAllowed, func(ctx context.Context, tx store.Tx) error {
		return tx.AddMember(ctx, "acme", "bob", "owner", "")
	})
	In(t, db, store.Bind{User: "ann"}, func(ctx context.Context, tx store.Tx) error {
		ws, err := tx.MyWorkspaces(ctx, "ann")
		if len(ws) != 2 || ws[0].Tenant != "acme" || ws[0].MyRole != "owner" {
			t.Errorf("own workspaces %v", ws)
		}
		if err := tx.Enter(ctx, "acme"); err != nil {
			return err
		}
		ts, err2 := tx.Teams(ctx, "acme")
		if len(ts) != 1 {
			t.Errorf("teams after entering: %v", ts)
		}
		return errors.Join(err, err2)
	})
}

// grants checks a scope has one grant per subject and how grants are counted and deleted.
func grants(t *testing.T, db store.Store) {
	Workspace(t, db, "acme")
	b := store.Bind{Tenant: "acme"}
	g := store.Grant{SubjectKind: "user", SubjectID: "ann", Role: "viewer", Namespace: "default", Cedar: "one"}
	In(t, db, b, func(ctx context.Context, tx store.Tx) error {
		first, err := tx.PutGrant(ctx, "acme", g)
		g.Role, g.Cedar = "editor", "two"
		second, err2 := tx.PutGrant(ctx, "acme", g)
		whole, err3 := tx.PutGrant(ctx, "acme", store.Grant{SubjectKind: "user", SubjectID: "ann", Role: "owner",
			Cedar: "three"})
		if first.ID == "" || first.ID != second.ID || whole.ID == first.ID {
			t.Errorf("ids %q %q %q", first.ID, second.ID, whole.ID)
		}
		use, err4 := tx.RoleUsage(ctx, "acme")
		if use["viewer"] != 0 || use["editor"] != 1 || use["owner"] != 1 {
			t.Errorf("usage %v", use)
		}
		if err := errors.Join(err, err2, err3, err4, tx.DeleteNamespaceGrant(ctx, "acme", first.ID)); err != nil {
			return err
		}
		if ok, _ := tx.Synced(ctx, "acme"); ok {
			t.Error("synced with changes waiting")
		}
		g = whole
		return nil
	})
	fails(t, db, b, store.ErrNotFound, func(ctx context.Context, tx store.Tx) error {
		return tx.DeleteNamespaceGrant(ctx, "acme", g.ID)
	})
	In(t, db, b, func(ctx context.Context, tx store.Tx) error {
		err := tx.DeleteGrantsOf(ctx, "acme", "user", "ann")
		gs, err2 := tx.Grants(ctx, "acme")
		if len(gs) != 0 {
			t.Errorf("left %v", gs)
		}
		return errors.Join(err, err2)
	})
}

// invites checks who sees an invite, that an address has one pending, and how one runs out.
func invites(t *testing.T, db store.Store) {
	Workspace(t, db, "acme")
	b, eve := store.Bind{Tenant: "acme"}, "eve@example.org"
	add := func(id string, left time.Duration) func(context.Context, store.Tx) error {
		return func(ctx context.Context, tx store.Tx) error {
			return tx.InsertInvite(ctx, store.Invite{Tenant: "acme", ID: id, Email: eve, Role: "viewer",
				InvitedBy: "ann", Grants: []store.NamespaceGrant{{Namespace: "default", Role: "editor"}},
				CreatedAt: time.Now(), ExpiresAt: time.Now().Add(left)})
		}
	}
	In(t, db, b, add("i1", -time.Minute))
	fails(t, db, b, store.ErrExists, add("i2", time.Hour))
	In(t, db, b, func(ctx context.Context, tx store.Tx) error {
		in, err := tx.InviteByID(ctx, "acme", "i1")
		if in.State != "expired" || in.WorkspaceName != "The acme" || len(in.Grants) != 1 {
			t.Errorf("ran out: %v", in)
		}
		return errors.Join(err, tx.ExpirePending(ctx, "acme", eve), add("i2", time.Hour)(ctx, tx))
	})
	seen := func(b store.Bind, want int) {
		t.Helper()
		In(t, db, b, func(ctx context.Context, tx store.Tx) error {
			ins, err := tx.InboxInvites(ctx, eve)
			if len(ins) != want {
				t.Errorf("%v sees %d invites, want %d", b, len(ins), want)
			}
			return err
		})
	}
	seen(store.Bind{User: "eve", Email: eve}, 2)
	seen(store.Bind{User: "bob", Email: "bob@example.org"}, 0)
	In(t, db, b, func(ctx context.Context, tx store.Tx) error {
		use, err := tx.RoleUsage(ctx, "acme")
		if use["viewer"] != 1 || use["editor"] != 1 {
			t.Errorf("usage %v", use)
		}
		err2 := tx.DecideInvite(ctx, "acme", "i2", "revoked", "ann")
		ins, err3 := tx.SentInvites(ctx, "acme")
		if len(ins) != 2 || ins[0].ID != "i2" || ins[0].State != "revoked" ||
			ins[0].DecidedAt == nil || ins[0].DecidedBy != "ann" {
			t.Errorf("sent %v", ins)
		}
		return errors.Join(err, err2, err3)
	})
	fails(t, db, b, store.ErrNotFound, func(ctx context.Context, tx store.Tx) error {
		_, err := tx.InviteByID(ctx, "acme", "none")
		return err
	})
}

// audit checks the log is paged from the newest and filtered.
func audit(t *testing.T, db store.Store) {
	Workspace(t, db, "acme")
	In(t, db, store.Bind{Tenant: "acme"}, func(ctx context.Context, tx store.Tx) error {
		for _, a := range []string{"team.created", "role.created", "team.deleted"} {
			if err := tx.Audit(ctx, "acme", store.AuditEvent{ActorID: "ann", Action: a}); err != nil {
				return err
			}
		}
		page, err := tx.AuditPage(ctx, "acme", 0, 2, "", "")
		if len(page) != 2 || page[0].Action != "team.deleted" || string(page[0].Details) != "{}" {
			t.Fatalf("first page %v, err %v", page, err)
		}
		rest, err := tx.AuditPage(ctx, "acme", page[1].ID, 2, "", "")
		ts, err2 := tx.AuditPage(ctx, "acme", 0, 9, "team.", "ann")
		none, err3 := tx.AuditPage(ctx, "acme", 0, 9, "", "bob")
		if len(rest) != 1 || rest[0].Action != "team.created" || len(ts) != 2 || len(none) != 0 {
			t.Errorf("rest %v, teams %v, of bob %v", rest, ts, none)
		}
		return errors.Join(err, err2, err3)
	})
}

// pass takes the changes that are due, gives each to fn and must find want of them.
func pass(t *testing.T, db store.Store, want int, fn func(context.Context, store.Outbox, store.Change) error) {
	t.Helper()
	ctx, n := context.Background(), 0
	err := db.Outbox(ctx, func(o store.Outbox) error {
		cs, err := o.Due(ctx, 20)
		n = len(cs)
		for _, c := range cs {
			err = errors.Join(err, fn(ctx, o, c))
		}
		return err
	})
	if err != nil || n != want {
		t.Fatalf("%d due, want %d, err %v", n, want, err)
	}
}

// waits checks how many changes are in the outbox.
func waits(t *testing.T, db store.Store, want int) {
	t.Helper()
	if n, age, err := db.Waiting(context.Background()); n != want || age < 0 || err != nil {
		t.Fatalf("%d waiting for %f s, want %d, err %v", n, age, want, err)
	}
}

// outbox checks only the newest change of a grant is due and what applying and failing leave behind.
func outbox(t *testing.T, db store.Store) {
	Workspace(t, db, "acme")
	b := store.Bind{Tenant: "acme"}
	var id string
	In(t, db, b, func(ctx context.Context, tx store.Tx) error {
		g := store.Grant{SubjectKind: "user", SubjectID: "ann", Role: "owner", Cedar: "old"}
		_, err := tx.PutGrant(ctx, "acme", g)
		g.Cedar = "new"
		saved, err2 := tx.PutGrant(ctx, "acme", g)
		id = saved.ID
		return errors.Join(err, err2)
	})
	waits(t, db, 2)
	pass(t, db, 1, func(ctx context.Context, o store.Outbox, c store.Change) error {
		if c.Grant != id || c.Op != "put" || c.Cedar != "new" || c.Tenant != "acme" {
			t.Errorf("due %v", c)
		}
		return o.Applied(ctx, c, "p1")
	})
	In(t, db, b, func(ctx context.Context, tx store.Tx) error {
		if ok, err := tx.Synced(ctx, "acme"); !ok || err != nil {
			t.Errorf("synced %v, err %v", ok, err)
		}
		return tx.DeleteGrantsOf(ctx, "acme", "user", "ann")
	})
	fail := func(ctx context.Context, o store.Outbox, c store.Change) error {
		if p, err := o.PolicyOf(ctx, "acme", id); p != "p1" || c.Op != "delete" || err != nil {
			t.Errorf("policy %q of %v, err %v", p, c, err)
		}
		return o.Failed(ctx, c, time.Hour, "throttled")
	}
	pass(t, db, 1, fail)
	pass(t, db, 0, fail)
	waits(t, db, 1)
}
