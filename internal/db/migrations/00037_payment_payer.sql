-- +goose Up
-- A payment keeps who paid it once the paying account is removed, so it does not count
-- as another person's. Nobody knows who paid from an account that is gone already.

alter table payment_links add column payer_id bigint references people (id) on delete restrict;

update payment_links l set payer_id = a.owner_id
from transactions t join accounts a on a.id = t.account_id
where t.id = l.transaction_id;

comment on column payment_links.payer_id is 'The owner of the transaction''s account when the payment was linked. Null when nobody knows.';
