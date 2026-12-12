-- +goose Up

-- A KMS signing key may require approval for every signature.
alter table kms_keys add column protected boolean not null default false;

-- An operation on a protected environment or KMS key, held until an approver
-- approves it. Values a change carries are sealed with the project master
-- key in payload; summary holds what may be shown without decrypting.
create table approval_requests (
    id             uuid primary key,
    org_id         uuid        not null references orgs (id) on delete cascade,
    -- Shown as #12; counts up per organization.
    number         int         not null,
    kind           text        not null check (kind in ('secret_change', 'secret_rollback', 'environment_rollback', 'kms_sign')),
    project_id     uuid        not null references projects (id) on delete cascade,
    environment_id uuid references environments (id) on delete cascade,
    kms_key_id     uuid references kms_keys (id) on delete cascade,
    status         text        not null default 'pending'
        check (status in ('pending', 'approved', 'rejected', 'withdrawn', 'expired', 'failed')),
    note           text        not null default '',
    submitter_type text        not null check (submitter_type in ('user', 'machine')),
    submitter_id   uuid        not null,
    submitter_name text        not null,
    payload        bytea,
    data_key       bytea,
    summary        jsonb       not null default '{}',
    -- The environment's latest change when the request was submitted, for
    -- requests that are judged against the whole environment.
    base_changeset uuid,
    decided_by     uuid,
    decided_by_name text       not null default '',
    decided_at     timestamptz,
    self_approved  boolean     not null default false,
    reason         text        not null default '',
    -- Why an approval could not apply, as an error code.
    failure        text        not null default '',
    result         jsonb,
    created_at     timestamptz not null default now(),
    expires_at     timestamptz not null,
    unique (org_id, number)
);
create index approval_requests_org_status_idx on approval_requests (org_id, status, created_at desc);
create index approval_requests_submitter_idx on approval_requests (org_id, submitter_id, created_at desc);

-- The keys a secret request touches, in the order shown.
create table approval_request_items (
    request_id   uuid not null references approval_requests (id) on delete cascade,
    position     int  not null,
    op           text not null check (op in ('create', 'update', 'delete', 'rollback')),
    secret_id    uuid,
    folder       text not null,
    key          text not null,
    -- The new name when the change renames the key.
    new_key      text,
    -- The version the change was made against; null for new keys.
    from_version int,
    primary key (request_id, position)
);
create index approval_request_items_secret_idx on approval_request_items (secret_id) where secret_id is not null;

-- +goose Down
drop table approval_request_items;
drop table approval_requests;
alter table kms_keys drop column protected;
