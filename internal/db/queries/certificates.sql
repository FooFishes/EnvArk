-- name: ListCertificates :many
select c.id, c.project_id, p.name as project_name, c.name, c.category, c.current_version, c.created_at, c.updated_at,
       v.source_format, v.subject, v.not_before, v.not_after, v.has_private_key, v.chain_complete
from certificates c
join projects p on p.id = c.project_id
join certificate_versions v on v.certificate_id = c.id and v.version = c.current_version
where c.org_id = $1
order by v.not_after asc nulls last, p.name, c.name;

-- name: GetCertificateByName :one
select * from certificates where project_id = $1 and name = $2;

-- name: LockCertificate :one
select * from certificates where org_id = $1 and id = $2 for update;

-- name: CreateCertificate :exec
insert into certificates (id, org_id, project_id, name, category, current_version) values ($1, $2, $3, $4, $5, 1);

-- name: SetCertificateVersion :exec
update certificates set current_version = $2, updated_at = now() where id = $1;

-- name: DeleteCertificate :execrows
delete from certificates where org_id = $1 and id = $2;

-- name: InsertCertificateVersion :exec
insert into certificate_versions (
    id, certificate_id, version, source_format, file_name, size, subject, not_before, not_after,
    has_private_key, chain_complete, details, ciphertext, data_key, uploaded_by, uploaded_by_name
) values (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16
);

-- name: ListCertificateVersions :many
select id, version, source_format, file_name, size, subject, not_before, not_after,
       has_private_key, chain_complete, uploaded_by_name, created_at
from certificate_versions
where certificate_id = $1
order by version desc;

-- name: GetCertificateVersion :one
select * from certificate_versions where certificate_id = $1 and version = $2;

-- name: ListCertificateReminders :many
select days, sent_at from certificate_reminders where version_id = $1 order by days desc;

-- name: ListReminderCandidates :many
-- Current versions that expire after now and within the horizon, with the
-- reminder points already sent for them.
select c.id as certificate_id, c.org_id, c.project_id, p.name as project_name, c.name, c.category, v.id as version_id, v.version, v.not_after, v.subject,
       o.slug as org_slug, o.name as org_name, o.settings as org_settings,
       coalesce((select array_agg(r.days order by r.days) from certificate_reminders r where r.version_id = v.id), '{}')::int[] as sent
from certificates c
join certificate_versions v on v.certificate_id = c.id and v.version = c.current_version
join orgs o on o.id = c.org_id
join projects p on p.id = c.project_id
where v.not_after is not null and v.not_after > sqlc.arg(now)::timestamptz and v.not_after <= sqlc.arg(horizon)::timestamptz;

-- name: ClaimReminder :execrows
insert into certificate_reminders (version_id, days) values ($1, $2) on conflict do nothing;

-- name: InsertReminderDelivery :exec
insert into certificate_reminder_deliveries (id, org_id, version_id, days, channel, target, payload)
values ($1, $2, $3, $4, $5, $6, $7);

-- name: LeaseReminderDeliveries :many
-- Takes due deliveries and pushes their next attempt to the lease end, so
-- that another server process does not send them at the same time.
update certificate_reminder_deliveries
set attempts = attempts + 1, next_attempt_at = sqlc.arg(lease_until)::timestamptz
where id in (
    select d.id from certificate_reminder_deliveries d
    where d.status = 'pending' and d.next_attempt_at <= sqlc.arg(now)::timestamptz
    order by d.next_attempt_at
    limit sqlc.arg(max_rows)::int
    for update skip locked
)
returning *;

-- name: FinishReminderDelivery :exec
update certificate_reminder_deliveries
set status = $2, last_error = $3, delivered_at = $4, next_attempt_at = $5
where id = $1;

-- name: CountReminderDeliveries :many
select days, channel, status, count(*)::int as n
from certificate_reminder_deliveries
where version_id = $1
group by days, channel, status;
