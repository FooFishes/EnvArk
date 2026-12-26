-- name: SetUserLanguage :exec
update users set language = @language::text, updated_at = now() where id = @id;

-- name: GetLanguageByEmail :one
-- The language of the user with an email, for a mail to that address.
select language::text from users
where lower(email) = lower(@email::text) and language is not null
order by updated_at desc limit 1;
