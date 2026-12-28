-- +goose Up

-- An account may log in several ways side by side: a password and any number
-- of identity providers, one identity at each. The subject identifies the
-- person at the provider; the email is the one the provider last named.
create table user_identities (
    user_id      uuid        not null references users (id) on delete cascade,
    idp_id       uuid        not null references identity_providers (id) on delete cascade,
    subject      text        not null,
    email        text        not null default '',
    created_at   timestamptz not null default now(),
    last_used_at timestamptz,
    primary key (user_id, idp_id)
);
create unique index user_identities_subject_key on user_identities (idp_id, subject);

drop index users_idp_idx;
drop index users_idp_subject_key;
alter table users drop column idp_subject;
alter table users drop column idp_id;

-- Whether a user has a login method the instance allows: a password, which
-- instance administrators can always use, or an identity at a provider.
-- Passkeys and mailed links do not count, as a device may be lost and a mail
-- server fail. Methods are allowed unless the settings turn them off, as in
-- instance.LoginPolicyOf.
-- +goose StatementBegin
create function can_log_in(uid uuid) returns boolean
language sql stable as $$
    select exists (
        select 1 from users u
        where u.id = uid and u.password_hash is not null
          and (u.is_instance_admin
               or coalesce((select i.settings #>> '{login,password}' from instance i), 'true') <> 'false')
    ) or exists (
        select 1 from user_identities d
        where d.user_id = uid
          and coalesce((select i.settings #>> '{login,sso}' from instance i), 'true') <> 'false'
    )
$$;
-- +goose StatementEnd

-- +goose Down
drop function can_log_in(uuid);
alter table users add column idp_id uuid references identity_providers (id) on delete set null;
alter table users add column idp_subject text;
create unique index users_idp_subject_key on users (idp_id, idp_subject) where idp_subject is not null;
create index users_idp_idx on users (idp_id) where idp_id is not null;
drop table user_identities;
