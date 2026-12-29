-- +goose Up
-- What the two sides of a transfer were when they were linked. Between two currencies a
-- side that a person typed says what the other one was worth then, so it does not hold
-- once a bank corrects that one.

alter table transfer_pairs
    add column out_cents bigint,
    add column out_currency text,
    add column in_cents bigint,
    add column in_currency text;
update transfer_pairs p set
    out_cents = o.amount_cents, out_currency = a.currency, in_cents = i.amount_cents, in_currency = b.currency
from transactions o join accounts a on a.id = o.account_id, transactions i join accounts b on b.id = i.account_id
where o.id = p.out_transaction_id and i.id = p.in_transaction_id;

comment on column transfer_pairs.out_cents is 'The amount of the money out when the two were linked, with its sign.';
comment on column transfer_pairs.in_cents is 'The amount of the money in when the two were linked.';
