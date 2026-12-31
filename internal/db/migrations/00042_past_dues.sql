-- +goose Up
-- The amounts due of a card, loan or promotion are worked out from its details. When these
-- change, the past ones keep what they came to, and the payments that paid them.

create table past_dues (
    id bigint generated always as identity primary key,
    account_id bigint not null references accounts (id) on delete cascade,
    due_on date not null,
    payoff boolean not null,
    promotion_id bigint references promotions (id) on delete cascade,
    amount_cents bigint not null check (amount_cents >= 0),
    marked boolean not null,
    check (promotion_id is null or payoff)
);
create unique index past_dues_month_idx on past_dues (account_id, date_trunc('month', due_on::timestamp)) where not payoff;
create unique index past_dues_payoff_idx on past_dues (account_id, due_on, coalesce(promotion_id, 0)) where payoff;
create index past_dues_promotion_id_idx on past_dues (promotion_id) where promotion_id is not null;

create table past_due_payments (
    past_due_id bigint not null references past_dues (id) on delete cascade,
    transaction_id bigint references transactions (id) on delete cascade,
    payment_link_id bigint references payment_links (id) on delete cascade,
    amount_cents bigint not null check (amount_cents > 0),
    check (num_nonnulls(transaction_id, payment_link_id) = 1)
);
create index past_due_payments_past_due_id_idx on past_due_payments (past_due_id);
create index past_due_payments_transaction_id_idx on past_due_payments (transaction_id) where transaction_id is not null;
create index past_due_payments_payment_link_id_idx on past_due_payments (payment_link_id) where payment_link_id is not null;

comment on table past_dues is 'What the past amounts due that nobody shares came to when the details of their account changed. A row holds while one of its payments is linked, or while it is marked Paid another way. The rows go when the kind of the account changes.';
comment on column past_dues.due_on is 'Its date then. A regular payment stands for that of its month, also on another due day.';
comment on column past_dues.promotion_id is 'The promotion inside a card whose payoff this is. Null for a promotion account or a regular due date.';
comment on column past_dues.amount_cents is 'What it came to then. 0 when nobody owed it: it is not due under later details either.';
comment on column past_dues.marked is 'It was marked Paid another way then.';
comment on table past_due_payments is 'The payments that paid a row of past_dues, each with its part. They count for it first. None when it was not paid.';
comment on column past_due_payments.transaction_id is 'The payment: the transaction that is linked, or one typed on the account while the bank has yet to report the other side.';
comment on column past_due_payments.payment_link_id is 'The link, in place of a transaction that went with its account.';
