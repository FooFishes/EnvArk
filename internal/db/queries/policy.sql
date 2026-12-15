-- name: CreateRoleBinding :exec
insert into role_bindings (id, org_id, builtin_role, role_id, subject_type, subject_id)
values ($1, $2, $3, $4, $5, $6)
on conflict do nothing;

-- name: ListRoleBindingsForSubjects :many
select b.builtin_role, r.permissions
from role_bindings b
left join roles r on r.id = b.role_id
where b.org_id = @org_id
  and ((b.subject_type = 'user' and b.subject_id = @user_id)
       or (b.subject_type = 'group' and b.subject_id = any(@group_ids::uuid[])));

-- name: CreatePathPolicy :exec
insert into path_policies (id, org_id, project_id, subject_type, subject_id, scope, actions, expires_at, single_use, created_by)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10);

-- name: ListPathPoliciesForSubjects :many
select p.id, p.project_id, p.scope, p.actions
from path_policies p
where p.org_id = @org_id
  and (p.expires_at is null or p.expires_at > now())
  and ((p.subject_type = 'user' and p.subject_id = @user_id)
       or (p.subject_type = 'group' and p.subject_id = any(@group_ids::uuid[]))
       or (p.subject_type = 'machine' and p.subject_id = @machine_id));

-- name: DeleteScopePolicies :exec
-- Removes the policies naming one KMS key, certificate or issuing template when it is deleted.
delete from path_policies where project_id = $1 and scope = $2;

-- name: DeleteExpiredPathPolicies :many
-- Takes back temporary grants past their expiry, for the audit log.
with gone as (
    delete from path_policies where expires_at <= now()
    returning id, org_id, project_id, subject_type, subject_id, scope, actions, expires_at
)
select g.id, g.org_id, pr.name as project_name, g.subject_type, g.scope, g.actions, g.expires_at,
       coalesce(u.username, ug.name, m.name, '')::text as subject_name
from gone g
join projects pr on pr.id = g.project_id
left join users u on g.subject_type = 'user' and u.id = g.subject_id
left join user_groups ug on g.subject_type = 'group' and ug.id = g.subject_id
left join machine_identities m on g.subject_type = 'machine' and m.id = g.subject_id;
