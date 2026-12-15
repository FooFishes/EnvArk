-- +goose Up

-- How the root key is kept. auto: the server reads it from ENVARK_MASTER_KEY
-- or ENVARK_MASTER_KEY_FILE at start. manual: the server starts sealed and an
-- instance administrator enters the root key, or enough of its shares, in the
-- Web console. With shares, unseal_shares were handed out and any
-- unseal_threshold of them rebuild the key; both are null for the whole key.
alter table instance
    add column custody          text     not null default 'auto' check (custody in ('auto', 'manual')),
    add column unseal_shares    smallint,
    add column unseal_threshold smallint;

-- +goose Down
alter table instance
    drop column custody,
    drop column unseal_shares,
    drop column unseal_threshold;
