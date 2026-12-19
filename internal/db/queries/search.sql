-- Searches by name for the top bar. Each query returns at most 500 rows; the
-- caller drops what the user may not see and keeps the first few.

-- name: SearchProjects :many
select p.id, p.name, p.display_name, p.description
from projects p
where p.org_id = @org_id
  and (strpos(p.name, lower(@q::text)) > 0 or strpos(lower(p.display_name), lower(@q::text)) > 0)
order by length(p.name), p.name
limit 500;

-- name: SearchEnvironments :many
select e.id, e.name, e.color, p.id as project_id, p.name as project_name
from environments e
join projects p on p.id = e.project_id
where p.org_id = @org_id and strpos(e.name, lower(@q::text)) > 0
order by length(e.name), p.name, e.name
limit 500;

-- name: SearchFolders :many
select f.path, e.name as environment_name, p.id as project_id, p.name as project_name
from folders f
join environments e on e.id = f.environment_id
join projects p on p.id = e.project_id
where p.org_id = @org_id and f.deleted_at is null and f.path <> '/'
  and strpos(regexp_replace(f.path, '^.*/', ''), lower(@q::text)) > 0
order by length(f.path), p.name, e.name, f.path
limit 500;

-- name: SearchSecrets :many
select s.id, s.key, f.path as folder_path, e.name as environment_name, p.id as project_id, p.name as project_name
from secrets s
join folders f on f.id = s.folder_id
join environments e on e.id = s.environment_id
join projects p on p.id = e.project_id
where p.org_id = @org_id and s.deleted_at is null and strpos(lower(s.key), lower(@q::text)) > 0
order by length(s.key), s.key, p.name, e.name
limit 500;

-- name: SearchCertificates :many
select c.id, c.name, c.project_id, p.name as project_name
from certificates c
join projects p on p.id = c.project_id
where c.org_id = @org_id and strpos(c.name, lower(@q::text)) > 0
order by length(c.name), c.name, p.name
limit 500;

-- name: SearchKMSKeys :many
select k.name, k.project_id, p.name as project_name, k.purpose
from kms_keys k
join projects p on p.id = k.project_id
where k.org_id = @org_id and strpos(lower(k.name), lower(@q::text)) > 0
order by length(k.name), k.name, p.name
limit 500;
