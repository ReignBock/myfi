package accounts

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
)

// CoveragePayoff is one 0% promotion payoff in the coverage check (plan
// decision S14). Key names it: a<account ID> for a promotion account,
// p<promotion ID> for a promotion inside a card. On is the payoff date, else
// the end date. Amount is the payoff amount, positive; with AmountUnknown it
// is 0 and the payoff takes nothing. Predicted is true when the amount is
// predicted. ResultPredicted is true when Covered or Short depends on a
// predicted amount or on predicted savings. A covered payoff has Left, what
// the savings hold after it; a short one has Short, what it lacks.
type CoveragePayoff struct {
	Key             string
	AccountID       int64
	AccountName     string
	PromotionID     *int64
	Name            string
	On              time.Time
	Amount          money.Cents
	AmountUnknown   bool
	Predicted       bool
	ResultPredicted bool
	Covered         bool
	Left            money.Cents
	Short           money.Cents
}

// Coverage says whether savings cover the 0% payoffs. Ran is false when the
// actor sees no US dollar savings account that is not hidden; then nothing
// else is set. Savings is their current balances added; SavingsPredicted is
// true when any is predicted. Payoffs are in date order. Total adds the
// known amounts, TotalShort the shorts, and ShortCount counts them.
type Coverage struct {
	Ran              bool
	Savings          money.Cents
	SavingsPredicted bool
	Payoffs          []CoveragePayoff
	Total            money.Cents
	TotalShort       money.Cents
	ShortCount       int
}

// coverageOf runs the check over payoffs already in order. What is left
// starts at the savings, never below 0. A payoff with a known amount is
// Covered when what is left holds it, else Short by the rest, and nothing is
// left after it. A payoff whose amount is not known takes nothing and is
// neither. Every result from the first predicted amount (or from predicted
// savings) on is predicted.
func coverageOf(savings money.Cents, savingsPredicted bool, payoffs []CoveragePayoff) Coverage {
	c := Coverage{Ran: true, Savings: savings, SavingsPredicted: savingsPredicted, Payoffs: make([]CoveragePayoff, 0, len(payoffs))}
	left := max(savings, 0)
	predicted := savingsPredicted
	for _, p := range payoffs {
		p.Covered, p.Left, p.Short, p.ResultPredicted = false, 0, 0, false
		if !p.AmountUnknown {
			predicted = predicted || p.Predicted
			p.ResultPredicted = predicted
			c.Total += p.Amount
			if left >= p.Amount {
				left -= p.Amount
				p.Covered, p.Left = true, left
			} else {
				p.Short = p.Amount - left
				left = 0
				c.TotalShort += p.Short
				c.ShortCount++
			}
		}
		c.Payoffs = append(c.Payoffs, p)
	}
	return c
}

// payoffKey names a plan's payoff: a<account ID> for a promotion account,
// p<promotion ID> for a promotion inside a card.
func payoffKey(p PromoPlan) string {
	if p.PromotionID != nil {
		return fmt.Sprintf("p%d", *p.PromotionID)
	}
	return fmt.Sprintf("a%d", p.AccountID)
}

// coveragePayoffs lists the payoffs of the visible plans the check counts,
// in order: date, then account name (case ignored), then promotion name,
// then promotion ID. It leaves out a card promotion paid off by its handled
// payoff item, a promotion account whose payoff item is marked handled, and
// a plan with a known amount that owes nothing or that payments clear
// before its payoff date.
func coveragePayoffs(plans []visiblePlan) []CoveragePayoff {
	out := []CoveragePayoff{}
	for _, vp := range plans {
		p := vp.plan
		if p.PayoffPaid || vp.payoffHandled || (!p.AmountUnknown && (p.Remaining == 0 || p.PayoffAmount == 0)) {
			continue
		}
		on := p.EndOn
		if p.PayoffOn != nil {
			on = *p.PayoffOn
		}
		cp := CoveragePayoff{Key: payoffKey(p), AccountID: p.AccountID, AccountName: vp.accountName, PromotionID: p.PromotionID,
			Name: p.Name, On: on, AmountUnknown: p.AmountUnknown}
		if !p.AmountUnknown {
			cp.Amount, cp.Predicted = p.PayoffAmount, p.PayoffPredicted
		}
		out = append(out, cp)
	}
	slices.SortStableFunc(out, func(x, y CoveragePayoff) int {
		if c := x.On.Compare(y.On); c != 0 {
			return c
		}
		if c := strings.Compare(strings.ToLower(x.AccountName), strings.ToLower(y.AccountName)); c != 0 {
			return c
		}
		if c := strings.Compare(x.Name, y.Name); c != 0 {
			return c
		}
		return cmp.Compare(promotionOrder(x.PromotionID), promotionOrder(y.PromotionID))
	})
	return out
}

// promotionOrder sorts a promotion account (no promotion ID) first.
func promotionOrder(id *int64) int64 {
	if id == nil {
		return 0
	}
	return *id
}

// savingsOf adds the current balances of every US dollar savings account the
// actor can see that is not hidden, as on the Overview. ok is false when
// there is none; predicted is true when any balance is predicted.
func savingsOf(ctx context.Context, q querier, actor money.PersonID, today time.Time) (total money.Cents, predicted, ok bool, err error) {
	accts, err := listAccounts(ctx, q, actor, ViewOurs, false, today)
	if err != nil {
		return 0, false, false, err
	}
	for _, a := range accts {
		if a.Kind != KindSavings || a.Currency != usd {
			continue
		}
		ok = true
		total += a.Balance
		predicted = predicted || a.Predicted
	}
	return total, predicted, ok, nil
}

// SavingsCoverage checks whether the savings the actor can see cover the 0%
// payoffs the actor can see, by the actor's finance days (plan decision
// S14). Two people can get different answers. Without a savings account the
// check does not run.
func (s *Service) SavingsCoverage(ctx context.Context, actor money.PersonID) (Coverage, error) {
	if err := requirePerson(ctx, s.db, actor); err != nil {
		return Coverage{}, err
	}
	out := Coverage{Payoffs: []CoveragePayoff{}}
	err := s.snapshot(ctx, func(tx pgx.Tx) error {
		today := s.today()
		savings, predicted, ok, err := savingsOf(ctx, tx, actor, today)
		if err != nil || !ok {
			return err
		}
		days, err := financeDaysOf(ctx, tx, actor)
		if err != nil {
			return err
		}
		plans, err := s.visiblePlans(ctx, tx, actor, days, today)
		if err != nil {
			return err
		}
		out = coverageOf(savings, predicted, coveragePayoffs(plans))
		return nil
	})
	if err != nil {
		return Coverage{}, err
	}
	return out, nil
}
