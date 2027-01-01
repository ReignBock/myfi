-- +goose Up
-- Every change of the details of a day starts from the state before the first one, which
-- needs the details of then, and the start of the split: a change can move it. The rows
-- serve only the day they are from, so they start anew.

delete from changed_details;
alter table changed_details
    add column split_from date not null,
    add column details jsonb not null,
    drop constraint changed_details_pkey,
    add primary key (account_id);

comment on table changed_details is 'How a loan or promotion whose bill a group splits was before the first change of its details on a day. The next change on that day starts from it.';
comment on column changed_details.split_from is 'The start of the split then.';
comment on column changed_details.details is 'The details then.';
