-- +goose Up
-- What the last payments of a loan need, so that the order and the day they are linked
-- do not change what a group shares.

alter table bill_dues
    add column highest_on date,
    add column unraised_cents bigint check (unraised_cents between 0 and 99999999999);

comment on column bill_dues.highest_on is 'The day highest_cents was worked out. A payment dated before it can be out of the balance already.';
comment on column bill_dues.unraised_cents is 'The amount of this due date before a payment raised it, until the balance has confirmed the raise for 7 days.';
comment on column bill_dues.lower_on is 'The first day the account''s balance gave this due date a lower amount than it has.';
comment on column bill_dues.higher_on is 'The first day the balance gave this due date, with no payment, a higher amount than it has. On a paid one, the first day the balance confirmed a raise.';
