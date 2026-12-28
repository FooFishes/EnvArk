-- name: SetUserEmail :exec
-- Sets or clears a user's email. Logins are untouched: an identity provider
-- knows a user by the subject, not the email.
-- verified is whether the user proved the email to be theirs.
update users
set email = sqlc.narg(email)::text,
    email_verified_at = case when @verified::boolean then now() end,
    updated_at = now()
where id = @id;

-- name: CountOtherUsersByEmail :one
-- Accounts other than the given one with an email, verified or not.
select count(*)::int from users where id <> @id and lower(email) = lower(@email::text);

-- name: GetUserByVerifiedEmail :one
select * from users where lower(email) = lower(@email::text) and email_verified_at is not null;
