-- name: ListSyncTargets :many
select t.*, p.name as project_name, e.name as environment_name
from sync_targets t
join projects p on p.id = t.project_id
join environments e on e.id = t.environment_id
where t.org_id = $1
order by lower(t.name);

-- name: GetSyncTarget :one
select t.*, p.name as project_name, e.name as environment_name
from sync_targets t
join projects p on p.id = t.project_id
join environments e on e.id = t.environment_id
where t.org_id = $1 and t.id = $2;

-- name: GetSyncTargetByID :one
select t.*, p.name as project_name, e.name as environment_name, o.slug as org_slug
from sync_targets t
join projects p on p.id = t.project_id
join environments e on e.id = t.environment_id
join orgs o on o.id = t.org_id
where t.id = $1;

-- name: CreateSyncTarget :exec
-- A new target is due at once: its first run pushes every key in scope.
insert into sync_targets (id, org_id, name, provider, project_id, environment_id, folder_path, config, credential,
                          dirty_at, next_run_at, created_by, created_by_name)
values (@id, @org_id, @name, @provider, @project_id, @environment_id, @folder_path, @config, @credential,
        now(), now(), @created_by, @created_by_name);

-- name: UpdateSyncTarget :exec
-- A changed target runs again at once and pushes every key in scope: the
-- platform location may be a new one.
update sync_targets
set name = @name, config = @config, credential = @credential,
    dirty_at = now(), next_run_at = now(), failures = 0, push_all = true, updated_at = now()
where id = @id;

-- name: ForgetSyncPushed :exec
-- The platform location changed: what was pushed to the old one is no longer
-- EnvArk's to delete.
delete from sync_pushed where target_id = $1;

-- name: DeleteSyncTarget :execrows
delete from sync_targets where org_id = $1 and id = $2;

-- name: RequestSyncRun :execrows
-- 立即同步: run soon and push every key, even when nothing changed.
update sync_targets
set dirty_at = now(), next_run_at = now(), failures = 0, push_all = true
where org_id = $1 and id = $2;

-- name: MarkSyncTargetsDirty :execrows
-- Keys changed in these folders of an environment: every target whose scope
-- covers one of them runs after a short delay that gathers nearby changes.
update sync_targets
set dirty_at = now(),
    next_run_at = least(coalesce(next_run_at, now() + make_interval(secs => @delay_seconds::float8)), now() + make_interval(secs => @delay_seconds::float8)),
    failures = 0
where environment_id = (select e.id from environments e where e.project_id = @project_id and e.name = @environment::text)
  and exists (
    select 1 from unnest(@folders::text[]) as f(path)
    where sync_targets.folder_path = '/' or f.path = sync_targets.folder_path or f.path like sync_targets.folder_path || '/%'
  );

-- name: ClaimDueSyncTarget :one
-- Takes the target that is due first and holds it for the lease, so other
-- replicas skip it. A lease that ran out (a crashed worker) is taken over.
-- started_at is the database clock, which dirty_at is compared with.
update sync_targets
set lease_until = now() + make_interval(secs => @lease_seconds::float8)
where id = (
    select id from sync_targets
    where next_run_at <= now() and (lease_until is null or lease_until < now())
    order by next_run_at
    limit 1
    for update skip locked
)
returning id, push_all, now()::timestamptz as started_at;

-- name: FinishSyncRun :exec
-- Records a run. A change that arrived while the run was going keeps the
-- target dirty and due; otherwise retry_seconds decides (null: nothing due).
update sync_targets
set lease_until = null,
    last_run_at = @started_at::timestamptz,
    last_status = @status::text,
    last_error_code = sqlc.narg(error_code)::text,
    last_error = sqlc.narg(error)::text,
    last_skipped = @skipped,
    failures = case when @status::text = 'failure' and coalesce(sqlc.narg(error_code)::text, '') <> 'keys_skipped' then failures + 1 else 0 end,
    dirty_at = case when dirty_at > @started_at::timestamptz then dirty_at else null end,
    -- A run that failed is retried with every key in scope pushed again,
    -- unchanged ones included; a flag set while this run was going stays.
    push_all = case
        when @status::text = 'failure' and coalesce(sqlc.narg(error_code)::text, '') <> 'keys_skipped' then true
        when dirty_at > @started_at::timestamptz then push_all
        else false end,
    next_run_at = case when dirty_at > @started_at::timestamptz then now() else now() + make_interval(secs => sqlc.narg(retry_seconds)::float8) end
where id = @id;

-- name: ListSyncPushed :many
select * from sync_pushed where target_id = $1 order by name;

-- name: UpsertSyncPushed :exec
insert into sync_pushed (target_id, name, digest, pushed_at)
values ($1, $2, $3, now())
on conflict (target_id, name) do update set digest = excluded.digest, pushed_at = excluded.pushed_at;

-- name: DeleteSyncPushed :exec
delete from sync_pushed where target_id = $1 and name = $2;

-- name: ListSyncTargetNamesInScope :many
-- Targets bound to a project, or to one environment of it when environment
-- is given; deleting those is refused while targets are bound.
select t.name
from sync_targets t
join environments e on e.id = t.environment_id
where t.project_id = @project_id and (sqlc.narg(environment)::text is null or e.name = sqlc.narg(environment)::text)
order by lower(t.name);
