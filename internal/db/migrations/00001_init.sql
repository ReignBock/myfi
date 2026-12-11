-- +goose Up
-- Phase-1 schema: people, sessions, administrator log, and bill splitting.
-- Amounts are integer cents. Percentages are basis points (10000 = 100%).
-- Columns named month, period, and start_month hold the first day of a month.

create table people (
    id                bigserial primary key,
    sub               text not null unique,
    display_name      text not null,
    picture_url       text,
    groups            text[] not null default '{}',
    created_at        timestamptz not null default now(),
    last_sign_in_at   timestamptz,
    access_removed_at timestamptz
);

create table sessions (
    id_hash      bytea primary key,
    kind         text not null check (kind in ('person', 'admin')),
    person_id    bigint references people (id) on delete cascade,
    admin_sub    text,
    admin_name   text,
    created_at   timestamptz not null default now(),
    last_seen_at timestamptz not null default now(),
    expires_at   timestamptz not null,
    check (
        (kind = 'person' and person_id is not null and admin_sub is null)
        or (kind = 'admin' and admin_sub is not null and person_id is null)
    )
);
create index sessions_person_id_idx on sessions (person_id) where person_id is not null;
create index sessions_expires_at_idx on sessions (expires_at);

create table admin_log (
    id               bigserial primary key,
    at               timestamptz not null default now(),
    admin_sub        text not null,
    admin_name       text not null,
    action           text not null,
    target_person_id bigint references people (id) on delete set null,
    detail           jsonb
);

create table split_groups (
    id         bigserial primary key,
    name       text not null check (length(name) between 1 and 60),
    created_at timestamptz not null default now()
);

create table group_members (
    group_id  bigint not null references split_groups (id) on delete restrict,
    person_id bigint not null references people (id) on delete restrict,
    added_at  timestamptz not null default now(),
    primary key (group_id, person_id)
);
create index group_members_person_id_idx on group_members (person_id);

create table bill_types (
    id          bigserial primary key,
    group_id    bigint not null references split_groups (id) on delete restrict,
    name        text not null,
    archived_at timestamptz,
    unique (group_id, name),
    unique (group_id, id)
);

create table bill_type_portions (
    bill_type_id bigint not null references bill_types (id) on delete cascade,
    person_id    bigint not null references people (id) on delete restrict,
    bp           int not null check (bp between 0 and 10000),
    primary key (bill_type_id, person_id)
);

create table recurring_bills (
    id             bigserial primary key,
    group_id       bigint not null references split_groups (id) on delete restrict,
    bill_type_id   bigint not null,
    payee          text not null,
    payer_id       bigint not null references people (id) on delete restrict,
    expected_cents bigint not null check (expected_cents between 1 and 99999999999),
    day_of_month   int not null check (day_of_month between 1 and 31),
    start_month    date not null check (extract(day from start_month) = 1),
    stopped_at     timestamptz,
    unique (group_id, id),
    foreign key (group_id, bill_type_id) references bill_types (group_id, id) on delete restrict
);
create index recurring_bills_group_id_idx on recurring_bills (group_id);

create table bills (
    id                bigserial primary key,
    group_id          bigint not null references split_groups (id) on delete restrict,
    bill_type_id      bigint not null,
    payee             text not null,
    payer_id          bigint not null references people (id) on delete restrict,
    bill_date         date not null,
    month             date not null check (extract(day from month) = 1),
    expected_cents    bigint check (expected_cents is null or expected_cents between 1 and 99999999999),
    actual_cents      bigint check (actual_cents is null or actual_cents between 1 and 99999999999),
    comment           text not null default '',
    recurring_bill_id bigint,
    period            date check (period is null or extract(day from period) = 1),
    created_at        timestamptz not null default now(),
    revision          bigint not null default 0,
    updated_at        timestamptz not null default now(),
    deleted_at        timestamptz,
    unique (recurring_bill_id, period),
    foreign key (group_id, bill_type_id) references bill_types (group_id, id) on delete restrict,
    foreign key (group_id, recurring_bill_id) references recurring_bills (group_id, id) on delete restrict,
    check ((recurring_bill_id is null) = (period is null)),
    check (month >= date_trunc('month', bill_date)::date),
    check (expected_cents is not null or actual_cents is not null)
);
create index bills_group_month_idx on bills (group_id, month) where deleted_at is null;

create table bill_portions (
    bill_id   bigint not null references bills (id) on delete cascade,
    person_id bigint not null references people (id) on delete restrict,
    bp        int not null check (bp between 0 and 10000),
    primary key (bill_id, person_id)
);

create table settled_months (
    group_id   bigint not null references split_groups (id) on delete restrict,
    month      date not null check (extract(day from month) = 1),
    settled_at timestamptz not null,
    settled_by bigint not null references people (id) on delete restrict,
    transfers  jsonb not null,
    primary key (group_id, month)
);

create table history (
    id       bigserial primary key,
    group_id bigint not null references split_groups (id) on delete restrict,
    actor_id bigint references people (id) on delete restrict,
    at       timestamptz not null default now(),
    kind     text not null,
    bill_id  bigint references bills (id) on delete restrict,
    month    date check (month is null or extract(day from month) = 1),
    before   jsonb,
    after    jsonb
);
create index history_group_id_idx on history (group_id, id desc);
