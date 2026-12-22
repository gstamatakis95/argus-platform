// Rows of the access schema and the queries that read and write them inside a bound transaction.

package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// User is a person who has signed in at least once.
type User struct {
	ID, Email, Name, Picture string
	LastSeen                 time.Time
}

// Workspace is a tenant with the caller's role in it.
type Workspace struct {
	Tenant, Name, MyRole string
	Members              int
	CreatedAt            time.Time
}

// Member is a person in a workspace.
type Member struct {
	User      User
	Role      string
	Teams     []string
	JoinedAt  time.Time
	InvitedBy string
}

// Team is a group of members.
type Team struct {
	ID, Name, Description string
	Members               []string
	CreatedAt             time.Time
}

// Namespace is one knowledge graph of a workspace.
type Namespace struct {
	Name, Description string
	CreatedAt         time.Time
}

// Role is a custom role.
type Role struct {
	ID, Name, Description string
	Actions               []string
}

// Grant is a role on a scope with its compiled policy.
type Grant struct {
	ID, SubjectKind, SubjectID, Role, Namespace, Cedar, CreatedBy string
	CreatedAt                                                     time.Time
}

// NamespaceGrant is a role on a namespace an invite gives.
type NamespaceGrant struct {
	Namespace string `json:"namespace"`
	Role      string `json:"role"`
}

// Invite asks an address to join a workspace.
type Invite struct {
	Tenant, ID, Email, Role, Message, State, InvitedBy, DecidedBy, WorkspaceName string
	RoleName                                                                     string
	Teams, TeamNames                                                             []string
	Grants                                                                       []NamespaceGrant
	CreatedAt, ExpiresAt                                                         time.Time
	DecidedAt                                                                    *time.Time
}

// AuditEvent is one entry of the audit log.
type AuditEvent struct {
	ID                                             int64
	At                                             time.Time
	ActorID, Action, TargetKind, TargetID, Summary string
	Details                                        json.RawMessage
}

// one maps no rows to ErrNotFound.
func one(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// UpsertUser records a sign-in.
func UpsertUser(ctx context.Context, tx pgx.Tx, u User) error {
	_, err := tx.Exec(ctx, `INSERT INTO users (id, email, name, picture) VALUES ($1, $2, $3, $4)
		ON CONFLICT (id) DO UPDATE SET email = EXCLUDED.email, name = EXCLUDED.name, picture = EXCLUDED.picture,
		last_seen_at = now()`, u.ID, u.Email, u.Name, u.Picture)
	return err
}

// Users reads people by id.
func Users(ctx context.Context, tx pgx.Tx, ids []string) (map[string]User, error) {
	rows, err := tx.Query(ctx, `SELECT id, email, name, picture, last_seen_at FROM users WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	out := map[string]User{}
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Email, &u.Name, &u.Picture, &u.LastSeen); err != nil {
			return nil, err
		}
		out[u.ID] = u
	}
	return out, rows.Err()
}

// MyWorkspaces lists the workspaces the bound person belongs to.
func MyWorkspaces(ctx context.Context, tx pgx.Tx, user string) ([]Workspace, error) {
	rows, err := tx.Query(ctx, `SELECT w.tenant, w.name, m.role, w.created_at,
		(SELECT count(*) FROM members x WHERE x.tenant = w.tenant)
		FROM members m JOIN workspaces w USING (tenant) WHERE m.user_id = $1 ORDER BY lower(w.name)`, user)
	if err != nil {
		return nil, err
	}
	var out []Workspace
	for rows.Next() {
		var w Workspace
		if err := rows.Scan(&w.Tenant, &w.Name, &w.MyRole, &w.CreatedAt, &w.Members); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// WorkspaceByID reads the bound workspace.
func WorkspaceByID(ctx context.Context, tx pgx.Tx, tenant string) (Workspace, error) {
	var w Workspace
	err := tx.QueryRow(ctx, `SELECT tenant, name, created_at, (SELECT count(*) FROM members m WHERE m.tenant = $1)
		FROM workspaces WHERE tenant = $1`, tenant).Scan(&w.Tenant, &w.Name, &w.CreatedAt, &w.Members)
	return w, one(err)
}

// WorkspaceExists reports whether a tenant key is taken, whoever owns it.
func WorkspaceExists(ctx context.Context, tx pgx.Tx, tenant string) (bool, error) {
	var n int
	err := tx.QueryRow(ctx, `SELECT count(*) FROM workspaces WHERE tenant = $1`, tenant).Scan(&n)
	return n > 0, err
}

// MembershipOf reads one person's role and teams in the bound workspace.
func MembershipOf(ctx context.Context, tx pgx.Tx, tenant, user string) (string, []string, error) {
	var role string
	err := tx.QueryRow(ctx, `SELECT role FROM members WHERE tenant = $1 AND user_id = $2`, tenant, user).Scan(&role)
	if err != nil {
		return "", nil, one(err)
	}
	var teams []string
	err = tx.QueryRow(ctx, `SELECT coalesce(array_agg(team_id ORDER BY team_id), '{}') FROM team_members
		WHERE tenant = $1 AND user_id = $2`, tenant, user).Scan(&teams)
	return role, teams, err
}

// Members lists the bound workspace's people.
func Members(ctx context.Context, tx pgx.Tx, tenant string) ([]Member, error) {
	rows, err := tx.Query(ctx, `SELECT u.id, u.email, u.name, u.picture, u.last_seen_at, m.role, m.joined_at,
		m.invited_by, coalesce((SELECT array_agg(t.team_id ORDER BY t.team_id) FROM team_members t
		WHERE t.tenant = m.tenant AND t.user_id = m.user_id), '{}')
		FROM members m JOIN users u ON u.id = m.user_id WHERE m.tenant = $1 ORDER BY lower(u.name), u.email`, tenant)
	if err != nil {
		return nil, err
	}
	var out []Member
	for rows.Next() {
		var m Member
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
func Teams(ctx context.Context, tx pgx.Tx, tenant string) ([]Team, error) {
	rows, err := tx.Query(ctx, `SELECT t.id, t.name, t.description, t.created_at,
		coalesce((SELECT array_agg(m.user_id ORDER BY m.user_id) FROM team_members m
		WHERE m.tenant = t.tenant AND m.team_id = t.id), '{}')
		FROM teams t WHERE t.tenant = $1 ORDER BY lower(t.name)`, tenant)
	if err != nil {
		return nil, err
	}
	var out []Team
	for rows.Next() {
		var t Team
		if err := rows.Scan(&t.ID, &t.Name, &t.Description, &t.CreatedAt, &t.Members); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Namespaces lists the bound workspace's namespaces.
func Namespaces(ctx context.Context, tx pgx.Tx, tenant string) ([]Namespace, error) {
	rows, err := tx.Query(ctx, `SELECT name, description, created_at FROM namespaces WHERE tenant = $1
		ORDER BY name`, tenant)
	if err != nil {
		return nil, err
	}
	var out []Namespace
	for rows.Next() {
		var n Namespace
		if err := rows.Scan(&n.Name, &n.Description, &n.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// Roles lists the bound workspace's custom roles.
func Roles(ctx context.Context, tx pgx.Tx, tenant string) ([]Role, error) {
	rows, err := tx.Query(ctx, `SELECT id, name, description, actions FROM roles WHERE tenant = $1
		ORDER BY lower(name)`, tenant)
	if err != nil {
		return nil, err
	}
	var out []Role
	for rows.Next() {
		var r Role
		if err := rows.Scan(&r.ID, &r.Name, &r.Description, &r.Actions); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// RoleUsage counts the grants and pending invites per role of the bound workspace.
func RoleUsage(ctx context.Context, tx pgx.Tx, tenant string) (map[string]int, error) {
	rows, err := tx.Query(ctx, `SELECT role, count(*) FROM (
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
func Grants(ctx context.Context, tx pgx.Tx, tenant string) ([]Grant, error) {
	rows, err := tx.Query(ctx, `SELECT id, subject_kind, subject_id, role, namespace, cedar, created_by, created_at
		FROM grants WHERE tenant = $1 ORDER BY namespace, subject_kind, subject_id`, tenant)
	if err != nil {
		return nil, err
	}
	var out []Grant
	for rows.Next() {
		var g Grant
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
func Synced(ctx context.Context, tx pgx.Tx, tenant string) (bool, error) {
	var n int
	err := tx.QueryRow(ctx, `SELECT count(*) FROM policy_outbox WHERE tenant = $1`, tenant).Scan(&n)
	return n == 0, err
}

// Waiting counts the policy changes of every tenant that have not reached Verified Permissions, and the age in seconds
// of the oldest.
func (d *DB) Waiting(ctx context.Context) (n int, age float64, err error) {
	err = d.Tx(ctx, Bind{}, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*), COALESCE(EXTRACT(EPOCH FROM now() - min(created_at)), 0)::float8
			FROM policy_outbox`).Scan(&n, &age)
	})
	return n, age, err
}

// Audit appends one event.
func Audit(ctx context.Context, tx pgx.Tx, tenant string, e AuditEvent) error {
	if len(e.Details) == 0 {
		e.Details = json.RawMessage("{}")
	}
	_, err := tx.Exec(ctx, `INSERT INTO audit (tenant, actor_id, action, target_kind, target_id, summary, details)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, tenant, e.ActorID, e.Action, e.TargetKind, e.TargetID, e.Summary,
		e.Details)
	return err
}

// AuditPage reads up to limit events older than before (0: the newest), filtered by action prefix and actor.
func AuditPage(ctx context.Context, tx pgx.Tx, tenant string, before int64, limit int, prefix, actor string) (
	[]AuditEvent, error) {
	rows, err := tx.Query(ctx, `SELECT id, at, actor_id, action, target_kind, target_id, summary, details
		FROM audit WHERE tenant = $1 AND ($2 = 0 OR id < $2) AND action LIKE $3 || '%' AND ($4 = '' OR actor_id = $4)
		ORDER BY id DESC LIMIT $5`, tenant, before, prefix, actor, limit)
	if err != nil {
		return nil, err
	}
	var out []AuditEvent
	for rows.Next() {
		var e AuditEvent
		err := rows.Scan(&e.ID, &e.At, &e.ActorID, &e.Action, &e.TargetKind, &e.TargetID, &e.Summary, &e.Details)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
