-- +goose Up

-- Hosted certificates belong to a project, like KMS keys: their names are
-- unique within the project and path policies (cert:* or cert:<name>)
-- grant them. Their versions are sealed with the project key.
--
-- Nothing was deployed before this change, so existing certificates are
-- dropped instead of being assigned to a project.
delete from certificates;
alter table certificates add column project_id uuid not null references projects (id) on delete cascade;
alter table certificates drop constraint certificates_org_id_name_key;
alter table certificates add constraint certificates_project_id_name_key unique (project_id, name);

-- +goose Down
alter table certificates drop constraint certificates_project_id_name_key;
alter table certificates drop column project_id;
alter table certificates add constraint certificates_org_id_name_key unique (org_id, name);
