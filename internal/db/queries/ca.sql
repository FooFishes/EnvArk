-- name: ListCAs :many
select c.id, c.parent_id, p.name as parent_name, c.name, c.description, c.kind, c.algorithm,
       c.subject, c.serial, c.not_before, c.not_after, c.created_by_name, c.created_at
from certificate_authorities c
left join certificate_authorities p on p.id = c.parent_id
where c.org_id = $1
order by c.name;

-- name: GetCA :one
select * from certificate_authorities where org_id = $1 and name = $2;

-- name: GetCAByID :one
select * from certificate_authorities where id = $1;

-- name: CreateCA :exec
insert into certificate_authorities (id, org_id, parent_id, name, description, kind, algorithm, certificate, private_key,
                                     subject, serial, not_before, not_after, created_by, created_by_name)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15);

-- name: CountChildCAs :one
select count(*) from certificate_authorities where parent_id = $1;

-- name: DeleteCA :exec
delete from certificate_authorities where id = $1;
