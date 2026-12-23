-- +goose Up
-- A promotion inside a card can come from one of the card's charges: its
-- name, purchase date and purchase amount are that transaction's. A charge
-- is at most one promotion's. A removed transaction leaves the promotion.
alter table promotions
    add column transaction_id bigint references transactions (id) on delete set null;

create unique index promotions_transaction_id_idx on promotions (transaction_id) where transaction_id is not null;

comment on column promotions.transaction_id is 'The card charge the promotion was made from. Null when typed in, or when the transaction was removed.';
