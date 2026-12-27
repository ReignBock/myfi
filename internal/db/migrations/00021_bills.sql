-- +goose Up
-- A bill is why money moves. It has due dates, and at most one running split:
-- the agreement that a group shares it. Each due date a split covers has one
-- split entry. A transaction pays a due date, or is split alone and has an
-- entry with no due date.

create table bills (
    id                   bigserial primary key,
    owner_id             bigint not null references people (id) on delete restrict,
    account_id           bigint unique references accounts (id) on delete restrict,
    name                 text not null,
    expected_cents       bigint check (expected_cents between 1 and 99999999999),
    repeat               text not null check (repeat in ('never', 'monthly', 'yearly')),
    first_on             date not null,
    from_on              date,
    stopped_on           date,
    made_through         date,
    paid_from_account_id bigint references accounts (id) on delete restrict,
    revision             bigint not null default 0,
    created_at           timestamptz not null default now()
);
create index bills_owner_id_idx on bills (owner_id);
create index bills_paid_from_account_id_idx on bills (paid_from_account_id) where paid_from_account_id is not null;

comment on column bills.account_id is 'The loan, card or promotion this is the payment of. Null for a bill a person entered.';
comment on column bills.first_on is 'The date whose day the repeats count from. It can be before from_on.';
comment on column bills.from_on is 'No due date falls before it. Null when first_on is the first due date.';
comment on column bills.stopped_on is 'No due date falls on or after it.';
comment on column bills.made_through is 'The last date up to which due dates were made. Null counts as today.';
comment on column bills.paid_from_account_id is 'The owner''s pick. While the bill is split, the split''s own applies.';

create table bill_dues (
    id             bigserial primary key,
    bill_id        bigint not null references bills (id) on delete restrict,
    scheduled_on   date not null,
    due_on         date not null,
    name           text,
    expected_cents bigint check (expected_cents between 1 and 99999999999),
    actual_cents   bigint check (actual_cents between 1 and 99999999999),
    comment        text not null default '',
    closed_at      timestamptz,
    closed_by      bigint references people (id) on delete restrict,
    deleted_at     timestamptz,
    unique (bill_id, scheduled_on)
);
create index bill_dues_closed_by_idx on bill_dues (closed_by) where closed_by is not null;

comment on column bill_dues.scheduled_on is 'The date the bill''s repeat gives. due_on is the date it is due, which a person can change.';
comment on column bill_dues.name is 'Its own name. Null: the bill''s.';
comment on column bill_dues.closed_at is 'When it was marked Paid another way.';

create table bill_splits (
    id                   bigserial primary key,
    bill_id              bigint not null references bills (id) on delete restrict,
    group_id             bigint not null references split_groups (id) on delete restrict,
    bill_type_id         bigint not null,
    payer_id             bigint not null references people (id) on delete restrict,
    from_on              date not null,
    ended_on             date,
    paid_from_account_id bigint references accounts (id) on delete restrict,
    foreign key (group_id, bill_type_id) references bill_types (group_id, id) on delete restrict
);
create unique index bill_splits_running_key on bill_splits (bill_id) where ended_on is null;
create index bill_splits_bill_id_idx on bill_splits (bill_id);
create index bill_splits_group_id_idx on bill_splits (group_id);
create index bill_splits_payer_id_idx on bill_splits (payer_id);
create index bill_splits_paid_from_account_id_idx on bill_splits (paid_from_account_id) where paid_from_account_id is not null;

comment on column bill_splits.from_on is 'The split covers the due dates scheduled on or after it.';
comment on column bill_splits.paid_from_account_id is 'The payer''s pick.';

create table bill_split_portions (
    split_id  bigint not null references bill_splits (id) on delete cascade,
    person_id bigint not null references people (id) on delete restrict,
    bp        int not null check (bp between 0 and 10000),
    primary key (split_id, person_id)
);
create index bill_split_portions_person_id_idx on bill_split_portions (person_id);

create table bill_history (
    id       bigserial primary key,
    bill_id  bigint not null references bills (id) on delete restrict,
    actor_id bigint references people (id) on delete restrict,
    via_ai   boolean not null default false,
    at       timestamptz not null default now(),
    action   text not null,
    before   jsonb,
    after    jsonb
);
create index bill_history_bill_id_idx on bill_history (bill_id, id desc);
create index bill_history_actor_id_idx on bill_history (actor_id) where actor_id is not null;

alter table split_entries add column bill_due_id bigint unique references bill_dues (id) on delete restrict;
comment on column split_entries.bill_due_id is 'The due date this shares. Null for a transaction split alone.';

alter table bill_links add column bill_due_id bigint references bill_dues (id) on delete restrict;
alter table bill_links alter column entry_id drop not null;
create index bill_links_bill_due_id_idx on bill_links (bill_due_id) where bill_due_id is not null;

-- A recurring bill becomes a monthly bill with the same ID, which history and
-- auto-confirm name. When its start month lacks its day, the month before has
-- it, and from_on holds the start. made_through ends before the first month
-- with no entry, so the months still to make are the same. A stopped one has
-- none, so it ends no earlier than the day before the stop.
insert into bills (id, owner_id, name, expected_cents, repeat, first_on, from_on, stopped_on, made_through)
select r.id, r.payer_id, r.payee, r.expected_cents, 'monthly',
    case when short then (r.start_month - interval '1 month')::date else r.start_month end + r.day_of_month - 1,
    case when short then r.start_month end,
    (r.stopped_at at time zone 'UTC')::date,
    greatest((r.stopped_at at time zone 'UTC')::date - 1, (select min(m)::date - 1
     from generate_series(r.start_month::timestamp,
         greatest(r.start_month, (select max(period) from split_entries where recurring_bill_id = r.id)) + interval '1 month',
         interval '1 month') m
     where not exists (select 1 from split_entries e where e.recurring_bill_id = r.id and e.period = m::date)))
from recurring_bills r
cross join lateral (
    select r.day_of_month > extract(day from r.start_month + interval '1 month' - interval '1 day') as short
) s;
select setval(pg_get_serial_sequence('bills', 'id'), max(id)) from bills;

insert into bill_splits (bill_id, group_id, bill_type_id, payer_id, from_on, paid_from_account_id)
select r.id, r.group_id, r.bill_type_id, r.payer_id, r.start_month, f.account_id
from recurring_bills r
left join recurring_paid_from f on f.recurring_bill_id = r.id and f.person_id = r.payer_id
order by r.id;

insert into bill_split_portions (split_id, person_id, bp)
select s.id, p.person_id, p.bp
from bill_splits s join bill_type_portions p on p.bill_type_id = s.bill_type_id;

-- Each bill a recurring bill made becomes a due date, scheduled on the bill's
-- day of its month.
insert into bill_dues (bill_id, scheduled_on, due_on, name, expected_cents, actual_cents, comment, deleted_at)
select r.id,
    e.period + least(r.day_of_month, extract(day from e.period + interval '1 month' - interval '1 day')::int) - 1,
    e.bill_date, nullif(e.payee, r.payee), e.expected_cents, e.actual_cents, e.comment, e.deleted_at
from split_entries e join recurring_bills r on r.id = e.recurring_bill_id
order by e.id;

update split_entries e set bill_due_id = d.id
from bill_dues d
where d.bill_id = e.recurring_bill_id and date_trunc('month', d.scheduled_on)::date = e.period;

-- Any other shared bill becomes a bill that does not repeat, with its due date
-- and split. One made from a transaction, and still linked to it alone, is a
-- split of that transaction and gets no bill: its bill.created record has the
-- time of the transaction's link record, since one database transaction wrote
-- both.
create temporary table one_time on commit drop as
select e.id as entry_id, nextval(pg_get_serial_sequence('bills', 'id')) as bill_id
from split_entries e
where e.recurring_bill_id is null
  and not (
    (select count(*) from bill_links l where l.entry_id = e.id) = 1
    and exists (
        select 1 from bill_links l
        join account_history a on a.action = 'link' and a.after ->> 'kind' = 'bill'
            and a.after ->> 'billId' = l.entry_id::text and a.after ->> 'transactionId' = l.transaction_id::text
        join history h on h.entry_id = l.entry_id and h.kind = 'bill.created' and h.at = a.at
        where l.entry_id = e.id))
order by e.id;

insert into bills (id, owner_id, name, expected_cents, repeat, first_on, made_through, created_at)
select o.bill_id, e.payer_id, e.payee, e.expected_cents, 'never', e.bill_date, e.bill_date, e.created_at
from one_time o join split_entries e on e.id = o.entry_id;

insert into bill_dues (bill_id, scheduled_on, due_on, expected_cents, actual_cents, comment, deleted_at)
select o.bill_id, e.bill_date, e.bill_date, e.expected_cents, e.actual_cents, e.comment, e.deleted_at
from one_time o join split_entries e on e.id = o.entry_id
order by e.id;

update split_entries e set bill_due_id = d.id
from one_time o join bill_dues d on d.bill_id = o.bill_id
where e.id = o.entry_id;

insert into bill_splits (bill_id, group_id, bill_type_id, payer_id, from_on)
select o.bill_id, e.group_id, e.bill_type_id, e.payer_id, e.bill_date
from one_time o join split_entries e on e.id = o.entry_id
order by e.id;

insert into bill_split_portions (split_id, person_id, bp)
select s.id, p.person_id, p.bp
from one_time o
join bill_splits s on s.bill_id = o.bill_id
join split_entry_portions p on p.entry_id = o.entry_id;

-- A link belongs to the due date it pays, or to the entry of a split
-- transaction.
update bill_links l set bill_due_id = e.bill_due_id, entry_id = null
from split_entries e
where e.id = l.entry_id and e.bill_due_id is not null;
alter table bill_links add constraint bill_links_target_check check (num_nonnulls(bill_due_id, entry_id) = 1);

-- A bill suggestion names a due date. One whose bill is gone or has no due date
-- goes. The two steps keep the new IDs apart from the ones not changed yet.
delete from suggestions s
where s.target_kind = 'bill'
  and not exists (select 1 from split_entries e where e.id = s.target_id and e.bill_due_id is not null);
update suggestions s set target_id = -e.bill_due_id
from split_entries e
where s.target_kind = 'bill' and e.id = s.target_id;
update suggestions set target_id = -target_id where target_kind = 'bill' and target_id < 0;
comment on column suggestions.target_id is 'For a bill, the ID of its due date.';

alter table auto_confirm drop constraint auto_confirm_target_kind_check;
update auto_confirm set target_kind = 'bill' where target_kind = 'recurring';
alter table auto_confirm add constraint auto_confirm_target_kind_check check (target_kind in ('bill', 'account'));

alter table split_entries drop column recurring_bill_id, drop column period;
drop table recurring_paid_from;
drop table recurring_bills;
