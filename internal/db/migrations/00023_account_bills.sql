-- +goose Up
-- The payment of a loan, card or promotion account is a bill too, for as long as
-- the account has details. Its name, amounts and due dates come from the
-- account. Its due dates are stored only while a group splits it, and a payment
-- linked to the account then names the one it pays.

insert into bills (owner_id, account_id, name, repeat, first_on)
select a.owner_id, a.id, left(coalesce(a.display_name, a.name), 80), 'monthly',
    make_date(extract(year from a.created_at)::int, 1, d.due_day)
from account_details d join accounts a on a.id = d.account_id
where a.removed_at is null and a.kind in ('card', 'loan', 'promotion')
order by a.id;

alter table payment_links add column bill_due_id bigint references bill_dues (id) on delete restrict;
create index payment_links_bill_due_id_idx on payment_links (bill_due_id) where bill_due_id is not null;

alter table bill_dues
    add column highest_cents bigint check (highest_cents between 0 and 99999999999),
    add column lower_on date,
    add column higher_on date,
    add column owed_cents bigint;

comment on column payment_links.bill_due_id is 'The shared due date this pays. Null while no group splits the account''s payment, and for money that pays none.';
comment on column bills.first_on is 'The date whose day the repeats count from. It can be before from_on. For an account''s payment, a January date with its due day.';
comment on column bill_dues.highest_cents is 'The most a shared due date of an account''s payment can be, with nothing taken off for the due dates before it. Null: work its amount out anew.';
comment on column bill_dues.lower_on is 'The first day the account''s balance gave this due date a lower amount than it has.';
comment on column bill_dues.higher_on is 'The first day the account''s balance gave this due date, with no payment, a higher amount than it has.';
comment on column bill_dues.owed_cents is 'What the account owed when the amount of this due date was last worked out. Negative when it was overpaid. Null: do not compare with the next.';
