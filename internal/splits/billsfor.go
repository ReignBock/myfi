package splits

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// PersonBill is a split bill as one person's finance day reads it, with every
// person's share of its amount: the actual amount, else the expected one.
// Shares are ordered by person ID.
type PersonBill struct {
	Entry
	Shares []money.Share
}

// BillsFor returns the bills of the groups person is a member of, dated from
// from to to, both included, that person pays or has a portion in, plus those
// dated before from that have no actual amount yet: they still wait to be paid.
// Deleted bills are left out. An active bill the group splits adds the ones it
// has not made yet for its due dates in range: they have ID 0, the due date's
// expected amount, and the split's payer and percentages; one whose percentages
// do not fit the members is left out, as MakeEntries leaves it.
// Bills are ordered by date, then by ID with the not-yet-made last.
func (s *Service) BillsFor(ctx context.Context, person money.PersonID, from, to time.Time) ([]PersonBill, error) {
	var out []PersonBill
	err := s.snapshot(ctx, func(tx pgx.Tx) (err error) {
		out, err = s.billsFor(ctx, tx, person, from, to)
		return err
	})
	return out, err
}

func (s *Service) billsFor(ctx context.Context, tx pgx.Tx, person money.PersonID, from, to time.Time) ([]PersonBill, error) {
	return s.personBills(ctx, tx, from, to,
		`select b.id, b.group_id from split_entries b
			join group_members m on m.group_id = b.group_id and m.person_id = $3
			where b.deleted_at is null and (b.bill_date between $1 and $2 or (b.bill_date < $1 and b.actual_cents is null))
			  and (b.payer_id = $3 or exists (select 1 from split_entry_portions p where p.entry_id = b.id and p.person_id = $3))
			order by b.id`, int64(person),
		func(ctx context.Context, tx pgx.Tx) ([]splitBill, error) {
			return s.splitBills(ctx, tx, `sp.group_id in (select group_id from group_members where person_id = $1)`, int64(person))
		},
		func(sp Split, portions []money.Portion) bool {
			return sp.Payer == person || slices.ContainsFunc(portions, func(p money.Portion) bool { return p.Person == person })
		})
}

// EntriesOfBills returns the split bills that are due dates of the given bills, by
// the same rules as BillsFor but whoever pays or has a portion in them. A finance day
// uses it for bills paid from an account the viewer sees in a group the viewer
// is not in; it shows them without names.
func (s *Service) EntriesOfBills(ctx context.Context, billIDs []int64, from, to time.Time) ([]PersonBill, error) {
	var out []PersonBill
	err := s.snapshot(ctx, func(tx pgx.Tx) (err error) {
		out, err = s.EntriesOfBillsIn(ctx, tx, billIDs, from, to)
		return err
	})
	return out, err
}

// EntriesOfBillsIn is EntriesOfBills inside tx.
func (s *Service) EntriesOfBillsIn(ctx context.Context, tx pgx.Tx, billIDs []int64, from, to time.Time) ([]PersonBill, error) {
	if len(billIDs) == 0 {
		return []PersonBill{}, nil
	}
	return s.personBills(ctx, tx, from, to,
		`select b.id, b.group_id from split_entries b
			where b.deleted_at is null and (b.bill_date between $1 and $2 or (b.bill_date < $1 and b.actual_cents is null))
			  and b.bill_due_id in (select id from bill_dues where bill_id = any($3))
			order by b.id`, billIDs,
		func(ctx context.Context, tx pgx.Tx) ([]splitBill, error) {
			return s.splitBills(ctx, tx, `b.id = any($1)`, billIDs)
		},
		func(Split, []money.Portion) bool { return true })
}

// personBills reads the bills billSQL lists (its arguments: from, to and
// arg) and the ones the bills from active have not made yet whose split and
// percentages keep accepts, in the order BillsFor gives.
func (s *Service) personBills(ctx context.Context, tx pgx.Tx, from, to time.Time, billSQL string, arg any,
	active func(context.Context, pgx.Tx) ([]splitBill, error), keep func(Split, []money.Portion) bool) ([]PersonBill, error) {
	rows, err := tx.Query(ctx, billSQL, from, to, arg)
	if err != nil {
		return nil, fmt.Errorf("list bills: %w", err)
	}
	type key struct{ id, group int64 }
	keys, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (key, error) {
		var k key
		err := r.Scan(&k.id, &k.group)
		return k, err
	})
	if err != nil {
		return nil, fmt.Errorf("list bills: %w", err)
	}
	out := []PersonBill{}
	for _, k := range keys {
		b, err := s.loadEntryIn(ctx, tx, k.group, k.id)
		if err != nil {
			return nil, err
		}
		if out, err = appendPersonBill(out, b); err != nil {
			return nil, err
		}
	}
	split, err := active(ctx, tx)
	if err != nil {
		return nil, err
	}
	future, err := s.unmadeBills(ctx, tx, split, keep, from, to)
	if err != nil {
		return nil, err
	}
	for _, b := range future {
		if out, err = appendPersonBill(out, b); err != nil {
			return nil, err
		}
	}
	slices.SortStableFunc(out, func(a, b PersonBill) int {
		if c := a.Date.Compare(b.Date); c != 0 {
			return c
		}
		if (a.ID == 0) != (b.ID == 0) {
			if a.ID == 0 {
				return 1
			}
			return -1
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out, nil
}

// appendPersonBill appends b with its shares.
func appendPersonBill(out []PersonBill, b Entry) ([]PersonBill, error) {
	amount := b.Actual
	if amount == nil {
		amount = b.Expected
	}
	var shares []money.Share
	if amount != nil {
		var err error
		if shares, err = money.Split(*amount, b.Portions); err != nil {
			return nil, fmt.Errorf("split bill %d: %w", b.ID, err)
		}
	}
	return append(out, PersonBill{Entry: b, Shares: shares}), nil
}

// unmadeBills returns the entries the split bills have not made yet, for due
// dates from from to to, keeping those whose split and percentages keep
// accepts. Each is the entry MakeEntries will make for its due date.
func (s *Service) unmadeBills(ctx context.Context, tx pgx.Tx, split []splitBill, keep func(Split, []money.Portion) bool,
	from, to time.Time) ([]Entry, error) {
	var out []Entry
	for _, x := range split {
		dues, err := s.dueWithoutEntry(ctx, tx, x, from, to)
		if err != nil {
			return nil, err
		}
		if len(dues) == 0 {
			continue
		}
		portions, ok, err := fittingPortions(ctx, tx, x.split)
		if err != nil {
			return nil, err
		}
		if !ok || !keep(x.split, portions) {
			continue
		}
		bt, err := s.loadBillTypeIn(ctx, tx, x.split.GroupID, x.split.BillTypeID)
		if err != nil {
			return nil, err
		}
		settled, err := settledMonths(ctx, tx, x.split.GroupID)
		if err != nil {
			return nil, err
		}
		for _, d := range dues {
			b := Entry{GroupID: x.split.GroupID, BillTypeID: bt.ID, BillTypeName: bt.Name, Payee: x.bill.Name, Comment: d.Comment,
				Payer: x.split.Payer, Date: d.On, Month: months.Assign(months.Of(d.On), settled), Expected: d.Expected, Actual: d.Actual,
				BillID: &x.bill.ID, ScheduledOn: &d.ScheduledOn, Portions: portions}
			if d.ID != 0 {
				b.DueID = &d.ID
			}
			if d.Closed && d.Actual == nil {
				b.Actual = d.Expected
			}
			out = append(out, b)
		}
	}
	return out, nil
}

// dueWithoutEntry returns the due dates from from to to that the split covers,
// that have an amount and that never had an entry.
func (s *Service) dueWithoutEntry(ctx context.Context, tx pgx.Tx, x splitBill, from, to time.Time) ([]bills.Due, error) {
	var dues []bills.Due
	var err error
	if x.bill.AccountID == nil {
		dues, err = bills.Dues(ctx, tx, x.bill, s.today(), from, to)
	} else if s.accounts != nil {
		dues, err = s.accounts.SplitDues(ctx, tx, x.bill, x.split, to)
		dues = slices.DeleteFunc(dues, func(d bills.Due) bool { return d.On.Before(from) || d.On.After(to) })
	}
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `select e.bill_due_id from split_entries e join bill_dues d on d.id = e.bill_due_id where d.bill_id = $1`, x.bill.ID)
	if err != nil {
		return nil, fmt.Errorf("list entries of bill %d: %w", x.bill.ID, err)
	}
	made, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("list entries of bill %d: %w", x.bill.ID, err)
	}
	return slices.DeleteFunc(dues, func(d bills.Due) bool {
		return !x.split.Covers(d) || d.Expected == nil && d.Actual == nil || d.ID != 0 && slices.Contains(made, d.ID)
	}), nil
}
