-- +goose Up
-- Links to the bank (owner, 2026-12-23). bank_site is the bank's website as
-- SimpleFIN sends it, written by a sync only. login_link is the login page a
-- person saved for the account, and shows in place of bank_site.
alter table accounts
    add column bank_site text check (bank_site like 'https://%'),
    add column login_link text check (login_link like 'https://%');

comment on column accounts.bank_site is 'The bank''s website from SimpleFIN. Null when it sent none, and on manual accounts.';
comment on column accounts.login_link is 'The login page a person saved for the account. Null when none.';
