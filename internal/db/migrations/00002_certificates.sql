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

-- One delivery of a sent reminder to one channel target: the console, a
-- webhook (target is its id) or an email address. Failed deliveries are
-- retried with backoff until they succeed or run out of attempts.
create table certificate_reminder_deliveries (
    id              uuid primary key,
    org_id          uuid        not null references orgs (id) on delete cascade,
    version_id      uuid        not null references certificate_versions (id) on delete cascade,
    days            int         not null,
    channel         text        not null check (channel in ('console', 'webhook', 'email')),
    target          text        not null,
    payload         jsonb       not null,
    status          text        not null default 'pending' check (status in ('pending', 'sent', 'failed')),
    attempts        int         not null default 0,
    last_error      text,
    next_attempt_at timestamptz not null default now(),
    delivered_at    timestamptz,
    created_at      timestamptz not null default now(),
    foreign key (version_id, days) references certificate_reminders (version_id, days) on delete cascade
);
create index certificate_reminder_deliveries_due_idx on certificate_reminder_deliveries (next_attempt_at) where status = 'pending';
create index certificate_reminder_deliveries_version_idx on certificate_reminder_deliveries (version_id);

-- +goose Down
drop table certificate_reminder_deliveries;
drop table certificate_reminders;
drop table certificate_versions;
drop table certificates;
