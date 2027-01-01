-- name: GetGitHubApp :one
select * from github_app where singleton;

-- name: CreateGitHubApp :exec
insert into github_app (app_id, slug, name, owner, html_url, client_id, public, credentials, credentials_key, created_by, created_by_name)
values (@app_id, @slug, @name, @owner, @html_url, @client_id, @public, @credentials, @credentials_key, @created_by, @created_by_name);

-- name: DeleteGitHubApp :execrows
delete from github_app where singleton;

-- name: CountGitHubAppTargets :one
-- Sync targets of every organization that push through the app.
select count(*) from sync_targets where provider = 'github' and config ->> 'auth' = 'app';

-- name: DeleteAllGitHubRepositories :exec
delete from github_repositories;

-- name: ListGitHubRepositories :many
select r.*, (
    select count(*) from sync_targets t
    where t.org_id = r.org_id and t.provider = 'github' and t.config ->> 'repository_id' = r.repository_id::text
) as target_count
from github_repositories r
where r.org_id = $1
order by lower(r.full_name), r.repository_id;

-- name: GetGitHubRepository :one
select * from github_repositories where org_id = $1 and repository_id = $2;

-- name: UpsertGitHubRepository :exec
-- Connecting again follows a rename or a new installation.
insert into github_repositories (org_id, repository_id, installation_id, full_name, private, connected_by, connected_by_name)
values (@org_id, @repository_id, @installation_id, @full_name, @private, @connected_by, @connected_by_name)
on conflict (org_id, repository_id) do update
set installation_id = excluded.installation_id, full_name = excluded.full_name, private = excluded.private,
    connected_by = excluded.connected_by, connected_by_name = excluded.connected_by_name, connected_at = now();

-- name: DeleteGitHubRepository :execrows
-- Refused, by deleting nothing, while sync targets push to the repository.
delete from github_repositories r
where r.org_id = $1 and r.repository_id = $2 and not exists (
    select 1 from sync_targets t
    where t.org_id = r.org_id and t.provider = 'github' and t.config ->> 'repository_id' = r.repository_id::text
);
