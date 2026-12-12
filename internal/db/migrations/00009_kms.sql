-- +goose Up

-- A KMS key of a project. The private key (or the symmetric key) never
-- leaves the server: it is sealed with the project master key and bound to
-- the key id.
create table kms_keys (
    id           uuid primary key,
    org_id       uuid        not null references orgs (id) on delete cascade,
    project_id   uuid        not null references projects (id) on delete cascade,
    name         text        not null,
    description  text        not null default '',
    purpose      text        not null check (purpose in ('sign', 'encrypt')),
    algorithm    text        not null check (algorithm in ('ecdsa-p256', 'ecdsa-p384', 'rsa-2048', 'rsa-3072', 'rsa-4096', 'aes-256-gcm')),
    -- The public key as DER (SubjectPublicKeyInfo); null for symmetric keys.
    public_key   bytea,
    material     bytea       not null,
    created_by   uuid,
    created_by_name text     not null default '',
    created_at   timestamptz not null default now(),
    last_used_at timestamptz
);
create unique index kms_keys_name_key on kms_keys (project_id, name);
create index kms_keys_org_idx on kms_keys (org_id);

-- Each use of a key: who, what and when. Sign and verify record the digest.
create table kms_usage (
    id          uuid primary key,
    key_id      uuid        not null references kms_keys (id) on delete cascade,
    operation   text        not null check (operation in ('sign', 'verify', 'encrypt', 'decrypt')),
    digest      bytea,
    actor_type  text        not null,
    actor_id    uuid,
    actor_name  text        not null,
    ip          text,
    occurred_at timestamptz not null default now()
);
create index kms_usage_key_time_idx on kms_usage (key_id, occurred_at desc, id desc);

-- +goose Down
drop table kms_usage;
drop table kms_keys;
