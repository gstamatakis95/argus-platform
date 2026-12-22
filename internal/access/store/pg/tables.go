// Writes of workspaces, members, namespaces, teams and roles.

package pg

import (
	"context"

	"github.com/gstamatakis95/argus-platform/internal/access/store"
)

// Enter binds the rest of the transaction to another tenant.
func (t *tx) Enter(ctx context.Context, tenant string) error {
	_, err := t.tx.Exec(ctx, `SELECT set_config('argus.tenant', $1, true)`, tenant)
	return err
}

// CreateWorkspace stores a new workspace.
func (t *tx) CreateWorkspace(ctx context.Context, tenant, name, by string) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO workspaces (tenant, name, created_by) VALUES ($1, $2, $3)`, tenant, name, by)
	return err
}

// RenameWorkspace changes a workspace's name.
func (t *tx) RenameWorkspace(ctx context.Context, tenant, name string) error {
	return t.changed(ctx, `UPDATE workspaces SET name = $2 WHERE tenant = $1`, tenant, name)
}

// CountMembers counts those with a role, or all when role is empty.
func (t *tx) CountMembers(ctx context.Context, tenant, role string) (int, error) {
	var n int
	err := t.tx.QueryRow(ctx, `SELECT count(*) FROM members WHERE tenant = $1 AND ($2 = '' OR role = $2)`, tenant,
		role).Scan(&n)
	return n, err
}

// AddMember puts a person in a workspace.
func (t *tx) AddMember(ctx context.Context, tenant, user, role, by string) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO members (tenant, user_id, role, invited_by) VALUES ($1, $2, $3, $4)`,
		tenant, user, role, by)
	return err
}

// SetMemberRole changes a member's role.
func (t *tx) SetMemberRole(ctx context.Context, tenant, user, role string) error {
	return t.changed(ctx, `UPDATE members SET role = $3 WHERE tenant = $1 AND user_id = $2`, tenant, user, role)
}

// RemoveMember takes a person out of a workspace and, by the foreign key, out of its teams.
func (t *tx) RemoveMember(ctx context.Context, tenant, user string) error {
	return t.changed(ctx, `DELETE FROM members WHERE tenant = $1 AND user_id = $2`, tenant, user)
}

// NamespaceExists tells whether a workspace has a namespace.
func (t *tx) NamespaceExists(ctx context.Context, tenant, name string) (bool, error) {
	var ok bool
	err := t.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM namespaces WHERE tenant = $1 AND name = $2)`, tenant,
		name).Scan(&ok)
	return ok, err
}

// CreateNamespace stores a new namespace.
func (t *tx) CreateNamespace(ctx context.Context, tenant string, n store.Namespace) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO namespaces (tenant, name, description) VALUES ($1, $2, $3)`, tenant, n.Name,
		n.Description)
	return err
}

// CreateTeam stores a new team without members.
func (t *tx) CreateTeam(ctx context.Context, tenant string, m store.Team) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO teams (tenant, id, name, description) VALUES ($1, $2, $3, $4)`, tenant, m.ID,
		m.Name, m.Description)
	return err
}

// UpdateTeam changes a team's name and description.
func (t *tx) UpdateTeam(ctx context.Context, tenant string, m store.Team) error {
	return t.changed(ctx, `UPDATE teams SET name = $3, description = $4 WHERE tenant = $1 AND id = $2`, tenant, m.ID,
		m.Name, m.Description)
}

// DeleteTeam deletes a team and, by the foreign key, who was in it.
func (t *tx) DeleteTeam(ctx context.Context, tenant, id string) error {
	return t.changed(ctx, `DELETE FROM teams WHERE tenant = $1 AND id = $2`, tenant, id)
}

// AddToTeam adds members to a team.
func (t *tx) AddToTeam(ctx context.Context, tenant, id string, users []string) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO team_members (tenant, team_id, user_id) SELECT $1, $2, u
		FROM unnest($3::text[]) u
		ON CONFLICT DO NOTHING`, tenant, id, users)
	return t.touch(ctx, tenant, err)
}

// RemoveFromTeam takes members out of a team.
func (t *tx) RemoveFromTeam(ctx context.Context, tenant, id string, users []string) error {
	_, err := t.tx.Exec(ctx, `DELETE FROM team_members WHERE tenant = $1 AND team_id = $2 AND user_id = ANY($3)`,
		tenant, id, users)
	return t.touch(ctx, tenant, err)
}

// touch bumps a workspace's policy version after a write that changes what its members may do.
func (t *tx) touch(ctx context.Context, tenant string, err error) error {
	if err == nil {
		_, err = t.tx.Exec(ctx, `UPDATE workspaces SET policy_version = policy_version + 1 WHERE tenant = $1`, tenant)
	}
	return err
}

// CreateRole stores a new custom role.
func (t *tx) CreateRole(ctx context.Context, tenant string, r store.Role) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO roles (tenant, id, name, description, actions) VALUES ($1, $2, $3, $4, $5)`,
		tenant, r.ID, r.Name, r.Description, r.Actions)
	return err
}

// UpdateRole changes a custom role.
func (t *tx) UpdateRole(ctx context.Context, tenant string, r store.Role) error {
	return t.changed(ctx, `UPDATE roles SET name = $3, description = $4, actions = $5 WHERE tenant = $1 AND id = $2`,
		tenant, r.ID, r.Name, r.Description, r.Actions)
}

// DeleteRole deletes a custom role.
func (t *tx) DeleteRole(ctx context.Context, tenant, id string) error {
	return t.changed(ctx, `DELETE FROM roles WHERE tenant = $1 AND id = $2`, tenant, id)
}
