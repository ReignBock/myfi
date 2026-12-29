-- +goose Up
-- A payment from a removed account keeps its text on the bill of the account paid, for
-- an owner who could see the paying account until then.
alter table payment_links add column owner_sees boolean not null default false;

-- Who could see an account that is gone already is not known. A payment that the owner
-- of the account paid linked came from an account they could edit.
update payment_links l set owner_sees = true
from accounts a
where a.id = l.target_account_id and l.transaction_id is null and l.linked_by = a.owner_id;

comment on column payment_links.owner_sees is 'The owner of the account paid could see the transaction''s account when it was removed.';
