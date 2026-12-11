-- +goose Up

-- How many snapshots each storage target keeps. After a snapshot is pushed to
-- a target, EnvArk removes that target's older snapshot files beyond this count.
alter table backup_settings
    add column retention integer not null default 30 check (retention between 1 and 1000);

-- When retention removed the file of a pushed snapshot from its target. The
-- record stays so the list still shows the snapshot.
alter table backup_snapshots add column pruned_at timestamptz;
-- Why removing the target's older snapshots after this push failed. The push
-- itself succeeded.
alter table backup_snapshots add column prune_error_code text;
alter table backup_snapshots add column prune_error_detail text;

-- +goose Down
alter table backup_snapshots drop column prune_error_detail;
alter table backup_snapshots drop column prune_error_code;
alter table backup_snapshots drop column pruned_at;
alter table backup_settings drop column retention;
