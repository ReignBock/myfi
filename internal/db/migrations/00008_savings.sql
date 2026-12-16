-- +goose Up
-- Savings: an account's typed APY over time, the interest pick of a synced
-- account, transactions marked as interest or not, and which person dismissed
-- which rate warning.

create table savings_rates (
    id         bigserial primary key,
    account_id bigint not null references accounts (id) on delete restrict,
    from_on    date not null,
    rate_bp    int not null check (rate_bp between 0 and 10000),
    unique (account_id, from_on)
);

create table savings_interest (
    account_id     bigint primary key references accounts (id) on delete restrict,
    description    text not null check (char_length(description) >= 1),
    transaction_id bigint references transactions (id) on delete set null,
    picked_by      bigint not null references people (id) on delete restrict,
    at             timestamptz not null default now()
);
create index savings_interest_transaction_id_idx on savings_interest (transaction_id) where transaction_id is not null;
create index savings_interest_picked_by_idx on savings_interest (picked_by);

create table interest_marks (
    transaction_id bigint primary key references transactions (id) on delete cascade,
    interest       boolean not null,
    marked_by      bigint not null references people (id) on delete restrict,
    at             timestamptz not null default now()
);
create index interest_marks_marked_by_idx on interest_marks (marked_by);

create table rate_warning_dismissals (
    person_id      bigint not null references people (id) on delete restrict,
    transaction_id bigint not null references transactions (id) on delete cascade,
    at             timestamptz not null default now(),
    primary key (person_id, transaction_id)
);
create index rate_warning_dismissals_transaction_id_idx on rate_warning_dismissals (transaction_id);

comment on column savings_rates.from_on is 'The rate applies from this date until the next entry. Before the first entry the account has no rate.';
comment on column savings_rates.rate_bp is 'The annual percentage yield (APY) the bank states, in basis points.';
comment on column savings_interest.description is 'The description of the picked transaction. A synced transaction with the same words in the same order is interest.';
comment on column savings_interest.transaction_id is 'The transaction the person picked. Null once it is removed; the description stays.';
comment on column savings_interest.picked_by is 'The person who picked the interest payment.';
comment on column interest_marks.interest is 'True makes the transaction interest, false keeps it out, whatever the pick matches.';
comment on column interest_marks.marked_by is 'The person who marked the transaction.';
comment on column rate_warning_dismissals.transaction_id is 'The interest payment whose rate warning the person dismissed.';
