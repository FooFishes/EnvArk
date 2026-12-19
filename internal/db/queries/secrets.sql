-- Projects -------------------------------------------------------------------

-- name: CreateProject :exec
insert into projects (id, org_id, name, display_name, description, master_key, created_by)
values ($1, $2, $3, $4, $5, $6, $7);

-- name: GetProjectByName :one
select * from projects where org_id = $1 and name = $2;

-- name: GetProjectByID :one
select * from projects where id = $1;

-- name: ListProjects :many
select * from projects where org_id = $1 order by name;

-- name: UpdateProjectDescription :exec
update projects set description = $2 where id = $1;

-- name: UpdateProjectDisplayName :exec
update projects set display_name = $2 where id = $1;

-- name: DeleteProject :exec
delete from projects where id = $1;

-- name: ListProjectLastChanges :many
select distinct on (e.project_id) e.project_id, c.created_at, c.actor_name
from changesets c
join environments e on e.id = c.environment_id
join projects p on p.id = e.project_id
where p.org_id = $1
order by e.project_id, c.created_at desc;

-- name: ListProjectReferrerCounts :many
-- For each project, how many other projects hold a live reference to one of its keys.
select src_env.project_id, count(distinct ref_env.project_id)::int as referrers
from secrets ref
join environments ref_env on ref_env.id = ref.environment_id
join secrets src on src.id = ref.ref_secret_id
join environments src_env on src_env.id = src.environment_id
join projects p on p.id = src_env.project_id
where p.org_id = $1
  and ref.deleted_at is null
  and ref_env.project_id <> src_env.project_id
group by src_env.project_id;

-- Environments ---------------------------------------------------------------

-- name: CreateEnvironment :exec
insert into environments (id, project_id, name, color, position, protected)
values ($1, $2, $3, $4, $5, $6);

-- name: GetEnvironment :one
select * from environments where project_id = $1 and name = $2;

-- name: GetEnvironmentByID :one
select * from environments where id = $1;

-- name: ListEnvironmentsByOrg :many
select e.*, (select count(*) from secrets s where s.environment_id = e.id and s.deleted_at is null)::int as key_count
from environments e
join projects p on p.id = e.project_id
where p.org_id = $1
order by e.project_id, e.position, e.created_at;

-- name: ListEnvironments :many
select e.*, (select count(*) from secrets s where s.environment_id = e.id and s.deleted_at is null)::int as key_count
from environments e
where e.project_id = $1
order by e.position, e.created_at;

-- name: NextEnvironmentPosition :one
select coalesce(max(position), -1)::int + 1 from environments where project_id = $1;

-- name: DeleteEnvironment :exec
delete from environments where id = $1;

-- Folders --------------------------------------------------------------------

-- name: EnsureFolder :one
-- Creates the folder, or revives it when it was deleted. Returns its id.
insert into folders (id, environment_id, path) values ($1, $2, $3)
on conflict (environment_id, path) do update set deleted_at = null
returning id;

-- name: GetFolder :one
select * from folders where environment_id = $1 and path = $2 and deleted_at is null;

-- name: ListFolders :many
select f.*
from folders f
where f.environment_id = $1 and f.deleted_at is null
order by f.path;

-- name: SoftDeleteFolderTree :exec
update folders set deleted_at = now()
where environment_id = @environment_id
  and deleted_at is null
  and (path = @path::text or path like @path::text || '/%');

-- name: ListLiveSecretsUnder :many
select s.*, f.path as folder_path
from secrets s
join folders f on f.id = s.folder_id
where s.environment_id = @environment_id and s.deleted_at is null
  and (f.path = @path::text or f.path like @path::text || '/%')
order by f.path, s.key;

-- Secrets --------------------------------------------------------------------

-- name: ListLiveSecrets :many
select s.*, f.path as folder_path
from secrets s
join folders f on f.id = s.folder_id
where s.environment_id = $1 and s.deleted_at is null
order by f.path, s.key;

-- name: ListLiveSecretKeys :many
select f.path as folder_path, s.key
from secrets s
join folders f on f.id = s.folder_id
where s.environment_id = $1 and s.deleted_at is null;

-- name: ListAllSecretsInEnvironment :many
select s.*, f.path as folder_path
from secrets s
join folders f on f.id = s.folder_id
where s.environment_id = $1
order by f.path, s.key, s.created_at;

-- name: GetSecret :one
select s.*, f.path as folder_path
from secrets s
join folders f on f.id = s.folder_id
where s.id = $1;

-- name: GetSecretForUpdate :one
select * from secrets where id = $1 for update;

-- name: InsertSecret :exec
insert into secrets (id, environment_id, folder_id, key, version, value_type, ref_secret_id, ref_label, file_name, size, created_at, updated_at, updated_by, updated_by_name)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $11, $12, $13);

-- name: UpdateSecretState :exec
update secrets
set key = $2, version = $3, value_type = $4, ref_secret_id = $5, ref_label = $6, file_name = $7, size = $8,
    deleted_at = $9, updated_at = $10, updated_by = $11, updated_by_name = $12
where id = $1;

-- name: InsertSecretVersion :exec
insert into secret_versions (secret_id, version, changeset_id, op, key, value_type, ciphertext, data_key, ref_secret_id, ref_label, file_name, size, actor_id, actor_name, created_at)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15);

-- name: GetSecretVersion :one
select * from secret_versions where secret_id = $1 and version = $2;

-- name: ListSecretVersions :many
select secret_id, version, changeset_id, op, key, value_type, ref_secret_id, ref_label, file_name, size, actor_id, actor_name, created_at
from secret_versions
where secret_id = $1
order by version desc;

-- name: ListVersionsAtTime :many
-- The newest version of every key in an environment as of a point in time.
select distinct on (v.secret_id) v.*
from secret_versions v
join secrets s on s.id = v.secret_id
where s.environment_id = @environment_id and v.created_at <= @at_time
order by v.secret_id, v.version desc;

-- name: ListReferrers :many
-- Live keys whose value references one of the given source keys.
select s.id, s.key, s.ref_secret_id, f.path as folder_path, e.name as environment_name, p.name as project_name, p.id as project_id
from secrets s
join folders f on f.id = s.folder_id
join environments e on e.id = s.environment_id
join projects p on p.id = e.project_id
where s.ref_secret_id = any(@source_ids::uuid[]) and s.deleted_at is null
order by p.name, e.position, f.path, s.key;

-- name: ResolveSecretLocation :one
select s.id, s.key, s.deleted_at, s.ref_secret_id, s.value_type, f.path as folder_path, e.name as environment_name, e.id as environment_id, p.name as project_name, p.id as project_id, p.org_id
from secrets s
join folders f on f.id = s.folder_id
join environments e on e.id = s.environment_id
join projects p on p.id = e.project_id
where s.id = $1;

-- name: FindLiveSecretsByKey :many
select s.id, f.path as folder_path
from secrets s
join folders f on f.id = s.folder_id
where s.environment_id = $1 and s.key = $2 and s.deleted_at is null;

-- Changesets -----------------------------------------------------------------

-- name: InsertChangeset :exec
insert into changesets (id, environment_id, kind, actor_type, actor_id, actor_name, rollback_to, created_at)
values ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: ListChangesets :many
select * from changesets
where environment_id = @environment_id
  and (sqlc.narg(before_time)::timestamptz is null or created_at < sqlc.narg(before_time)::timestamptz)
order by created_at desc
limit @row_limit;

-- name: GetChangeset :one
select * from changesets where id = $1;

-- name: ListChangesetItems :many
select v.changeset_id, v.op, v.version, v.key, f.path as folder_path, s.id as secret_id
from secret_versions v
join secrets s on s.id = v.secret_id
join folders f on f.id = s.folder_id
where v.changeset_id = any(@changeset_ids::uuid[])
order by f.path, s.key;

-- name: ResolveSecretLocations :many
select s.id, s.key, s.deleted_at, s.ref_secret_id, f.path as folder_path, e.name as environment_name, p.name as project_name, p.id as project_id
from secrets s
join folders f on f.id = s.folder_id
join environments e on e.id = s.environment_id
join projects p on p.id = e.project_id
where s.id = any(@ids::uuid[]);

-- name: CountReferrers :many
select ref_secret_id::uuid as source_id, count(*)::int as referrers
from secrets
where ref_secret_id = any(@source_ids::uuid[]) and deleted_at is null
group by ref_secret_id;

-- name: LockEnvironment :exec
-- Serializes writers of one environment until the transaction ends.
select pg_advisory_xact_lock(hashtextextended(sqlc.arg(environment_key)::text, 0));

-- name: LatestChangeset :one
-- The newest change of an environment; no rows before the first change.
select id from changesets where environment_id = $1 order by created_at desc, id desc limit 1;

-- name: SetEnvironmentProtected :exec
update environments set protected = $2 where id = $1;

-- name: CountProtectedEnvironments :one
select count(*)::int from environments where project_id = $1 and protected;

-- name: GetLiveSecretAt :one
select s.*, f.path as folder_path
from secrets s
join folders f on f.id = s.folder_id
where s.environment_id = @environment_id and f.path = @folder and f.deleted_at is null
  and s.key = @key and s.deleted_at is null;

-- name: ListFoldersDeletedSince :many
-- Folders that existed at a point in time and were deleted after it.
select path from folders
where environment_id = @environment_id and deleted_at is not null
  and created_at <= @at_time and deleted_at > @at_time
order by path;
