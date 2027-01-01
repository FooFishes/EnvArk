-- +goose Up

-- The user can change what an authorization includes. asks_write is whether
-- the agent asked for writing when it connected; without that, the user
-- cannot add it. Older rows only tell what was allowed. narrowed_at is when
-- something was last taken away: what the agent had prepared before is void.
alter table agent_grants
    add column asks_write boolean not null default false,
    add column narrowed_at timestamptz;
update agent_grants set asks_write = write;

-- +goose Down
alter table agent_grants drop column asks_write, drop column narrowed_at;
