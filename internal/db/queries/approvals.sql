-- name: NextApprovalNumber :one
-- Called with the organization locked, so numbers do not repeat.
select coalesce(max(number), 0)::int + 1 from approval_requests where org_id = $1;

-- name: LockOrgApprovals :exec
select pg_advisory_xact_lock(hashtextextended('approvals:' || sqlc.arg(org_id)::text, 0));

-- name: InsertApprovalRequest :exec
insert into approval_requests (
    id, org_id, number, kind, project_id, environment_id, kms_key_id, note,
    submitter_type, submitter_id, submitter_name, payload, data_key, summary, base_changeset, expires_at
) values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16);

-- name: InsertApprovalItem :exec
insert into approval_request_items (request_id, position, op, secret_id, folder, key, new_key, from_version)
values ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: ExpireApprovalRequests :exec
update approval_requests set status = 'expired', decided_at = expires_at
where org_id = $1 and status = 'pending' and expires_at <= now();

-- name: ListApprovalRequests :many
-- One page of an organization's requests, newest first. Filters are optional.
select r.id, r.number, r.kind, r.status, r.note, r.submitter_type, r.submitter_id, r.submitter_name,
       r.decided_by_name, r.decided_at, r.self_approved, r.reason, r.failure, r.created_at, r.expires_at,
       r.summary, p.name as project_name, e.name as environment_name, k.name as kms_key_name,
       (select count(*) from approval_request_items i where i.request_id = r.id)::int as item_count
from approval_requests r
join projects p on p.id = r.project_id
left join environments e on e.id = r.environment_id
left join kms_keys k on k.id = r.kms_key_id
where r.org_id = @org_id
  and (sqlc.narg(statuses)::text[] is null or r.status = any(sqlc.narg(statuses)::text[]))
  and (sqlc.narg(submitter_id)::uuid is null
       or (r.submitter_id = sqlc.narg(submitter_id)::uuid and r.submitter_type = sqlc.narg(submitter_type)::text))
  and (sqlc.narg(before_number)::int is null or r.number < sqlc.narg(before_number)::int)
order by r.number desc
limit @row_limit;

-- name: CountPendingApprovals :one
select count(*)::int from approval_requests where org_id = $1 and status = 'pending' and expires_at > now();

-- name: GetApprovalRequest :one
select r.*, p.name as project_name, e.name as environment_name, k.name as kms_key_name
from approval_requests r
join projects p on p.id = r.project_id
left join environments e on e.id = r.environment_id
left join kms_keys k on k.id = r.kms_key_id
where r.org_id = $1 and r.number = $2;

-- name: LockApprovalRequest :one
select * from approval_requests where id = $1 for update;

-- name: ListApprovalItems :many
select * from approval_request_items where request_id = $1 order by position;

-- name: DecideApprovalRequest :exec
update approval_requests
set status = $2, decided_by = $3, decided_by_name = $4, decided_at = now(),
    self_approved = $5, reason = $6, failure = $7, result = $8
where id = $1;

-- name: ListPendingSecretItems :many
-- Keys of an environment with a change waiting for approval.
select i.secret_id::uuid as secret_id, r.number
from approval_request_items i
join approval_requests r on r.id = i.request_id
where r.environment_id = $1 and r.status = 'pending' and r.expires_at > now() and i.secret_id is not null
order by r.number;

-- name: ListProtectionTargets :many
-- Every environment of the organization, for the protection settings.
select p.name as project_name, e.name as environment_name, e.color, e.protected
from environments e
join projects p on p.id = e.project_id
where p.org_id = $1
order by p.name, e.position, e.name;

-- name: SingleUseUsedSince :one
-- Whether a single-use grant that applies to a submitter was used since
-- since: one still held with a recorded use, or one used up and removed. A
-- request that fails for want of permission then failed because the grant
-- it relied on was used before the approval.
select (
    exists (
        select 1 from path_policy_uses u
        join path_policies p on p.id = u.policy_id
        where p.org_id = @org_id and u.used_at > @since
          and ((p.subject_type = @subject_type::text and p.subject_id = @subject_id::uuid)
               or (p.subject_type = 'group' and p.subject_id in (
                     select gm.group_id from user_group_members gm where gm.user_id = @subject_id::uuid)))
    ) or exists (
        select 1 from audit_events e
        where e.org_id = @org_id and e.action = 'policy.used_up' and e.occurred_at > @since
          and ((e.detail->>'subject_type' = @subject_type::text and e.detail->>'subject_id' = (@subject_id::uuid)::text)
               or (e.detail->>'subject_type' = 'group' and e.detail->>'subject_id' in (
                     select gm.group_id::text from user_group_members gm where gm.user_id = @subject_id::uuid)))
    )
)::boolean;
