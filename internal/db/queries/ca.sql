-- name: ListCAs :many
select c.id, c.parent_id, p.name as parent_name, c.name, c.description, c.kind, c.algorithm,
       c.subject, c.serial, c.not_before, c.not_after, c.created_by_name, c.created_at, c.revoked_at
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

-- name: LockCA :one
select * from certificate_authorities where id = $1 for update;

-- name: RevokeCA :exec
update certificate_authorities
set revoked_at = @revoked_at, revocation_reason = @reason, revoked_by_name = @revoked_by_name
where id = @id;

-- name: CreateRevocation :exec
insert into ca_revocations (id, issuer_id, serial, kind, name, subject, reason, revoked_at, revoked_by_name)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9);

-- name: ListRevocations :many
select * from ca_revocations where issuer_id = $1 order by revoked_at desc, id desc;

-- name: SaveCRL :exec
update certificate_authorities set crl = @crl, crl_number = @crl_number, crl_signed_at = @signed_at where id = @id;

-- name: CountCATemplates :one
select count(*) from cert_templates where ca_id = $1;

-- name: ListCATemplates :many
select t.*, p.name as project_name
from cert_templates t
join projects p on p.id = t.project_id
where t.ca_id = $1
order by p.name, t.name;

-- name: ListOrgTemplates :many
select t.id, t.project_id, p.name as project_name, t.ca_id, c.name as ca_name, t.name
from cert_templates t
join projects p on p.id = t.project_id
join certificate_authorities c on c.id = t.ca_id
where t.org_id = $1
order by p.name, t.name;

-- name: ListProjectTemplates :many
select t.*, c.name as ca_name
from cert_templates t
join certificate_authorities c on c.id = t.ca_id
where t.project_id = $1
order by t.name;

-- name: GetCertTemplate :one
select * from cert_templates where project_id = $1 and name = $2;

-- name: CreateCertTemplate :exec
insert into cert_templates (id, org_id, project_id, ca_id, name, description, domains, ip_ranges, usage, max_days,
                            created_by, created_by_name)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12);

-- name: UpdateCertTemplate :exec
update cert_templates
set description = @description, domains = @domains, ip_ranges = @ip_ranges, usage = @usage, max_days = @max_days,
    updated_at = now()
where id = @id;

-- name: DeleteCertTemplate :exec
delete from cert_templates where id = $1;

-- name: CreateIssuedCertificate :exec
insert into issued_certificates (id, org_id, ca_id, template_id, project_id, template_name, serial, common_name, subject,
                                 dns_names, ip_addresses, not_before, not_after, certificate, key_source,
                                 issued_by_type, issued_by_id, issued_by_name, issued_at)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19);

-- name: ListIssuedCertificates :many
select i.id, i.template_name, p.name as project_name, i.serial, i.common_name, i.subject, i.dns_names, i.ip_addresses,
       i.not_before, i.not_after, i.key_source, i.issued_by_type, i.issued_by_name, i.issued_at,
       i.revoked_at, i.revocation_reason, i.revoked_by_name
from issued_certificates i
left join projects p on p.id = i.project_id
where i.ca_id = $1
order by i.issued_at desc, i.id desc
limit $2;

-- name: CountIssuedCertificates :one
select count(*) from issued_certificates where ca_id = $1;

-- name: GetIssuedCertificate :one
select * from issued_certificates where ca_id = $1 and serial = $2;

-- name: RevokeIssuedCertificate :exec
update issued_certificates
set revoked_at = @revoked_at, revocation_reason = @reason, revoked_by_name = @revoked_by_name
where id = @id;
