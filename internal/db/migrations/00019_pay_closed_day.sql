-- +goose Up
-- What pay does when its date is a weekend or a bank holiday.
alter table pay_sources
    add column closed_day text not null default 'before' check (closed_day in ('before', 'after', 'keep'));
comment on column pay_sources.closed_day is 'Pay due on a weekend or a Federal Reserve holiday comes the business day before or after, or keeps its date.';
