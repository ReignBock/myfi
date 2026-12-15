-- +goose Up
-- Expected matches: a synced charge linked to the expected transaction it
-- paid. The expected transaction's fields are copied here because a one-off
-- expected transaction is deleted when it matches, and undo needs it back.

create table expected_matches (
    transaction_id  bigint primary key references transactions (id) on delete cascade,
    account_id      bigint not null references accounts (id) on delete restrict,
    expected_id     bigint references transactions (id) on delete set null,
    description     text not null,
    expected_on     date not null,
    expected_cents  bigint not null,
    repeat          text not null check (repeat in ('none', 'monthly', 'yearly')),
    repeat_anchor   date,
    automatic       boolean not null,
    matched_by      bigint references people (id) on delete restrict,
    at              timestamptz not null default now(),
    acknowledged_by bigint references people (id) on delete restrict,
    acknowledged_at timestamptz,
    amount_answer   text check (amount_answer in ('changed', 'kept')),
    note            text check (char_length(note) between 1 and 500)
);
create index expected_matches_account_id_idx on expected_matches (account_id);
create index expected_matches_expected_id_idx on expected_matches (expected_id) where expected_id is not null;
create index expected_matches_matched_by_idx on expected_matches (matched_by) where matched_by is not null;
create index expected_matches_acknowledged_by_idx on expected_matches (acknowledged_by) where acknowledged_by is not null;

comment on column expected_matches.transaction_id is 'The real charge that paid the expected transaction.';
comment on column expected_matches.expected_id is 'The repeating expected transaction that moved on. Null for a one-off one, which is deleted on a match, or when it was deleted since.';
comment on column expected_matches.expected_cents is 'The expected amount at the time of the match, with the bank''s sign: money out is negative.';
comment on column expected_matches.expected_on is 'The date the expected transaction was due. It decides which finance day period the match belongs to.';
comment on column expected_matches.repeat_anchor is 'Copied from the expected transaction, so undo can insert it again. Null when repeat is none.';
comment on column expected_matches.matched_by is 'Null when myFi made the match.';
comment on column expected_matches.amount_answer is 'The answer to "change the expected amount?": changed or kept. Null until answered.';
