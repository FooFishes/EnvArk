-- +goose Up

-- A database of a project that EnvArk manages accounts of: it rotates the
-- passwords of long-lived accounts and creates temporary ones. The
-- administrator password is sealed with the project key and bound to the id.
create table databases (
    id              uuid primary key,
    org_id          uuid        not null references orgs (id) on delete cascade,
    project_id      uuid        not null references projects (id) on delete cascade,
    name            text        not null,
    kind            text        not null check (kind in ('postgres', 'redis')),
    host            text        not null,
    port            integer     not null check (port between 1 and 65535),
    -- The PostgreSQL database the administrator logs in to; '' for Redis.
    database_name   text        not null default '',
    username        text        not null default '',
    password        bytea,
    tls             text        not null default 'disable' check (tls in ('disable', 'require', 'verify-full')),
    -- What temporary accounts may do: PostgreSQL roles they join, or Redis
    -- ACL rules. Neither set means no dynamic credentials.
    grant_roles     text[]      not null default '{}',
    grant_acl       text        not null default '',
    created_by      uuid,
    created_by_name text        not null default '',
    created_at      timestamptz not null default now(),
    updated_at      timestamptz not null default now()
);
create unique index databases_name_key on databases (project_id, name);
create index databases_org_idx on databases (org_id);

-- Automatic rotation of the password of one database account, kept in one
-- single-line key of the same project.
create table db_rotations (
    id                uuid primary key,
    database_id       uuid        not null references databases (id),
    secret_id         uuid        not null references secrets (id) on delete cascade,
    username          text        not null,
    period_days       integer     not null check (period_days between 1 and 365),
    -- When the worker next rotates.
    next_at           timestamptz not null,
    -- The worker that holds the rotation and until when.
    lease_until       timestamptz,
    -- A new password set in the database but not saved to the key yet,
    -- sealed with the project key. The next attempt saves it.
    pending_password  bytea,
    last_rotated_at   timestamptz,
    last_attempt_at   timestamptz,
    last_status       text check (last_status in ('success', 'failure')),
    last_error_code   text,
    last_error        text,
    created_by        uuid,
    created_by_name   text        not null default '',
    created_at        timestamptz not null default now()
);
create unique index db_rotations_secret_key on db_rotations (secret_id);
create index db_rotations_database_idx on db_rotations (database_id);
create index db_rotations_due_idx on db_rotations (next_at);

-- A temporary account created for one requester.
create table db_credentials (
    id              uuid primary key,
    database_id     uuid        not null references databases (id),
    username        text        not null,
    requester_type  text        not null check (requester_type in ('user', 'machine')),
    requester_id    uuid        not null,
    requester_name  text        not null,
    created_at      timestamptz not null default now(),
    expires_at      timestamptz not null,
    -- Set when the requester or a manager took it back before it expired.
    revoked_at      timestamptz,
    revoked_by_name text,
    -- Set once the account is gone from the database.
    dropped_at      timestamptz,
    -- Dropping failed: why, and when to try again.
    drop_error_code text,
    drop_error      text,
    next_attempt_at timestamptz,
    lease_until     timestamptz
);
create unique index db_credentials_username_key on db_credentials (database_id, username);
create index db_credentials_live_idx on db_credentials (database_id) where dropped_at is null;
create index db_credentials_due_idx on db_credentials (expires_at) where dropped_at is null;

alter table changesets drop constraint changesets_kind_check;
alter table changesets add constraint changesets_kind_check check (kind in ('edit', 'rollback', 'secret_rollback', 'rotation'));

-- +goose Down
alter table changesets drop constraint changesets_kind_check;
alter table changesets add constraint changesets_kind_check check (kind in ('edit', 'rollback', 'secret_rollback'));
drop table db_credentials;
drop table db_rotations;
drop table databases;
