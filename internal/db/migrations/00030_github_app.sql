-- +goose Up

-- The GitHub App of this instance. Sync targets may push with its short-lived
-- tokens instead of an access token of a member.
create table github_app (
    singleton       boolean     primary key default true check (singleton),
    app_id          bigint      not null,
    slug            text        not null,
    name            text        not null,
    owner           text        not null,
    html_url        text        not null,
    client_id       text        not null,
    -- Whether accounts other than the owner may install it.
    public          boolean     not null,
    -- Private key and client secret, sealed with a data key that the system key wraps.
    credentials     bytea       not null,
    credentials_key bytea       not null,
    created_by      uuid,
    created_by_name text        not null default '',
    created_at      timestamptz not null default now()
);

-- Repositories an organization may push to through the app. A member connects
-- them after proving at GitHub that they administer them: an installation id
-- alone proves nothing.
create table github_repositories (
    org_id            uuid        not null references orgs (id) on delete cascade,
    repository_id     bigint      not null,
    installation_id   bigint      not null,
    full_name         text        not null,
    private           boolean     not null,
    connected_by      uuid,
    connected_by_name text        not null default '',
    connected_at      timestamptz not null default now(),
    primary key (org_id, repository_id)
);

-- +goose Down
drop table github_repositories;
drop table github_app;
