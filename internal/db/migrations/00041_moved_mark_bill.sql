-- +goose Up
-- A mark that came with a moved bill names the bill, so it stays only while that bill
-- has the month. A move stops the bill and marks the due dates in one transaction, so both
-- have one time. A mark that a person made before the move has the bill of the others. When
-- no bill or more than one can have the month, the mark can be taken back.

alter table due_handled add column kept_by bigint references bills (id) on delete set null;
update due_handled h set kept_by = (
    select min(b.id) from bills b
    where b.account_id is null
      and exists (select 1 from bill_dues d where d.bill_id = b.id and d.deleted_at is null
        and date_trunc('month', d.scheduled_on) = date_trunc('month', h.due_on))
      and exists (select 1 from bill_history s join due_handled m on m.at = s.at and m.by_person = s.actor_id
        where s.bill_id = b.id and s.action = 'bill.stopped' and m.account_id = h.account_id and m.moved)
    having count(*) = 1)
where h.moved;
alter table due_handled drop column moved;

comment on column due_handled.kept_by is 'The mark came with this bill, which moved to the account. While the bill has a due date in the month, nobody can take the mark back.';
