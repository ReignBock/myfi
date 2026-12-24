-- +goose Up
-- A loan's type. Only a mortgage offers escrow on its screen; escrow already
-- set on any loan still counts in its payments.
alter table account_details
    add column loan_type text check (loan_type in ('mortgage', 'auto', 'student', 'personal', 'other'));

comment on column account_details.loan_type is 'Loans only: mortgage, auto, student, personal or other. Null until chosen.';

-- A loan that already has escrow is a mortgage.
update account_details set loan_type = 'mortgage'
    where account_id in (select account_id from loan_escrow);
