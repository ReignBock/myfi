-- +goose Up
-- The amounts due of a card, loan or promotion follow from terms. Each term holds from a
-- month on, so a change of the details leaves the due dates before it as they were.

create table due_terms (
    id bigint generated always as identity primary key,
    account_id bigint not null references accounts (id) on delete cascade,
    promotion_id bigint references promotions (id) on delete cascade,
    from_month date check (extract(day from from_month) = 1),
    due_day integer check (due_day between 1 and 31),
    rate_bp integer check (rate_bp between 0 and 10000),
    payment_cents bigint check (payment_cents >= 0),
    card_payment text check (card_payment in ('due_date', 'finance_day', 'amount')),
    payoff_on date,
    payoff_listed boolean not null default true,
    payoff_order date,
    entered_on date,
    replaced_on date,
    check (promotion_id is null or (due_day is null and rate_bp is null and payment_cents is null and card_payment is null))
);
create unique index due_terms_month_idx on due_terms (account_id, promotion_id, from_month) nulls not distinct where replaced_on is null;
create index due_terms_promotion_id_idx on due_terms (promotion_id) where promotion_id is not null;

create table past_payoffs (
    id bigint generated always as identity primary key,
    account_id bigint not null references accounts (id) on delete cascade,
    promotion_id bigint references promotions (id) on delete cascade,
    due_on date not null,
    amount_cents bigint not null check (amount_cents > 0),
    payoff_order date,
    kept_on date not null
);
create unique index past_payoffs_due_idx on past_payoffs (account_id, promotion_id, due_on) nulls not distinct;
create index past_payoffs_promotion_id_idx on past_payoffs (promotion_id) where promotion_id is not null;

create table changed_details (
    account_id bigint not null references accounts (id) on delete cascade,
    changed_on date not null,
    links jsonb not null,
    dues jsonb not null,
    had jsonb not null,
    terms text not null,
    state text not null,
    primary key (account_id, terms)
);

insert into due_terms (account_id, due_day, rate_bp, payment_cents, card_payment, payoff_on)
select account_id, due_day, rate_bp, payment_cents, card_payment, promo_end_on - payoff_days from account_details;
insert into due_terms (account_id, promotion_id, payoff_on)
select account_id, id, end_on - payoff_days from promotions;

comment on table due_terms is 'What the amounts due of an account follow from. The month of a due date picks its term: the latest that starts in or before it. account_details has the details of now.';
comment on column due_terms.promotion_id is 'The promotion inside a card that the term is for. It then has the payoff date alone. Null for the account itself.';
comment on column due_terms.from_month is 'The first day of its first month. Null for a first term, which has no start.';
comment on column due_terms.due_day is 'Null for the months before the kind of the account changed: these have no due date.';
comment on column due_terms.payoff_on is 'The payoff date. A promotion account has no regular payment on or after it.';
comment on column due_terms.payoff_listed is 'False when a payoff in past_payoffs stands for this one.';
comment on column due_terms.payoff_order is 'The day a payoff date was entered that had passed already. Payments go to that payoff as if it were due on this day.';
comment on column due_terms.entered_on is 'The day a person entered it. Null for one that a correction on the same day does not take back.';
comment on column due_terms.replaced_on is 'The day another term took its place. It comes back when the change is corrected on that day.';
comment on table past_payoffs is 'Payoffs that were past and paid, part-paid or marked Paid another way when their terms changed. They keep their date and amount.';
comment on column past_payoffs.payoff_order is 'As in due_terms.';

comment on table changed_details is 'What the payments of a loan or promotion whose bill a group splits paid before a change of its details. A change back on that day brings it back.';
comment on column changed_details.links is 'As in undone_marks, like dues and had.';
comment on column changed_details.terms is 'A hash of the rows of due_terms and past_payoffs then.';
comment on column changed_details.state is 'The due dates and payments right after the last change. The row holds while this is still so.';
comment on table undone_marks is 'What the payments of a loan or promotion whose bill a group splits paid before a due date was marked Paid another way, or before that mark was taken back.';
comment on column undone_marks.state is 'The due dates and payments right after that. The row holds while this is still so.';
comment on table payment_states is 'What the payments of a loan or promotion whose bill a group splits paid before a link or an unlink. The rows of an account go when anything changes it but unlinks and links of those payments.';
