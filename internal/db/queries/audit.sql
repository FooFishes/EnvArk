-- name: InsertAuditEvent :exec
insert into audit_events (id, org_id, occurred_at, actor_type, actor_id, actor_name, action, resource_type, resource, result, ip, detail)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12);

-- name: ListAuditEvents :many
select *
from audit_events
where org_id = @org_id
  and occurred_at >= @from_time
  and occurred_at < @to_time
  and (sqlc.narg(actor)::text is null or actor_name ilike '%' || sqlc.narg(actor)::text || '%')
  and (sqlc.narg(resource)::text is null or resource ilike '%' || sqlc.narg(resource)::text || '%')
  and (sqlc.narg(action)::text is null or action = sqlc.narg(action)::text)
  and (sqlc.narg(before_time)::timestamptz is null
       or (occurred_at, id) < (sqlc.narg(before_time)::timestamptz, sqlc.narg(before_id)::uuid))
order by occurred_at desc, id desc
limit @row_limit;
