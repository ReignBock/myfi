-- +goose Up
-- A bill that loses its account stays in the currency it was in.

alter table bills add column currency text;

comment on column bills.currency is 'The currency of a bill that lost an account in another currency than US dollars and has none since. Null: the currency of its account, or US dollars.';
comment on column bill_dues.currency is 'The currency of a paid due date with no split entry, when the bill has another since. Null: the bill''s.';
