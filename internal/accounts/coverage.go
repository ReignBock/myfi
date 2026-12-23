package accounts

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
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
// predicted amount, on predicted savings, or on an earlier amount not known.
// A promotion not in US dollars is left out. A covered payoff has Left, what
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
// SavingsAccounts names the savings accounts counted, in Accounts order.
// TotalShortPredicted is true when TotalShort rests on a predicted figure:
// the last short payoff's result is predicted, so a predicted or unknown
// amount up to it, or the savings, is predicted.
type Coverage struct {
	Ran                 bool
	Savings             money.Cents
	SavingsPredicted    bool
	SavingsAccounts     []CoverageSaving
	Payoffs             []CoveragePayoff
	Total               money.Cents
	TotalShort          money.Cents
	ShortCount          int
	TotalShortPredicted bool

	// savingsID is the first savings account counted, which shows the
	// coverage list.
	savingsID int64
}

// CoverageSaving is one savings account the coverage check counts.
type CoverageSaving struct {
	ID   int64
	Name string
}

// coverageOf runs the check over payoffs already in order. What is left
// starts at the savings, never below 0. A payoff with a known amount is
// Covered when what is left holds it, else Short by the rest, and nothing is
// left after it. A payoff whose amount is not known takes nothing and is
// neither. Every result from the first predicted amount (or from predicted
// savings) on is predicted, and so is every result after an amount not
// known, since it assumes that payoff costs nothing.
func coverageOf(savings money.Cents, savingsPredicted bool, payoffs []CoveragePayoff) Coverage {
	c := Coverage{Ran: true, Savings: savings, SavingsPredicted: savingsPredicted, Payoffs: make([]CoveragePayoff, 0, len(payoffs))}
	left := max(savings, 0)
	predicted := savingsPredicted
	for _, p := range payoffs {
		p.Covered, p.Left, p.Short, p.ResultPredicted = false, 0, 0, false
		if p.AmountUnknown {
			// Later results assume it costs nothing, so they are predicted.
			predicted = true
		} else {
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
				c.TotalShortPredicted = predicted
			}
		}
		c.Payoffs = append(c.Payoffs, p)
	}
	return c
}

// payoffKey names a payoff: a<account ID> for a promotion account,
// p<promotion ID> for a promotion inside a card.
func payoffKey(accountID int64, promotionID *int64) string {
	if promotionID != nil {
		return fmt.Sprintf("p%d", *promotionID)
	}
	return fmt.Sprintf("a%d", accountID)
}

// coveragePayoffs lists the payoffs of the visible plans the check counts,
// in order: date, then account name (case ignored), then promotion name,
// then promotion ID. It leaves out a promotion not in US dollars, a card
// promotion paid off by its handled payoff item, a promotion account whose
// payoff item is marked handled, and a plan with a known amount that owes
// nothing or that payments clear before its payoff date.
func coveragePayoffs(plans []visiblePlan) []CoveragePayoff {
	out := []CoveragePayoff{}
	for _, vp := range plans {
		p := vp.plan
		if vp.currency != usd || p.PayoffPaid || vp.payoffHandled || (!p.AmountUnknown && (p.Remaining == 0 || p.PayoffAmount == 0)) {
			continue
		}
		on := p.EndOn
		if p.PayoffOn != nil {
			on = *p.PayoffOn
		}
		cp := CoveragePayoff{Key: payoffKey(p.AccountID, p.PromotionID), AccountID: p.AccountID, AccountName: vp.accountName, PromotionID: p.PromotionID,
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
// there is none; predicted is true when any balance is predicted. first is
// the first of them, the actor's own before shared ones; names lists them
// all in that order.
func savingsOf(ctx context.Context, q querier, actor money.PersonID, today time.Time) (total money.Cents, predicted, ok bool, names []CoverageSaving, err error) {
	accts, err := listAccounts(ctx, q, actor, ViewOurs, false, today)
	if err != nil {
		return 0, false, false, nil, err
	}
	for _, a := range accts {
		if a.Kind != KindSavings || a.Currency != usd {
			continue
		}
		ok = true
		names = append(names, CoverageSaving{ID: a.ID, Name: a.Name})
		total += a.Balance
		predicted = predicted || a.Predicted
	}
	return total, predicted, ok, names, nil
}

// coverageFrom runs the check on the actor's savings and the visible plans
// already read. Without a savings account it does not run.
func coverageFrom(ctx context.Context, q querier, actor money.PersonID, plans []visiblePlan, today time.Time) (Coverage, error) {
	savings, predicted, ok, names, err := savingsOf(ctx, q, actor, today)
	if err != nil || !ok {
		return Coverage{Payoffs: []CoveragePayoff{}, SavingsAccounts: []CoverageSaving{}}, err
	}
	c := coverageOf(savings, predicted, coveragePayoffs(plans))
	c.SavingsAccounts, c.savingsID = names, names[0].ID
	return c, nil
}

// coverageIn reads the actor's plans and runs the check inside tx.
func (s *Service) coverageIn(ctx context.Context, tx pgx.Tx, actor money.PersonID) (Coverage, error) {
	today := s.today()
	days, err := financeDaysOf(ctx, tx, actor)
	if err != nil {
		return Coverage{}, err
	}
	plans, err := s.visiblePlans(ctx, tx, actor, days, today)
	if err != nil {
		return Coverage{}, err
	}
	return coverageFrom(ctx, tx, actor, plans, today)
}

// SavingsCoverage checks whether the savings the actor can see cover the 0%
// payoffs the actor can see, by the actor's finance days (plan decision
// S14). Two people can get different answers. Without a savings account the
// check does not run. With nothing short it clears the actor's shortfall
// dismissal (clearStaleDismissal).
func (s *Service) SavingsCoverage(ctx context.Context, actor money.PersonID) (Coverage, error) {
	if err := requirePerson(ctx, s.db, actor); err != nil {
		return Coverage{}, err
	}
	var out Coverage
	var stale *time.Time
	err := s.snapshot(ctx, func(tx pgx.Tx) (err error) {
		if out, err = s.coverageIn(ctx, tx, actor); err != nil {
			return err
		}
		if out.ShortCount == 0 {
			_, _, stale, err = readShortfallDismissal(ctx, tx, actor)
		}
		return err
	})
	if err != nil {
		return Coverage{}, err
	}
	if err := s.clearStaleDismissal(ctx, actor, stale); err != nil {
		return Coverage{}, err
	}
	return out, nil
}

// readShortfallDismissal reads the actor's shortfall dismissal: the total
// short and the short payoffs then, and when it was made. at is nil without
// one.
func readShortfallDismissal(ctx context.Context, tx pgx.Tx, actor money.PersonID) (short money.Cents, keys []string, at *time.Time, err error) {
	var when time.Time
	err = tx.QueryRow(ctx, `select short_cents, payoff_keys, at from shortfall_dismissals where person_id = $1`, int64(actor)).
		Scan(&short, &keys, &when)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return 0, nil, nil, nil
	case err != nil:
		return 0, nil, nil, fmt.Errorf("read dismissed shortfall: %w", err)
	}
	return short, keys, &when, nil
}

// clearStaleDismissal deletes the actor's shortfall dismissal made at at,
// which a read found with nothing short, so a later shortfall shows again,
// even a smaller one on the same payoff (milestone 2 ruling). Reads run
// read-only, so this is its own small write after the read. A dismissal made
// since then is kept. A nil at does nothing. A failure is logged, not
// returned, so it never hides the warnings; only an ended context is an
// error.
func (s *Service) clearStaleDismissal(ctx context.Context, actor money.PersonID, at *time.Time) error {
	if at == nil {
		return nil
	}
	if _, err := s.db.Exec(ctx, `delete from shortfall_dismissals where person_id = $1 and at = $2`, int64(actor), *at); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.log.LogAttrs(ctx, slog.LevelError, "clear dismissed shortfall failed",
			slog.Int64("person_id", int64(actor)), slog.Any("error", err))
	}
	return nil
}

// KindAttentionShortfall is the Attention kind of the shortfall warning.
const KindAttentionShortfall = "shortfall"

// coveredMessage is the reason there is no shortfall warning to dismiss.
const coveredMessage = "Savings cover every payoff."

// topWarnings lists the warnings at the top of Needs attention, from one
// read of the actor's plans (plan decisions S9, S14 to S16): the promotion
// warnings, each noting whether savings cover its payoff, then the
// shortfall warning, then the rate warnings. stale is as in shortfallWarning.
func (s *Service) topWarnings(ctx context.Context, tx pgx.Tx, actor money.PersonID) (out []Attention, stale *time.Time, err error) {
	today := s.today()
	days, err := financeDaysOf(ctx, tx, actor)
	if err != nil {
		return nil, nil, err
	}
	plans, err := s.visiblePlans(ctx, tx, actor, days, today)
	if err != nil {
		return nil, nil, err
	}
	if out, err = promotionWarningsOf(ctx, tx, actor, plans, today); err != nil {
		return nil, nil, err
	}
	c, err := coverageFrom(ctx, tx, actor, plans, today)
	if err != nil {
		return nil, nil, err
	}
	noteSavings(out, c)
	short, ok, stale, err := shortfallWarning(ctx, tx, actor, c)
	if err != nil {
		return nil, nil, err
	}
	if ok {
		out = append(out, short)
	}
	rates, err := rateWarnings(ctx, tx, actor, today)
	if err != nil {
		return nil, nil, err
	}
	return append(out, rates...), stale, nil
}

// noteSavings marks each promotion warning whose payoff the check counts
// with a known amount: SavingsChecked, and SavingsShort what the savings lack
// for it (plan decision S16). Without savings, or with an amount not known,
// a warning stays unmarked.
func noteSavings(warnings []Attention, c Coverage) {
	if !c.Ran {
		return
	}
	byKey := map[string]CoveragePayoff{}
	for _, p := range c.Payoffs {
		if !p.AmountUnknown {
			byKey[p.Key] = p
		}
	}
	for i, w := range warnings {
		if p, ok := byKey[payoffKey(*w.AccountID, w.PromotionID)]; ok && !w.AmountUnknown {
			warnings[i].SavingsChecked, warnings[i].SavingsShort = true, p.Short
		}
	}
}

// shortKeys lists the keys of the short payoffs.
func shortKeys(c Coverage) []string {
	out := []string{}
	for _, p := range c.Payoffs {
		if p.Short > 0 {
			out = append(out, p.Key)
		}
	}
	return out
}

// shortfallWarning returns the shortfall warning (plan decision S15), ok
// false when nothing is short or the actor dismissed it: the dismissal
// holds while the total short is at most the dismissed one and every short
// payoff was short then. With nothing short, stale is when the actor's
// dismissal was made, for clearStaleDismissal, nil without one.
func shortfallWarning(ctx context.Context, tx pgx.Tx, actor money.PersonID, c Coverage) (a Attention, ok bool, stale *time.Time, err error) {
	dismissedShort, dismissedKeys, at, err := readShortfallDismissal(ctx, tx, actor)
	switch {
	case err != nil:
		return Attention{}, false, nil, err
	case c.ShortCount == 0:
		return Attention{}, false, at, nil
	case at != nil && c.TotalShort <= dismissedShort &&
		!slices.ContainsFunc(shortKeys(c), func(k string) bool { return !slices.Contains(dismissedKeys, k) }):
		return Attention{}, false, nil, nil
	}
	i := slices.IndexFunc(c.Payoffs, func(p CoveragePayoff) bool { return p.Short > 0 })
	p := c.Payoffs[i]
	id, on, savingsID := p.AccountID, p.On, c.savingsID
	return Attention{Kind: KindAttentionShortfall, AccountID: &id, AccountName: p.AccountName, PromotionID: p.PromotionID,
		Message: p.Name, Amount: p.Short, PayoffOn: &on, At: on, Predicted: p.ResultPredicted,
		TotalShort: c.TotalShort, ShortCount: c.ShortCount, TotalShortPredicted: c.TotalShortPredicted,
		SavingsAccountID: &savingsID}, true, nil, nil
}

// DismissShortfallWarning hides the shortfall warning from the actor only
// (plan decision S15), at today's total short and short payoffs. It shows
// again when the total short grows or another payoff falls short, and after
// the actor reads Needs attention or the coverage list while savings cover
// every payoff (clearStaleDismissal). Without a shortfall it is a
// ConflictError.
func (s *Service) DismissShortfallWarning(ctx context.Context, actor money.PersonID) error {
	if err := requirePerson(ctx, s.db, actor); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		c, err := s.coverageIn(ctx, tx, actor)
		if err != nil {
			return err
		}
		if c.ShortCount == 0 {
			return &ConflictError{Reason: coveredMessage}
		}
		if _, err := tx.Exec(ctx, `insert into shortfall_dismissals (person_id, short_cents, payoff_keys) values ($1, $2, $3)
			on conflict (person_id) do update set short_cents = excluded.short_cents, payoff_keys = excluded.payoff_keys, at = now()`,
			int64(actor), c.TotalShort, shortKeys(c)); err != nil {
			return fmt.Errorf("dismiss shortfall warning: %w", err)
		}
		return nil
	})
}
