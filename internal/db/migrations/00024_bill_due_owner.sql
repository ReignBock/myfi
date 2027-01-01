-- +goose Up
-- A due date keeps the currency its amounts were entered in, and one whose split
-- entry a member removed stays with the bill's owner alone.

alter table bill_dues
    add column currency text,
    add column unshared boolean not null default false;

-- The changes that took an entry out of a due date and left the due date with its
-- bill. One database transaction wrote both records, so their times are equal.
create temporary table removed_entries on commit drop as
select distinct d.id as due_id
from bill_history h
join history g on g.at = h.at and g.kind = 'bill.deleted' and g.group_id = (h.before->'split'->>'groupId')::bigint
join bills b on b.id = h.bill_id
join bill_dues d on d.bill_id = b.id and d.deleted_at is null
    and (d.scheduled_on = (h.before->>'scheduledOn')::date or b.repeat = 'never')
where h.action = 'bill.due' and b.account_id is null
  and h.before->'split'->'billTypeName' is not null and h.after->'split'->'billTypeName' is null
  and not exists (select 1 from split_entries e where e.bill_due_id = d.id and e.deleted_at is null);

update bill_dues set unshared = true where id in (select due_id from removed_entries);

-- What a group shared is in US dollars.
update bill_dues d set currency = 'USD'
where id in (select due_id from removed_entries)
  and (d.actual_cents is not null or d.closed_at is not null or exists (select 1 from bill_links l where l.bill_due_id = d.id));

-- A payment in another currency than the bill has now.
update bill_dues d set currency = x.currency
from (select distinct on (l.bill_due_id) l.bill_due_id, a.currency from bill_links l
    join transactions t on t.id = l.transaction_id join accounts a on a.id = t.account_id
    where l.bill_due_id is not null order by l.bill_due_id, l.id) x, bills b
where x.bill_due_id = d.id and b.id = d.bill_id and b.account_id is null and d.currency is null
  and not exists (select 1 from split_entries e where e.bill_due_id = d.id and e.deleted_at is null)
  and x.currency <> coalesce((select a.currency from accounts a where a.id = b.paid_from_account_id), 'USD');

comment on column bill_dues.currency is 'The currency of a paid due date with no split entry, when the bill may have another. Null: the bill''s.';
comment on column bill_dues.unshared is 'A member took its split entry out. Only a split that the bill''s owner starts later shares it again.';
