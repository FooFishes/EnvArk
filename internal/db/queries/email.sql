-- name: SetUserEmail :exec
-- Sets or clears a user's email. Logins are untouched: a user already linked
-- to an identity provider is known by the provider's subject, not the email.
-- verified is whether the user proved the email to be theirs.
update users
set email = sqlc.narg(email)::text,
    email_verified_at = case when @verified::boolean then now() end,
    updated_at = now()
where id = @id;

-- name: CountOtherUnboundProviderUsersByEmail :one
-- Users of a provider, other than the given one, who wait for their first
-- login with this email: two such users would both be passed over.
select count(*)::int from users
where idp_id = @idp_id and idp_subject is null and id <> @id and lower(email) = lower(@email::text);
