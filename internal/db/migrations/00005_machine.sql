-- +goose Up

-- Machine identities: AppRoles and OIDC federation trust rules. Both can hold
-- path policies (path_policies.subject_type = 'machine').
create table machine_identities (
    id                uuid primary key,
    org_id            uuid        not null references orgs (id) on delete cascade,
    kind              text        not null check (kind in ('approle', 'oidc')),
    name              text        not null,
    -- Raised when the credentials or the trust conditions change; access
    -- tokens issued under an older generation stop working.
    token_generation  int         not null default 0,
    last_auth_at      timestamptz,
    created_by        uuid references users (id) on delete set null,
    created_at        timestamptz not null default now(),
    updated_at        timestamptz not null default now(),

    -- AppRole. Only a SHA-256 hash of the random secret is kept.
    client_id         text unique,
    secret_hash       bytea,
    secret_created_at timestamptz,
    ip_allowlist      text[]      not null default '{}',
    expires_at        timestamptz,
    max_renewals      int check (max_renewals > 0),
    renewals          int         not null default 0,

    -- OIDC federation.
    issuer            text,
    audience          text,
    repository        text,
    branches          text[]      not null default '{}',
    environment       text        not null default '',

    check (kind <> 'approle' or (client_id is not null and secret_hash is not null
                                 and expires_at is not null and max_renewals is not null)),
    check (kind <> 'oidc' or (issuer is not null and audience is not null and repository is not null))
);
create unique index machine_identities_name_key on machine_identities (org_id, lower(name));
create index machine_identities_issuer_idx on machine_identities (org_id, issuer) where kind = 'oidc';

-- +goose Down
delete from path_policies where subject_type = 'machine';
drop table machine_identities;
