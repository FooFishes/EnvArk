-- +goose Up

-- Where snapshots are pushed. The credential (S3 secret access key or WebDAV
-- password) is sealed with a per-target data key; the data key is wrapped by
-- the system key and both are bound to the target id.
create table backup_targets (
    id         uuid primary key,
    name       text        not null,
    kind       text        not null check (kind in ('s3', 'r2', 'webdav', 'local')),
    -- Non-secret location: endpoint, bucket, prefix, path, access key id, username.
    config     jsonb       not null default '{}'::jsonb,
    secret     bytea,
    data_key   bytea,
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now()
);
create unique index backup_targets_name_key on backup_targets (lower(name));

-- The optional backup public key (age recipient). The private key is never stored.
create table backup_settings (
    singleton         boolean primary key default true check (singleton),
    public_key        text,
    public_key_set_at timestamptz
);

-- One row per snapshot pushed to one target. Snapshots leave this table out.
create table backup_snapshots (
    id           uuid primary key,
    run_id       uuid        not null,
    origin       text        not null check (origin in ('schedule', 'manual')),
    target_id    uuid references backup_targets (id) on delete set null,
    target_name  text        not null,
    target_kind  text        not null,
    started_at   timestamptz not null,
    finished_at  timestamptz,
    status       text        not null check (status in ('running', 'success', 'failure')),
    size         bigint,
    object       text,
    -- Whether the snapshot was additionally encrypted to the backup public key.
    encrypted    boolean     not null default false,
    error_code   text,
    error_detail text
);
create index backup_snapshots_time_idx on backup_snapshots (started_at desc, id desc);
create index backup_snapshots_run_idx on backup_snapshots (run_id);

-- +goose Down
drop table backup_snapshots;
drop table backup_settings;
drop table backup_targets;
