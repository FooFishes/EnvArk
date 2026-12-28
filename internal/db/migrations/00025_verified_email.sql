-- +goose Up

-- When the user proved that mail to their email reaches them. Only a verified
-- email identifies an account, so no two accounts share one; an unverified
-- email is a note, which must not keep its owner from verifying it.
alter table users
    add column email_verified_at timestamptz;
create unique index users_verified_email_key on users (lower(email)) where email_verified_at is not null;

-- +goose Down
drop index users_verified_email_key;
alter table users drop column email_verified_at;
