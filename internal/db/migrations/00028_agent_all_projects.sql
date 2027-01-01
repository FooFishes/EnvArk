-- +goose Up

-- The user may let an agent into the whole organization: every project they
-- can see, later ones included. Such a grant has no agent_grant_projects. A
-- grant without this flag whose projects were all deleted reaches nothing.
alter table agent_grants add column all_projects boolean not null default false;

-- +goose Down
-- Without the column these grants would reach nothing.
delete from agent_grants where all_projects;
alter table agent_grants drop column all_projects;
