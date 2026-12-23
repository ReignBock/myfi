-- +goose Up
-- A 0% promotion's payment may be $0: some lenders allow no payment until
-- the end. A loan's payment stays more than $0 (checked by the service).
-- myFi always estimates back-interest, so the lender's figure is gone.
alter table promotions drop constraint promotions_payment_cents_check;
alter table promotions add constraint promotions_payment_cents_check check (payment_cents >= 0);
alter table account_details drop constraint account_details_payment_cents_check;
alter table account_details add constraint account_details_payment_cents_check
    check (payment_cents is null or payment_cents >= 0);

alter table promotions drop column lender_back_interest_cents;
alter table account_details drop column lender_back_interest_cents;

comment on column promotions.payment_cents is 'The payment each due date. 0 or more.';
