-- +goose Up
-- A month that stays on a bill that moved to a loan or promotion account is owed once. Its
-- due date on the account is marked Paid another way for good.

alter table due_handled add column moved boolean not null default false;
update due_handled h set moved = true
from bills b join bill_dues d on d.bill_id = b.id
where b.account_id = h.account_id and d.unshared and not h.payoff
  and date_trunc('month', d.scheduled_on) = date_trunc('month', h.due_on);

comment on column due_handled.moved is 'The mark came with a bill that moved to the account and has this month. Nobody can take it back.';
