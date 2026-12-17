-- +goose Up

-- Names the snapshot files this instance writes, so that retention removes
-- only those from a storage target other instances write to as well. A
-- restored instance gets a new one: the instance its snapshot came from may
-- still write to the same targets.
alter table instance
    add column snapshot_tag text not null default substr(md5(gen_random_uuid()::text), 1, 12);

-- +goose Down
alter table instance drop column snapshot_tag;
