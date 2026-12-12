-- +goose Up

-- Revocation of private CAs, and the certificate revocation list (CRL) each
-- CA signs for what it issued.
alter table certificate_authorities
    add column revoked_at        timestamptz,
    add column revocation_reason text,
    add column revoked_by_name   text        not null default '',
    -- The last CRL the CA signed, as DER, its number and when it was signed.
    add column crl               bytea,
    add column crl_number        bigint      not null default 0,
    add column crl_signed_at     timestamptz;

-- What a CA has revoked: the CAs it signed and, later, the certificates it
-- issued. The entry stays after the revoked CA or certificate is deleted.
create table ca_revocations (
    id              uuid primary key,
    issuer_id       uuid        not null references certificate_authorities (id) on delete cascade,
    serial          text        not null,
    kind            text        not null check (kind in ('ca', 'certificate')),
    name            text        not null,
    subject         text        not null,
    reason          text        not null,
    revoked_at      timestamptz not null default now(),
    revoked_by_name text        not null default ''
);
create unique index ca_revocations_serial_key on ca_revocations (issuer_id, serial);

-- +goose Down
drop table ca_revocations;
alter table certificate_authorities
    drop column revoked_at,
    drop column revocation_reason,
    drop column revoked_by_name,
    drop column crl,
    drop column crl_number,
    drop column crl_signed_at;
