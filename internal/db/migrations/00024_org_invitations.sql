-- +goose Up

-- Invitations to an organization: of an email address, answered with the
-- link mailed to it, or of an existing account, answered in the console. The
-- row goes when the invitation is accepted, declined or withdrawn; an expired
-- one stays until the same address or account is invited again.
create table org_invitations (
    id         uuid primary key,
    org_id     uuid        not null references orgs (id) on delete cascade,
    user_id    uuid references users (id) on delete cascade,
    email      text,
    -- SHA-256 of the token in the mailed link.
    token_hash bytea unique,
    -- Granted on acceptance: org_admin, auditor or custom role ids, and user groups.
    roles      text[]      not null default '{}',
    groups     uuid[]      not null default '{}',
    invited_by uuid references users (id) on delete set null,
    created_at timestamptz not null default now(),
    expires_at timestamptz not null,
    unique (org_id, user_id),
    check ((user_id is null) <> (email is null)),
    check ((email is null) = (token_hash is null))
);
create unique index org_invitations_email_key on org_invitations (org_id, lower(email));
create index org_invitations_user_idx on org_invitations (user_id);

-- +goose Down
drop table org_invitations;
