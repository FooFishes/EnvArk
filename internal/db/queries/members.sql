-- name: ListOrgMembers :many
select u.id, u.username, u.email, u.display_name, u.totp_enabled_at, u.is_instance_admin,
       u.disabled_at, m.disabled_at as member_disabled_at, u.last_login_at, m.joined_at,
       (select count(*) from org_members x where x.user_id = u.id)::int as org_count
from org_members m
join users u on u.id = m.user_id
where m.org_id = $1
order by lower(u.username);

-- name: SetUserDisabled :exec
update users set disabled_at = $2, updated_at = now() where id = $1;

-- name: SetUserLastLogin :exec
update users set last_login_at = now() where id = $1;

-- name: ListOrgGroupMemberships :many
select gm.group_id, gm.user_id, gm.added_at
from user_group_members gm
join user_groups g on g.id = gm.group_id
where g.org_id = $1;

-- name: ListGroups :many
select * from user_groups where org_id = $1 order by lower(name);

-- name: GetGroup :one
select * from user_groups where org_id = $1 and id = $2;

-- name: CreateGroup :exec
insert into user_groups (id, org_id, name, description) values ($1, $2, $3, $4);

-- name: UpdateGroup :exec
update user_groups set name = $3, description = $4 where org_id = $1 and id = $2;

-- name: DeleteGroup :exec
delete from user_groups where org_id = $1 and id = $2;

-- name: AddGroupMember :exec
insert into user_group_members (group_id, user_id) values ($1, $2) on conflict do nothing;

-- name: RemoveGroupMember :execrows
delete from user_group_members where group_id = $1 and user_id = $2;

-- name: ListRoles :many
select * from roles where org_id = $1 order by lower(name);

-- name: GetRole :one
select * from roles where org_id = $1 and id = $2;

-- name: CreateRole :exec
insert into roles (id, org_id, name, description, permissions) values ($1, $2, $3, $4, $5);

-- name: UpdateRole :exec
update roles set name = $3, description = $4, permissions = $5, updated_at = now()
where org_id = $1 and id = $2;

-- name: DeleteRole :exec
delete from roles where org_id = $1 and id = $2;

-- name: ListOrgRoleBindings :many
select * from role_bindings where org_id = $1 order by created_at, id;

-- name: GetRoleBinding :one
select * from role_bindings where org_id = $1 and id = $2;

-- name: DeleteRoleBinding :exec
delete from role_bindings where org_id = $1 and id = $2;

-- name: DeleteRoleBindingsForSubject :exec
delete from role_bindings where org_id = $1 and subject_type = $2 and subject_id = $3;

-- name: LockOrgAdmins :exec
-- Serializes the changes that check an organization keeps an administrator
-- who can log in: each locks the organization row before counting, so two
-- changes cannot both count the other's administrator. The lock does not
-- block rows that only reference the organization.
select 1 from orgs where id = $1 for no key update;

-- name: CountActiveOrgAdmins :one
-- Enabled organization members who can log in, with a password or through
-- an identity provider, and hold the organization administrator role,
-- directly or through a user group. A user of a removed identity provider
-- has neither and cannot log in.
select count(distinct u.id)::int
from users u
join org_members m on m.user_id = u.id and m.org_id = @org_id and m.disabled_at is null
where u.disabled_at is null
  and (u.password_hash is not null or u.idp_id is not null)
  and exists (
    select 1 from role_bindings b
    where b.org_id = @org_id and b.builtin_role = 'org_admin'
      and ((b.subject_type = 'user' and b.subject_id = u.id)
           or (b.subject_type = 'group' and b.subject_id in (
                 select gm.group_id from user_group_members gm where gm.user_id = u.id))));

-- name: ListOrgPathPolicies :many
select p.id, p.project_id, pr.name as project_name, p.subject_type, p.subject_id, p.scope, p.actions,
       p.expires_at, p.single_use, p.created_by, p.created_at
from path_policies p
join projects pr on pr.id = p.project_id
where p.org_id = $1 and (p.expires_at is null or p.expires_at > now())
order by p.created_at, p.id;

-- name: GetPathPolicy :one
select * from path_policies where org_id = $1 and id = $2;

-- name: DeletePathPolicy :exec
delete from path_policies where org_id = $1 and id = $2;

-- name: DeletePathPoliciesForSubject :exec
delete from path_policies where org_id = $1 and subject_type = $2 and subject_id = $3;

-- name: ListProjectLiveKeys :many
select e.name as environment, f.path as folder, s.key
from secrets s
join folders f on f.id = s.folder_id
join environments e on e.id = s.environment_id
where e.project_id = $1 and s.deleted_at is null and f.deleted_at is null
order by e.position, f.path, s.key;

-- name: ListInstanceAdmins :many
-- Locks the rows so that two removals cannot both leave the other in place.
select id, username, display_name, email, disabled_at,
       (disabled_at is null and (password_hash is not null or idp_id is not null))::boolean as can_log_in
from users
where is_instance_admin
order by lower(username)
for update;

-- name: SetInstanceAdmin :exec
update users set is_instance_admin = @is_instance_admin where id = @id;

-- name: CountActiveInstanceAdmins :one
-- Instance administrators who can log in.
select count(*) from users
where is_instance_admin and disabled_at is null and (password_hash is not null or idp_id is not null);
