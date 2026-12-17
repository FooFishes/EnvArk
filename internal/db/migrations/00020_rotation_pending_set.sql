-- +goose Up

-- The pending password of an automatic rotation is already set in the
-- database: a retry only saves it to the key and does not change the
-- password in the database again.
alter table db_rotations add column pending_set boolean not null default false;

-- +goose Down
alter table db_rotations drop column pending_set;
