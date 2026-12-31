-- +goose Up
-- The amounts due of a card, loan or promotion are worked out from its details. One that is
-- paid keeps the amount it was paid with when the details change.

create table paid_dues (
    account_id bigint not null references accounts (id) on delete cascade,
    due_on date not null,
    payoff boolean not null,
    promotion_id bigint references promotions (id) on delete cascade,
    amount_cents bigint not null check (amount_cents > 0),
    counts_from date not null,
    check (promotion_id is null or payoff)
);
create unique index paid_dues_item_idx on paid_dues (account_id, due_on, payoff, coalesce(promotion_id, 0));
create index paid_dues_promotion_id_idx on paid_dues (promotion_id) where promotion_id is not null;

comment on table paid_dues is 'The amounts due that nobody shares and that were paid when the details of their account changed. A row holds while its payments are linked.';
comment on column paid_dues.due_on is 'Its date then. A regular payment stands for that of its month, also on another due day.';
comment on column paid_dues.promotion_id is 'The promotion inside a card whose payoff this is. Null for a promotion account or a regular due date.';
comment on column paid_dues.amount_cents is 'What it came to then.';
comment on column paid_dues.counts_from is 'The first day whose payments counted toward it then.';
