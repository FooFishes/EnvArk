-- +goose Up

-- Private certificate authorities of an organization: root CAs and the
-- intermediate CAs below them. The private key is sealed with the
-- organization master key.
create table certificate_authorities (
    id              uuid primary key,
    org_id          uuid        not null references orgs (id) on delete cascade,
    parent_id       uuid        references certificate_authorities (id) on delete restrict,
    name            text        not null,
    description     text        not null default '',
    kind            text        not null check (kind in ('root', 'intermediate')),
    algorithm       text        not null check (algorithm in ('ecdsa-p256', 'ecdsa-p384', 'rsa-2048', 'rsa-3072', 'rsa-4096')),
    -- The CA certificate as DER.
    certificate     bytea       not null,
    private_key     bytea       not null,
    subject         text        not null,
    serial          text        not null,
    not_before      timestamptz not null,
    not_after       timestamptz not null,
    created_by      uuid,
    created_by_name text        not null default '',
    created_at      timestamptz not null default now()
);
create unique index certificate_authorities_name_key on certificate_authorities (org_id, name);
create index certificate_authorities_parent_idx on certificate_authorities (parent_id);

-- +goose Down
drop table certificate_authorities;
