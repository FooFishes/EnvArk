-- name: CreateAgentClient :exec
insert into agent_clients (id, name, redirect_uris) values ($1, $2, $3);

-- name: GetAgentClient :one
select * from agent_clients where id = $1;

-- name: DeleteUnusedAgentClients :exec
-- Registration is open to anyone, so registrations nobody authorized go away.
delete from agent_clients c
where c.created_at < now() - interval '30 days'
  and not exists (select 1 from agent_grants g where g.client_id = c.id::text);

-- name: CreateAgentGrant :exec
insert into agent_grants (id, user_id, org_id, client_id, client_name, write, asks_write, all_projects, manage, expires_at)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10);

-- name: AddAgentGrantProject :exec
insert into agent_grant_projects (grant_id, project_id, environments) values ($1, $2, $3);

-- name: GetAgentGrant :one
-- A grant together with the account it acts for and its organization.
select g.*, u.username, u.display_name, u.disabled_at, u.is_instance_admin, o.slug as org_slug, o.name as org_name
from agent_grants g
join users u on u.id = g.user_id
join orgs o on o.id = g.org_id
where g.id = $1;

-- name: ListAgentGrantProjects :many
select gp.grant_id, gp.project_id, gp.environments, p.name
from agent_grant_projects gp
join projects p on p.id = gp.project_id
where gp.grant_id = any(sqlc.arg(grant_ids)::uuid[])
order by p.name;

-- name: ListUserAgentGrants :many
select g.id, g.client_id, g.client_name, g.write, g.asks_write, g.all_projects, g.manage, g.created_at, g.last_used_at, g.expires_at, o.slug as org_slug, o.name as org_name
from agent_grants g
join orgs o on o.id = g.org_id
where g.user_id = $1 and g.expires_at > now()
order by g.created_at desc;

-- name: GetUserAgentGrantForUpdate :one
select * from agent_grants where id = $1 and user_id = $2 and expires_at > now() for update;

-- name: UpdateAgentGrant :exec
update agent_grants set write = $2, all_projects = $3, manage = $4, narrowed_at = coalesce(sqlc.narg(narrowed_at), narrowed_at)
where id = $1;

-- name: DeleteAgentGrantProjects :exec
delete from agent_grant_projects where grant_id = $1;

-- name: TouchAgentGrant :exec
-- Records use at most once a minute, so reads do not write on every request.
update agent_grants set last_used_at = now()
where id = $1 and last_used_at < now() - interval '1 minute';

-- name: DeleteAgentGrant :one
delete from agent_grants where id = $1 and user_id = $2 returning client_name, org_id;

-- name: DeleteAllUserAgentGrants :exec
-- Ends everything a user granted to agents, e.g. after their login method
-- changed. A new password or a disabled account is handled by the
-- users_end_agent_grants trigger instead.
delete from agent_grants where user_id = $1;

-- name: DeleteExpiredAgentGrants :exec
delete from agent_grants where expires_at < now();

-- name: CreateAgentToken :exec
insert into agent_tokens (token_hash, grant_id, kind, expires_at) values ($1, $2, $3, $4);

-- name: GetAgentToken :one
select * from agent_tokens where token_hash = $1 and kind = $2;

-- name: GetAgentTokenForUpdate :one
select * from agent_tokens where token_hash = $1 and kind = 'refresh' for update;

-- name: UseAgentToken :exec
update agent_tokens set used_at = now() where token_hash = $1;

-- name: DeleteExpiredAgentTokens :exec
delete from agent_tokens where grant_id = $1 and expires_at < now();
