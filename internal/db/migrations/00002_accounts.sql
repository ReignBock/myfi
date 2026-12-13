-- +goose Up
-- Phase-2 schema: accounts, transactions, links, and bank sync.
-- Amounts are integer cents. Percentages are basis points (10000 = 100%).
-- Foreign keys restrict deletion unless a clause says otherwise.

create table simplefin_connections (
    id              bigserial primary key,
    person_id       bigint not null references people (id) on delete restrict,
    access_url_enc  bytea not null,
    sync_minute     int not null check (sync_minute between 0 and 1439),
    last_synced_at  timestamptz,
    synced_until    timestamptz,
    backfilled_until date,
    backfill_done_at timestamptz,
    backfill_empty_windows int not null default 0 check (backfill_empty_windows >= 0),
    disconnected_at timestamptz,
    created_at      timestamptz not null default now()
);
create index simplefin_connections_person_id_idx on simplefin_connections (person_id);
create unique index simplefin_connections_person_id_open_key on simplefin_connections (person_id) where disconnected_at is null;

create table simplefin_requests (
    id            bigserial primary key,
    connection_id bigint not null references simplefin_connections (id) on delete restrict,
    at            timestamptz not null default now(),
    kind          text not null check (kind in ('daily', 'manual', 'backfill', 'claim')),
    ok            bool not null
);
create index simplefin_requests_connection_id_at_idx on simplefin_requests (connection_id, at);

create table accounts (
    id             bigserial primary key,
    owner_id       bigint not null references people (id) on delete restrict,
    connection_id  bigint references simplefin_connections (id) on delete restrict,
    simplefin_id   text,
    bank_name      text not null,
    name           text not null,
    display_name   text,
    kind           text not null check (kind in ('checking', 'savings', 'card', 'loan', 'promotion')),
    kind_confirmed bool not null default false,
    currency       text not null default 'USD',
    manual         bool not null default false,
    hidden         bool not null default false,
    created_at     timestamptz not null default now(),
    removed_at     timestamptz,
    unique (connection_id, simplefin_id),
    check (manual = (connection_id is null)),
    check ((connection_id is null) = (simplefin_id is null))
);
create index accounts_owner_id_idx on accounts (owner_id);
create index accounts_connection_id_idx on accounts (connection_id) where connection_id is not null;

create table connection_errors (
    id            bigserial primary key,
    connection_id bigint not null references simplefin_connections (id) on delete restrict,
    account_id    bigint references accounts (id) on delete restrict,
    code          text not null,
    message       text not null,
    at            timestamptz not null default now(),
    cleared_at    timestamptz
);
create index connection_errors_connection_id_idx on connection_errors (connection_id);
create index connection_errors_account_id_idx on connection_errors (account_id) where account_id is not null;

create table account_balances (
    account_id      bigint not null references accounts (id) on delete restrict,
    day             date not null,
    balance_cents   bigint not null,
    available_cents bigint,
    primary key (account_id, day)
);

create table transactions (
    id           bigserial primary key,
    account_id   bigint not null references accounts (id) on delete restrict,
    simplefin_id text,
    posted_on    date not null,
    amount_cents bigint not null,
    description  text not null,
    pending      bool not null default false,
    source       text not null check (source in ('synced', 'manual', 'expected')),
    created_by   bigint references people (id) on delete restrict,
    created_at   timestamptz not null default now(),
    unique (account_id, simplefin_id),
    check ((source = 'synced') = (simplefin_id is not null)),
    check (not pending or source = 'synced')
);
create index transactions_account_id_posted_on_idx on transactions (account_id, posted_on);

create table transaction_comments (
    id             bigserial primary key,
    transaction_id bigint not null references transactions (id) on delete cascade,
    person_id      bigint not null references people (id) on delete restrict,
    body           text not null check (length(body) between 1 and 500),
    at             timestamptz not null default now()
);
create index transaction_comments_transaction_id_idx on transaction_comments (transaction_id);
create index transaction_comments_person_id_idx on transaction_comments (person_id);

create table account_shares (
    account_id bigint not null references accounts (id) on delete restrict,
    person_id  bigint not null references people (id) on delete restrict,
    rights     text not null check (rights in ('view', 'edit')),
    primary key (account_id, person_id)
);
create index account_shares_person_id_idx on account_shares (person_id);

create table finance_days (
    person_id bigint not null references people (id) on delete restrict,
    day       int not null check (day between 1 and 31),
    primary key (person_id, day)
);

create table account_details (
    account_id               bigint primary key references accounts (id) on delete restrict,
    due_day                  int not null check (due_day between 1 and 31),
    rate_bp                  int not null check (rate_bp between 0 and 10000),
    min_payment_cents        bigint check (min_payment_cents is null or min_payment_cents > 0),
    min_payment_bp           int check (min_payment_bp is null or min_payment_bp between 0 and 10000),
    min_payment_floor_cents  bigint check (min_payment_floor_cents is null or min_payment_floor_cents > 0),
    payment_cents            bigint check (payment_cents is null or payment_cents > 0),
    term_months              int check (term_months is null or term_months > 0),
    payoff_on                date,
    promo_end_on             date,
    post_promo_rate_bp       int check (post_promo_rate_bp is null or post_promo_rate_bp between 0 and 10000)
);

create table promotions (
    id                 bigserial primary key,
    account_id         bigint not null references accounts (id) on delete restrict,
    name               text not null check (length(name) between 1 and 60),
    purchase_on        date not null,
    end_on             date not null,
    payment_cents      bigint not null check (payment_cents > 0),
    post_promo_rate_bp int not null check (post_promo_rate_bp between 0 and 10000),
    created_at         timestamptz not null default now(),
    unique (account_id, id)
);
create index promotions_account_id_idx on promotions (account_id);

create table planned_payments (
    account_id   bigint not null references accounts (id) on delete restrict,
    due_on       date not null,
    amount_cents bigint not null check (amount_cents > 0),
    primary key (account_id, due_on)
);

create table confirmed_balances (
    id            bigserial primary key,
    account_id    bigint not null references accounts (id) on delete restrict,
    promotion_id  bigint,
    on_day        date not null,
    balance_cents bigint not null,
    confirmed_by  bigint not null references people (id) on delete restrict,
    at            timestamptz not null default now(),
    foreign key (account_id, promotion_id) references promotions (account_id, id) on delete restrict
);
create index confirmed_balances_account_id_on_day_idx on confirmed_balances (account_id, on_day);
create index confirmed_balances_promotion_id_idx on confirmed_balances (promotion_id) where promotion_id is not null;
create index confirmed_balances_confirmed_by_idx on confirmed_balances (confirmed_by);

create table due_handled (
    account_id bigint not null references accounts (id) on delete restrict,
    due_on     date not null,
    by_person  bigint not null references people (id) on delete restrict,
    at         timestamptz not null default now(),
    primary key (account_id, due_on)
);

-- A removed account keeps the link's record: transaction_id becomes null and
-- the snapshot columns stay.
create table bill_links (
    id                bigserial primary key,
    bill_id           bigint not null references bills (id) on delete restrict,
    transaction_id    bigint references transactions (id) on delete set null,
    linked_by         bigint not null references people (id) on delete restrict,
    automatic         bool not null default false,
    snap_posted_on    date not null,
    snap_amount_cents bigint not null,
    snap_description  text not null,
    snap_account_name text not null,
    at                timestamptz not null default now()
);
create unique index bill_links_transaction_id_key on bill_links (transaction_id) where transaction_id is not null;
create index bill_links_bill_id_idx on bill_links (bill_id);
create index bill_links_linked_by_idx on bill_links (linked_by);

create table payment_links (
    id                bigserial primary key,
    transaction_id    bigint references transactions (id) on delete set null,
    target_account_id bigint not null references accounts (id) on delete restrict,
    linked_by         bigint not null references people (id) on delete restrict,
    automatic         bool not null default false,
    snap_posted_on    date not null,
    snap_amount_cents bigint not null,
    snap_description  text not null,
    snap_account_name text not null,
    at                timestamptz not null default now()
);
create unique index payment_links_transaction_id_key on payment_links (transaction_id) where transaction_id is not null;
create index payment_links_target_account_id_idx on payment_links (target_account_id);
create index payment_links_linked_by_idx on payment_links (linked_by);

create table transfer_pairs (
    out_transaction_id bigint not null unique references transactions (id) on delete cascade,
    in_transaction_id  bigint not null unique references transactions (id) on delete cascade,
    linked_by          bigint not null references people (id) on delete restrict,
    automatic          bool not null default false,
    at                 timestamptz not null default now(),
    check (out_transaction_id <> in_transaction_id)
);
create index transfer_pairs_linked_by_idx on transfer_pairs (linked_by);

create table suggestions (
    id             bigserial primary key,
    transaction_id bigint not null references transactions (id) on delete cascade,
    person_id      bigint not null references people (id) on delete restrict,
    target_kind    text not null check (target_kind in ('bill', 'payment', 'transfer', 'expected')),
    target_id      bigint not null,
    score          int not null,
    state          text not null default 'open' check (state in ('open', 'rejected')),
    at             timestamptz not null default now(),
    unique (transaction_id, person_id, target_kind, target_id)
);
create index suggestions_person_id_state_idx on suggestions (person_id, state);
create index suggestions_transaction_id_idx on suggestions (transaction_id);

create table auto_confirm (
    person_id   bigint not null references people (id) on delete restrict,
    target_kind text not null check (target_kind in ('recurring', 'account')),
    target_id   bigint not null,
    "on"        bool not null default false,
    streak      int not null default 0 check (streak >= 0),
    primary key (person_id, target_kind, target_id)
);

create table account_history (
    id         bigserial primary key,
    account_id bigint not null references accounts (id) on delete restrict,
    actor_id   bigint references people (id) on delete restrict,
    at         timestamptz not null default now(),
    action     text not null,
    before     jsonb,
    after      jsonb
);
create index account_history_account_id_at_idx on account_history (account_id, at);
create index account_history_actor_id_idx on account_history (actor_id) where actor_id is not null;

comment on column account_balances.balance_cents is 'As the bank reports it: negative when owed on a card or loan.';
comment on column account_balances.available_cents is 'As the bank reports it.';
comment on column confirmed_balances.balance_cents is 'As the bank reports it: negative when owed on a card or loan.';
comment on column transactions.amount_cents is 'Keeps the SimpleFIN sign: positive is money into the account.';
comment on column bill_links.snap_amount_cents is 'Keeps the SimpleFIN sign: positive is money into the account.';
comment on column payment_links.snap_amount_cents is 'Keeps the SimpleFIN sign: positive is money into the account.';
comment on column account_details.min_payment_cents is 'Positive.';
comment on column account_details.min_payment_floor_cents is 'Positive.';
comment on column account_details.payment_cents is 'Positive.';
comment on column promotions.payment_cents is 'Positive.';
comment on column planned_payments.amount_cents is 'Positive.';
