-- +goose Up
-- A payment counts for what arrived, in the currency of the account it pays. It is
-- the transaction's own amount when both accounts are in one currency.

alter table payment_links add column counted_cents bigint check (counted_cents >= 0);

-- Between two currencies only the money in on the account paid says what arrived. With
-- none, nobody knows, and the payment counts for nothing.
update payment_links l set counted_cents = coalesce(
    (select abs(l.snap_amount_cents) where not exists (select 1 from transactions t join accounts a on a.id = t.account_id
        join accounts p on p.id = l.target_account_id where t.id = l.transaction_id and a.currency <> p.currency)),
    (select i.amount_cents from transfer_pairs x join transactions i on i.id = x.in_transaction_id
        where x.out_transaction_id = l.transaction_id and i.account_id = l.target_account_id and i.amount_cents > 0),
    0);
alter table payment_links alter column counted_cents set not null;

comment on column payment_links.counted_cents is 'What the payment counts for, positive, in the currency of the account paid. 0 when it is from another currency and nobody said what arrived.';
