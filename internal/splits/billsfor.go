package splits

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// PersonBill is a split bill as one person's finance day reads it, with every
// person's share of its amount: the actual amount, else the expected one.
// Shares are ordered by person ID.
type PersonBill struct {
	Bill
	Shares []money.Share
}

// BillsFor returns the bills of the groups person is a member of, dated from
// from to to, both included, that person pays or has a portion in. Deleted
// bills are left out. An active recurring bill adds the bills it has not
// made yet for the months in range: they have ID 0, the recurring bill's
// expected amount, payer and due date, and its type's percentages; one whose
// percentages do not fit the members is left out, as the generator leaves
// it. Bills are ordered by date, then by ID with the not-yet-made last.
func (s *Service) BillsFor(ctx context.Context, person money.PersonID, from, to time.Time) ([]PersonBill, error) {
	var out []PersonBill
	err := s.snapshot(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select b.id, b.group_id from bills b
			join group_members m on m.group_id = b.group_id and m.person_id = $1
			where b.deleted_at is null and b.bill_date between $2 and $3
			  and (b.payer_id = $1 or exists (select 1 from bill_portions p where p.bill_id = b.id and p.person_id = $1))
			order by b.id`, int64(person), from, to)
		if err != nil {
			return fmt.Errorf("list bills: %w", err)
		}
		type key struct{ id, group int64 }
		keys, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (key, error) {
			var k key
			err := r.Scan(&k.id, &k.group)
			return k, err
		})
		if err != nil {
			return fmt.Errorf("list bills: %w", err)
		}
		for _, k := range keys {
			b, err := s.loadBillIn(ctx, tx, k.group, k.id)
			if err != nil {
				return err
			}
			if out, err = appendPersonBill(out, b); err != nil {
				return err
			}
		}
		future, err := s.unmadeBills(ctx, tx, person, from, to)
		if err != nil {
			return err
		}
		for _, b := range future {
			if out, err = appendPersonBill(out, b); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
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
func appendPersonBill(out []PersonBill, b Bill) ([]PersonBill, error) {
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
	return append(out, PersonBill{Bill: b, Shares: shares}), nil
}

// unmadeBills returns the bills the active recurring bills of person's groups
// have not made yet, for months whose due date falls from from to to, that
// person pays or has a portion in. A month that ever had a bill, even one
// deleted since, gets none, as in the generator.
func (s *Service) unmadeBills(ctx context.Context, tx pgx.Tx, person money.PersonID, from, to time.Time) ([]Bill, error) {
	rows, err := tx.Query(ctx, recurringSelect+` where stopped_at is null
		and group_id in (select group_id from group_members where person_id = $1) order by id`, int64(person))
	if err != nil {
		return nil, fmt.Errorf("list recurring bills: %w", err)
	}
	active, err := pgx.CollectRows(rows, scanRecurring)
	if err != nil {
		return nil, fmt.Errorf("list recurring bills: %w", err)
	}
	var out []Bill
	for _, r := range active {
		rows, err := tx.Query(ctx, `select period from bills where recurring_bill_id = $1`, r.ID)
		if err != nil {
			return nil, fmt.Errorf("load periods: %w", err)
		}
		periods, err := pgx.CollectRows(rows, pgx.RowTo[time.Time])
		if err != nil {
			return nil, fmt.Errorf("load periods: %w", err)
		}
		have := make(map[months.Month]bool, len(periods))
		for _, p := range periods {
			have[months.Of(p)] = true
		}
		var missing []months.Month
		for m := months.Of(from); !months.Of(to).Before(m); m = m.Next() {
			if m.Before(r.StartMonth) || have[m] {
				continue
			}
			if due := months.DueDate(m, r.DayOfMonth); !due.Before(from) && !due.After(to) {
				missing = append(missing, m)
			}
		}
		if len(missing) == 0 {
			continue
		}
		bt, err := loadBillTypeIn(ctx, tx, r.GroupID, r.BillTypeID)
		if err != nil {
			return nil, err
		}
		portions, err := memberPortions(ctx, tx, r.GroupID, bt.Portions)
		if err != nil {
			return nil, err
		}
		if err := checkPortions(ctx, tx, r.GroupID, portions); err != nil {
			var ve *ValidationError
			if errors.As(err, &ve) {
				continue
			}
			return nil, err
		}
		if r.Payer != person && !slices.ContainsFunc(portions, func(p money.Portion) bool { return p.Person == person }) {
			continue
		}
		settled, err := settledMonths(ctx, tx, r.GroupID)
		if err != nil {
			return nil, err
		}
		for _, m := range missing {
			due := months.DueDate(m, r.DayOfMonth)
			expected, id := r.Expected, r.ID
			out = append(out, Bill{GroupID: r.GroupID, BillTypeID: r.BillTypeID, BillTypeName: bt.Name, Payee: r.Payee,
				Payer: r.Payer, Date: due, Month: months.Assign(months.Of(due), settled), Expected: &expected,
				RecurringBillID: &id, Portions: portions})
		}
	}
	return out, nil
}
