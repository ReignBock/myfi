-- +goose Up
-- The bill of a loan or card that no group splits kept its old due day when the details
-- got another one.

update bills b set due_day = d.due_day, first_on = make_date(extract(year from b.first_on)::int, 1, d.due_day)
from account_details d
where d.account_id = b.account_id and b.stopped_on is null and b.due_day <> d.due_day;
