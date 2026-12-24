-- +goose Up
-- Deposits matched to pay (owner, 2026-12-23). A pay match is a row of
-- expected_matches with pay true: description is the pay's name, expected_on
-- the pay date, expected_cents the pay's amount and repeat none.
alter table expected_matches
    add column pay boolean not null default false,
    add column pay_source_id bigint references pay_sources (id) on delete set null,
    add constraint expected_matches_pay_check check (
        (pay or pay_source_id is null)
        and (not pay or (expected_id is null and repeat = 'none' and expected_cents > 0)));
create unique index expected_matches_pay_date_idx on expected_matches (pay_source_id, expected_on) where pay_source_id is not null;
comment on column expected_matches.pay is 'True for a deposit matched to a pay date, not to an expected transaction.';
comment on column expected_matches.pay_source_id is 'The pay the deposit is. Null for other matches, or when the pay was removed since.';

-- Pay dates a person said are not coming.
create table pay_missed (
    pay_source_id bigint not null references pay_sources (id) on delete cascade,
    pay_on        date not null,
    person_id     bigint not null references people (id) on delete restrict,
    at            timestamptz not null default now(),
    primary key (pay_source_id, pay_on)
);
create index pay_missed_person_id_idx on pay_missed (person_id);

-- Late pay is asked about from this day on, so pay that started long ago
-- does not ask about dates from before myFi matched deposits.
alter table pay_sources add column ask_from date not null default (current_date - 7);
comment on column pay_sources.ask_from is 'The first pay date myFi asks about when no deposit arrives: 7 days before the pay was added.';

alter table suggestions drop constraint suggestions_target_kind_check;
alter table suggestions add constraint suggestions_target_kind_check
    check (target_kind in ('bill', 'payment', 'transfer', 'expected', 'pay'));
