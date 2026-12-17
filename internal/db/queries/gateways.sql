-- name: GetGatewayCA :one
select * from gateway_ca where id = 1;

-- name: CreateGatewayCA :exec
insert into gateway_ca (id, cert, key_sealed) values (1, @cert, @key_sealed)
on conflict (id) do nothing;

-- name: ListGateways :many
select g.*, coalesce(dc.n, 0)::int as databases
from gateways g
left join (select gateway_id, count(*) as n from databases where gateway_id is not null group by gateway_id) dc
  on dc.gateway_id = g.id
where g.org_id = $1
order by g.name;

-- name: GetGateway :one
select * from gateways where org_id = $1 and name = $2;

-- name: GetGatewayByID :one
select * from gateways where id = $1;

-- name: CreateGateway :exec
insert into gateways (id, org_id, name, serial, not_after, created_by, created_by_name)
values (@id, @org_id, @name, @serial, @not_after, @created_by, @created_by_name);

-- name: ReenrollGateway :exec
-- Registering an existing name again replaces its certificate.
update gateways set serial = @serial, prev_serial = null, not_after = @not_after where id = @id;

-- name: RenewGateway :exec
update gateways set prev_serial = serial, serial = @serial, not_after = @not_after where id = @id;

-- name: ConfirmGatewaySerial :exec
-- A gateway connected with its newest certificate: the one before stops working.
update gateways set prev_serial = null where id = @id and serial = @serial;

-- name: GatewayConnected :exec
update gateways
set last_connected_at = now(), last_address = @last_address, hostname = @hostname, version = @version
where id = @id;

-- name: GatewaysHeartbeat :exec
-- The gateways connected to this replica are online a while longer.
update gateways set online_until = now() + make_interval(secs => @seconds::float8)
where id = any(@ids::uuid[]);

-- name: GatewayOffline :exec
update gateways set online_until = null where id = $1;

-- name: DeleteGateway :exec
delete from gateways where id = $1;

-- name: CountGatewayDatabases :one
select count(*)::int from databases where gateway_id = $1;

-- name: CreateGatewayToken :exec
insert into gateway_tokens (id, org_id, name, gateway_id, token_hash, expires_at, created_by, created_by_name)
values (@id, @org_id, @name, @gateway_id, @token_hash, @expires_at, @created_by, @created_by_name);

-- name: UseGatewayToken :one
-- Takes a token once; an expired or used one matches nothing.
update gateway_tokens set used_at = now()
where token_hash = @token_hash and used_at is null and expires_at > now()
returning *;

-- name: DeleteStaleGatewayTokens :exec
delete from gateway_tokens where expires_at < now() - interval '1 day';

-- name: GatewayCertificates :many
-- The certificates the gateways connected to a replica may still use.
select id, serial, prev_serial from gateways where id = any(@ids::uuid[]);
