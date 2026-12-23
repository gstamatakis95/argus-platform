// Package store is where the access domain keeps its people, workspaces, teams, roles, grants, invites, audit log and
// the outbox of policy changes. The service and the relay know only the interfaces here. store/pg keeps them in
// Postgres, store/mem in the process, and store/storetest is the suite every adapter has to pass.
package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"
)

// The errors an adapter gives for what the caller can put right. Everything else is a failure of the store.
var (
	ErrNotFound   = errors.New("not found")
	ErrExists     = errors.New("that already exists")
	ErrNotAllowed = errors.New("that value is not allowed")
)

// Bind is who a transaction acts for: the tenant it works in, and the person whose own rows it may also see. A
// transaction never sees or writes the rows of another tenant, except the bound person's own memberships and the
// invites to the bound address with their workspaces.
type Bind struct {
	Tenant string
	User   string
	Email  string
}

// Store opens transactions.
type Store interface {
	// Migrate brings the store to the current layout. Processes starting together may all call it.
	Migrate(ctx context.Context) error
	// Tx runs fn in one transaction bound to b. An error of fn undoes everything it wrote and is returned.
	Tx(ctx context.Context, b Bind, fn func(Tx) error) error
	// Outbox runs fn in one transaction over the policy changes of every tenant.
	Outbox(ctx context.Context, fn func(Outbox) error) error
	// Waiting counts the policy changes of every tenant that have not been applied, and the age in seconds of the
	// oldest.
	Waiting(ctx context.Context) (n int, age float64, err error)
	Close()
}

// Tx is one bound transaction. A write that names a row which is not there, or not visible, gives ErrNotFound. One
// that breaks a uniqueness rule gives ErrExists, and one with a bad key or a missing parent gives ErrNotAllowed.
type Tx interface {
	people
	workspaces
	teams
	roles
	invites
	audits
}

// people are those who have signed in.
type people interface {
	UpsertUser(ctx context.Context, u User) error
	Users(ctx context.Context, ids []string) (map[string]User, error)
}

// workspaces are tenants with their members and namespaces.
type workspaces interface {
	// Enter binds the rest of the transaction to another tenant.
	Enter(ctx context.Context, tenant string) error
	MyWorkspaces(ctx context.Context, user string) ([]Workspace, error)
	WorkspaceByID(ctx context.Context, tenant string) (Workspace, error)
	WorkspaceExists(ctx context.Context, tenant string) (bool, error)
	CreateWorkspace(ctx context.Context, tenant, name, by string) error
	RenameWorkspace(ctx context.Context, tenant, name string) error
	// LockWorkspace makes every other transaction that locks the workspace wait until this one ends.
	LockWorkspace(ctx context.Context, tenant string) error

	Members(ctx context.Context, tenant string) ([]Member, error)
	// CountMembers counts those with a role, or all when role is empty.
	CountMembers(ctx context.Context, tenant, role string) (int, error)
	// MembershipOf reads a person's role and teams.
	MembershipOf(ctx context.Context, tenant, user string) (string, []string, error)
	// MemberByEmail is the id of the member with an address, or "".
	MemberByEmail(ctx context.Context, tenant, email string) (string, error)
	AddMember(ctx context.Context, tenant, user, role, by string) error
	SetMemberRole(ctx context.Context, tenant, user, role string) error
	// RemoveMember also takes the person out of the teams.
	RemoveMember(ctx context.Context, tenant, user string) error

	Namespaces(ctx context.Context, tenant string) ([]Namespace, error)
	NamespaceExists(ctx context.Context, tenant, name string) (bool, error)
	CreateNamespace(ctx context.Context, tenant string, n Namespace) error
}

// teams are groups of members.
type teams interface {
	Teams(ctx context.Context, tenant string) ([]Team, error)
	CreateTeam(ctx context.Context, tenant string, t Team) error
	// UpdateTeam changes the name and the description.
	UpdateTeam(ctx context.Context, tenant string, t Team) error
	DeleteTeam(ctx context.Context, tenant, id string) error
	// AddToTeam adds members. One who is in the team already stays in it.
	AddToTeam(ctx context.Context, tenant, id string, users []string) error
	RemoveFromTeam(ctx context.Context, tenant, id string, users []string) error
}

// roles are the custom roles and what is granted. Every change of a grant also queues its policy in the outbox.
type roles interface {
	Roles(ctx context.Context, tenant string) ([]Role, error)
	CreateRole(ctx context.Context, tenant string, r Role) error
	UpdateRole(ctx context.Context, tenant string, r Role) error
	DeleteRole(ctx context.Context, tenant, id string) error
	// RoleUsage counts the grants and pending invites per role.
	RoleUsage(ctx context.Context, tenant string) (map[string]int, error)

	Grants(ctx context.Context, tenant string) ([]Grant, error)
	// PutGrant creates or replaces the grant of a subject on a scope.
	PutGrant(ctx context.Context, tenant string, g Grant) (Grant, error)
	// DeleteNamespaceGrant deletes one grant on a namespace. The grant of a workspace role is not found.
	DeleteNamespaceGrant(ctx context.Context, tenant, id string) error
	// DeleteGrantsOf deletes every grant of a person or a team.
	DeleteGrantsOf(ctx context.Context, tenant, kind, subject string) error
	// Synced tells whether every policy change of the tenant has been applied.
	Synced(ctx context.Context, tenant string) (bool, error)
}

// invites ask an address to join. A pending invite past its expiry reads as expired.
type invites interface {
	// SentInvites are a workspace's invites, the newest first.
	SentInvites(ctx context.Context, tenant string) ([]Invite, error)
	// InboxInvites are the invites to an address over every workspace, the newest first.
	InboxInvites(ctx context.Context, email string) ([]Invite, error)
	// InviteByID reads one invite and keeps others from deciding it until the transaction ends.
	InviteByID(ctx context.Context, tenant, id string) (Invite, error)
	// InsertInvite stores a pending invite. An address has at most one per workspace.
	InsertInvite(ctx context.Context, in Invite) error
	// ExpirePending marks the pending invites to an address that have run out as expired.
	ExpirePending(ctx context.Context, tenant, email string) error
	// DecideInvite moves an invite out of pending.
	DecideInvite(ctx context.Context, tenant, id, state, by string) error
}

// audits is the audit log.
type audits interface {
	Audit(ctx context.Context, tenant string, e AuditEvent) error
	// AuditPage reads up to limit events older than before (0 for the newest), by action prefix and actor.
	AuditPage(ctx context.Context, tenant string, before int64, limit int, prefix, actor string) ([]AuditEvent, error)
}

// Outbox is one transaction over the policy changes that wait to be applied elsewhere.
type Outbox interface {
	// Due takes the changes that are due, only the newest of each grant and none that another process has taken.
	Due(ctx context.Context, limit int) ([]Change, error)
	// PolicyOf is the id the other side gave a grant's policy, or "".
	PolicyOf(ctx context.Context, tenant, grant string) (string, error)
	// Applied drops a change and the older ones of its grant and remembers the policy's id, "" for one now deleted.
	Applied(ctx context.Context, c Change, policyID string) error
	// Failed notes a failure and makes the change due again after wait.
	Failed(ctx context.Context, c Change, wait time.Duration, cause string) error
}

// Change is one policy change of a grant. Op is put or delete.
type Change struct {
	ID                       int64
	Tenant, Grant, Op, Cedar string
	Attempts                 int
}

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

// NewID returns a short random id.
func NewID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
