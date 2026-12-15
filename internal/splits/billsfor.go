package splits

import (
	"cmp"
	"context"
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
// from to to, both included, that person pays or has a portion in, plus
// those dated before from that have no actual amount yet: they still wait to
// be paid (ruling R11). Deleted bills are left out. An active recurring bill
// adds the bills it has not made yet for the months in range: they have ID
// 0, the recurring bill's expected amount, payer and due date, and its
// type's percentages; one whose percentages do not fit the members is left
// out, as the generator leaves it. Bills are ordered by date, then by ID
// with the not-yet-made last.
func (s *Service) BillsFor(ctx context.Context, person money.PersonID, from, to time.Time) ([]PersonBill, error) {
	return s.personBills(ctx, from, to,
		`select b.id, b.group_id from bills b
			join group_members m on m.group_id = b.group_id and m.person_id = $3
			where b.deleted_at is null and (b.bill_date between $1 and $2 or (b.bill_date < $1 and b.actual_cents is null))
			  and (b.payer_id = $3 or exists (select 1 from bill_portions p where p.bill_id = b.id and p.person_id = $3))
			order by b.id`, int64(person),
		func(ctx context.Context, tx pgx.Tx) ([]RecurringBill, error) {
			return activeRecurring(ctx, tx, `group_id in (select group_id from group_members where person_id = $1)`, int64(person))
		},
		func(r RecurringBill, portions []money.Portion) bool {
			return r.Payer == person || slices.ContainsFunc(portions, func(p money.Portion) bool { return p.Person == person })
		})
}

// BillsOfRecurring returns the bills of the given recurring bills, by the
// same rules as BillsFor but whoever pays or has a portion in them. A finance
// day uses it for bills paid from an account the viewer sees in a group the
// viewer is not in; it shows them without names (ruling R12).
func (s *Service) BillsOfRecurring(ctx context.Context, recurringIDs []int64, from, to time.Time) ([]PersonBill, error) {
	if len(recurringIDs) == 0 {
		return []PersonBill{}, nil
	}
	return s.personBills(ctx, from, to,
		`select b.id, b.group_id from bills b
			where b.deleted_at is null and (b.bill_date between $1 and $2 or (b.bill_date < $1 and b.actual_cents is null))
			  and b.recurring_bill_id = any($3)
			order by b.id`, recurringIDs,
		func(ctx context.Context, tx pgx.Tx) ([]RecurringBill, error) {
			return activeRecurring(ctx, tx, `id = any($1)`, recurringIDs)
		},
		func(RecurringBill, []money.Portion) bool { return true })
}

// personBills reads the bills billSQL lists (its arguments: from, to and
// arg) and the bills the recurring bills from recurring have not made yet
// whose portions keep says to keep, in the order BillsFor gives.
func (s *Service) personBills(ctx context.Context, from, to time.Time, billSQL string, arg any,
	recurring func(context.Context, pgx.Tx) ([]RecurringBill, error), keep func(RecurringBill, []money.Portion) bool) ([]PersonBill, error) {
	out := []PersonBill{}
	err := s.snapshot(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, billSQL, from, to, arg)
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
		active, err := recurring(ctx, tx)
		if err != nil {
			return err
		}
		future, err := unmadeBills(ctx, tx, active, keep, from, to)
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

// activeRecurring returns the active recurring bills that where selects,
// with arg as its $1.
func activeRecurring(ctx context.Context, tx pgx.Tx, where string, arg any) ([]RecurringBill, error) {
	rows, err := tx.Query(ctx, recurringSelect+` where stopped_at is null and `+where+` order by id`, arg)
	if err != nil {
		return nil, fmt.Errorf("list recurring bills: %w", err)
	}
	active, err := pgx.CollectRows(rows, scanRecurring)
	if err != nil {
		return nil, fmt.Errorf("list recurring bills: %w", err)
	}
	return active, nil
}

// unmadeBills returns the bills the active recurring bills have not made
// yet, for months whose due date falls from from to to, keeping those whose
// portions keep accepts. They follow the generator's rules (unmadeMonths,
// recurringPortions, recurringDates), so each is the bill the generator will
// make for its month.
func unmadeBills(ctx context.Context, tx pgx.Tx, active []RecurringBill, keep func(RecurringBill, []money.Portion) bool,
	from, to time.Time) ([]Bill, error) {
	var out []Bill
	for _, r := range active {
		missing, err := unmadeMonths(ctx, tx, r, months.Of(to))
		if err != nil {
			return nil, err
		}
		missing = slices.DeleteFunc(missing, func(m months.Month) bool {
			due := months.DueDate(m, r.DayOfMonth)
			return due.Before(from) || due.After(to)
		})
		if len(missing) == 0 {
			continue
		}
		bt, portions, ok, err := recurringPortions(ctx, tx, r)
		if err != nil {
			return nil, err
		}
		if !ok || !keep(r, portions) {
			continue
		}
		settled, err := settledMonths(ctx, tx, r.GroupID)
		if err != nil {
			return nil, err
		}
		for _, m := range missing {
			due, month := recurringDates(r, m, settled)
			expected, id := r.Expected, r.ID
			out = append(out, Bill{GroupID: r.GroupID, BillTypeID: r.BillTypeID, BillTypeName: bt.Name, Payee: r.Payee,
				Payer: r.Payer, Date: due, Month: month, Expected: &expected, RecurringBillID: &id, Portions: portions})
		}
	}
	return out, nil
}
