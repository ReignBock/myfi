package accounts

import (
	"context"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/financeday"
	"github.com/ReignBock/myfi/internal/money"
)

// myFi suggests two changes to a savings deposit. A raise is the smallest deposit that
// covers the promotions of the account that a deposit can help. A correction is the
// amount that really went in during each of the last finished periods. A raise stands for its
// account, shown or dismissed: a correction can lower a deposit that is too small already.

// The Attention kinds of the suggestions to change a savings deposit.
const (
	KindAttentionDepositRaise   = "depositRaise"
	KindAttentionDepositCorrect = "depositCorrect"
)

// storedKind is each kind as deposit_dismissals has it.
var storedKind = map[string]string{KindAttentionDepositRaise: "raise", KindAttentionDepositCorrect: "correct"}

// correctPeriods is how many finished periods in a row must have the same amount.
const correctPeriods = 3

// depositRaise is a deposit that covers count promotions of an account. Those it stands for
// are short by short in all now.
type depositRaise struct {
	amount, short money.Cents
	count         int
}

// suggestedOn returns the finance days that a suggestion to the actor goes by, or none when
// the actor gets none: those of the deposit, for its person alone, and without a deposit own,
// those of the actor, who can edit the account. An account that failed has no suggestion.
func (c *CoverageAccount) suggestedOn(actor money.PersonID, own financeday.Days) financeday.Days {
	switch {
	case !c.canEdit || c.failed:
		return nil
	case c.deposit == nil:
		return own
	case c.deposit.Person != actor:
		return nil
	}
	return c.deposit.Days
}

// raiseDeposit sets the raise of the account, from what the walk counted, and marks the
// payoffs it stands for. There is none when the deposit would be more than one can be.
func (c *CoverageAccount) raiseDeposit(deposit money.CoverDeposit, outs []money.CoverOut, payoffs []money.CoverPayoff) {
	amount, ok := money.SmallestDeposit(c.Balance, deposit, outs, payoffs)
	if !ok || amount > money.MaxBillCents {
		return
	}
	raise := depositRaise{amount: amount}
	deposit.Amount = amount
	for i, r := range money.CoverPayoffs(c.Balance, deposit, outs, payoffs) {
		if !r.Covered {
			continue
		}
		raise.count++
		if p := &c.Payoffs[i]; p.Short > 0 {
			p.raised = true
			raise.short += p.Short
		}
	}
	c.raise = &raise
}

// raises reports whether an account of the check has a raise for the actor.
func (c Coverage) raises(accountID int64) bool {
	return slices.ContainsFunc(c.Accounts, func(a CoverageAccount) bool { return a.ID == accountID && a.raise != nil })
}

// depositSuggestion is a suggestion with what its dismissal stores: what the promotions of a
// raise are short, or the amount of a correction.
type depositSuggestion struct {
	Attention
	dismissal depositDismissal
}

// depositDismissal is a suggestion that a person dismissed.
type depositDismissal struct {
	accountID int64
	kind      string
	amount    money.Cents
}

// hides reports whether the dismissal holds for a suggestion as it is now: a raise while its
// promotions are not more short, a correction while the amount is the same.
func (d depositDismissal) hides(now depositDismissal) bool {
	if d.accountID != now.accountID || d.kind != now.kind {
		return false
	}
	if d.kind == KindAttentionDepositRaise {
		return now.amount <= d.amount
	}
	return now.amount == d.amount
}

// depositSuggestions lists the suggestions of a check that the actor did not dismiss. stale
// are the dismissals of suggestions that no longer fit, for clearStale. There are none when
// part of the check failed. A correction that a raise stands before may still fit, so its
// dismissal is not among them.
func (s *Service) depositSuggestions(ctx context.Context, q querier, actor money.PersonID, c Coverage) (out []Attention, stale []depositDismissal, err error) {
	all, err := allDepositSuggestions(ctx, q, actor, c)
	if err != nil {
		return nil, nil, err
	}
	dismissed, err := readDepositDismissals(ctx, q, actor)
	if err != nil {
		return nil, nil, err
	}
	for _, a := range all {
		if !slices.ContainsFunc(dismissed, func(d depositDismissal) bool { return d.hides(a.dismissal) }) {
			out = append(out, a.Attention)
		}
	}
	for _, d := range dismissed {
		fits := slices.ContainsFunc(all, func(a depositSuggestion) bool { return a.dismissal.accountID == d.accountID && a.Kind == d.kind })
		if !c.failed && !fits && (d.kind == KindAttentionDepositRaise || !c.raises(d.accountID)) {
			stale = append(stale, d)
		}
	}
	return out, stale, nil
}

// allDepositSuggestions lists the suggestions to the actor, also dismissed ones, at most
// one for each account.
func allDepositSuggestions(ctx context.Context, q querier, actor money.PersonID, c Coverage) ([]depositSuggestion, error) {
	var out []depositSuggestion
	for i := range c.Accounts {
		a := &c.Accounts[i]
		item := Attention{AccountID: &a.ID, AccountName: a.Name, At: c.today}
		if a.deposit != nil {
			item.Expected, item.FromAccountID = a.deposit.Amount, &a.deposit.FromAccountID
		}
		if r := a.raise; r != nil {
			item.Kind, item.Message = KindAttentionDepositRaise, "A larger savings deposit covers the promotions of this account."
			item.Amount, item.Count = r.amount, r.count
			out = append(out, depositSuggestion{item, depositDismissal{a.ID, item.Kind, r.short}})
			continue
		}
		amount, ids, err := correction(ctx, q, actor, a, c)
		if err != nil {
			return nil, err
		}
		if amount == 0 {
			continue
		}
		item.Kind, item.Message = KindAttentionDepositCorrect, "The same amount goes into this account each finance day, and it is not the savings deposit."
		item.Amount = amount
		if a.deposit == nil {
			item.Message = "The same amount goes into this account each finance day."
			if item.FromAccountID, err = paidInFrom(ctx, q, actor, ids); err != nil {
				return nil, err
			}
		}
		out = append(out, depositSuggestion{item, depositDismissal{a.ID, item.Kind, amount}})
	}
	return out, nil
}

// correction returns what went into an account in each of the last finished periods, with the
// transactions, or 0 when there is nothing to correct. Periods that began before the deposit
// was last set do not count: they say nothing about it.
func correction(ctx context.Context, q querier, actor money.PersonID, a *CoverageAccount, c Coverage) (money.Cents, []int64, error) {
	periods := finishedPeriods(a.suggestedOn(actor, c.days), c.today, correctPeriods)
	if len(periods) == 0 || a.deposit != nil && periods[len(periods)-1].Start.Before(a.deposit.SetOn) {
		return 0, nil, nil
	}
	totals, ids, err := depositTotals(ctx, q, a.ID, periods, c.today)
	if err != nil {
		return 0, nil, err
	}
	amount := totals[0]
	if amount > money.MaxBillCents || a.deposit != nil && amount == a.deposit.Amount ||
		slices.ContainsFunc(totals, func(t money.Cents) bool { return t != amount }) {
		return 0, nil, nil
	}
	return amount, ids, nil
}

// paidInFrom returns the account that every one of the transactions came from by a transfer,
// when it is one that a deposit of the actor can come from (checkDepositFrom), else nil.
func paidInFrom(ctx context.Context, q querier, actor money.PersonID, ids []int64) (*int64, error) {
	var from *int64
	if err := q.QueryRow(ctx, `select case when count(a.id) = count(*) and count(distinct a.id) = 1 then min(a.id) end
		from unnest($1::bigint[]) i (id)
		left join transfer_pairs p on p.in_transaction_id = i.id
		left join transactions o on o.id = p.out_transaction_id
		left join accounts a on a.id = o.account_id and a.kind = $3 and a.currency = $4 and not a.hidden and `+seenAccount("$2"),
		ids, int64(actor), KindChecking, usd).Scan(&from); err != nil {
		return nil, fmt.Errorf("read where the money into a savings account came from: %w", err)
	}
	return from, nil
}

// readDepositDismissals lists the suggestions that a person dismissed.
func readDepositDismissals(ctx context.Context, q querier, person money.PersonID) ([]depositDismissal, error) {
	var out []depositDismissal
	if err := collect(ctx, q, `select account_id, case kind when 'raise' then '`+KindAttentionDepositRaise+`' else '`+KindAttentionDepositCorrect+`' end, amount_cents
		from deposit_dismissals where person_id = $1 order by account_id, kind`, int64(person), func(r pgx.Rows) error {
		var d depositDismissal
		err := r.Scan(&d.accountID, &d.kind, &d.amount)
		out = append(out, d)
		return err
	}); err != nil {
		return nil, fmt.Errorf("list dismissed deposit suggestions: %w", err)
	}
	return out, nil
}

// DismissDepositSuggestion hides a suggestion to change the deposit into a savings account
// from the actor only. kind is its Attention kind. A raise shows again when its promotions
// are more short, and a correction when the amount that goes in changes. Either also does
// when it comes back after a read without it. It is a ConflictError when there is none, and
// ErrNotFound when the actor does not see the account.
func (s *Service) DismissDepositSuggestion(ctx context.Context, actor money.PersonID, savingsID int64, kind string) error {
	var all []depositSuggestion
	if err := s.readAccount(ctx, actor, savingsID, RightsView, func(tx pgx.Tx, _ Rights) error {
		c, err := s.coverageIn(ctx, tx, actor, s.newPlanReads())
		if err != nil {
			return err
		}
		all, err = allDepositSuggestions(ctx, tx, actor, c)
		return err
	}); err != nil {
		return err
	}
	i := slices.IndexFunc(all, func(a depositSuggestion) bool { return a.dismissal.accountID == savingsID && a.Kind == kind })
	if i < 0 {
		return &ConflictError{Reason: "This suggestion no longer shows."}
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		return inAccount(ctx, tx, actor, savingsID, RightsView, func(tx pgx.Tx, _ Rights) error {
			if _, err := tx.Exec(ctx, `insert into deposit_dismissals (person_id, account_id, kind, amount_cents) values ($1, $2, $3, $4)
				on conflict (person_id, account_id, kind) do update set amount_cents = excluded.amount_cents`,
				int64(actor), savingsID, storedKind[kind], int64(all[i].dismissal.amount)); err != nil {
				return fmt.Errorf("dismiss a deposit suggestion: %w", err)
			}
			return nil
		})
	})
}
