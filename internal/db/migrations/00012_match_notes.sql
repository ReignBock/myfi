-- +goose Up
-- A match's note becomes a comment on its transaction, so Comments is the
-- one place to write about a transaction. The comment is by whoever last
-- wrote the note, at that time, as history records it. With no such record
-- it is by whoever matched it, or else the account's owner, at the match's
-- time.
insert into transaction_comments (transaction_id, person_id, body, at)
select m.transaction_id, coalesce(h.actor_id, m.matched_by, a.owner_id), m.note, coalesce(h.at, m.at)
from expected_matches m
join accounts a on a.id = m.account_id
left join lateral (
    select actor_id, at from account_history
    where account_id = m.account_id and action = 'match.note'
        and after ->> 'transactionId' = m.transaction_id::text
        and after ->> 'note' = m.note
    order by at desc, id desc
    limit 1
) h on true
where m.note is not null;

alter table expected_matches drop column note;
