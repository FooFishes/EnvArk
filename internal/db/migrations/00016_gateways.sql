-- +goose Up

-- The certificate authority of gateways: it signs the mTLS client
-- certificates of gateways and the server certificate of the gateway port.
-- Its private key is sealed with the system key.
create table gateway_ca (
    id         smallint primary key default 1 check (id = 1),
    cert       bytea       not null,
    key_sealed bytea       not null,
    created_at timestamptz not null default now()
);

-- A gateway inside a private network: envarkd --gateway, which keeps one
-- mTLS connection to the server and carries connections to databases there.
-- Only the certificate whose serial is current, or the one it replaced
-- while a renewal is under way, may connect.
create table gateways (
    id                uuid primary key,
    org_id            uuid        not null references orgs (id) on delete cascade,
    name              text        not null,
    serial            text        not null,
    prev_serial       text,
    not_after         timestamptz not null,
    created_by        uuid,
    created_by_name   text        not null default '',
    created_at        timestamptz not null default now(),
    last_connected_at timestamptz,
    last_address      text        not null default '',
    hostname          text        not null default '',
    version           text        not null default '',
    -- Kept a little ahead of now by the server replica the gateway is
    -- connected to; past or null means offline.
    online_until      timestamptz
);
create unique index gateways_name_key on gateways (org_id, name);

-- A database reached through a gateway; none dials directly.
alter table databases add column gateway_id uuid references gateways (id);

-- +goose Down
alter table databases drop column gateway_id;
drop table gateways;
drop table gateway_ca;
