-- name: ListMachineIdentities :many
select * from machine_identities where org_id = $1 order by lower(name);

-- name: ListOrgMachineSubjects :many
-- Names and kinds of every machine identity, for path policy subjects.
select id, kind, name from machine_identities where org_id = $1 order by lower(name);

-- name: GetMachineIdentity :one
select * from machine_identities where org_id = $1 and id = $2;

-- name: GetMachineIdentityByID :one
select * from machine_identities where id = $1;

-- name: GetAppRoleByClientID :one
select * from machine_identities where client_id = $1 and kind = 'approle';

-- name: ListTrustRulesByIssuer :many
select * from machine_identities
where org_id = $1 and kind = 'oidc' and issuer = $2
order by lower(name);

-- name: CreateAppRole :exec
insert into machine_identities (
    id, org_id, kind, name, created_by,
    client_id, secret_hash, secret_created_at, ip_allowlist, expires_at, max_renewals
) values (
    @id, @org_id, 'approle', @name, @created_by,
    @client_id, @secret_hash, now(), @ip_allowlist::text[], @expires_at, @max_renewals
);

-- name: UpdateAppRole :exec
update machine_identities
set name = @name, ip_allowlist = @ip_allowlist::text[], expires_at = @expires_at,
    max_renewals = @max_renewals, updated_at = now()
where org_id = @org_id and id = @id and kind = 'approle';

-- name: SetAppRoleSecret :exec
-- A new secret starts a new credential: earlier tokens stop working and the
-- renewal count starts over.
update machine_identities
set secret_hash = @secret_hash, secret_created_at = now(), renewals = 0,
    token_generation = token_generation + 1, updated_at = now()
where org_id = @org_id and id = @id and kind = 'approle';

-- name: RenewAppRole :one
-- Counts one renewal unless the AppRole expired or used up its renewals.
update machine_identities
set renewals = renewals + 1, last_auth_at = now()
where id = $1 and kind = 'approle' and renewals < max_renewals and expires_at > now()
returning renewals, max_renewals, expires_at;

-- name: CreateTrustRule :exec
insert into machine_identities (
    id, org_id, kind, name, created_by, issuer, audience, repository, branches, environment
) values (
    @id, @org_id, 'oidc', @name, @created_by, @issuer, @audience, @repository, @branches::text[], @environment
);

-- name: UpdateTrustRule :exec
update machine_identities
set name = @name, issuer = @issuer, audience = @audience, repository = @repository,
    branches = @branches::text[], environment = @environment,
    token_generation = token_generation + (case when @conditions_changed::boolean then 1 else 0 end),
    updated_at = now()
where org_id = @org_id and id = @id and kind = 'oidc';

-- name: DeleteMachineIdentity :exec
delete from machine_identities where org_id = $1 and id = $2;

-- name: TouchMachineAuth :exec
update machine_identities set last_auth_at = now() where id = $1;

-- name: ListMachinePathPolicies :many
select p.id, p.project_id, pr.name as project_name, p.scope, p.actions, p.expires_at, p.single_use, p.created_at
from path_policies p
join projects pr on pr.id = p.project_id
where p.org_id = @org_id and p.subject_type = 'machine' and p.subject_id = @machine_id
  and (p.expires_at is null or p.expires_at > now())
order by p.created_at, p.id;

-- name: CountMachinePathPolicies :many
select p.subject_id, count(*)::int as policies
from path_policies p
where p.org_id = $1 and p.subject_type = 'machine' and (p.expires_at is null or p.expires_at > now())
group by p.subject_id;
