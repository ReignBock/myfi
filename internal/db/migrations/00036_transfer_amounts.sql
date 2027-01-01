-- +goose Up
-- What the two sides of a transfer were when they were linked or last corrected. Between
-- two currencies a side that a person typed says what the other one was worth then, so it
-- does not hold once a bank corrects that one.

alter table transfer_pairs
    add column out_cents bigint,
    add column out_currency text,
    add column in_cents bigint,
    add column in_currency text;

-- A transfer of two banks whose money no longer goes that way comes apart, with a line by
-- myFi on both accounts. One that is linked as a payment stays: its month can be settled,
-- and the app corrects it once that is open. One with a side that a person typed stays
-- too: nobody knows whether a bank corrected the other side since the two were linked.
with ended as (
    delete from transfer_pairs p using transactions o, transactions i
    where o.id = p.out_transaction_id and i.id = p.in_transaction_id
      and o.source = 'synced' and i.source = 'synced' and (o.amount_cents >= 0 or i.amount_cents <= 0)
      and not exists (select 1 from payment_links l where l.transaction_id = o.id)
    returning p.out_transaction_id, p.in_transaction_id, p.automatic, o.account_id as out_account, i.account_id as in_account
)
insert into account_history (account_id, action, before)
select a.id, 'unlink', jsonb_build_object('kind', 'transfer', 'transactionId', e.out_transaction_id,
    'inTransactionId', e.in_transaction_id, 'automatic', e.automatic)
from ended e cross join lateral (values (e.out_account), (e.in_account)) a(id);

-- For the others, the amounts of today are the nearest there is to those of the link.
update transfer_pairs p set
    out_cents = o.amount_cents, out_currency = a.currency, in_cents = i.amount_cents, in_currency = b.currency
from transactions o join accounts a on a.id = o.account_id, transactions i join accounts b on b.id = i.account_id
where o.id = p.out_transaction_id and i.id = p.in_transaction_id;

comment on column transfer_pairs.out_cents is 'The amount of the money out when the two were linked or last corrected together, with its sign.';
comment on column transfer_pairs.in_cents is 'The amount of the money in when the two were linked or last corrected together.';
