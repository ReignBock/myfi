-- +goose Up
-- A bill keeps the day of the month it was given. The first date of one on the 31st can be
-- the last day of a shorter month, when a person changes how often it repeats from there.
-- History then has the day it had before that change. Any other bill has it in its first date.

alter table bills add column due_day int;
update bills b set due_day = coalesce((
    select was.day
    from (
        select h.before, h.after, extract(day from (h.before ->> 'firstOn')::date)::int as day
        from bill_history h
        where h.bill_id = b.id and h.before ->> 'firstOn' <> h.after ->> 'firstOn'
        order by h.id desc limit 1) was
    where (was.after ->> 'firstOn')::date = b.first_on
      and was.before ->> 'repeat' <> was.after ->> 'repeat'
      and was.day > extract(day from b.first_on)
      and extract(day from b.first_on + 1) = 1), extract(day from b.first_on));
alter table bills alter column due_day set not null, add constraint bills_due_day_check check (due_day between 1 and 31);

comment on column bills.due_day is 'The day of the month the bill repeats on. A shorter month has it on its last day.';
