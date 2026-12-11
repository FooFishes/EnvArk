-- +goose Up

-- The instance row exists once initialization has completed.
create table instance (
    singleton       boolean primary key default true check (singleton),
    fingerprint     text        not null,
    root_key_check  bytea       not null,
    -- The root key sealed with the recovery key printed on the recovery kit.
    root_key_escrow bytea       not null,
    -- The system key wrapped by the root key; protects TOTP seeds and similar.
    system_key      bytea       not null,
    settings        jsonb       not null default '{}'::jsonb,
    initialized_at  timestamptz not null default now()
);

create table users (
    id                uuid primary key,
    username          text        not null,
    email             text,
    display_name      text        not null default '',
    password_hash     text,
    totp_secret       bytea,
    totp_enabled_at   timestamptz,
    is_instance_admin boolean     not null default false,
    disabled_at       timestamptz,
    password_changed_at timestamptz,
    last_login_at     timestamptz,
    created_at        timestamptz not null default now(),
    updated_at        timestamptz not null default now()
);
create unique index users_username_key on users (lower(username));

create table orgs (
    id         uuid primary key,
    slug       text        not null unique,
    name       text        not null,
    master_key bytea       not null,
    settings   jsonb       not null default '{}'::jsonb,
    created_at timestamptz not null default now()
);

create table org_members (
    org_id      uuid        not null references orgs (id) on delete cascade,
    user_id     uuid        not null references users (id) on delete cascade,
    disabled_at timestamptz,
    joined_at   timestamptz not null default now(),
    primary key (org_id, user_id)
);
create index org_members_user_idx on org_members (user_id);

create table user_groups (
    id          uuid primary key,
    org_id      uuid        not null references orgs (id) on delete cascade,
    name        text        not null,
    description text        not null default '',
    created_at  timestamptz not null default now()
);
create unique index user_groups_name_key on user_groups (org_id, lower(name));

create table user_group_members (
    group_id uuid        not null references user_groups (id) on delete cascade,
    user_id  uuid        not null references users (id) on delete cascade,
    added_at timestamptz not null default now(),
    primary key (group_id, user_id)
);
create index user_group_members_user_idx on user_group_members (user_id);

-- Custom roles. Built-in roles are defined in code.
create table roles (
    id          uuid primary key,
    org_id      uuid        not null references orgs (id) on delete cascade,
    name        text        not null,
    description text        not null default '',
    permissions jsonb       not null default '{}'::jsonb,
    created_at  timestamptz not null default now(),
    updated_at  timestamptz not null default now()
);
create unique index roles_name_key on roles (org_id, lower(name));

create table role_bindings (
    id           uuid primary key,
    org_id       uuid        not null references orgs (id) on delete cascade,
    builtin_role text check (builtin_role in ('org_admin', 'auditor')),
    role_id      uuid references roles (id) on delete cascade,
    subject_type text        not null check (subject_type in ('user', 'group')),
    subject_id   uuid        not null,
    created_at   timestamptz not null default now(),
    check ((builtin_role is null) <> (role_id is null))
);
create unique index role_bindings_unique on role_bindings (
    org_id, coalesce(builtin_role, ''), coalesce(role_id, '00000000-0000-0000-0000-000000000000'::uuid), subject_type, subject_id
);
create index role_bindings_subject_idx on role_bindings (subject_type, subject_id);

create table projects (
    id          uuid primary key,
    org_id      uuid        not null references orgs (id) on delete cascade,
    name        text        not null,
    description text        not null default '',
    master_key  bytea       not null,
    created_by  uuid references users (id) on delete set null,
    created_at  timestamptz not null default now(),
    unique (org_id, name)
);

create table environments (
    id         uuid primary key,
    project_id uuid        not null references projects (id) on delete cascade,
    name       text        not null,
    color      text        not null check (color in ('celadon', 'mist', 'gamboge', 'clay', 'graphite', 'indigo')),
    position   int         not null default 0,
    protected  boolean     not null default false,
    created_at timestamptz not null default now(),
    unique (project_id, name)
);

create table folders (
    id             uuid primary key,
    environment_id uuid        not null references environments (id) on delete cascade,
    path           text        not null check (path ~ '^/([a-z0-9][a-z0-9-]*(/[a-z0-9][a-z0-9-]*)*)?$'),
    created_at     timestamptz not null default now(),
    -- Deleted folders keep their row so that key history and environment
    -- rollback still work; creating the same path again revives the row.
    deleted_at     timestamptz,
    unique (environment_id, path)
);

-- One changeset per save or rollback; the environment history lists changesets.
create table changesets (
    id             uuid primary key,
    environment_id uuid        not null references environments (id) on delete cascade,
    kind           text        not null check (kind in ('edit', 'rollback', 'secret_rollback')),
    actor_type     text        not null check (actor_type in ('user', 'machine', 'system')),
    actor_id       uuid,
    actor_name     text        not null,
    rollback_to    timestamptz,
    created_at     timestamptz not null default now()
);
create index changesets_env_time_idx on changesets (environment_id, created_at desc);

-- The current state of each key. Deleted keys keep their row so that history
-- and rollback still work; a key added again later gets a new row.
create table secrets (
    id              uuid primary key,
    environment_id  uuid        not null references environments (id) on delete cascade,
    folder_id       uuid        not null references folders (id) on delete cascade,
    key             text        not null check (key ~ '^[A-Za-z_][A-Za-z0-9_]*$'),
    version         int         not null,
    value_type      text        not null check (value_type in ('text', 'multiline', 'file')),
    ref_secret_id   uuid references secrets (id) on delete set null,
    ref_label       text,
    file_name       text,
    size            int         not null default 0,
    deleted_at      timestamptz,
    created_at      timestamptz not null default now(),
    updated_at      timestamptz not null default now(),
    updated_by      uuid,
    updated_by_name text        not null default ''
);
create unique index secrets_live_key on secrets (folder_id, key) where deleted_at is null;
create index secrets_env_idx on secrets (environment_id) where deleted_at is null;
create index secrets_ref_idx on secrets (ref_secret_id) where ref_secret_id is not null and deleted_at is null;

create table secret_versions (
    secret_id     uuid        not null references secrets (id) on delete cascade,
    version       int         not null,
    changeset_id  uuid        not null references changesets (id) on delete cascade,
    op            text        not null check (op in ('create', 'update', 'delete', 'rollback')),
    -- Key name at this version, so that renames show in history and roll back.
    key           text        not null,
    value_type    text        not null check (value_type in ('text', 'multiline', 'file')),
    ciphertext    bytea,
    data_key      bytea,
    ref_secret_id uuid,
    ref_label     text,
    file_name     text,
    size          int         not null default 0,
    actor_id      uuid,
    actor_name    text        not null,
    created_at    timestamptz not null default now(),
    primary key (secret_id, version)
);
create index secret_versions_changeset_idx on secret_versions (changeset_id);

create table path_policies (
    id           uuid primary key,
    org_id       uuid        not null references orgs (id) on delete cascade,
    project_id   uuid        not null references projects (id) on delete cascade,
    subject_type text        not null check (subject_type in ('user', 'group', 'machine')),
    subject_id   uuid        not null,
    scope        text        not null,
    actions      text[]      not null,
    expires_at   timestamptz,
    single_use   boolean     not null default false,
    created_by   uuid,
    created_at   timestamptz not null default now()
);
create index path_policies_subject_idx on path_policies (org_id, subject_type, subject_id);
create index path_policies_project_idx on path_policies (project_id);

create table audit_events (
    id            uuid primary key,
    org_id        uuid references orgs (id) on delete cascade,
    occurred_at   timestamptz not null default now(),
    actor_type    text        not null,
    actor_id      uuid,
    actor_name    text        not null,
    action        text        not null,
    resource_type text        not null,
    resource      text        not null,
    result        text        not null check (result in ('success', 'denied', 'failure')),
    ip            text,
    detail        jsonb       not null default '{}'::jsonb
);
create index audit_events_org_time_idx on audit_events (org_id, occurred_at desc, id desc);

-- +goose Down
drop table audit_events;
drop table path_policies;
drop table secret_versions;
drop table secrets;
drop table changesets;
drop table folders;
drop table environments;
drop table projects;
drop table role_bindings;
drop table roles;
drop table user_group_members;
drop table user_groups;
drop table org_members;
drop table orgs;
drop table users;
drop table instance;
