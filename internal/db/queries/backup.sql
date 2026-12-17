-- name: ListBackupTargets :many
select * from backup_targets order by lower(name);

-- name: GetBackupTarget :one
select * from backup_targets where id = $1;

-- name: CreateBackupTarget :exec
insert into backup_targets (id, name, kind, config, secret, data_key)
values ($1, $2, $3, $4, $5, $6);

-- name: UpdateBackupTarget :exec
update backup_targets
set name = $2, kind = $3, config = $4, secret = $5, data_key = $6, updated_at = now()
where id = $1;

-- name: DeleteBackupTarget :execrows
delete from backup_targets where id = $1;

-- name: EarliestBackupTarget :one
select created_at from backup_targets order by created_at limit 1;

-- name: GetBackupSettings :one
select * from backup_settings where singleton;

-- name: SetBackupPublicKey :exec
insert into backup_settings (singleton, public_key, public_key_set_at)
values (true, $1, $2)
on conflict (singleton) do update set public_key = excluded.public_key, public_key_set_at = excluded.public_key_set_at;

-- name: ClearBackupPublicKey :exec
update backup_settings set public_key = null, public_key_set_at = null where singleton;

-- name: SetBackupRetention :exec
insert into backup_settings (singleton, retention)
values (true, $1)
on conflict (singleton) do update set retention = excluded.retention;

-- name: InsertBackupSnapshot :exec
insert into backup_snapshots (id, run_id, origin, target_id, target_name, target_kind, started_at, status, encrypted)
values ($1, $2, $3, $4, $5, $6, $7, 'running', $8);

-- name: FinishBackupSnapshot :exec
update backup_snapshots
set status = $2, finished_at = $3, size = $4, object = $5, error_code = $6, error_detail = $7,
    prune_error_code = $8, prune_error_detail = $9
where id = $1;

-- name: MarkBackupSnapshotsPruned :execrows
-- Retention removed these files from the target; their records stay.
update backup_snapshots
set pruned_at = @pruned_at
where target_id = @target_id and object = any(@objects::text[]) and status = 'success' and pruned_at is null;

-- name: FailRunningBackupSnapshots :execrows
update backup_snapshots
set status = 'failure', finished_at = now(), error_code = 'interrupted', error_detail = 'server stopped before the snapshot finished'
where status = 'running';

-- name: DeleteBackupRun :exec
-- A run the server could not take, being sealed meanwhile, leaves no records.
delete from backup_snapshots where run_id = $1;

-- name: ListBackupSnapshots :many
select *
from backup_snapshots
where (sqlc.narg(before_time)::timestamptz is null
       or (started_at, id) < (sqlc.narg(before_time)::timestamptz, sqlc.narg(before_id)::uuid))
order by started_at desc, id desc
limit @row_limit;

-- name: LatestBackupRun :many
-- Every row of the most recent run that has finished on every target; a run
-- still pushing to some target does not count yet.
select *
from backup_snapshots
where run_id = (
    select s.run_id from backup_snapshots s
    where not exists (select 1 from backup_snapshots r where r.run_id = s.run_id and r.status = 'running')
    order by s.started_at desc, s.id desc
    limit 1
)
order by target_name;

-- name: CountRunningBackupSnapshots :one
select count(*) from backup_snapshots where status = 'running';

-- name: LastScheduledBackup :one
select started_at from backup_snapshots where origin = 'schedule' order by started_at desc limit 1;
