// Rows of the access schema and the queries that read and write them inside a bound transaction.

package pg

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/gstamatakis95/argus-platform/internal/access/store"
)

// one maps no rows to ErrNotFound.
func one(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return store.ErrNotFound
	}
	return err
}

// list reads every row of a query into a T, whose fields are given in the order of the columns.
func list[T any](ctx context.Context, tx pgx.Tx, fields func(*T) []any, sql string, args ...any) ([]T, error) {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (T, error) {
		var out T
		err := row.Scan(fields(&out)...)
		return out, err
	})
}

// UpsertUser records a sign-in.
func (t *tx) UpsertUser(ctx context.Context, u store.User) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO users (id, email, name, picture) VALUES ($1, $2, $3, $4)
		ON CONFLICT (id) DO UPDATE SET email = EXCLUDED.email, name = EXCLUDED.name, picture = EXCLUDED.picture,
		last_seen_at = now()`, u.ID, u.Email, u.Name, u.Picture)
	return err
}

// Users reads people by id.
func (t *tx) Users(ctx context.Context, ids []string) (map[string]store.User, error) {
	users, err := list(ctx, t.tx, func(u *store.User) []any {
		return []any{&u.ID, &u.Email, &u.Name, &u.Picture, &u.LastSeen}
	}, `SELECT id, email, name, picture, last_seen_at FROM users WHERE id = ANY($1)`, ids)
	out := make(map[string]store.User, len(users))
	for _, u := range users {
		out[u.ID] = u
	}
	return out, err
}

// MyWorkspaces lists the workspaces the bound person belongs to.
func (t *tx) MyWorkspaces(ctx context.Context, user string) ([]store.Workspace, error) {
	return list(ctx, t.tx, func(w *store.Workspace) []any {
		return []any{&w.Tenant, &w.Name, &w.MyRole, &w.CreatedAt, &w.Members}
	}, `SELECT w.tenant, w.name, m.role, w.created_at,
		(SELECT count(*) FROM members x WHERE x.tenant = w.tenant)
		FROM members m JOIN workspaces w USING (tenant) WHERE m.user_id = $1 ORDER BY lower(w.name)`, user)
}

// WorkspaceByID reads the bound workspace.
func (t *tx) WorkspaceByID(ctx context.Context, tenant string) (store.Workspace, error) {
	var w store.Workspace
	err := t.tx.QueryRow(ctx, `SELECT tenant, name, created_at, (SELECT count(*) FROM members m WHERE m.tenant = $1)
		FROM workspaces WHERE tenant = $1`, tenant).Scan(&w.Tenant, &w.Name, &w.CreatedAt, &w.Members)
	return w, one(err)
}

// WorkspaceExists reports whether a tenant key is taken, whoever owns it.
func (t *tx) WorkspaceExists(ctx context.Context, tenant string) (bool, error) {
	var n int
	err := t.tx.QueryRow(ctx, `SELECT count(*) FROM workspaces WHERE tenant = $1`, tenant).Scan(&n)
	return n > 0, err
}

// MembershipOf reads one person's role and teams in the bound workspace.
func (t *tx) MembershipOf(ctx context.Context, tenant, user string) (string, []string, error) {
	var role string
	err := t.tx.QueryRow(ctx, `SELECT role FROM members WHERE tenant = $1 AND user_id = $2`, tenant, user).Scan(&role)
	if err != nil {
		return "", nil, one(err)
	}
	var teams []string
	err = t.tx.QueryRow(ctx, `SELECT coalesce(array_agg(team_id ORDER BY team_id), '{}') FROM team_members
		WHERE tenant = $1 AND user_id = $2`, tenant, user).Scan(&teams)
	return role, teams, err
}

// Members lists the bound workspace's people.
func (t *tx) Members(ctx context.Context, tenant string) ([]store.Member, error) {
	return list(ctx, t.tx, func(m *store.Member) []any {
		return []any{&m.User.ID, &m.User.Email, &m.User.Name, &m.User.Picture, &m.User.LastSeen, &m.Role, &m.JoinedAt,
			&m.InvitedBy, &m.Teams}
	}, `SELECT u.id, u.email, u.name, u.picture, u.last_seen_at, m.role, m.joined_at,
		m.invited_by, coalesce((SELECT array_agg(t.team_id ORDER BY t.team_id) FROM team_members t
		WHERE t.tenant = m.tenant AND t.user_id = m.user_id), '{}')
		FROM members m JOIN users u ON u.id = m.user_id WHERE m.tenant = $1 ORDER BY lower(u.name), u.email`, tenant)
}

// Teams lists the bound workspace's teams with their members.
func (t *tx) Teams(ctx context.Context, tenant string) ([]store.Team, error) {
	return list(ctx, t.tx, func(t *store.Team) []any {
		return []any{&t.ID, &t.Name, &t.Description, &t.CreatedAt, &t.Members}
	}, `SELECT t.id, t.name, t.description, t.created_at,
		coalesce((SELECT array_agg(m.user_id ORDER BY m.user_id) FROM team_members m
		WHERE m.tenant = t.tenant AND m.team_id = t.id), '{}')
		FROM teams t WHERE t.tenant = $1 ORDER BY lower(t.name)`, tenant)
}

// Namespaces lists the bound workspace's namespaces.
func (t *tx) Namespaces(ctx context.Context, tenant string) ([]store.Namespace, error) {
	return list(ctx, t.tx, func(n *store.Namespace) []any {
		return []any{&n.Name, &n.Description, &n.CreatedAt}
	}, `SELECT name, description, created_at FROM namespaces WHERE tenant = $1
		ORDER BY name`, tenant)
}

// Roles lists the bound workspace's custom roles.
func (t *tx) Roles(ctx context.Context, tenant string) ([]store.Role, error) {
	return list(ctx, t.tx, func(r *store.Role) []any {
		return []any{&r.ID, &r.Name, &r.Description, &r.Actions}
	}, `SELECT id, name, description, actions FROM roles WHERE tenant = $1
		ORDER BY lower(name)`, tenant)
}

// RoleUsage counts the grants and pending invites per role of the bound workspace.
func (t *tx) RoleUsage(ctx context.Context, tenant string) (map[string]int, error) {
	rows, err := t.tx.Query(ctx, `SELECT role, count(*) FROM (
		SELECT role FROM grants WHERE tenant = $1
		UNION ALL SELECT role FROM invites WHERE tenant = $1 AND state = 'pending'
		UNION ALL SELECT g->>'role' FROM invites, jsonb_array_elements(grants) g WHERE tenant = $1 AND state = 'pending'
		) x GROUP BY role`, tenant)
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	var role string
	var n int
	_, err = pgx.ForEachRow(rows, []any{&role, &n}, func() error {
		out[role] = n
		return nil
	})
	return out, err
}

// Grants lists the bound workspace's grants.
func (t *tx) Grants(ctx context.Context, tenant string) ([]store.Grant, error) {
	return list(ctx, t.tx, func(g *store.Grant) []any {
		return []any{&g.ID, &g.SubjectKind, &g.SubjectID, &g.Role, &g.Namespace, &g.Cedar, &g.CreatedBy, &g.CreatedAt}
	}, `SELECT id, subject_kind, subject_id, role, namespace, cedar, created_by, created_at
		FROM grants WHERE tenant = $1 ORDER BY namespace, subject_kind, subject_id`, tenant)
}

// Synced reports whether every policy change of the tenant has reached Verified Permissions.
func (t *tx) Synced(ctx context.Context, tenant string) (bool, error) {
	var n int
	err := t.tx.QueryRow(ctx, `SELECT count(*) FROM policy_outbox WHERE tenant = $1`, tenant).Scan(&n)
	return n == 0, err
}

// Audit appends one event.
func (t *tx) Audit(ctx context.Context, tenant string, e store.AuditEvent) error {
	if len(e.Details) == 0 {
		e.Details = json.RawMessage("{}")
	}
	_, err := t.tx.Exec(ctx, `INSERT INTO audit (tenant, actor_id, action, target_kind, target_id, summary, details)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, tenant, e.ActorID, e.Action, e.TargetKind, e.TargetID, e.Summary,
		e.Details)
	return err
}

// AuditPage reads up to limit events older than before (0: the newest), filtered by action prefix and actor.
func (t *tx) AuditPage(ctx context.Context, tenant string, before int64, limit int, prefix, actor string) (
	[]store.AuditEvent, error) {
	return list(ctx, t.tx, func(e *store.AuditEvent) []any {
		return []any{&e.ID, &e.At, &e.ActorID, &e.Action, &e.TargetKind, &e.TargetID, &e.Summary, &e.Details}
	}, `SELECT id, at, actor_id, action, target_kind, target_id, summary, details
		FROM audit WHERE tenant = $1 AND ($2 = 0 OR id < $2) AND action LIKE $3 || '%' AND ($4 = '' OR actor_id = $4)
		ORDER BY id DESC LIMIT $5`, tenant, before, prefix, actor, limit)
}
