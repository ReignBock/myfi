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

comment on column payment_links.bill_due_id is 'The shared due date this pays. Null while no group splits the account''s payment, and for money that pays none.';
comment on column bills.first_on is 'The date whose day the repeats count from. It can be before from_on. For an account''s payment, a January date with its due day.';
