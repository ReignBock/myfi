-- +goose Up
-- The two currencies a payment was counted in. A bank can change that of an account, and
-- then what the payment counts for is no longer known from its amount alone.

alter table payment_links
    add column snap_currency text,
    add column counted_currency text;
update payment_links l set
    snap_currency = (select a.currency from transactions t join accounts a on a.id = t.account_id where t.id = l.transaction_id),
    counted_currency = (select currency from accounts where id = l.target_account_id);
alter table payment_links alter column counted_currency set not null;

comment on column payment_links.snap_currency is 'What snap_amount_cents is in. Null when that is not known: its account is gone.';
comment on column payment_links.counted_currency is 'What counted_cents is in: the currency of the account paid, when the payment was counted.';
