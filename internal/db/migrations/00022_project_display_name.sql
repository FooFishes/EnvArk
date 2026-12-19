-- +goose Up

-- What people call a project; its name stays the identifier used in paths,
-- references and the command line. Empty shows the name instead.
alter table projects
    add column display_name text not null default '';

-- +goose Down
alter table projects drop column display_name;
