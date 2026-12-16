-- +goose Up
-- Savings coverage: which person dismissed the shortfall warning, and at
-- which shortfall.

create table shortfall_dismissals (
    person_id   bigint primary key references people (id) on delete restrict,
    short_cents bigint not null check (short_cents > 0),
    payoff_keys text[] not null,
    at          timestamptz not null default now()
);

comment on column shortfall_dismissals.short_cents is 'The total short when the person dismissed the warning. A larger total shows it again.';
comment on column shortfall_dismissals.payoff_keys is 'The short payoffs when the person dismissed the warning: a<account ID> for a promotion account, p<promotion ID> for a promotion inside a card. Another short payoff shows it again.';
