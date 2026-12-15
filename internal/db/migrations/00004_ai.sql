-- +goose Up
-- Per-person AI switches. ai_access lets the person's AI client read; ai_changes
-- lets it also make changes. Both start off.
alter table people
    add column ai_access  boolean not null default false,
    add column ai_changes boolean not null default false;

-- A history row made through the AI endpoint carries the mark.
alter table history add column via_ai boolean not null default false;
alter table account_history add column via_ai boolean not null default false;

-- Changes to a person: the AI switches, and whatever else a later feature adds.
create table person_history (
    id        bigserial primary key,
    person_id bigint not null references people on delete restrict,
    actor_id  bigint references people on delete restrict,
    via_ai    boolean not null default false,
    at        timestamptz not null default now(),
    action    text not null,
    before    jsonb,
    after     jsonb
);
create index person_history_person_idx on person_history (person_id, id desc);
