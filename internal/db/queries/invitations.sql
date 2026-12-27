-- name: CreateOrgInvitation :execrows
-- Invites a user, replacing an expired invitation; 0 rows when one is open.
insert into org_invitations (id, org_id, user_id, roles, groups, invited_by, expires_at)
values ($1, $2, $3, $4, $5, $6, $7)
on conflict (org_id, user_id) do update
set id = excluded.id, roles = excluded.roles, groups = excluded.groups,
    invited_by = excluded.invited_by, created_at = now(), expires_at = excluded.expires_at
where org_invitations.expires_at <= now();

-- name: CreateEmailInvitation :execrows
-- Invites an email address, replacing an expired invitation; 0 rows when one is open.
insert into org_invitations (id, org_id, email, token_hash, roles, groups, invited_by, expires_at)
values (@id, @org_id, @email::text, @token_hash, @roles, @groups, @invited_by, @expires_at)
on conflict (org_id, lower(email)) do update
set id = excluded.id, email = excluded.email, token_hash = excluded.token_hash,
    roles = excluded.roles, groups = excluded.groups,
    invited_by = excluded.invited_by, created_at = now(), expires_at = excluded.expires_at
where org_invitations.expires_at <= now();

-- name: RenewEmailInvitation :one
-- Gives an open invitation a new link; the one mailed before stops working.
update org_invitations set token_hash = @token_hash, expires_at = @expires_at
where id = @id and org_id = @org_id and email is not null and expires_at > now()
returning *;

-- name: GetInvitationByToken :one
select i.*, o.name as org_name, coalesce(b.username, '')::text as inviter,
       exists (select 1 from users u where lower(u.email) = lower(i.email)) as has_account
from org_invitations i
join orgs o on o.id = i.org_id
left join users b on b.id = i.invited_by
where i.token_hash = $1 and i.expires_at > now();

-- name: TakeInvitationByToken :one
-- Removes an open invitation as the holder of its link answers it.
delete from org_invitations where token_hash = $1 and expires_at > now()
returning *;

-- name: DeleteUserOrgInvitations :exec
-- Drops what is left of the invitations of a user who joined.
delete from org_invitations where org_id = $1 and user_id = $2;

-- name: ListOrgInvitations :many
select i.id, i.roles, i.groups, i.created_at, i.expires_at,
       coalesce(u.username, '')::text as username, coalesce(i.email, '')::text as email,
       coalesce(b.username, '')::text as invited_by
from org_invitations i
left join users u on u.id = i.user_id
left join users b on b.id = i.invited_by
where i.org_id = $1 and i.expires_at > now()
order by i.created_at desc, i.id;

-- name: ListUserInvitations :many
select i.id, i.org_id, i.roles, i.groups, i.created_at, i.expires_at, o.name as org_name,
       coalesce(b.username, '')::text as invited_by
from org_invitations i
join orgs o on o.id = i.org_id
left join users b on b.id = i.invited_by
where i.user_id = $1 and i.expires_at > now()
order by i.created_at desc, i.id;

-- name: TakeOrgInvitation :one
-- Removes an open invitation as an administrator withdraws it.
delete from org_invitations
where id = @id and org_id = @org_id and expires_at > now()
returning user_id, email;

-- name: TakeUserInvitation :one
-- Removes an open invitation as the user answers it.
delete from org_invitations
where id = @id and user_id = @user_id and expires_at > now()
returning *;

-- name: LockUser :exec
-- Serializes joining an organization with the changes an administrator may
-- only make to an account that belongs to their organization alone.
select 1 from users where id = $1 for update;

-- name: CountUserOrgs :one
-- Organizations a user belongs to, also those that disabled them.
select count(*)::int from org_members where user_id = $1;

-- name: SetOrgMemberDisabled :exec
-- Bars a user from one organization; their account and the others stay.
update org_members set disabled_at = $3 where org_id = $1 and user_id = $2;
