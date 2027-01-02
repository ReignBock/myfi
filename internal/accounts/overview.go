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
// is Cash minus what is still unpaid on items in Due, minus what a payment typed for a later
// day pays of them, and minus what is left of Deposits. LeftAfterPredicted is true when a predicted
// amount is part of that. Deposits lists the actor's own savings deposits from
// an account in the view, by the name of the savings account.
// CriticalDebt and LongTermDebt list what the cards, loans and 0% promotions
// owe, as debtGroups splits them.
// Handled items are not listed. Accounts lists every account in the view,
// each with its own currency. Totals and Due count only US dollar accounts.
// Hidden accounts are left out of all of it, for everyone, their owner too.
type Overview struct {
	Cash               money.Cents
	Due                []Due
	Deposits           []DepositStep
	LeftAfter          money.Cents
	LeftAfterPredicted bool
	CriticalDebt       DebtGroup
	LongTermDebt       DebtGroup
	Accounts           []Account
	Attention          AttentionList
	FinanceDaysSet     bool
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
	o := Overview{Due: []Due{}, Deposits: []DepositStep{}}
	today := s.today()
	err := s.snapshot(ctx, func(tx pgx.Tx) error {
		accts, err := listAccounts(ctx, tx, actor, v, false, today)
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
		if o.CriticalDebt, o.LongTermDebt, err = s.debtGroups(ctx, tx, accts, days, today); err != nil {
			return err
		}
		deposits, err := depositsOf(ctx, tx, actor, today)
		if err != nil {
			return err
		}
		for _, d := range deposits {
			if slices.ContainsFunc(accts, func(a Account) bool { return a.ID == d.FromAccountID }) {
				o.Deposits = append(o.Deposits, d.step())
			}
		}
		for _, a := range accts {
			if a.Currency != usd {
				continue
			}
			if a.Kind == KindChecking || a.Kind == KindSavings {
				o.Cash += a.Balance
				continue
			}
			det, err := readDetails(ctx, tx, a.ID)
			if err != nil {
				return err
			}
			items, links, _, err := countedDues(ctx, tx, dueAccountOf(a, s.loc), det, days, today, current)
			if err != nil {
				return err
			}
			for _, d := range listedDues(items) {
				if d.Handled {
					continue
				}
				listed := d.Overdue
				if o.FinanceDaysSet {
					listed = listed || d.FinanceDay.Equal(current)
				} else {
					// The next amount due is the only one on or after today.
					listed = listed || !d.DueOn.Before(today)
				}
				if listed {
					o.Due = append(o.Due, d)
					if left := d.left() + d.typedAhead(links, today); left > 0 {
						o.LeftAfter -= left
						o.LeftAfterPredicted = o.LeftAfterPredicted || d.Predicted
					}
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
	o.LeftAfter += o.Cash
	for _, d := range o.Deposits {
		o.LeftAfter -= d.Left
	}
	if o.Attention, err = s.NeedsAttention(ctx, actor); err != nil {
		return Overview{}, err
	}
	return o, nil
}
