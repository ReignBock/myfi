-- +goose Up
-- Budgeting: the spending amount per panel, pay sources, repeating expected
-- transactions, matched bills, and the accounts bills are paid from.

-- A panel is a set of people, sorted and distinct. Arrays cannot carry foreign
-- keys, so a person's delete is not restricted by a panel; history rows below do
-- restrict it.
-- +goose StatementBegin
create function budget_members_ok(members bigint[]) returns boolean
language sql immutable as $$
    select coalesce(
        array_ndims(members) = 1
        and array_lower(members, 1) = 1
        and not exists (
            select 1 from generate_subscripts(members, 1) as i
            where members[i] is null or (i > 1 and members[i - 1] >= members[i])
        ),
        false)
$$;
-- +goose StatementEnd

create table budgets (
    id                 bigserial primary key,
    members            bigint[] not null unique check (budget_members_ok(members)),
    default_account_id bigint references accounts (id) on delete restrict,
    created_at         timestamptz not null default now()
);
create index budgets_default_account_id_idx on budgets (default_account_id) where default_account_id is not null;

create table budget_amounts (
    budget_id    bigint not null references budgets (id) on delete restrict,
    from_on      date not null,
    amount_cents bigint not null check (amount_cents between 0 and 99999999999),
    primary key (budget_id, from_on)
);

create table pay_sources (
    id           bigserial primary key,
    account_id   bigint not null references accounts (id) on delete restrict,
    name         text not null check (length(name) between 1 and 60),
    amount_cents bigint not null check (amount_cents between 1 and 99999999999),
    schedule     text not null check (schedule in ('weekly', 'biweekly', 'semimonthly', 'monthly')),
    day1         int,
    day2         int,
    start_on     date not null,
    stopped_on   date,
    created_at   timestamptz not null default now(),
    check (
        (schedule in ('weekly', 'biweekly') and day1 is null and day2 is null)
        or (schedule = 'monthly' and day1 is not null and day1 between 1 and 31 and day2 is null)
        or (schedule = 'semimonthly' and day1 is not null and day2 is not null and day1 between 1 and 31 and day2 between 1 and 31 and day1 < day2)
    )
);
create index pay_sources_account_id_idx on pay_sources (account_id);

alter table transactions
    add column repeat text not null default 'none' check (repeat in ('none', 'monthly', 'yearly')),
    add column repeat_anchor date,
    add column budget_bill boolean not null default false,
    add constraint transactions_repeat_expected_check check (repeat = 'none' or source = 'expected'),
    add constraint transactions_repeat_anchor_check check ((repeat = 'none') = (repeat_anchor is null)),
    add constraint transactions_budget_bill_check check (not budget_bill or source <> 'expected');

alter table account_details
    add column paid_from_account_id bigint references accounts (id) on delete restrict;
create index account_details_paid_from_account_id_idx on account_details (paid_from_account_id) where paid_from_account_id is not null;

-- The payer's pick of the account a recurring bill is paid from.
create table recurring_paid_from (
    recurring_bill_id bigint not null references recurring_bills (id) on delete restrict,
    person_id         bigint not null references people (id) on delete restrict,
    account_id        bigint not null references accounts (id) on delete restrict,
    primary key (recurring_bill_id, person_id)
);
create index recurring_paid_from_person_id_idx on recurring_paid_from (person_id);
create index recurring_paid_from_account_id_idx on recurring_paid_from (account_id);

-- IDs come from person_history's sequence: Profile Changes lists a person's
-- Mine panel records with their own records, paged by one ID.
create table budget_history (
    id        bigint primary key default nextval('person_history_id_seq'),
    budget_id bigint not null references budgets (id) on delete restrict,
    actor_id  bigint references people (id) on delete restrict,
    via_ai    boolean not null default false,
    at        timestamptz not null default now(),
    action    text not null,
    before    jsonb,
    after     jsonb
);
create index budget_history_budget_idx on budget_history (budget_id, id desc);
create index budget_history_actor_id_idx on budget_history (actor_id) where actor_id is not null;

comment on column budget_amounts.amount_cents is 'Positive or zero: what the panel plans to spend in a finance-day period.';
comment on column pay_sources.amount_cents is 'Positive.';
comment on column pay_sources.day1 is 'Day of month for monthly and semimonthly; 29 to 31 clamp to the month end.';
comment on column transactions.budget_bill is 'A real transaction matched to an expected one: a bill, not spending.';
comment on column pay_sources.stopped_on is 'The first day without pay: pay dates on or after it are left out.';
comment on column transactions.repeat_anchor is 'The date a repeat counts from, so a repeat on the 31st or on Feb 29 returns to that day. Null when repeat is none.';
