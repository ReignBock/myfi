-- +goose Up
-- A record that holds an amount names its currency. An older one without it gets US
-- dollars where that is certain: everywhere when nothing in the database is in another
-- currency, else for a manual account, whose currency never changes, and for a bill
-- that one paid then. History reads those of groups and panels, always in US dollars,
-- without it.

create temporary table only_dollars on commit drop as
select not exists (select 1 from accounts where currency <> 'USD')
    and not exists (select 1 from bills where currency <> 'USD')
    and not exists (select 1 from bill_dues where currency <> 'USD')
    and not exists (select 1 from account_history where before->>'currency' <> 'USD' or after->>'currency' <> 'USD')
    and not exists (select 1 from bill_history where before->>'currency' <> 'USD' or after->>'currency' <> 'USD')
    as yes;

-- An object with no currency and a number, at any depth, under cents or a name that
-- ends in Cents.
create function pg_temp.lacks_currency(r jsonb) returns boolean language sql immutable as $$
    select coalesce(jsonb_typeof(r) = 'object' and not r ? 'currency' and jsonb_path_exists(r,
        'strict $.** ? (@.type() == "object").keyvalue() ? (@.key == "cents" || @.key like_regex "Cents$") ? (@.value.type() == "number")'), false)
$$;

update account_history h
set before = case when x.before then h.before || '{"currency": "USD"}' else h.before end,
    after = case when x.after then h.after || '{"currency": "USD"}' else h.after end
from (select h.id, pg_temp.lacks_currency(h.before) as before, pg_temp.lacks_currency(h.after) as after
    from account_history h join accounts a on a.id = h.account_id
    where (select yes from only_dollars) or (a.manual and a.currency = 'USD')) x
where x.id = h.id and (x.before or x.after);

update bill_history h
set before = case when x.before then h.before || '{"currency": "USD"}' else h.before end,
    after = case when x.after then h.after || '{"currency": "USD"}' else h.after end
from (select h.id,
        pg_temp.lacks_currency(h.before) and (d.yes or h.before->>'paidFromAccountId' in (select id::text from accounts where manual and currency = 'USD')) as before,
        pg_temp.lacks_currency(h.after) and (d.yes or h.after->>'paidFromAccountId' in (select id::text from accounts where manual and currency = 'USD')) as after
    from bill_history h cross join only_dollars d) x
where x.id = h.id and (x.before or x.after);

drop function pg_temp.lacks_currency(jsonb);
