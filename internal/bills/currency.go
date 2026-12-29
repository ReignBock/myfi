package bills

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// An amount and its currency are one value. The currency of a bill is that of its
// account, or US dollars while a group splits it, and an unpaid due date is in its
// bill's, so a change of either would leave the amounts as they are under another
// sign. Save, SaveDue and Revalue make such a change, and all three go through revalue.
// Two changes do without it. A new split is refused unless the bill is in US dollars
// already. A bank that corrects the currency of an account corrects that of all its
// amounts, and the numbers stay.

// CurrencySQL is the currency of the amounts of bill b: that of the account it is the
// payment of, US dollars while a group splits it, that of the account it is paid from,
// or without an account the one it had last.
const CurrencySQL = `(case
	when b.account_id is not null then (select a.currency from accounts a where a.id = b.account_id)
	when exists (select 1 from bill_splits r where r.bill_id = b.id and r.ended_on is null) then 'USD'
	when b.paid_from_account_id is not null then (select a.currency from accounts a where a.id = b.paid_from_account_id)
	else coalesce(b.currency, 'USD') end)`

// Revalue runs a change after which locked bills or their due dates may be in another
// currency, when nobody entered an amount in it: a split entry or a split that ends,
// or an account that goes. A bill stays in the currency it was in, and lets go of an
// account in another. The due dates follow the rules of revalue.
func Revalue(ctx context.Context, tx pgx.Tx, billIDs []int64, change func() error) error {
	return revalue(ctx, tx, billIDs, false, change)
}

// revalue runs a change to locked bills and gives each due date that is in another
// currency after it an amount in that currency. A paid one keeps its currency and its
// amounts. Any other takes the expected amount of its bill. saved says that the change
// stored the bill's own amount in its new currency.
func revalue(ctx context.Context, tx pgx.Tx, billIDs []int64, saved bool, change func() error) error {
	was, err := currencies(ctx, tx, billIDs)
	if err != nil {
		return err
	}
	if err := change(); err != nil || len(was.bills) == 0 {
		return err
	}
	if _, err := tx.Exec(ctx, `update bill_dues d set currency = null where d.bill_id = any($1) and d.currency is not null and `+unpaid, billIDs); err != nil {
		return fmt.Errorf("clear the currency of unpaid due dates: %w", err)
	}
	is, err := currencies(ctx, tx, billIDs)
	if err != nil {
		return err
	}
	if !saved {
		moved := false
		for id, currency := range is.bills {
			if currency == was.bills[id] {
				continue
			}
			if _, err := tx.Exec(ctx, `update bills set paid_from_account_id = null, currency = nullif($2, 'USD') where id = $1`, id, was.bills[id]); err != nil {
				return fmt.Errorf("keep the currency of bill %d: %w", id, err)
			}
			moved = true
		}
		if moved {
			if is, err = currencies(ctx, tx, billIDs); err != nil {
				return err
			}
		}
	}
	for id, d := range is.dues {
		before, ok := was.dues[id]
		if !ok {
			before.currency = was.bills[d.bill] // the change made it
		}
		if d.currency == before.currency {
			continue
		}
		if _, err := tx.Exec(ctx, `update bill_dues d set currency = case when $2 then $3 end,
				expected_cents = case when $2 then d.expected_cents else b.expected_cents end
			from bills b where d.id = $1 and b.id = d.bill_id`, id, d.paid, before.currency); err != nil {
			return fmt.Errorf("keep the amount of due date %d with its currency: %w", id, err)
		}
	}
	return nil
}

// valued is the currency of bills and of their due dates, by ID.
type valued struct {
	bills map[int64]string
	dues  map[int64]valuedDue
}

type valuedDue struct {
	bill     int64
	currency string
	paid     bool
}

// currencies reads the currencies of bills that a person entered. The payment of an
// account is in that account's, whatever changes.
func currencies(ctx context.Context, tx pgx.Tx, billIDs []int64) (valued, error) {
	v := valued{bills: map[int64]string{}, dues: map[int64]valuedDue{}}
	rows, err := tx.Query(ctx, `select x.id, x.currency, coalesce(d.id, 0),
			case when exists (select 1 from split_entries e where e.bill_due_id = d.id and e.deleted_at is null) then 'USD' else coalesce(d.currency, x.currency) end,
			d.id is not null and not (`+unpaid+`)
		from (select b.id, `+CurrencySQL+` as currency from bills b where b.id = any($1) and b.account_id is null) x
		left join bill_dues d on d.bill_id = x.id`, billIDs)
	if err != nil {
		return v, fmt.Errorf("read the currencies of bills: %w", err)
	}
	var bill, due int64
	var ofBill, ofDue string
	var paid bool
	if _, err := pgx.ForEachRow(rows, []any{&bill, &ofBill, &due, &ofDue, &paid}, func() error {
		v.bills[bill] = ofBill
		if due != 0 {
			v.dues[due] = valuedDue{bill, ofDue, paid}
		}
		return nil
	}); err != nil {
		return v, fmt.Errorf("read the currencies of bills: %w", err)
	}
	return v, nil
}
