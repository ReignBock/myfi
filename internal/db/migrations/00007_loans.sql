-- +goose Up
-- Loans and promotion payoff: the purchase and payoff settings of a promotion,
-- the original amount and first payment of a loan, escrow over time, and which
-- person dismissed which promotion warning.

alter table promotions
    add column purchase_cents             bigint check (purchase_cents is null or purchase_cents > 0),
    add column payoff_days                int check (payoff_days is null or payoff_days between 1 and 1095),
    add column lender_back_interest_cents bigint check (lender_back_interest_cents is null or lender_back_interest_cents > 0);

alter table account_details
    add column purchase_on                date,
    add column purchase_cents             bigint check (purchase_cents is null or purchase_cents > 0),
    add column payoff_days                int check (payoff_days is null or payoff_days between 1 and 1095),
    add column lender_back_interest_cents bigint check (lender_back_interest_cents is null or lender_back_interest_cents > 0),
    add column original_cents             bigint check (original_cents is null or original_cents > 0),
    add column first_payment_on           date;

create table loan_escrow (
    id           bigserial primary key,
    account_id   bigint not null references accounts (id) on delete restrict,
    from_on      date not null,
    amount_cents bigint not null check (amount_cents > 0),
    unique (account_id, from_on)
);

create table promotion_dismissals (
    id           bigserial primary key,
    person_id    bigint not null references people (id) on delete restrict,
    account_id   bigint not null references accounts (id) on delete restrict,
    promotion_id bigint references promotions (id) on delete cascade,
    at           timestamptz not null default now()
);
create unique index promotion_dismissals_person_account_promotion_idx
    on promotion_dismissals (person_id, account_id, coalesce(promotion_id, 0));
create index promotion_dismissals_account_id_idx on promotion_dismissals (account_id);
create index promotion_dismissals_promotion_id_idx on promotion_dismissals (promotion_id) where promotion_id is not null;

-- A payoff has its own handled mark, apart from a regular due date on the
-- same day, and apart from another promotion's payoff on that day.
alter table due_handled
    drop constraint due_handled_pkey,
    add column payoff       boolean not null default false,
    add column promotion_id bigint references promotions (id) on delete cascade,
    add constraint due_handled_promotion_payoff check (promotion_id is null or payoff);
create unique index due_handled_item_idx
    on due_handled (account_id, due_on, payoff, coalesce(promotion_id, 0));
create index due_handled_promotion_id_idx on due_handled (promotion_id) where promotion_id is not null;

comment on column due_handled.payoff is 'True for a promotion''s payoff, false for a regular due date.';
comment on column due_handled.promotion_id is 'The promotion inside a card whose payoff this is. Null for a promotion account or a regular due date.';
comment on column promotions.purchase_cents is 'The amount of the purchase, positive. Back-interest is figured on it.';
comment on column promotions.payoff_days is 'Days before the end date to pay the promotion off. Null means the end date.';
comment on column promotions.lender_back_interest_cents is 'The back-interest the lender states, positive. Null means myFi estimates it.';
comment on column account_details.purchase_on is 'Promotion accounts only: the date of the purchase.';
comment on column account_details.purchase_cents is 'Promotion accounts only: the amount of the purchase, positive.';
comment on column account_details.payoff_days is 'Promotion accounts only: days before promo_end_on to pay off. Null means the end date.';
comment on column account_details.lender_back_interest_cents is 'Promotion accounts only: the back-interest the lender states, positive.';
comment on column account_details.original_cents is 'Loans only: the amount borrowed, positive.';
comment on column account_details.first_payment_on is 'Loans only: the date of the first payment.';
comment on column loan_escrow.from_on is 'The escrow amount applies to payments from this date until the next entry.';
comment on column loan_escrow.amount_cents is 'The part of each loan payment that goes to escrow, positive.';
comment on column promotion_dismissals.promotion_id is 'Null for a promotion account, which is its own promotion.';
