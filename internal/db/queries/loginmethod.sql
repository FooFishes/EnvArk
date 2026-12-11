-- name: SetUserLocalLogin :exec
-- Makes a user log in with a password. The identity provider and its subject
-- link go with the old login method.
update users
set password_hash = @password_hash::text, password_changed_at = now(),
    idp_id = null, idp_subject = null, updated_at = now()
where id = @id;

-- name: SetUserProviderLogin :exec
-- Makes a user log in through an identity provider. The password and any
-- subject link go, so the next login through the provider links the user again
-- by the provider-verified email, as on a first login.
update users
set password_hash = null, idp_id = @idp_id::uuid, idp_subject = null, updated_at = now()
where id = @id;

-- name: ListIdentityProviderUsers :many
-- The users who log in through each identity provider, once per organization
-- they belong to.
select u.idp_id::uuid as idp_id, u.username, u.display_name,
       o.slug as org_slug, o.name as org_name
from users u
left join org_members m on m.user_id = u.id
left join orgs o on o.id = m.org_id
where u.idp_id is not null
order by lower(u.username), o.slug;
