-- +goose Up
-- What a synced loan or promotion owed on the finance day of a shared due date.
-- A payment lowers the bank's balance, often before it is linked, and must not
-- lower the amount it pays.

alter table bill_dues
    add column owed_on date,
    add column owed_cents bigint check (owed_cents >= 0),
    add column owed_seen_cents bigint check (owed_seen_cents >= 0),
    add constraint bill_dues_owed_check check (num_nulls(owed_on, owed_cents, owed_seen_cents) in (0, 3));

comment on column bill_dues.owed_on is 'The finance day whose balance sets the amount. Only for a shared due date of a synced loan or promotion.';
comment on column bill_dues.owed_cents is 'What the account owed that day, without the payments of that day.';
comment on column bill_dues.owed_seen_cents is 'What the bank last said it owed that day.';
