-- +goose Up
-- A 0% promotion has the savings account that pays it off. A savings account has the
-- deposit that goes into it on every finance day of the person who set it. A dismissed
-- shortfall holds what each payoff was short.

alter table account_details add column payoff_account_id bigint references accounts (id) on delete restrict;
create index account_details_payoff_account_id_idx on account_details (payoff_account_id) where payoff_account_id is not null;
alter table promotions add column payoff_account_id bigint references accounts (id) on delete restrict;
create index promotions_payoff_account_id_idx on promotions (payoff_account_id) where payoff_account_id is not null;

create table savings_deposits (
    account_id      bigint primary key references accounts (id) on delete restrict,
    amount_cents    bigint not null check (amount_cents between 1 and 99999999999),
    from_account_id bigint not null references accounts (id) on delete restrict,
    person_id       bigint not null references people (id) on delete restrict,
    set_on          date not null,
    check (from_account_id <> account_id)
);
create index savings_deposits_from_account_id_idx on savings_deposits (from_account_id);
create index savings_deposits_person_id_idx on savings_deposits (person_id);

create table savings_deposit_ticks (
    account_id bigint not null references savings_deposits (account_id) on delete cascade,
    on_day     date not null,
    person_id  bigint not null references people (id) on delete restrict,
    primary key (account_id, on_day)
);
create index savings_deposit_ticks_person_id_idx on savings_deposit_ticks (person_id);

-- Once matched, the expected transaction is gone, and only the match can say what it was.
alter table expected_matches add column other_side_id bigint;

-- Only the total was stored, which does not say what each payoff was short. These dismissals
-- go, so the warning shows again to the people who dismissed it.
delete from shortfall_dismissals;
alter table shortfall_dismissals drop column short_cents;
alter table shortfall_dismissals add column payoff_short_cents bigint[] not null;
alter table shortfall_dismissals add constraint shortfall_dismissals_payoffs_check check (
    cardinality(payoff_keys) > 0 and cardinality(payoff_short_cents) = cardinality(payoff_keys)
    and array_position(payoff_keys, null) is null and array_position(payoff_short_cents, null) is null
    and 0 < all (payoff_short_cents));

create table deposit_dismissals (
    person_id    bigint not null references people (id) on delete restrict,
    account_id   bigint not null references accounts (id) on delete restrict,
    kind         text not null check (kind in ('raise', 'correct')),
    amount_cents bigint not null check (amount_cents > 0),
    payoff_keys  text[] not null,
    at           timestamptz not null default now(),
    primary key (person_id, account_id, kind),
    check ((kind = 'raise') = (cardinality(payoff_keys) > 0))
);
create index deposit_dismissals_account_id_idx on deposit_dismissals (account_id);

comment on column account_details.payoff_account_id is 'The savings account that a person chose to pay off this promotion account. Null when nobody chose. A choice that is hidden, or that the owner of the promotion does not see, does not count until that changes.';
comment on column promotions.payoff_account_id is 'As in account_details, for a promotion inside a card.';
comment on table savings_deposits is 'What a person moves into a savings account on every finance day of theirs.';
comment on column savings_deposits.account_id is 'The savings account that the money goes into.';
comment on column savings_deposits.from_account_id is 'The checking account that the money comes from.';
comment on column savings_deposits.person_id is 'The person who set the deposit last. It repeats on their finance days.';
comment on column savings_deposits.set_on is 'The day the deposit was last set or changed.';
comment on table savings_deposit_ticks is 'The deposits that a person ticked Done before the money arrived.';
comment on column savings_deposit_ticks.on_day is 'The day of the tick. The tick is for the finance-day period that holds this date, also after the finance days change.';
comment on column savings_deposit_ticks.person_id is 'The person who ticked it.';
comment on column expected_matches.other_side_id is 'transactions.other_side_id of the expected transaction: what a person typed in another account, which makes this money a transfer. It stays when that one is removed, so it is no foreign key.';
comment on column shortfall_dismissals.payoff_keys is 'The short payoffs that the warning was for when the person dismissed it: a<account ID> for a promotion account, p<promotion ID> for a promotion inside a card. Another short payoff shows it again.';
comment on column shortfall_dismissals.payoff_short_cents is 'What each payoff of payoff_keys was short then, in the same order. A larger total shows the warning again. An amount does not count while a raise or the warning of the promotion stands for its payoff.';
comment on table deposit_dismissals is 'The suggestions to change a savings deposit that a person dismissed.';
comment on column deposit_dismissals.kind is 'raise is a deposit that does not cover the promotions of the account. correct is one that differs from the deposits made.';
comment on column deposit_dismissals.amount_cents is 'What a raise was for: the total that its promotions were short. For correct, the deposit that the suggestion gave.';
comment on column deposit_dismissals.payoff_keys is 'The short payoffs that a raise was for, with keys as in shortfall_dismissals. The person may not see all of them, so they are never sent out. Empty for correct.';
