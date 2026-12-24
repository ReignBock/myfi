-- +goose Up
-- How a card is paid: its full balance by each due date, its full balance on
-- every finance day, or a set amount (payment_cents) each due date.
alter table account_details add column card_payment text
    check (card_payment in ('due_date', 'finance_day', 'amount'));

comment on column account_details.card_payment is 'How a card is paid. Null reads as due_date; null for other kinds.';
