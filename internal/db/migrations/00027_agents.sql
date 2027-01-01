-- +goose Up

-- MCP clients that registered themselves (RFC 7591). Clients that identify
-- themselves by a metadata document (an https client_id) leave no row.
create table agent_clients (
    id            uuid primary key,
    name          text        not null,
    redirect_uris text[]      not null,
    created_at    timestamptz not null default now()
);

-- What a user lets an agent do over MCP: one organization, some of its
-- projects and environments, reading only or writing too. It never gives
-- more than the user's own permissions at the time of each call.
create table agent_grants (
    id           uuid primary key,
    user_id      uuid        not null references users (id) on delete cascade,
    org_id       uuid        not null references orgs (id) on delete cascade,
    client_id    text        not null,
    client_name  text        not null,
    write        boolean     not null,
    created_at   timestamptz not null default now(),
    last_used_at timestamptz not null default now(),
    expires_at   timestamptz not null
);
create index agent_grants_user_idx on agent_grants (user_id, created_at desc);
create index agent_grants_client_idx on agent_grants (client_id);

-- environments null: every environment of the project, later ones included.
create table agent_grant_projects (
    grant_id     uuid not null references agent_grants (id) on delete cascade,
    project_id   uuid not null references projects (id) on delete cascade,
    environments text[],
    primary key (grant_id, project_id)
);

-- Opaque tokens; only their SHA-256 is kept. A refresh token works once:
-- used_at is set when it is exchanged, and the row stays so that presenting
-- it again is noticed.
create table agent_tokens (
    token_hash bytea primary key,
    grant_id   uuid        not null references agent_grants (id) on delete cascade,
    kind       text        not null check (kind in ('access', 'refresh')),
    expires_at timestamptz not null,
    used_at    timestamptz
);
create index agent_tokens_grant_idx on agent_tokens (grant_id);

-- A new password or a disabled account ends what the user granted to agents,
-- as it ends command-line logins, whichever code path makes the change.
-- +goose StatementBegin
create function agent_grants_end_for_user() returns trigger
language plpgsql as $$
begin
    delete from agent_grants where user_id = new.id;
    return null;
end;
$$;
-- +goose StatementEnd

create trigger users_end_agent_grants
after update of password_hash, disabled_at on users
for each row
when (new.password_hash is distinct from old.password_hash
      or (new.disabled_at is not null and old.disabled_at is null))
execute function agent_grants_end_for_user();

-- +goose Down
drop trigger users_end_agent_grants on users;
drop function agent_grants_end_for_user();
drop table agent_tokens;
drop table agent_grant_projects;
drop table agent_grants;
drop table agent_clients;
