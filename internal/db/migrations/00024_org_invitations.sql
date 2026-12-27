-- +goose Up

-- Invitations of existing accounts to an organization. The row goes when the
-- user accepts or declines, or an administrator withdraws it; an expired one
-- stays until the user is invited again.
create table org_invitations (
    id         uuid primary key,
    org_id     uuid        not null references orgs (id) on delete cascade,
    user_id    uuid        not null references users (id) on delete cascade,
    -- Granted on acceptance: org_admin, auditor or custom role ids, and user groups.
    roles      text[]      not null default '{}',
    groups     uuid[]      not null default '{}',
    invited_by uuid references users (id) on delete set null,
    created_at timestamptz not null default now(),
    expires_at timestamptz not null,
    unique (org_id, user_id)
);
create index org_invitations_user_idx on org_invitations (user_id);

-- +goose Down
drop table org_invitations;
