-- name: ListInstanceAuditEvents :many
-- The instance audit log (实例审计): events recorded without an organization.
-- Same filter and order as ListAuditEvents.
select *
from audit_events
where org_id is null
  and occurred_at >= @from_time
  and occurred_at < @to_time
  and (sqlc.narg(actor)::text is null or actor_name ilike '%' || sqlc.narg(actor)::text || '%')
  and (sqlc.narg(resource)::text is null or resource ilike '%' || sqlc.narg(resource)::text || '%')
  and (sqlc.narg(action)::text is null or action = sqlc.narg(action)::text)
  and (sqlc.narg(before_time)::timestamptz is null
       or (occurred_at, id) < (sqlc.narg(before_time)::timestamptz, sqlc.narg(before_id)::uuid))
order by occurred_at desc, id desc
limit @row_limit;
