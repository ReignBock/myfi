-- +goose Up
-- A bill that moved to a loan or promotion account names the account. While any such bill
-- has a month, the mark on the account's due date in that month stays.

alter table bills add column moved_to_account_id bigint references accounts (id) on delete restrict;
create index bills_moved_to_account_id_idx on bills (moved_to_account_id) where moved_to_account_id is not null;
comment on column bills.moved_to_account_id is 'The loan or promotion this bill became the payment of. The bill keeps the due dates of its own.';
comment on column due_handled.moved is 'A bill moving to the account made or kept this mark. Nobody can take it back while a bill that moved here has a due date in the month.';

-- A move stops the bill, and marks the account's due dates or splits its bill, in one
-- transaction. Its history rows have one time.
update bills b set moved_to_account_id = (
    select min(m.account_id) from bill_history s
    join (select h.account_id, h.actor_id, h.at from account_history h where h.action = 'due.handled'
        union all
        select o.account_id, h.actor_id, h.at from bill_history h join bills o on o.id = h.bill_id
        where o.account_id is not null and h.action = 'bill.changed') m on m.at = s.at and m.actor_id = s.actor_id
    where s.bill_id = b.id and s.action = 'bill.stopped')
where b.account_id is null;

-- A move leaves no such rows when nobody splits the bill and every month was marked before
-- it. Then a stopped bill moved if whoever stopped it can edit the account, and a mark that
-- a move kept was there before in each month that the bill has. This can take in a bill
-- that was only stopped: a month is then owed once, and not twice.
update bills b set moved_to_account_id = (
    select min(a.id) from accounts a join bill_history s on s.bill_id = b.id and s.action = 'bill.stopped'
    where a.removed_at is null
      and (a.owner_id = s.actor_id or exists (select 1 from account_shares r where r.account_id = a.id and r.person_id = s.actor_id and r.rights = 'edit'))
      and not exists (select 1 from bill_dues d where d.bill_id = b.id and d.deleted_at is null
        and not exists (select 1 from due_handled h where h.account_id = a.id and h.moved and h.at < s.at
          and date_trunc('month', h.due_on) = date_trunc('month', d.scheduled_on))))
where b.account_id is null and b.moved_to_account_id is null and b.stopped_on is not null
  and exists (select 1 from bill_dues d where d.bill_id = b.id and d.deleted_at is null);
