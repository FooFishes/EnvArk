-- name: ListIdentityProviders :many
select p.*, (select count(*) from user_identities d where d.idp_id = p.id)::int as user_count
from identity_providers p
order by lower(p.name);

-- name: GetIdentityProvider :one
select * from identity_providers where id = $1;

-- name: CreateIdentityProvider :exec
insert into identity_providers (id, name, issuer, client_id, client_secret, client_secret_key, updated_by, updated_by_name)
values ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: UpdateIdentityProvider :exec
update identity_providers
set name = $2, issuer = $3, client_id = $4, client_secret = $5, client_secret_key = $6,
    updated_at = now(), updated_by = $7, updated_by_name = $8
where id = $1;

-- name: DeleteIdentityProvider :execrows
delete from identity_providers where id = $1;

-- name: ListIdentityProviderUserIDs :many
-- Locks the users with an identity at a provider, before it is removed.
select u.id from users u
where exists (select 1 from user_identities d where d.user_id = u.id and d.idp_id = $1)
order by u.id
for update;

-- name: ListIdentityProviderUserOrgs :many
-- The organizations the users of a provider belong to, in a fixed order so
-- that their rows are always locked in the same order.
select distinct m.org_id from org_members m join user_identities d on d.user_id = m.user_id
where d.idp_id = $1
order by m.org_id;

-- name: ListIdentityProviderUsers :many
-- The users with an identity at each provider, once per organization they
-- belong to.
select d.idp_id, u.username, u.display_name,
       (u.password_hash is not null
        or exists (select 1 from user_identities x where x.user_id = u.id and x.idp_id <> d.idp_id))::boolean as other_login,
       o.slug as org_slug, o.name as org_name
from user_identities d
join users u on u.id = d.user_id
left join org_members m on m.user_id = u.id
left join orgs o on o.id = m.org_id
order by lower(u.username), o.slug;

-- name: GetUserByIdentity :one
select u.* from users u join user_identities d on d.user_id = u.id
where d.idp_id = @idp_id and d.subject = @subject;

-- name: ListUsersByEmail :many
-- The accounts with an email, verified or not. An account nobody has used
-- yet, which an administrator added without a password, is unclaimed.
select sqlc.embed(u),
       (u.password_hash is null and not u.is_instance_admin
        and not exists (select 1 from user_identities d where d.user_id = u.id)
        and not exists (select 1 from passkeys k where k.user_id = u.id))::boolean as unclaimed
from users u
where lower(u.email) = lower(@email::text)
order by u.created_at;

-- name: CreateUserIdentity :exec
insert into user_identities (user_id, idp_id, subject, email, last_used_at)
values (@user_id, @idp_id, @subject, @email, sqlc.narg(last_used_at));

-- name: UseUserIdentity :exec
update user_identities set last_used_at = now(), email = @email
where idp_id = @idp_id and subject = @subject;

-- name: DeleteUserIdentity :execrows
delete from user_identities where user_id = $1 and idp_id = $2;

-- name: ListUserIdentities :many
select d.idp_id, p.name, d.email, d.created_at, d.last_used_at
from user_identities d join identity_providers p on p.id = d.idp_id
where d.user_id = $1
order by lower(p.name);

-- name: CanUserLogIn :one
-- Whether the user has a login method that the instance allows.
select can_log_in(@id::uuid)::boolean;

-- name: MarkUserEmailVerified :exec
update users set email_verified_at = now(), updated_at = now() where id = $1 and email_verified_at is null;

-- name: ListOrgMemberLogins :many
-- How each member of an organization logs in and which second factors they have.
select u.id, (u.password_hash is not null)::boolean as has_password,
       (select count(*) from passkeys k where k.user_id = u.id)::int as passkey_count
from org_members m
join users u on u.id = m.user_id
where m.org_id = $1;

-- name: ListOrgMemberIdentities :many
select d.user_id, d.idp_id, p.name
from org_members m
join user_identities d on d.user_id = m.user_id
join identity_providers p on p.id = d.idp_id
where m.org_id = $1
order by lower(p.name);

-- name: ListUserPasskeys :many
select * from passkeys where user_id = $1 order by created_at, id;

-- name: CountUserPasskeys :one
select count(*)::int from passkeys where user_id = $1;

-- name: CreatePasskey :exec
insert into passkeys (id, user_id, rp_id, credential_id, credential, sign_count, name)
values ($1, $2, $3, $4, $5, $6, $7);

-- name: UpdatePasskeyUse :execrows
-- Records a successful assertion. The counter only moves forward, so two
-- concurrent uses of one assertion cannot both succeed.
update passkeys set credential = @credential, sign_count = @sign_count, last_used_at = now()
where id = @id and (sign_count < @sign_count or (sign_count = 0 and @sign_count::bigint = 0));

-- name: DeletePasskey :execrows
delete from passkeys where id = $1 and user_id = $2;
