-- name: CreateCLIToken :exec
insert into cli_tokens (id, user_id, token_hash, device_name) values ($1, $2, $3, $4);

-- name: GetCLITokenByHash :one
-- The login of a presented token together with the account it acts for.
select t.id, t.user_id, t.device_name, t.created_at, t.last_used_at,
       u.username, u.display_name, u.is_instance_admin, u.disabled_at, u.password_changed_at
from cli_tokens t
join users u on u.id = t.user_id
where t.token_hash = $1;

-- name: TouchCLIToken :exec
-- Records use at most once a minute, so reads do not write on every request.
update cli_tokens set last_used_at = now()
where id = $1 and last_used_at < now() - interval '1 minute';

-- name: ListUserCLITokens :many
select id, device_name, created_at, last_used_at
from cli_tokens
where user_id = $1
order by created_at desc;

-- name: DeleteUserCLIToken :one
delete from cli_tokens where id = $1 and user_id = $2 returning device_name;

-- name: DeleteAllUserCLITokens :exec
-- Ends every command-line login of a user, e.g. after their login method
-- changed. A new password or a disabled account is handled by the
-- users_end_cli_tokens trigger instead.
delete from cli_tokens where user_id = $1;
