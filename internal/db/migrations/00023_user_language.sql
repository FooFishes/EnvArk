-- +goose Up

-- The language a user reads the console and mails in, en or zh-CN; null until
-- the console has told.
alter table users
    add column language text;

-- +goose Down
alter table users drop column language;
