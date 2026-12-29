-- +goose Up
-- The other side that a manually added transaction expects is here once that transaction
-- is in a transfer. A one-time one goes, and a repeating one stays as an expected
-- transaction of its own.

delete from suggestions s using transactions e
where s.target_kind = 'expected' and s.target_id = e.id and e.source = 'expected'
  and exists (select 1 from transfer_pairs p where e.other_side_id in (p.out_transaction_id, p.in_transaction_id));
delete from transactions e
where e.source = 'expected' and e.repeat = 'none'
  and exists (select 1 from transfer_pairs p where e.other_side_id in (p.out_transaction_id, p.in_transaction_id));
update transactions e set other_side_id = null
where e.source = 'expected'
  and exists (select 1 from transfer_pairs p where e.other_side_id in (p.out_transaction_id, p.in_transaction_id));
