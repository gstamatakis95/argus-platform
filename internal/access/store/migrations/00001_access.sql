-- Access: people, workspaces, teams, roles, grants, invites and the audit log (docs/access.md). Every table that belongs to
-- a workspace carries its tenant and has the row-level security policy argus_scope, forced, so the app's role sees
-- only the tenant bound with set_config('argus.tenant'). A person also sees their own memberships and the invites
-- addressed to their verified address ('argus.user', 'argus.email'), which is how the Invites tab works before
-- they belong to the workspace. The policy outbox feeds Verified Permissions for every tenant, like the jobs table.

-- +goose Up
CREATE TABLE users (
    id           text PRIMARY KEY,
    email        text NOT NULL,
    name         text NOT NULL DEFAULT '',
    picture      text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX users_email ON users (lower(email));

CREATE TABLE workspaces (
    tenant         text PRIMARY KEY CHECK (tenant ~ '^[a-z0-9][a-z0-9_-]{0,62}$'),
    name           text NOT NULL,
    created_by     text NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    policy_version bigint NOT NULL DEFAULT 1
);

CREATE TABLE members (
    tenant     text NOT NULL REFERENCES workspaces ON DELETE CASCADE,
    user_id    text NOT NULL REFERENCES users,
    role       text NOT NULL,
    invited_by text NOT NULL DEFAULT '',
    joined_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant, user_id)
);
CREATE INDEX members_user ON members (user_id);

CREATE TABLE teams (
    tenant      text NOT NULL REFERENCES workspaces ON DELETE CASCADE,
    id          text NOT NULL,
    name        text NOT NULL,
    description text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant, id)
);
CREATE UNIQUE INDEX teams_name ON teams (tenant, lower(name));

CREATE TABLE team_members (
    tenant  text NOT NULL,
    team_id text NOT NULL,
    user_id text NOT NULL,
    PRIMARY KEY (tenant, team_id, user_id),
    FOREIGN KEY (tenant, team_id) REFERENCES teams ON DELETE CASCADE,
    FOREIGN KEY (tenant, user_id) REFERENCES members ON DELETE CASCADE
);

CREATE TABLE namespaces (
    tenant      text NOT NULL REFERENCES workspaces ON DELETE CASCADE,
    name        text NOT NULL CHECK (name ~ '^[a-z0-9][a-z0-9_-]{0,62}$'),
    description text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant, name)
);

CREATE TABLE roles (
    tenant      text NOT NULL REFERENCES workspaces ON DELETE CASCADE,
    id          text NOT NULL,
    name        text NOT NULL,
    description text NOT NULL DEFAULT '',
    actions     text[] NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant, id)
);
CREATE UNIQUE INDEX roles_name ON roles (tenant, lower(name));

CREATE TABLE grants (
    tenant       text NOT NULL REFERENCES workspaces ON DELETE CASCADE,
    id           text NOT NULL,
    subject_kind text NOT NULL CHECK (subject_kind IN ('user', 'team')),
    subject_id   text NOT NULL,
    role         text NOT NULL,
    namespace    text NOT NULL DEFAULT '',
    cedar        text NOT NULL,
    created_by   text NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant, id),
    UNIQUE (tenant, subject_kind, subject_id, namespace)
);

CREATE TABLE invites (
    tenant     text NOT NULL REFERENCES workspaces ON DELETE CASCADE,
    id         text NOT NULL,
    email      text NOT NULL CHECK (email = lower(email)),
    role       text NOT NULL,
    role_name  text NOT NULL DEFAULT '',
    team_ids   text[] NOT NULL DEFAULT '{}',
    team_names text[] NOT NULL DEFAULT '{}',
    grants     jsonb NOT NULL DEFAULT '[]',
    message    text NOT NULL DEFAULT '',
    state      text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'accepted', 'rejected', 'revoked', 'expired')),
    invited_by text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    decided_at timestamptz,
    decided_by text NOT NULL DEFAULT '',
    PRIMARY KEY (tenant, id)
);
CREATE UNIQUE INDEX invites_one_pending ON invites (tenant, email) WHERE state = 'pending';
CREATE INDEX invites_inbox ON invites (email, created_at DESC);

CREATE TABLE audit (
    tenant      text NOT NULL REFERENCES workspaces ON DELETE CASCADE,
    id          bigint GENERATED ALWAYS AS IDENTITY,
    at          timestamptz NOT NULL DEFAULT now(),
    actor_id    text NOT NULL,
    action      text NOT NULL,
    target_kind text NOT NULL,
    target_id   text NOT NULL,
    summary     text NOT NULL,
    details     jsonb NOT NULL DEFAULT '{}',
    PRIMARY KEY (tenant, id)
);
CREATE INDEX audit_recent ON audit (tenant, id DESC);

CREATE TABLE policy_outbox (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tenant     text NOT NULL,
    grant_id   text NOT NULL,
    op         text NOT NULL CHECK (op IN ('put', 'delete')),
    cedar      text NOT NULL DEFAULT '',
    attempts   int NOT NULL DEFAULT 0,
    next_at    timestamptz NOT NULL DEFAULT now(),
    last_error text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX policy_outbox_due ON policy_outbox (next_at);
CREATE INDEX policy_outbox_tenant ON policy_outbox (tenant);

CREATE TABLE avp_policies (
    tenant    text NOT NULL,
    grant_id  text NOT NULL,
    policy_id text NOT NULL,
    PRIMARY KEY (tenant, grant_id)
);

ALTER TABLE workspaces ENABLE ROW LEVEL SECURITY;
ALTER TABLE workspaces FORCE ROW LEVEL SECURITY;
CREATE POLICY argus_scope ON workspaces
    USING (tenant = current_setting('argus.tenant', true)
        OR EXISTS (SELECT 1 FROM members m WHERE m.tenant = workspaces.tenant
                   AND m.user_id = current_setting('argus.user', true))
        OR EXISTS (SELECT 1 FROM invites i WHERE i.tenant = workspaces.tenant
                   AND i.email = current_setting('argus.email', true)))
    WITH CHECK (tenant = current_setting('argus.tenant', true));

ALTER TABLE members ENABLE ROW LEVEL SECURITY;
ALTER TABLE members FORCE ROW LEVEL SECURITY;
CREATE POLICY argus_scope ON members
    USING (tenant = current_setting('argus.tenant', true) OR user_id = current_setting('argus.user', true))
    WITH CHECK (tenant = current_setting('argus.tenant', true));

ALTER TABLE invites ENABLE ROW LEVEL SECURITY;
ALTER TABLE invites FORCE ROW LEVEL SECURITY;
CREATE POLICY argus_scope ON invites
    USING (tenant = current_setting('argus.tenant', true) OR email = current_setting('argus.email', true))
    WITH CHECK (tenant = current_setting('argus.tenant', true));

ALTER TABLE teams ENABLE ROW LEVEL SECURITY;
ALTER TABLE teams FORCE ROW LEVEL SECURITY;
CREATE POLICY argus_scope ON teams USING (tenant = current_setting('argus.tenant', true));

ALTER TABLE team_members ENABLE ROW LEVEL SECURITY;
ALTER TABLE team_members FORCE ROW LEVEL SECURITY;
CREATE POLICY argus_scope ON team_members USING (tenant = current_setting('argus.tenant', true));

ALTER TABLE namespaces ENABLE ROW LEVEL SECURITY;
ALTER TABLE namespaces FORCE ROW LEVEL SECURITY;
CREATE POLICY argus_scope ON namespaces USING (tenant = current_setting('argus.tenant', true));

ALTER TABLE roles ENABLE ROW LEVEL SECURITY;
ALTER TABLE roles FORCE ROW LEVEL SECURITY;
CREATE POLICY argus_scope ON roles USING (tenant = current_setting('argus.tenant', true));

ALTER TABLE grants ENABLE ROW LEVEL SECURITY;
ALTER TABLE grants FORCE ROW LEVEL SECURITY;
CREATE POLICY argus_scope ON grants USING (tenant = current_setting('argus.tenant', true));

ALTER TABLE audit ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit FORCE ROW LEVEL SECURITY;
CREATE POLICY argus_scope ON audit USING (tenant = current_setting('argus.tenant', true));

ALTER TABLE policy_outbox ENABLE ROW LEVEL SECURITY;
CREATE POLICY argus_scope ON policy_outbox USING (tenant = current_setting('argus.tenant', true));
ALTER TABLE avp_policies ENABLE ROW LEVEL SECURITY;
CREATE POLICY argus_scope ON avp_policies USING (tenant = current_setting('argus.tenant', true));

-- +goose Down
DROP TABLE avp_policies, policy_outbox, audit, invites, grants, roles, namespaces, team_members, teams, members,
    workspaces, users;
