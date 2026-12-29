-- +goose Up
-- What an unlink changed, so that linking the payment again changes it back.

create table payment_unlinks (
    transaction_id bigint primary key references transactions (id) on delete cascade,
    account_id bigint not null references accounts (id) on delete cascade,
    paid_none boolean not null,
    links jsonb not null,
    dues jsonb not null,
    state text not null
);
create index payment_unlinks_account on payment_unlinks (account_id);

comment on table payment_unlinks is 'The last unlink of each payment from a loan or promotion whose bill a group splits.';
comment on column payment_unlinks.paid_none is 'The payment was linked and counted for nobody.';
comment on column payment_unlinks.links is 'The payments of the account before the unlink, each with the due date it had.';
comment on column payment_unlinks.dues is 'The due dates of the bill before the unlink, as rows of bill_dues.';
comment on column payment_unlinks.state is 'The due dates and payments right after the unlink. Linking the payment again brings links and dues back while this still holds.';
