-- +goose Up

-- Objects a single-use path policy has been used on. Every object in the
-- policy's scope (a key, a KMS key, a certificate, an issuing template or a
-- database connection) can be used once; the policy is deleted once each
-- one has been. The primary key lets one of two concurrent uses through.
create table path_policy_uses (
    policy_id uuid        not null references path_policies (id) on delete cascade,
    object    text        not null,
    used_at   timestamptz not null default now(),
    primary key (policy_id, object)
);

-- +goose Down
drop table path_policy_uses;
