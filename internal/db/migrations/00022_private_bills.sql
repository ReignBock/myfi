-- +goose Up
-- Expected withdrawals become private bills. Each match of one becomes a link
-- to a paid due date, with the match's answers on the link.

alter table bill_links
    alter column linked_by drop not null,
    add column acknowledged_by bigint references people (id) on delete restrict,
    add column acknowledged_at timestamptz,
    add column amount_answer text check (amount_answer in ('changed', 'kept')),
    add column owner_sees boolean not null default false;
create index bill_links_acknowledged_by_idx on bill_links (acknowledged_by) where acknowledged_by is not null;

comment on column transactions.budget_bill is 'A real transaction matched to an expected one: a bill, not spending. One that pays a bill has a bill_links row instead.';
comment on column bill_links.linked_by is 'Null when myFi made the link.';
comment on column bill_links.acknowledged_at is 'When a person said Got it to an amount that differs from the expected one.';
comment on column bill_links.amount_answer is 'The answer to "change the expected amount?": changed or kept. Null until answered.';
comment on column bill_links.owner_sees is 'The bill''s owner could see the transaction''s account when it was removed.';

-- An expected withdrawal becomes a bill of its account's owner, paid from that
-- account. The date it waits on is its one open due date. Its repeats count from
-- the same day as before, which can come after that date. The other side of a
-- transfer or payment stays an expected transaction.
create temporary table withdrawal on commit drop as
select t.id as transaction_id, nextval(pg_get_serial_sequence('bills', 'id')) as bill_id
from transactions t
where t.source = 'expected' and t.amount_cents < 0 and t.other_side_id is null
order by t.id;

insert into bills (id, owner_id, name, expected_cents, repeat, first_on, from_on, paid_from_account_id, created_at)
select w.bill_id, a.owner_id, left(t.description, 80), -t.amount_cents,
    case t.repeat when 'none' then 'never' else t.repeat end,
    coalesce(t.repeat_anchor, t.posted_on),
    case when t.posted_on > t.repeat_anchor then t.posted_on end,
    t.account_id, t.created_at
from withdrawal w
join transactions t on t.id = w.transaction_id
join accounts a on a.id = t.account_id;

insert into bill_dues (bill_id, scheduled_on, due_on, expected_cents, comment)
select w.bill_id, t.posted_on, t.posted_on, -t.amount_cents,
    coalesce((select string_agg(c.body, E'\n' order by c.at, c.id) from transaction_comments c where c.transaction_id = t.id), '')
from withdrawal w join transactions t on t.id = w.transaction_id;

update suggestions s set target_kind = 'bill', target_id = d.id
from withdrawal w join bill_dues d on d.bill_id = w.bill_id
where s.target_kind = 'expected' and s.target_id = w.transaction_id;

-- The matches of withdrawals. One whose expected transaction is gone gets a
-- bill of its own: once for a one-time one, and once for all the matches of a
-- repeating one, which is stopped after its last match.
create temporary table paid on commit drop as
select m.transaction_id, m.expected_id, w.bill_id,
    case when m.repeat = 'none' then m.transaction_id end as one_time
from expected_matches m left join withdrawal w on w.transaction_id = m.expected_id
where m.expected_cents < 0 and not m.pay and (m.expected_id is null or w.bill_id is not null);

create temporary table gone on commit drop as
select nextval(pg_get_serial_sequence('bills', 'id')) as bill_id, g.*
from (
    select p.one_time, m.account_id, m.description, m.repeat, m.repeat_anchor,
        min(m.expected_on) as first_on, max(m.expected_on) as last_on, min(m.at) as at,
        (array_agg(-m.expected_cents order by m.at desc, m.transaction_id desc))[1] as expected_cents
    from paid p join expected_matches m on m.transaction_id = p.transaction_id
    where p.bill_id is null
    group by p.one_time, m.account_id, m.description, m.repeat, m.repeat_anchor
    order by min(m.at), min(m.transaction_id)
) g;

insert into bills (id, owner_id, name, expected_cents, repeat, first_on, stopped_on, paid_from_account_id, created_at)
select g.bill_id, a.owner_id, left(g.description, 80), g.expected_cents,
    case g.repeat when 'none' then 'never' else g.repeat end,
    coalesce(g.repeat_anchor, g.first_on),
    case when g.repeat <> 'none' then g.last_on + 1 end,
    case when a.removed_at is null then g.account_id end, g.at
from gone g join accounts a on a.id = g.account_id;

update paid p set bill_id = g.bill_id
from expected_matches m join gone g on (g.account_id, g.description, g.repeat) = (m.account_id, m.description, m.repeat)
    and g.repeat_anchor is not distinct from m.repeat_anchor
where p.bill_id is null and m.transaction_id = p.transaction_id and g.one_time is not distinct from p.one_time;

-- A due date is scheduled on its own day. When two matches of a bill have the
-- same one, the later match takes the nearest free day before it. A transaction
-- that is no longer money out pays nothing: its due date is marked Paid another
-- way, and it gets no link.
-- +goose StatementBegin
do $$
declare
    p record;
    day date;
    due bigint;
begin
    for p in
        select paid.bill_id, m.*, t.posted_on, t.amount_cents, t.description as charge, b.name,
            coalesce(a.display_name, a.name) as account_name
        from paid
        join expected_matches m on m.transaction_id = paid.transaction_id
        join transactions t on t.id = m.transaction_id
        join accounts a on a.id = m.account_id
        join bills b on b.id = paid.bill_id
        order by m.at, m.transaction_id
    loop
        day := p.expected_on;
        while exists (select 1 from bill_dues d where d.bill_id = p.bill_id and d.scheduled_on = day) loop
            day := day - 1;
        end loop;
        if p.amount_cents >= 0 then
            insert into bill_dues (bill_id, scheduled_on, due_on, name, expected_cents, closed_at, closed_by)
            values (p.bill_id, day, p.expected_on, nullif(left(p.description, 80), p.name), -p.expected_cents, p.at, p.matched_by);
            continue;
        end if;
        insert into bill_dues (bill_id, scheduled_on, due_on, name, expected_cents, actual_cents)
        values (p.bill_id, day, p.expected_on, nullif(left(p.description, 80), p.name), -p.expected_cents, -p.amount_cents)
        returning id into due;
        insert into bill_links (bill_due_id, transaction_id, linked_by, automatic, snap_posted_on, snap_amount_cents,
            snap_description, snap_account_name, at, acknowledged_by, acknowledged_at, amount_answer)
        values (due, p.transaction_id, p.matched_by, p.automatic, p.posted_on, p.amount_cents,
            p.charge, p.account_name, p.at, p.acknowledged_by, p.acknowledged_at, p.amount_answer);
    end loop;
end
$$;
-- +goose StatementEnd

update transactions t set budget_bill = false from paid p where p.transaction_id = t.id;
delete from expected_matches m using paid p where p.transaction_id = m.transaction_id;
delete from transactions t using withdrawal w where w.transaction_id = t.id;
