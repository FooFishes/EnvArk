-- name: GetInstance :one
select * from instance where singleton;

-- name: CreateInstance :exec
insert into instance (fingerprint, root_key_check, root_key_escrow, system_key, settings)
values ($1, $2, $3, $4, $5);

-- name: UpdateInstanceSettings :exec
update instance set settings = $1 where singleton;

-- name: SetInstanceCustody :exec
update instance set custody = $1, unseal_shares = $2, unseal_threshold = $3 where singleton;
