-- +goose Up
-- What a shared due date and a payment were before, for when a payment is taken away
-- and linked again.

alter table split_entries add column payer_before_id bigint references people (id) on delete set null;

create table payment_dues (
    transaction_id bigint not null references transactions (id) on delete cascade,
    bill_due_id bigint not null references bill_dues (id) on delete cascade,
    primary key (transaction_id, bill_due_id)
);
create index payment_dues_due on payment_dues (bill_due_id);

insert into payment_dues (transaction_id, bill_due_id)
select transaction_id, bill_due_id from payment_links where transaction_id is not null and bill_due_id is not null;

comment on column split_entries.payer_before_id is 'Who the payer was before the first linked payment of a loan or promotion decided it.';
comment on table payment_dues is 'Every due date a payment of a loan or promotion has paid. It can pay each of them again, whatever the finance days are since.';
