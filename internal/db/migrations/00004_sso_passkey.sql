-- +goose Up

-- OIDC identity providers for single sign-on, connected by the instance
-- administrator. The client secret is sealed with a per-row data key that the
-- system key wraps; both are bound to the row id.
create table identity_providers (
    id                uuid primary key,
    name              text        not null,
    issuer            text        not null,
    client_id         text        not null,
    client_secret     bytea       not null,
    client_secret_key bytea       not null,
    created_at        timestamptz not null default now(),
    updated_at        timestamptz not null default now(),
    updated_by        uuid,
    updated_by_name   text        not null default ''
);
create unique index identity_providers_name_key on identity_providers (lower(name));

-- A user who logs in through an identity provider. The subject is bound on
-- the first login and identifies the user from then on.
alter table users add column idp_id uuid references identity_providers (id) on delete set null;
alter table users add column idp_subject text;
create unique index users_idp_subject_key on users (idp_id, idp_subject) where idp_subject is not null;
create index users_idp_idx on users (idp_id) where idp_id is not null;

-- Passkeys bound as a second factor. The credential column keeps the full
-- WebAuthn credential record; sign_count mirrors its counter.
create table passkeys (
    id            uuid primary key,
    user_id       uuid        not null references users (id) on delete cascade,
    rp_id         text        not null,
    credential_id bytea       not null,
    credential    jsonb       not null,
    sign_count    bigint      not null default 0,
    name          text        not null,
    created_at    timestamptz not null default now(),
    last_used_at  timestamptz
);
create unique index passkeys_credential_key on passkeys (rp_id, credential_id);
create index passkeys_user_idx on passkeys (user_id);

-- +goose Down
drop table passkeys;
drop index users_idp_idx;
drop index users_idp_subject_key;
alter table users drop column idp_subject;
alter table users drop column idp_id;
drop table identity_providers;
