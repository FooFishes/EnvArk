-- name: CreateUser :exec
insert into users (id, username, email, email_verified_at, display_name, password_hash, is_instance_admin, password_changed_at)
values (@id, @username, @email, case when @email_verified::boolean then now() end, @display_name, @password_hash, @is_instance_admin, now());

-- name: GetUserByID :one
select * from users where id = $1;

-- name: GetUserByUsername :one
select * from users where lower(username) = lower(@username::text);

-- name: SetUserPassword :exec
update users set password_hash = $2, password_changed_at = now(), updated_at = now() where id = $1;

-- name: RemoveUserPassword :exec
update users set password_hash = null, updated_at = now() where id = $1;

-- name: SetUserTOTP :exec
update users set totp_secret = $2, totp_enabled_at = $3, updated_at = now() where id = $1;

-- name: CreateOrg :exec
insert into orgs (id, slug, name, master_key, settings) values ($1, $2, $3, $4, $5);

-- name: GetOrgBySlug :one
select * from orgs where slug = $1;

-- name: GetOrgByID :one
select * from orgs where id = $1;

-- name: UpdateOrgSettings :exec
update orgs set settings = $2 where id = $1;

-- name: AddOrgMember :exec
insert into org_members (org_id, user_id) values ($1, $2) on conflict do nothing;

-- name: GetOrgMember :one
select * from org_members where org_id = $1 and user_id = $2;

-- name: ListUserOrgs :many
select o.id, o.slug, o.name
from orgs o
join org_members m on m.org_id = o.id
where m.user_id = $1 and m.disabled_at is null
order by o.created_at;

-- name: ListUserGroupIDs :many
select g.id
from user_group_members gm
join user_groups g on g.id = gm.group_id
where gm.user_id = $1 and g.org_id = $2;
