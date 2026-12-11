-- name: SetInstanceMail :exec
update instance set settings = jsonb_set(settings, '{mail}', sqlc.arg(mail)::jsonb) where singleton;

-- name: ClearInstanceMail :exec
update instance set settings = settings - 'mail' where singleton;
