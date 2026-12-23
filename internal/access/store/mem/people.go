// People, workspaces, members, namespaces and teams.

package mem

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gstamatakis95/argus-platform/internal/access/store"
)

// keyRe is the shape of tenant and namespace keys.
var keyRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// UpsertUser records a sign-in.
func (t *tx) UpsertUser(_ context.Context, u store.User) error {
	u.LastSeen = time.Now()
	t.users[u.ID] = u
	return nil
}

// Users reads people by id.
func (t *tx) Users(_ context.Context, ids []string) (map[string]store.User, error) {
	out := map[string]store.User{}
	for _, id := range ids {
		if u, ok := t.users[id]; ok {
			out[id] = u
		}
	}
	return out, nil
}

// visible tells whether the transaction may read a workspace: it is bound to it, or the bound person is a member or
// invited.
func (t *tx) visible(tenant string) bool {
	if t.mine(tenant) {
		return true
	}
	if _, ok := t.members[key{tenant, t.bind.User}]; ok && t.bind.User != "" {
		return true
	}
	for k, in := range t.invites {
		if k.tenant == tenant && t.bind.Email != "" && in.Email == t.bind.Email {
			return true
		}
	}
	return false
}

// seen are the members of a workspace the transaction may read, by role when one is given.
func (t *tx) seen(tenant, role string) []store.Member {
	var out []store.Member
	for k, m := range t.members {
		own := k.id != "" && k.id == t.bind.User
		if k.tenant == tenant && (own || t.mine(tenant)) && (role == "" || m.Role == role) {
			out = append(out, m)
		}
	}
	return out
}

// MyWorkspaces lists the workspaces the bound person belongs to.
func (t *tx) MyWorkspaces(_ context.Context, user string) ([]store.Workspace, error) {
	var out []store.Workspace
	for k, m := range t.members {
		if k.id != user || (user != t.bind.User && !t.mine(k.tenant)) {
			continue
		}
		w := t.workspaces[k.tenant]
		out = append(out, store.Workspace{Tenant: k.tenant, Name: w.name, MyRole: m.Role, CreatedAt: w.created,
			Members: len(t.seen(k.tenant, ""))})
	}
	slices.SortFunc(out, func(a, b store.Workspace) int {
		return strings.Compare(strings.ToLower(a.Name)+a.Tenant, strings.ToLower(b.Name)+b.Tenant)
	})
	return out, nil
}

// WorkspaceByID reads a workspace.
func (t *tx) WorkspaceByID(_ context.Context, tenant string) (store.Workspace, error) {
	w, ok := t.workspaces[tenant]
	if !ok || !t.visible(tenant) {
		return store.Workspace{}, store.ErrNotFound
	}
	return store.Workspace{Tenant: tenant, Name: w.name, CreatedAt: w.created, Members: len(t.seen(tenant, ""))}, nil
}

// WorkspaceExists tells whether the bound tenant's key is taken.
func (t *tx) WorkspaceExists(_ context.Context, tenant string) (bool, error) {
	_, ok := t.workspaces[tenant]
	return ok && t.visible(tenant), nil
}

// CreateWorkspace stores a new workspace.
func (t *tx) CreateWorkspace(_ context.Context, tenant, name, _ string) error {
	if !t.mine(tenant) || !keyRe.MatchString(tenant) {
		return store.ErrNotAllowed
	}
	if _, ok := t.workspaces[tenant]; ok {
		return store.ErrExists
	}
	t.workspaces[tenant] = workspace{name: name, created: time.Now()}
	return nil
}

// RenameWorkspace changes a workspace's name.
func (t *tx) RenameWorkspace(_ context.Context, tenant, name string) error {
	w, ok := t.workspaces[tenant]
	if !ok || !t.mine(tenant) {
		return store.ErrNotFound
	}
	w.name = name
	t.workspaces[tenant] = w
	return nil
}

// Members lists a workspace's people.
func (t *tx) Members(_ context.Context, tenant string) ([]store.Member, error) {
	out := t.seen(tenant, "")
	for i := range out {
		out[i].User = t.users[out[i].User.ID]
		out[i].Teams = t.teamsOf(tenant, out[i].User.ID)
	}
	slices.SortFunc(out, func(a, b store.Member) int {
		return strings.Compare(strings.ToLower(a.User.Name)+"\x00"+a.User.Email,
			strings.ToLower(b.User.Name)+"\x00"+b.User.Email)
	})
	return out, nil
}

// teamsOf are the ids of the teams a person is in.
func (t *tx) teamsOf(tenant, user string) []string {
	out := []string{}
	for _, m := range list(t, t.teams, tenant, func(m store.Team) string { return m.ID }) {
		if slices.Contains(m.Members, user) {
			out = append(out, m.ID)
		}
	}
	return out
}

// CountMembers counts those with a role, or all when role is empty.
func (t *tx) CountMembers(_ context.Context, tenant, role string) (int, error) {
	return len(t.seen(tenant, role)), nil
}

// MembershipOf reads a person's role and teams.
func (t *tx) MembershipOf(_ context.Context, tenant, user string) (string, []string, error) {
	for _, m := range t.seen(tenant, "") {
		if m.User.ID == user {
			return m.Role, t.teamsOf(tenant, user), nil
		}
	}
	return "", nil, store.ErrNotFound
}

// MemberByEmail is the id of the member with an address, or "".
func (t *tx) MemberByEmail(_ context.Context, tenant, email string) (string, error) {
	for _, m := range t.seen(tenant, "") {
		if strings.ToLower(t.users[m.User.ID].Email) == email {
			return m.User.ID, nil
		}
	}
	return "", nil
}

// AddMember puts a person in a workspace.
func (t *tx) AddMember(_ context.Context, tenant, user, role, by string) error {
	if err := t.writable(tenant); err != nil {
		return err
	}
	if _, ok := t.users[user]; !ok {
		return store.ErrNotAllowed
	}
	k := key{tenant, user}
	if _, ok := t.members[k]; ok {
		return store.ErrExists
	}
	t.members[k] = store.Member{User: store.User{ID: user}, Role: role, InvitedBy: by, JoinedAt: time.Now()}
	return nil
}

// SetMemberRole changes a member's role.
func (t *tx) SetMemberRole(_ context.Context, tenant, user, role string) error {
	return change(t, t.members, key{tenant, user}, func(m store.Member) store.Member {
		m.Role = role
		return m
	})
}

// RemoveMember takes a person out of a workspace and its teams.
func (t *tx) RemoveMember(ctx context.Context, tenant, user string) error {
	if err := drop(t, t.members, key{tenant, user}); err != nil {
		return err
	}
	for _, id := range t.teamsOf(tenant, user) {
		if err := t.RemoveFromTeam(ctx, tenant, id, []string{user}); err != nil {
			return err
		}
	}
	return nil
}

// Namespaces lists a workspace's namespaces.
func (t *tx) Namespaces(_ context.Context, tenant string) ([]store.Namespace, error) {
	return list(t, t.namespaces, tenant, func(n store.Namespace) string { return n.Name }), nil
}

// NamespaceExists tells whether a workspace has a namespace.
func (t *tx) NamespaceExists(_ context.Context, tenant, name string) (bool, error) {
	_, ok := t.namespaces[key{tenant, name}]
	return ok && t.mine(tenant), nil
}

// CreateNamespace stores a new namespace.
func (t *tx) CreateNamespace(_ context.Context, tenant string, n store.Namespace) error {
	if err := t.writable(tenant); err != nil {
		return err
	}
	if !keyRe.MatchString(n.Name) {
		return store.ErrNotAllowed
	}
	k := key{tenant, n.Name}
	if _, ok := t.namespaces[k]; ok {
		return store.ErrExists
	}
	n.CreatedAt = time.Now()
	t.namespaces[k] = n
	return nil
}

// Teams lists a workspace's teams with their members.
func (t *tx) Teams(_ context.Context, tenant string) ([]store.Team, error) {
	return list(t, t.teams, tenant, func(m store.Team) string { return strings.ToLower(m.Name) }), nil
}

// CreateTeam stores a new team without members.
func (t *tx) CreateTeam(_ context.Context, tenant string, m store.Team) error {
	if err := t.writable(tenant); err != nil {
		return err
	}
	k := key{tenant, m.ID}
	if _, ok := t.teams[k]; ok || taken(t.teams, k, m.Name, teamName) {
		return store.ErrExists
	}
	m.Members, m.CreatedAt = []string{}, time.Now()
	t.teams[k] = m
	return nil
}

// teamName is a team's name.
func teamName(m store.Team) string { return m.Name }

// UpdateTeam changes a team's name and description.
func (t *tx) UpdateTeam(_ context.Context, tenant string, m store.Team) error {
	k := key{tenant, m.ID}
	if t.mine(tenant) && taken(t.teams, k, m.Name, teamName) {
		return store.ErrExists
	}
	return change(t, t.teams, k, func(old store.Team) store.Team {
		old.Name, old.Description = m.Name, m.Description
		return old
	})
}

// DeleteTeam deletes a team.
func (t *tx) DeleteTeam(_ context.Context, tenant, id string) error {
	return drop(t, t.teams, key{tenant, id})
}

// AddToTeam adds members to a team.
func (t *tx) AddToTeam(_ context.Context, tenant, id string, users []string) error {
	k := key{tenant, id}
	m, ok := t.teams[k]
	if len(users) == 0 {
		return nil
	}
	if !ok || !t.mine(tenant) {
		return store.ErrNotAllowed
	}
	in := slices.Clone(m.Members)
	for _, u := range users {
		if _, ok := t.members[key{tenant, u}]; !ok {
			return store.ErrNotAllowed
		}
		in = append(in, u)
	}
	slices.Sort(in)
	m.Members = slices.Compact(in)
	t.teams[k] = m
	return nil
}

// RemoveFromTeam takes members out of a team.
func (t *tx) RemoveFromTeam(_ context.Context, tenant, id string, users []string) error {
	k := key{tenant, id}
	if m, ok := t.teams[k]; ok && t.mine(tenant) {
		m.Members = slices.DeleteFunc(slices.Clone(m.Members), func(u string) bool { return slices.Contains(users, u) })
		t.teams[k] = m
	}
	return nil
}

// LockWorkspace finds the workspace. Transactions of this store run one after another, so there is nobody to hold back.
func (t *tx) LockWorkspace(_ context.Context, tenant string) error {
	if _, ok := t.workspaces[tenant]; !ok || !t.mine(tenant) {
		return store.ErrNotFound
	}
	return nil
}
