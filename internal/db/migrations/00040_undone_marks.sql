-- +goose Up
-- How the payments and due dates of a split loan or promotion were before a person took
-- Paid another way back, so that marking the same due date again gives the same again.

create table undone_marks (
    account_id bigint not null references accounts (id) on delete cascade,
    due_on date not null,
    payoff boolean not null,
    links jsonb not null,
    dues jsonb not null,
    had jsonb not null,
    state text not null,
    primary key (account_id, due_on, payoff)
);

comment on table undone_marks is 'What the payments of a loan or promotion whose bill a group splits paid while a due date was marked Paid another way, before the mark was taken back.';
comment on column undone_marks.links is 'Those payments, each with the due date it had.';
comment on column undone_marks.dues is 'The due dates of the bill then, as rows of bill_dues.';
comment on column undone_marks.had is 'The due dates each payment had until then, as rows of payment_dues.';
comment on column undone_marks.state is 'The due dates and payments right after the mark was taken back. The row holds while this is still so.';
