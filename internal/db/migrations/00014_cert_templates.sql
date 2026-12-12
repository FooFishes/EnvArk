-- +goose Up

-- An issuing template of an intermediate CA. It belongs to a project, whose
-- path policies grant who issues within it.
create table cert_templates (
    id              uuid primary key,
    org_id          uuid        not null references orgs (id) on delete cascade,
    project_id      uuid        not null references projects (id) on delete cascade,
    ca_id           uuid        not null references certificate_authorities (id) on delete restrict,
    name            text        not null,
    description     text        not null default '',
    -- Names a certificate may carry: example.internal, or *.example.internal
    -- for every name below it.
    domains         text[]      not null default '{}',
    -- Addresses a certificate may carry, as CIDR blocks.
    ip_ranges       text[]      not null default '{}',
    usage           text        not null check (usage in ('server', 'client', 'both')),
    max_days        integer     not null check (max_days > 0),
    created_by      uuid,
    created_by_name text        not null default '',
    created_at      timestamptz not null default now(),
    updated_at      timestamptz not null default now()
);
create unique index cert_templates_name_key on cert_templates (project_id, name);
create index cert_templates_ca_idx on cert_templates (ca_id);

-- A certificate a private CA issued.
create table issued_certificates (
    id                uuid primary key,
    org_id            uuid        not null references orgs (id) on delete cascade,
    ca_id             uuid        not null references certificate_authorities (id) on delete cascade,
    template_id       uuid        references cert_templates (id) on delete set null,
    project_id        uuid        references projects (id) on delete set null,
    template_name     text        not null,
    serial            text        not null,
    common_name       text        not null,
    subject           text        not null,
    dns_names         text[]      not null default '{}',
    ip_addresses      text[]      not null default '{}',
    not_before        timestamptz not null,
    not_after         timestamptz not null,
    certificate       bytea       not null,
    -- csr when the caller kept the private key; server when EnvArk made it.
    key_source        text        not null check (key_source in ('csr', 'server')),
    issued_by_type    text        not null,
    issued_by_id      uuid,
    issued_by_name    text        not null,
    issued_at         timestamptz not null default now(),
    revoked_at        timestamptz,
    revocation_reason text,
    revoked_by_name   text        not null default ''
);
create unique index issued_certificates_serial_key on issued_certificates (ca_id, serial);
create index issued_certificates_ca_time_idx on issued_certificates (ca_id, issued_at desc);

-- +goose Down
drop table issued_certificates;
drop table cert_templates;
