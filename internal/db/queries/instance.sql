-- name: GetInstance :one
select * from instance where singleton;

-- name: CreateInstance :exec
insert into instance (fingerprint, root_key_check, root_key_escrow, system_key, settings)
values ($1, $2, $3, $4, $5);

-- name: UpdateInstanceSettings :exec
update instance set settings = $1 where singleton;

-- name: SetInstanceCustody :exec
update instance set custody = $1, unseal_shares = $2, unseal_threshold = $3 where singleton;

-- name: GetInstanceForUpdate :one
-- Holds off writes that wrap keys under the root key while it is replaced.
select * from instance where singleton for update;

-- name: ShareInstanceKeyCheck :one
-- Keeps the root key from being replaced until the transaction ends.
select root_key_check from instance where singleton for share;

-- name: GetInstanceSettings :one
select settings from instance where singleton;

-- name: SetInstanceLimits :exec
update instance set settings = jsonb_set(settings, '{limits}', sqlc.arg(limits)::jsonb) where singleton;

-- name: SetInstanceRegistration :exec
update instance set settings = jsonb_set(settings, '{registration}', sqlc.arg(registration)::jsonb) where singleton;

-- name: SetInstanceLogin :exec
update instance set settings = jsonb_set(settings, '{login}', sqlc.arg(login)::jsonb) where singleton;

-- name: SetInstanceMCP :exec
update instance set settings = jsonb_set(settings, '{mcp}', sqlc.arg(mcp)::jsonb) where singleton;
