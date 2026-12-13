-- +goose Up

-- A one-time registration token of a gateway, made in the Web console and
-- typed into envarkd --gateway on the server inside the private network.
-- Only its SHA-256 is kept. A token for an existing gateway replaces that
-- gateway's certificate when used.
create table gateway_tokens (
    id              uuid primary key,
    org_id          uuid        not null references orgs (id) on delete cascade,
    name            text        not null,
    gateway_id      uuid references gateways (id) on delete cascade,
    token_hash      bytea       not null unique,
    expires_at      timestamptz not null,
    used_at         timestamptz,
    created_by      uuid,
    created_by_name text        not null default '',
    created_at      timestamptz not null default now()
);
create index gateway_tokens_org_idx on gateway_tokens (org_id);

-- +goose Down
drop table gateway_tokens;
