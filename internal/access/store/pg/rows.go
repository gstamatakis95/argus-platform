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

// UpsertUser records a sign-in.
func (t *tx) UpsertUser(ctx context.Context, u store.User) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO users (id, email, name, picture) VALUES ($1, $2, $3, $4)
		ON CONFLICT (id) DO UPDATE SET email = EXCLUDED.email, name = EXCLUDED.name, picture = EXCLUDED.picture,
		last_seen_at = now()`, u.ID, u.Email, u.Name, u.Picture)
	return err
}

// Users reads people by id.
func (t *tx) Users(ctx context.Context, ids []string) (map[string]store.User, error) {
	rows, err := t.tx.Query(ctx, `SELECT id, email, name, picture, last_seen_at FROM users WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	out := map[string]store.User{}
	for rows.Next() {
		var u store.User
		if err := rows.Scan(&u.ID, &u.Email, &u.Name, &u.Picture, &u.LastSeen); err != nil {
			return nil, err
		}
		out[u.ID] = u
	}
	return out, rows.Err()
}

// MyWorkspaces lists the workspaces the bound person belongs to.
func (t *tx) MyWorkspaces(ctx context.Context, user string) ([]store.Workspace, error) {
	rows, err := t.tx.Query(ctx, `SELECT w.tenant, w.name, m.role, w.created_at,
		(SELECT count(*) FROM members x WHERE x.tenant = w.tenant)
		FROM members m JOIN workspaces w USING (tenant) WHERE m.user_id = $1 ORDER BY lower(w.name)`, user)
	if err != nil {
		return nil, err
	}
	var out []store.Workspace
	for rows.Next() {
		var w store.Workspace
		if err := rows.Scan(&w.Tenant, &w.Name, &w.MyRole, &w.CreatedAt, &w.Members); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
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
	rows, err := t.tx.Query(ctx, `SELECT u.id, u.email, u.name, u.picture, u.last_seen_at, m.role, m.joined_at,
		m.invited_by, coalesce((SELECT array_agg(t.team_id ORDER BY t.team_id) FROM team_members t
		WHERE t.tenant = m.tenant AND t.user_id = m.user_id), '{}')
		FROM members m JOIN users u ON u.id = m.user_id WHERE m.tenant = $1 ORDER BY lower(u.name), u.email`, tenant)
	if err != nil {
		return nil, err
	}
	var out []store.Member
	for rows.Next() {
		var m store.Member
		err := rows.Scan(&m.User.ID, &m.User.Email, &m.User.Name, &m.User.Picture, &m.User.LastSeen, &m.Role,
			&m.JoinedAt, &m.InvitedBy, &m.Teams)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Teams lists the bound workspace's teams with their members.
func (t *tx) Teams(ctx context.Context, tenant string) ([]store.Team, error) {
	rows, err := t.tx.Query(ctx, `SELECT t.id, t.name, t.description, t.created_at,
		coalesce((SELECT array_agg(m.user_id ORDER BY m.user_id) FROM team_members m
		WHERE m.tenant = t.tenant AND m.team_id = t.id), '{}')
		FROM teams t WHERE t.tenant = $1 ORDER BY lower(t.name)`, tenant)
	if err != nil {
		return nil, err
	}
	var out []store.Team
	for rows.Next() {
		var t store.Team
		if err := rows.Scan(&t.ID, &t.Name, &t.Description, &t.CreatedAt, &t.Members); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Namespaces lists the bound workspace's namespaces.
func (t *tx) Namespaces(ctx context.Context, tenant string) ([]store.Namespace, error) {
	rows, err := t.tx.Query(ctx, `SELECT name, description, created_at FROM namespaces WHERE tenant = $1
		ORDER BY name`, tenant)
	if err != nil {
		return nil, err
	}
	var out []store.Namespace
	for rows.Next() {
		var n store.Namespace
		if err := rows.Scan(&n.Name, &n.Description, &n.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// Roles lists the bound workspace's custom roles.
func (t *tx) Roles(ctx context.Context, tenant string) ([]store.Role, error) {
	rows, err := t.tx.Query(ctx, `SELECT id, name, description, actions FROM roles WHERE tenant = $1
		ORDER BY lower(name)`, tenant)
	if err != nil {
		return nil, err
	}
	var out []store.Role
	for rows.Next() {
		var r store.Role
		if err := rows.Scan(&r.ID, &r.Name, &r.Description, &r.Actions); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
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
	for rows.Next() {
		var r string
		var n int
		if err := rows.Scan(&r, &n); err != nil {
			return nil, err
		}
		out[r] = n
	}
	return out, rows.Err()
}

// Grants lists the bound workspace's grants.
func (t *tx) Grants(ctx context.Context, tenant string) ([]store.Grant, error) {
	rows, err := t.tx.Query(ctx, `SELECT id, subject_kind, subject_id, role, namespace, cedar, created_by, created_at
		FROM grants WHERE tenant = $1 ORDER BY namespace, subject_kind, subject_id`, tenant)
	if err != nil {
		return nil, err
	}
	var out []store.Grant
	for rows.Next() {
		var g store.Grant
		err := rows.Scan(&g.ID, &g.SubjectKind, &g.SubjectID, &g.Role, &g.Namespace, &g.Cedar, &g.CreatedBy,
			&g.CreatedAt)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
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
	rows, err := t.tx.Query(ctx, `SELECT id, at, actor_id, action, target_kind, target_id, summary, details
		FROM audit WHERE tenant = $1 AND ($2 = 0 OR id < $2) AND action LIKE $3 || '%' AND ($4 = '' OR actor_id = $4)
		ORDER BY id DESC LIMIT $5`, tenant, before, prefix, actor, limit)
	if err != nil {
		return nil, err
	}
	var out []store.AuditEvent
	for rows.Next() {
		var e store.AuditEvent
		err := rows.Scan(&e.ID, &e.At, &e.ActorID, &e.Action, &e.TargetKind, &e.TargetID, &e.Summary, &e.Details)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
