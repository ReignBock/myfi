-- +goose Up
-- The other side that a manually added transaction expects is here once that transaction
-- is in a transfer. A one-time one goes. A repeating one moves to its next date that is
-- not over, counted from its anchor, as an expected transaction of its own. No place is
-- more than a day behind UTC, so a date that is today for the app stays.

delete from suggestions s using transactions e
where s.target_kind = 'expected' and s.target_id = e.id and e.source = 'expected'
  and exists (select 1 from transfer_pairs p where e.other_side_id in (p.out_transaction_id, p.in_transaction_id));
delete from transactions e
where e.source = 'expected' and e.repeat = 'none'
  and exists (select 1 from transfer_pairs p where e.other_side_id in (p.out_transaction_id, p.in_transaction_id));
-- The anchor plus whole months or years keeps the 31st and February 29. The next date is
-- in the month or year of low, the first day it can be, or in the one after.
update transactions e set other_side_id = null, posted_on = (
    select min(d.day)
    from (select greatest(e.posted_on + 1, (now() at time zone 'UTC')::date - 1) as low,
            case e.repeat when 'monthly' then interval '1 month' else interval '1 year' end as step,
            case e.repeat when 'monthly' then 12 else 1 end as per_year) r
    cross join lateral (select greatest(0, r.per_year * (extract(year from r.low) - extract(year from e.repeat_anchor))::int
        + case e.repeat when 'monthly' then (extract(month from r.low) - extract(month from e.repeat_anchor))::int else 0 end) as past) k
    cross join lateral (select (e.repeat_anchor + n * r.step)::date as day from generate_series(k.past, k.past + 1) n) d
    where d.day >= r.low)
where e.source = 'expected'
  and exists (select 1 from transfer_pairs p where e.other_side_id in (p.out_transaction_id, p.in_transaction_id));
