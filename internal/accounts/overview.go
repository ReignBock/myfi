package accounts

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/financeday"
	"github.com/ReignBock/myfi/internal/money"
)

// usd is the only currency in totals.
const usd = "USD"

// Overview is the overview screen for one person and one view.
//
// Cash is the total of checking and savings balances. Due lists what belongs
// to the current finance day plus everything overdue; without finance days
// it lists each account's next amount due plus everything overdue. LeftAfter
// is Cash minus what is still unpaid on items in Due that are neither covered
// nor handled. Accounts lists every account in the view with its own
// currency. Totals and Due count only US dollar accounts. Hidden accounts are
// left out of all of it, for everyone, their owner too.
type Overview struct {
	Cash           money.Cents
	Due            []Due
	LeftAfter      money.Cents
	Accounts       []Account
	Attention      []Attention
	FinanceDaysSet bool
}

// Overview builds the overview for the actor in view v. Only accounts the
// actor can see appear. The actor's own finance days apply to every account.
func (s *Service) Overview(ctx context.Context, actor money.PersonID, v View) (Overview, error) {
	if v != ViewOurs && v != ViewMine {
		return Overview{}, &ValidationError{Field: "view", Message: "Choose ours or mine."}
	}
	if err := requirePerson(ctx, s.db, actor); err != nil {
		return Overview{}, err
	}
	o := Overview{Due: []Due{}}
	today := s.today()
	err := s.snapshot(ctx, func(tx pgx.Tx) error {
		accts, err := listAccounts(ctx, tx, actor, v, false)
		if err != nil {
			return err
		}
		o.Accounts = accts
		days, err := financeDaysOf(ctx, tx, actor)
		if err != nil {
			return err
		}
		o.FinanceDaysSet = len(days) > 0
		current, _ := financeday.Current(today, days)
		for _, a := range accts {
			if a.Currency != usd {
				continue
			}
			if a.Kind == KindChecking || a.Kind == KindSavings {
				o.Cash += a.Balance
				continue
			}
			da, err := s.readDueAccount(ctx, tx, a.ID)
			if err != nil {
				return err
			}
			items, err := dueItems(ctx, tx, da, days, today)
			if err != nil {
				return err
			}
			for _, d := range items {
				listed := d.Overdue
				if o.FinanceDaysSet {
					listed = listed || d.FinanceDay.Equal(current)
				} else {
					// The next amount due is the only one on or after today.
					listed = listed || !d.DueOn.Before(today)
				}
				if listed {
					o.Due = append(o.Due, d)
				}
			}
		}
		return nil
	})
	if err != nil {
		return Overview{}, err
	}
	slices.SortStableFunc(o.Due, func(a, b Due) int {
		if a.Overdue != b.Overdue {
			if a.Overdue {
				return -1
			}
			return 1
		}
		if c := a.DueOn.Compare(b.DueOn); c != 0 {
			return c
		}
		if c := strings.Compare(strings.ToLower(a.AccountName), strings.ToLower(b.AccountName)); c != 0 {
			return c
		}
		return cmp.Compare(a.AccountID, b.AccountID)
	})
	o.LeftAfter = o.Cash
	for _, d := range o.Due {
		if !d.Covered && !d.Handled {
			o.LeftAfter -= d.Amount - d.Paid
		}
	}
	if o.Attention, err = s.NeedsAttention(ctx, actor); err != nil {
		return Overview{}, err
	}
	return o, nil
}
