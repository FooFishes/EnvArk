-- +goose Up

-- An external platform that receives the keys of one environment or folder.
-- The platform credential (an access token) is sealed with the organization
-- key and bound to the target id.
create table sync_targets (
    id              uuid primary key,
    org_id          uuid        not null references orgs (id) on delete cascade,
    name            text        not null,
    provider        text        not null check (provider in ('github', 'jenkins', 'cloudflare', 'docker')),
    project_id      uuid        not null references projects (id) on delete cascade,
    environment_id  uuid        not null references environments (id) on delete cascade,
    -- The bound folder and its subfolders; '/' binds the whole environment.
    folder_path     text        not null default '/',
    -- Non-secret settings of the platform: repository, URL, account, script.
    config          jsonb       not null default '{}'::jsonb,
    credential      bytea,
    -- Set when keys in scope changed and the platform has not caught up.
    -- A run clears it only when nothing changed after the run started.
    dirty_at        timestamptz,
    -- The next run pushes every key, even those whose digest matches: set by
    -- 立即同步 and when the platform settings change.
    push_all        boolean     not null default false,
    -- When the worker next pushes; null when nothing is due.
    next_run_at     timestamptz,
    -- Failed runs in a row, for spacing out retries.
    failures        integer     not null default 0,
    -- The worker that holds the target and until when, so replicas never push
    -- the same target at once.
    lease_until     timestamptz,
    last_run_at     timestamptz,
    last_status     text check (last_status in ('success', 'failure')),
    last_error_code text,
    last_error      text,
    -- Keys left out of the last run and why: duplicate names, names the
    -- platform refuses, unreadable references.
    last_skipped    jsonb       not null default '[]'::jsonb,
    created_by      uuid,
    created_by_name text        not null default '',
    created_at      timestamptz not null default now(),
    updated_at      timestamptz not null default now()
);
create unique index sync_targets_name_key on sync_targets (org_id, lower(name));
create index sync_targets_env_idx on sync_targets (environment_id);
create index sync_targets_due_idx on sync_targets (next_run_at) where next_run_at is not null;

-- The keys EnvArk pushed to a target. EnvArk only ever deletes these from the
-- platform; anything else at the platform is left alone.
create table sync_pushed (
    target_id uuid        not null references sync_targets (id) on delete cascade,
    name      text        not null,
    -- Keyed digest of the pushed value, so an unchanged value is not pushed again.
    digest    bytea       not null,
    pushed_at timestamptz not null default now(),
    primary key (target_id, name)
);

-- +goose Down
drop table sync_pushed;
drop table sync_targets;
