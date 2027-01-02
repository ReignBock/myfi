package accounts

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/financeday"
	"github.com/ReignBock/myfi/internal/money"
)

// myFi suggests two changes to a savings deposit. A raise is the smallest deposit that
// covers the promotions of the account that a deposit can help. A correction is the
// amount that really went in during each of the last finished periods.
//
// A raise comes before a correction, shown or dismissed, and a correction never lowers a
// deposit that is too small already. It can suggest a deposit that would be too small, because
// it says what is really moved. Once that is the deposit, a raise follows.

// The Attention kinds of the suggestions to change a savings deposit.
const (
	KindAttentionDepositRaise   = "depositRaise"
	KindAttentionDepositCorrect = "depositCorrect"
)

// DepositSuggestionKind returns the Attention kind of the suggestion raise or correct, as
// the API and MCP name them, or "" for another name.
func DepositSuggestionKind(name string) string {
	for kind, stored := range storedKind {
		if stored == name {
			return kind
		}
	}
	return ""
}

// storedKind is each kind as deposit_dismissals has it.
var storedKind = map[string]string{KindAttentionDepositRaise: "raise", KindAttentionDepositCorrect: "correct"}

// correctPeriods is how many finished periods in a row must have the same amount.
const correctPeriods = 3

// depositRaise is a deposit that covers count promotions of an account. keys are those of the
// short payoffs it stands for, and short is what they lack in all now. The actor may not see
// all of them. predicted is true when it rests on a predicted balance or amount, or one not
// known.
type depositRaise struct {
	amount, short money.Cents
	count         int
	keys          []string
	predicted     bool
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
// payoffs it stands for. There is none when the deposit would be more than one can be, or
// while a payoff may be paid already: then only tooSmall says that the deposit does not do.
func (c *CoverageAccount) raiseDeposit(deposit money.CoverDeposit, outs []money.CoverOut, payoffs []money.CoverPayoff) {
	amount, ok := money.SmallestDeposit(c.Balance, deposit, outs, payoffs)
	c.tooSmall = ok
	if !ok || amount > money.MaxBillCents || c.maybePaid {
		return
	}
	raise := depositRaise{amount: amount}
	deposit.Amount = amount
	for i, r := range money.CoverPayoffs(c.Balance, deposit, outs, payoffs) {
		if !r.Covered {
			continue
		}
		p := &c.Payoffs[i]
		raise.count++
		raise.predicted = raise.predicted || p.ResultPredicted
		if p.Short > 0 {
			p.raised = true
			raise.short += p.Short
			raise.keys = append(raise.keys, p.Key)
		}
	}
	c.raise = &raise
}

// staleDismissals returns the dismissals of the actor whose suggestion no longer fits, for
// clearStale: none when part of the check failed, and none while a deposit counts nothing for
// now. That of a raise stays while a payoff may be paid already, as long as the deposit is
// too small. corrected has the accounts with a
// correction, nil when nobody looked for one. While a deposit is too small a correction may
// still fit, so its dismissal is not stale.
func (c Coverage) staleDismissals(dismissed []depositDismissal, corrected map[int64]bool) []depositDismissal {
	if c.failed {
		return nil
	}
	raised, tooSmall, stopped := map[int64]bool{}, map[int64]bool{}, map[int64]bool{}
	for _, a := range c.Accounts {
		stopped[a.ID] = a.DepositStopped
		raised[a.ID], tooSmall[a.ID] = a.raise != nil || a.maybePaid && a.tooSmall, a.tooSmall
	}
	var out []depositDismissal
	for _, d := range dismissed {
		if stopped[d.accountID] {
			continue
		}
		if d.kind == KindAttentionDepositRaise && !raised[d.accountID] ||
			d.kind == KindAttentionDepositCorrect && corrected != nil && !corrected[d.accountID] && !tooSmall[d.accountID] {
			out = append(out, d)
		}
	}
	return out
}

// depositSuggestion is a suggestion with what its dismissal stores: what the promotions of a
// raise are short, or the amount of a correction.
type depositSuggestion struct {
	Attention
	dismissal depositDismissal
}

// depositDismissal is a suggestion that a person dismissed at at. keys are the short payoffs
// of a raise. The person may not see all of them, so they never leave the service.
type depositDismissal struct {
	accountID int64
	kind      string
	amount    money.Cents
	keys      []string
	at        time.Time
}

// hides reports whether the dismissal holds for a suggestion as it is now: a raise while its
// promotions are not more short and each short one was short then, a correction while the
// amount is the same.
func (d depositDismissal) hides(now depositDismissal) bool {
	if d.accountID != now.accountID || d.kind != now.kind {
		return false
	}
	if d.kind == KindAttentionDepositRaise {
		return now.amount <= d.amount && !slices.ContainsFunc(now.keys, func(k string) bool { return !slices.Contains(d.keys, k) })
	}
	return now.amount == d.amount
}

// depositSuggestions lists the suggestions of a check that the actor did not dismiss. stale
// are the dismissals of suggestions that no longer fit, for clearStale.
func (s *Service) depositSuggestions(ctx context.Context, q querier, actor money.PersonID, c Coverage) (out []Attention, stale []depositDismissal, err error) {
	all, err := s.allDepositSuggestions(ctx, q, actor, c)
	if err != nil {
		return nil, nil, err
	}
	dismissed, err := readDepositDismissals(ctx, q, actor)
	if err != nil {
		return nil, nil, err
	}
	corrected := map[int64]bool{}
	for _, a := range all {
		if a.Kind == KindAttentionDepositCorrect {
			corrected[a.dismissal.accountID] = true
		}
		if !slices.ContainsFunc(dismissed, func(d depositDismissal) bool { return d.hides(a.dismissal) }) {
			out = append(out, a.Attention)
		}
	}
	return out, c.staleDismissals(dismissed, corrected), nil
}

// allDepositSuggestions lists the suggestions to the actor, also dismissed ones, at most
// one for each account.
func (s *Service) allDepositSuggestions(ctx context.Context, q querier, actor money.PersonID, c Coverage) ([]depositSuggestion, error) {
	var out []depositSuggestion
	if len(c.Accounts) == 0 || len(c.days) == 0 {
		return nil, nil
	}
	daysSetOn, err := s.financeDaysSetOn(ctx, q, actor)
	if err != nil {
		return nil, err
	}
	for i := range c.Accounts {
		a := &c.Accounts[i]
		item := Attention{AccountID: &a.ID, AccountName: a.Name, At: c.today}
		if a.deposit != nil {
			item.Expected, item.FromAccountID = a.deposit.Amount, &a.deposit.FromAccountID
		}
		if r := a.raise; r != nil {
			item.Kind, item.Message = KindAttentionDepositRaise, "A larger savings deposit covers the promotions of this account."
			item.Amount, item.Count, item.Predicted = r.amount, r.count, r.predicted
			out = append(out, depositSuggestion{item, depositDismissal{accountID: a.ID, kind: item.Kind, amount: r.short, keys: r.keys}})
			continue
		}
		amount, ids, err := correction(ctx, q, actor, a, c, daysSetOn)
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
		out = append(out, depositSuggestion{item, depositDismissal{accountID: a.ID, kind: item.Kind, amount: amount, keys: []string{}}})
	}
	return out, nil
}

// correction returns what went into an account in each of the last finished periods, with the
// transactions, or 0 when there is nothing to correct. Periods that began before the deposit
// was last set, or before daysSetOn, when the actor last changed their finance days, do not
// count: they say nothing about the deposit on these days. A deposit that is too small is not
// lowered.
func correction(ctx context.Context, q querier, actor money.PersonID, a *CoverageAccount, c Coverage, daysSetOn time.Time) (money.Cents, []int64, error) {
	periods := finishedPeriods(a.suggestedOn(actor, c.days), c.today, correctPeriods)
	if len(periods) == 0 {
		return 0, nil, nil
	}
	first := periods[len(periods)-1].Start
	if first.Before(daysSetOn) || a.deposit != nil && first.Before(a.deposit.SetOn) {
		return 0, nil, nil
	}
	totals, ids, err := depositTotals(ctx, q, a.ID, periods, c.today)
	if err != nil {
		return 0, nil, err
	}
	amount := totals[0]
	if amount > money.MaxBillCents || a.deposit != nil && (amount == a.deposit.Amount || a.tooSmall && amount < a.deposit.Amount) ||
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
	if err := collect(ctx, q, `select account_id, case kind when 'raise' then '`+KindAttentionDepositRaise+`' else '`+KindAttentionDepositCorrect+`' end,
			amount_cents, payoff_keys, at
		from deposit_dismissals where person_id = $1 order by account_id, kind`, int64(person), func(r pgx.Rows) error {
		var d depositDismissal
		err := r.Scan(&d.accountID, &d.kind, &d.amount, &d.keys, &d.at)
		out = append(out, d)
		return err
	}); err != nil {
		return nil, fmt.Errorf("list dismissed deposit suggestions: %w", err)
	}
	return out, nil
}

// DismissDepositSuggestion hides a suggestion to change the deposit into a savings account
// from the actor only. kind is its Attention kind. A raise shows again when its promotions
// are more short or another one is, and a correction when the amount that goes in changes.
// Either also does when it comes back after a read without it. It is a ConflictError when
// there is none, a ValidationError for another kind, and ErrNotFound when the actor does
// not see the account.
func (s *Service) DismissDepositSuggestion(ctx context.Context, actor money.PersonID, savingsID int64, kind string) error {
	var all []depositSuggestion
	if err := s.readAccount(ctx, actor, savingsID, RightsView, func(tx pgx.Tx, _ Rights) error {
		if storedKind[kind] == "" {
			return &ValidationError{Field: "kind", Message: "Choose raise or correct."}
		}
		c, err := s.coverageIn(ctx, tx, actor, s.newPlanReads())
		if err != nil {
			return err
		}
		all, err = s.allDepositSuggestions(ctx, tx, actor, c)
		return err
	}); err != nil {
		return err
	}
	i := slices.IndexFunc(all, func(a depositSuggestion) bool { return a.dismissal.accountID == savingsID && a.Kind == kind })
	if i < 0 {
		return &ConflictError{Reason: "This suggestion no longer shows."}
	}
	dismissed := all[i].dismissal
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		return inAccount(ctx, tx, actor, savingsID, RightsView, func(tx pgx.Tx, _ Rights) error {
			if _, err := tx.Exec(ctx, `insert into deposit_dismissals (person_id, account_id, kind, amount_cents, payoff_keys) values ($1, $2, $3, $4, $5)
				on conflict (person_id, account_id, kind) do update set amount_cents = excluded.amount_cents,
					payoff_keys = excluded.payoff_keys, at = now()`,
				int64(actor), savingsID, storedKind[kind], int64(dismissed.amount), dismissed.keys); err != nil {
				return fmt.Errorf("dismiss a deposit suggestion: %w", err)
			}
			return nil
		})
	})
}
