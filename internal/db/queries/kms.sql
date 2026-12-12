-- name: ListKMSKeys :many
select k.id, k.project_id, p.name as project_name, k.name, k.description, k.purpose, k.algorithm,
       k.public_key, k.protected, k.created_by_name, k.created_at, k.last_used_at
from kms_keys k
join projects p on p.id = k.project_id
where k.org_id = $1
order by p.name, k.name;

-- name: GetKMSKey :one
select * from kms_keys where project_id = $1 and name = $2;

-- name: CreateKMSKey :exec
insert into kms_keys (id, org_id, project_id, name, description, purpose, algorithm, public_key, material, created_by, created_by_name)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11);

-- name: DeleteKMSKey :exec
delete from kms_keys where id = $1;

-- name: RecordKMSUsage :exec
with used as (
    update kms_keys set last_used_at = now() where id = @key_id
)
insert into kms_usage (id, key_id, operation, digest, actor_type, actor_id, actor_name, ip)
values (@id, @key_id, @operation, @digest, @actor_type, @actor_id, @actor_name, @ip);

-- name: ListKMSUsage :many
select id, operation, digest, actor_type, actor_name, ip, occurred_at
from kms_usage
where key_id = $1
order by occurred_at desc, id desc
limit $2;

-- name: SetKMSKeyProtected :exec
update kms_keys set protected = $2 where id = $1;

-- name: GetKMSKeyByID :one
select * from kms_keys where id = $1;
