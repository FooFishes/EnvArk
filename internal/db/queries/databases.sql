-- name: ListDatabases :many
select d.id, d.org_id, d.project_id, d.name, d.kind, d.host, d.port, d.database_name, d.username, d.tls,
       d.grant_roles, d.grant_acl, d.created_by_name, d.created_at, d.updated_at, p.name as project_name,
       coalesce(g.name, '')::text as gateway_name,
       coalesce(rc.n, 0)::int as rotations, coalesce(cc.n, 0)::int as live_credentials
from databases d
join projects p on p.id = d.project_id
left join gateways g on g.id = d.gateway_id
left join (select database_id, count(*) as n from db_rotations group by database_id) rc on rc.database_id = d.id
left join (select database_id, count(*) as n from db_credentials where dropped_at is null group by database_id) cc on cc.database_id = d.id
where d.org_id = $1
order by p.name, d.name;

-- name: GetDatabase :one
select d.*, p.name as project_name
from databases d
join projects p on p.id = d.project_id
where d.project_id = $1 and d.name = $2;

-- name: GetDatabaseByID :one
select d.*, p.name as project_name
from databases d
join projects p on p.id = d.project_id
where d.id = $1;

-- name: CreateDatabase :exec
insert into databases (id, org_id, project_id, name, kind, host, port, database_name, username, password, tls,
                       grant_roles, grant_acl, gateway_id, created_by, created_by_name)
values (@id, @org_id, @project_id, @name, @kind, @host, @port, @database_name, @username, @password, @tls,
        @grant_roles, @grant_acl, @gateway_id, @created_by, @created_by_name);

-- name: UpdateDatabase :exec
update databases
set name = @name, host = @host, port = @port, database_name = @database_name, username = @username,
    password = @password, tls = @tls, grant_roles = @grant_roles, grant_acl = @grant_acl,
    gateway_id = @gateway_id, updated_at = now()
where id = @id;

-- name: DeleteDatabase :exec
delete from databases where id = $1;

-- name: ListDatabaseDependents :many
-- What keeps a database from being deleted: its rotations and the temporary
-- accounts still in the database.
select 'rotation'::text as kind, r.username, e.name::text as environment, f.path::text as folder, s.key::text as key
from db_rotations r
join secrets s on s.id = r.secret_id
join environments e on e.id = s.environment_id
join folders f on f.id = s.folder_id
where r.database_id = @database_id
union all
select 'credential'::text, c.username, ''::text, ''::text, ''::text
from db_credentials c
where c.database_id = @database_id and c.dropped_at is null
order by 1, 2;

-- name: ListRotations :many
select r.id, r.database_id, d.name as database_name, d.kind as database_kind, d.project_id, p.name as project_name,
       r.secret_id, e.name as environment, f.path as folder, s.key, r.username, r.period_days, r.next_at,
       r.last_rotated_at, r.last_attempt_at, r.last_status, r.last_error_code, r.last_error,
       r.created_by_name, r.created_at
from db_rotations r
join databases d on d.id = r.database_id
join projects p on p.id = d.project_id
join secrets s on s.id = r.secret_id
join environments e on e.id = s.environment_id
join folders f on f.id = s.folder_id
where d.org_id = $1
order by p.name, d.name, e.name, f.path, s.key;

-- name: GetRotation :one
select r.*, d.org_id, d.project_id, d.name as database_name, p.name as project_name
from db_rotations r
join databases d on d.id = r.database_id
join projects p on p.id = d.project_id
where r.id = $1;

-- name: GetRotationBySecret :one
select * from db_rotations where secret_id = $1;

-- name: CreateRotation :exec
insert into db_rotations (id, database_id, secret_id, username, period_days, next_at, created_by, created_by_name)
values (@id, @database_id, @secret_id, @username, @period_days, @next_at, @created_by, @created_by_name);

-- name: UpdateRotationPeriod :exec
update db_rotations
set period_days = @period_days,
    next_at = coalesce(last_rotated_at, created_at) + make_interval(days => @period_days::int)
where id = @id;

-- name: DeleteRotation :exec
delete from db_rotations where id = $1;

-- name: RotatedSecretIDs :many
-- Which of the keys have automatic rotation on.
select secret_id from db_rotations where secret_id = any(@ids::uuid[]);

-- name: ClaimDueRotation :one
-- Takes the rotation that is due first and holds it for the lease.
update db_rotations
set lease_until = now() + make_interval(secs => @lease_seconds::float8)
-- A database behind a gateway is taken by the replica the gateway is
-- connected to; one offline everywhere is taken anywhere, to record the failure.
where id = (
    select r.id from db_rotations r
    join databases d on d.id = r.database_id
    left join gateways g on g.id = d.gateway_id
    where r.next_at <= now() and (r.lease_until is null or r.lease_until < now())
      and (d.gateway_id is null or d.gateway_id = any(@gateways::uuid[])
           or g.online_until is null or g.online_until < now())
    order by r.next_at
    limit 1
    for update of r skip locked
)
returning id;

-- name: LeaseRotation :one
-- Holds one rotation for 立即轮换; fails when a worker holds it.
update db_rotations
set lease_until = now() + make_interval(secs => @lease_seconds::float8)
where id = @id and (lease_until is null or lease_until < now())
returning id;

-- name: SetRotationPending :exec
update db_rotations set pending_password = $2, pending_set = false where id = $1;

-- name: MarkRotationPendingSet :exec
-- The database accepted the pending password.
update db_rotations set pending_set = true where id = $1;

-- name: FinishRotation :exec
update db_rotations
set pending_password = null, pending_set = false, lease_until = null, last_rotated_at = now(), last_attempt_at = now(),
    last_status = 'success', last_error_code = null, last_error = null,
    next_at = now() + period_days * interval '1 day'
where id = $1;

-- name: FailRotation :exec
update db_rotations
set lease_until = null, last_attempt_at = now(), last_status = 'failure', last_error_code = @code,
    last_error = @error, next_at = @next_at
where id = @id;

-- name: ListCredentials :many
select c.id, c.database_id, d.name as database_name, d.kind as database_kind, d.project_id, p.name as project_name,
       c.username, c.requester_type, c.requester_id, c.requester_name, c.created_at, c.expires_at,
       c.revoked_at, c.revoked_by_name, c.drop_error_code, c.drop_error
from db_credentials c
join databases d on d.id = c.database_id
join projects p on p.id = d.project_id
where d.org_id = $1 and c.dropped_at is null
order by c.expires_at, c.id;

-- name: GetCredential :one
select c.*, d.org_id, d.project_id, d.name as database_name, p.name as project_name
from db_credentials c
join databases d on d.id = c.database_id
join projects p on p.id = d.project_id
where c.id = $1;

-- name: CreateCredential :exec
insert into db_credentials (id, database_id, username, requester_type, requester_id, requester_name, expires_at)
values (@id, @database_id, @username, @requester_type, @requester_id, @requester_name, @expires_at);

-- name: RevokeCredential :exec
update db_credentials set revoked_at = now(), revoked_by_name = @by_name, next_attempt_at = now()
where id = @id and dropped_at is null and revoked_at is null;

-- name: ClaimDueCredential :one
-- Takes an expired or revoked account that is still in the database.
update db_credentials
set lease_until = now() + make_interval(secs => @lease_seconds::float8)
where id = (
    select c.id from db_credentials c
    join databases d on d.id = c.database_id
    left join gateways g on g.id = d.gateway_id
    where c.dropped_at is null
      and (c.expires_at <= now() or c.revoked_at is not null)
      and (c.next_attempt_at is null or c.next_attempt_at <= now())
      and (c.lease_until is null or c.lease_until < now())
      and (d.gateway_id is null or d.gateway_id = any(@gateways::uuid[])
           or g.online_until is null or g.online_until < now())
    order by coalesce(c.next_attempt_at, c.expires_at)
    limit 1
    for update of c skip locked
)
returning id;

-- name: LeaseCredential :one
update db_credentials
set lease_until = now() + make_interval(secs => @lease_seconds::float8)
where id = @id and dropped_at is null and (lease_until is null or lease_until < now())
returning id;

-- name: CredentialDropped :exec
update db_credentials
set dropped_at = now(), lease_until = null, drop_error_code = null, drop_error = null
where id = $1;

-- name: CredentialDropFailed :exec
update db_credentials
set lease_until = null, drop_error_code = @code, drop_error = @error, next_attempt_at = @next_at
where id = @id;

-- name: ListDatabaseNamesInProject :many
select name from databases where project_id = $1 order by name;

-- name: ListRotatedKeysInEnvironment :many
select f.path as folder, s.key
from db_rotations r
join secrets s on s.id = r.secret_id
join folders f on f.id = s.folder_id
where s.environment_id = $1 and s.deleted_at is null
order by f.path, s.key;

-- name: ReleaseCredential :exec
update db_credentials set lease_until = null where id = $1;

-- name: DeleteDroppedCredentials :exec
-- Accounts gone from the database leave with their connection; the audit log keeps them.
delete from db_credentials where database_id = $1 and dropped_at is not null;
