-- +goose Up

-- Command-line logins: one row per device on which a user ran envark login
-- and allowed it in the browser. The token is opaque; only its SHA-256 is
-- kept. Logging out, revoking the device in 个人设置, changing the password
-- or disabling the user deletes the row.
create table cli_tokens (
    id           uuid primary key,
    user_id      uuid        not null references users (id) on delete cascade,
    token_hash   bytea       not null unique,
    device_name  text        not null,
    created_at   timestamptz not null default now(),
    last_used_at timestamptz not null default now()
);
create index cli_tokens_user_idx on cli_tokens (user_id, created_at desc);

-- A new password or a disabled account ends every command-line login of the
-- user, whichever code path makes the change.
-- +goose StatementBegin
create function cli_tokens_end_for_user() returns trigger
language plpgsql as $$
begin
    delete from cli_tokens where user_id = new.id;
    return null;
end;
$$;
-- +goose StatementEnd

create trigger users_end_cli_tokens
after update of password_hash, disabled_at on users
for each row
when (new.password_hash is distinct from old.password_hash
      or (new.disabled_at is not null and old.disabled_at is null))
execute function cli_tokens_end_for_user();

-- +goose Down
drop trigger users_end_cli_tokens on users;
drop function cli_tokens_end_for_user();
drop table cli_tokens;
