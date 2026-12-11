-- +goose Up

-- Hosted certificates. Each upload is a version; the certificate shows its
-- current version, older versions stay downloadable.
create table certificates (
    id              uuid primary key,
    org_id          uuid        not null references orgs (id) on delete cascade,
    name            text        not null check (name ~ '^[a-z0-9][a-z0-9-]{0,62}$'),
    category        text        not null check (category in ('web', 'mobile', 'payment', 'client')),
    current_version int         not null,
    created_at      timestamptz not null default now(),
    updated_at      timestamptz not null default now(),
    unique (org_id, name)
);

create table certificate_versions (
    id               uuid primary key,
    certificate_id   uuid        not null references certificates (id) on delete cascade,
    version          int         not null,
    -- The format of the uploaded file: pem, der, pkcs12, jks or pkcs8 (a key without a certificate).
    source_format    text        not null check (source_format in ('pem', 'der', 'pkcs12', 'jks', 'pkcs8')),
    file_name        text        not null default '',
    size             int         not null,
    -- Subject of the leaf certificate, for the list and its search.
    subject          text        not null default '',
    -- Null when the upload holds no X.509 certificate.
    not_before       timestamptz,
    not_after        timestamptz,
    has_private_key  boolean     not null,
    chain_complete   boolean,
    -- Everything parsed from the certificates; never contains key material.
    details          jsonb       not null,
    -- The certificates and the private key as one PEM document, sealed with a
    -- data key that is wrapped by the organization key. Both bind to id.
    ciphertext       bytea       not null,
    data_key         bytea       not null,
    uploaded_by      uuid,
    uploaded_by_name text        not null,
    created_at       timestamptz not null default now(),
    unique (certificate_id, version)
);
create index certificate_versions_not_after_idx on certificate_versions (not_after) where not_after is not null;

-- Expiry reminders already sent: at most one per version and reminder point.
create table certificate_reminders (
    version_id uuid        not null references certificate_versions (id) on delete cascade,
    days       int         not null,
    sent_at    timestamptz not null default now(),
    primary key (version_id, days)
);

-- +goose Down
drop table certificate_reminders;
drop table certificate_versions;
drop table certificates;
