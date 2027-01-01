-- +goose Up
-- How the payments and due dates of a split loan or promotion were before a payment was
-- unlinked, so that the same payments, linked again in any order, give the same again.

create table payment_states (
    account_id bigint not null references accounts (id) on delete cascade,
    payments text not null,
    links jsonb not null,
    dues jsonb not null,
    state text not null,
    primary key (account_id, payments)
);

comment on table payment_states is 'What the payments of a loan or promotion whose bill a group splits paid before an unlink. The rows of an account go when anything changes it but unlinks and links of those payments.';
comment on column payment_states.payments is 'A hash of the payments linked then, each with its date and amount.';
comment on column payment_states.links is 'Those payments, each with the due date it had and how it got it: linked, once a person linked the payment again.';
comment on column payment_states.dues is 'The due dates of the bill then, as rows of bill_dues.';
comment on column payment_states.state is 'The due dates and payments right after the last link or unlink. The row holds while this is still so.';
