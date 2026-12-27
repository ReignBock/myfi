-- +goose Up

-- A shared bill's row is a split entry: one amount that a group's members
-- split.
alter table bills rename to split_entries;
alter table bill_portions rename to split_entry_portions;
alter table split_entry_portions rename column bill_id to entry_id;
alter table bill_links rename column bill_id to entry_id;
alter table history rename column bill_id to entry_id;

-- Renaming a table or column keeps the names PostgreSQL made from the old one.
alter sequence bills_id_seq rename to split_entries_id_seq;

alter table split_entries rename constraint bills_pkey to split_entries_pkey;
alter table split_entries rename constraint bills_recurring_bill_id_period_key to split_entries_recurring_bill_id_period_key;
alter table split_entries rename constraint bills_group_id_fkey to split_entries_group_id_fkey;
alter table split_entries rename constraint bills_group_id_bill_type_id_fkey to split_entries_group_id_bill_type_id_fkey;
alter table split_entries rename constraint bills_group_id_recurring_bill_id_fkey to split_entries_group_id_recurring_bill_id_fkey;
alter table split_entries rename constraint bills_payer_id_fkey to split_entries_payer_id_fkey;
alter table split_entries rename constraint bills_month_check to split_entries_month_check;
alter table split_entries rename constraint bills_period_check to split_entries_period_check;
alter table split_entries rename constraint bills_expected_cents_check to split_entries_expected_cents_check;
alter table split_entries rename constraint bills_actual_cents_check to split_entries_actual_cents_check;
alter table split_entries rename constraint bills_check to split_entries_check;
alter table split_entries rename constraint bills_check1 to split_entries_check1;
alter table split_entries rename constraint bills_check2 to split_entries_check2;
alter index bills_group_month_idx rename to split_entries_group_month_idx;

alter table split_entry_portions rename constraint bill_portions_pkey to split_entry_portions_pkey;
alter table split_entry_portions rename constraint bill_portions_bill_id_fkey to split_entry_portions_entry_id_fkey;
alter table split_entry_portions rename constraint bill_portions_person_id_fkey to split_entry_portions_person_id_fkey;
alter table split_entry_portions rename constraint bill_portions_bp_check to split_entry_portions_bp_check;

alter table bill_links rename constraint bill_links_bill_id_fkey to bill_links_entry_id_fkey;
alter index bill_links_bill_id_idx rename to bill_links_entry_id_idx;

alter table history rename constraint history_bill_id_fkey to history_entry_id_fkey;
