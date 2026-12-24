-- +goose Up
-- An expected transaction on a synced account can be the other side of a
-- hand-entered one: a payment typed on a card, still to be reported by the
-- bank. The bank's transaction takes its place and is linked to the
-- hand-entered one. Removing that one leaves a plain expected transaction.
alter table transactions
    add column other_side_id bigint references transactions (id) on delete set null,
    add constraint transactions_other_side_expected check (other_side_id is null or source = 'expected');

create unique index transactions_other_side_id_idx on transactions (other_side_id) where other_side_id is not null;

comment on column transactions.other_side_id is 'The hand-entered transaction this expected one is the other side of. Null for every other transaction.';
