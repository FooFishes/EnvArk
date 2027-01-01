-- +goose Up

-- The user may also let an agent manage the organization: members,
-- permissions, audit and settings. Only together with all_projects.
alter table agent_grants add column manage boolean not null default false,
    add constraint agent_grants_manage_check check (all_projects or not manage);

-- +goose Down
alter table agent_grants drop constraint agent_grants_manage_check, drop column manage;
