-- name: ListIdentityProviders :many
select p.*, (select count(*) from users u where u.idp_id = p.id)::int as user_count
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

-- name: ClearIdentityProviderSubjects :many
-- Unbinds the users of a provider before it is removed; they keep their
-- account but cannot log in: any password they have is cleared too. Returns
-- them, so their logins can be ended.
update users set idp_subject = null, password_hash = null, updated_at = now() where idp_id = $1
returning id;

-- name: ListIdentityProviderUserOrgs :many
-- The organizations the users of a provider belong to, in a fixed order so
-- that their rows are always locked in the same order.
select distinct m.org_id from org_members m join users u on u.id = m.user_id
where u.idp_id = $1
order by m.org_id;

-- name: GetUserByIdentity :one
select * from users where idp_id = @idp_id and idp_subject = @subject::text;

-- name: ListUsersByEmail :many
-- Candidates for binding a first single sign-on login; the caller applies the rules.
select * from users where lower(email) = lower(@email::text) order by created_at;

-- name: BindUserIdentity :execrows
update users set idp_subject = @subject::text, updated_at = now()
where id = @id and idp_id = @idp_id and idp_subject is null;

-- name: SetUserIdentityProvider :exec
update users set idp_id = $2, idp_subject = null, updated_at = now() where id = $1;

-- name: CountUnboundProviderUsersByEmail :one
select count(*)::int from users
where idp_id = @idp_id and idp_subject is null and lower(email) = lower(@email::text);

-- name: ListOrgMemberLogins :many
-- How each member of an organization logs in and which second factors they have.
select u.id, u.idp_id, p.name as idp_name, (u.password_hash is not null)::boolean as has_password,
       (select count(*) from passkeys k where k.user_id = u.id)::int as passkey_count
from org_members m
join users u on u.id = m.user_id
left join identity_providers p on p.id = u.idp_id
where m.org_id = $1;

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
