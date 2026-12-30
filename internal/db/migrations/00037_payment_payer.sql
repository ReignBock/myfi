-- +goose Up
-- A payment keeps who paid it once the paying account is removed, so it does not count
-- as another person's. From an account that is gone already, the entry of the due date
-- says who paid. Without one nobody knows.

alter table payment_links add column payer_id bigint references people (id) on delete restrict;
alter table bill_links add column payer_id bigint references people (id) on delete restrict;

update payment_links l set payer_id = a.owner_id
from transactions t join accounts a on a.id = t.account_id
where t.id = l.transaction_id;

update bill_links l set payer_id = a.owner_id
from transactions t join accounts a on a.id = t.account_id
where t.id = l.transaction_id;

update bill_links l set payer_id = e.payer_id
from split_entries e
where l.payer_id is null and e.bill_due_id = l.bill_due_id and e.deleted_at is null;

comment on column payment_links.payer_id is 'The owner of the transaction''s account when the payment was linked. Null when nobody knows.';
comment on column bill_links.payer_id is 'The owner of the transaction''s account when it was linked. Null when nobody knows.';
