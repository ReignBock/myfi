package accounts

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
)

// KindAttentionRate is the Attention kind of a rate warning.
const KindAttentionRate = "rate"

// Why the rate check did not run (plan decision S8), in the order they are
// checked.
const (
	CheckManual           = "manual"
	CheckNoInterest       = "no-interest"
	CheckNoEarlierPayment = "no-earlier-payment"
	CheckPeriod           = "period"
	CheckNoRate           = "no-rate"
	CheckMissingBalances  = "missing-balances"
	CheckNoBalance        = "no-balance"
)

// The rate check's limits: the shortest and longest period it checks, and
// the most missing daily balances it fills in.
const (
	minCheckDays   = 20
	maxCheckDays   = 45
	maxMissingDays = 3
)

// DayBalance is an account's balance at the end of one day.
type DayBalance struct {
	Day     time.Time
	Balance money.Cents
}

// RateCheck compares the newest interest payment with the typed rate (plan
// decision S8). Ran is false with a Reason when the check could not run;
// the fields it reached are still filled in. The period runs from
// PeriodFrom, included, to InterestOn, left out, Days long. RateFrom is the
// day after the previous payment. BalanceDays sums the period's daily
// balances, MissingDays of them filled from an earlier day. Differs means
// ImpliedBP and TypedBP are more than money.RateMarginBP apart;
// ChangedInPeriod means a rate row starts after PeriodFrom and on or before
// InterestOn.
type RateCheck struct {
	Ran                      bool
	Reason                   string
	TransactionID            int64
	InterestOn, PeriodFrom   time.Time
	RateFrom                 time.Time
	Days, MissingDays        int
	Interest, BalanceDays    money.Cents
	ImpliedBP, TypedBP       money.RateBP
	Differs, ChangedInPeriod bool
}

// Warns reports whether the check raises a rate warning: it ran, the rates
// differ, and no rate row starts inside the period.
func (c RateCheck) Warns() bool { return c.Ran && c.Differs && !c.ChangedInPeriod }

// lastTwoPaymentDays returns the days of the two newest payments, payments on
// one day counted once, and the sum and last transaction ID of the newest
// day. n is the number of payment days found, at most 2. Payments are oldest
// first.
func lastTwoPaymentDays(payments []InterestPayment) (prev, newest time.Time, interest money.Cents, id int64, n int) {
	for i := len(payments) - 1; i >= 0; i-- {
		p := payments[i]
		switch {
		case n == 0:
			newest, interest, id, n = p.On, p.Amount, p.TransactionID, 1
		case p.On.Equal(newest) && n == 1:
			interest += p.Amount
		default:
			return p.On, newest, interest, id, 2
		}
	}
	return prev, newest, interest, id, n
}

// checkRate checks the newest interest payment against the typed rate (plan
// decision S8). Payments are oldest first; rates in any order; balances
// oldest first, from the latest one before the period. It never returns
// CheckManual: the caller does.
func checkRate(payments []InterestPayment, rates []SavingsRate, balances []DayBalance) RateCheck {
	var c RateCheck
	prev, newest, interest, id, n := lastTwoPaymentDays(payments)
	if n == 0 {
		c.Reason = CheckNoInterest
		return c
	}
	c.TransactionID, c.InterestOn, c.Interest = id, newest, interest
	if n == 1 {
		c.Reason = CheckNoEarlierPayment
		return c
	}
	c.PeriodFrom, c.RateFrom = prev, prev.AddDate(0, 0, 1)
	for d := prev; d.Before(newest); d = d.AddDate(0, 0, 1) {
		c.Days++
	}
	if c.Days < minCheckDays || c.Days > maxCheckDays {
		c.Reason = CheckPeriod
		return c
	}

	daily := make([]money.RateBP, 0, c.Days)
	for d := prev; d.Before(newest); d = d.AddDate(0, 0, 1) {
		r, ok := rateOn(rates, d)
		if !ok {
			c.Reason = CheckNoRate
			return c
		}
		daily = append(daily, r)
	}
	for _, r := range rates {
		if r.FromOn.After(prev) && !r.FromOn.After(newest) {
			c.ChangedInPeriod = true
		}
	}

	// A missing day takes the latest earlier balance; a missing first day
	// with none earlier takes the first balance in the period. No balance at
	// all leaves every day missing.
	i, have := 0, false
	var cur money.Cents
	for d := prev; d.Before(newest); d = d.AddDate(0, 0, 1) {
		found := false
		for i < len(balances) && !balances[i].Day.After(d) {
			cur, have, found = balances[i].Balance, true, balances[i].Day.Equal(d)
			i++
		}
		if !found {
			c.MissingDays++
		}
		if !have && i < len(balances) && balances[i].Day.Before(newest) {
			cur, have = balances[i].Balance, true
		}
		c.BalanceDays += cur
	}
	if c.MissingDays > maxMissingDays {
		c.Reason = CheckMissingBalances
		return c
	}

	implied, err := money.ImpliedAPY(c.Interest, c.BalanceDays)
	if err != nil {
		c.Reason = CheckNoBalance
		return c
	}
	typed, err := money.MeanRate(daily)
	if err != nil {
		c.Reason = CheckNoRate
		return c
	}
	c.Ran, c.ImpliedBP, c.TypedBP = true, implied, typed
	c.Differs = max(implied-typed, typed-implied) > money.RateMarginBP
	return c
}

// readDayBalances returns an account's daily balances before through, oldest
// first, from the latest one before from.
func readDayBalances(ctx context.Context, q querier, accountID int64, from, through time.Time) ([]DayBalance, error) {
	rows, err := q.Query(ctx, `select day, balance_cents from account_balances
		where account_id = $1 and day < $3
		  and day >= coalesce((select max(day) from account_balances where account_id = $1 and day < $2), $2)
		order by day`, accountID, from, through)
	if err != nil {
		return nil, fmt.Errorf("read balances of account %d: %w", accountID, err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (DayBalance, error) {
		var b DayBalance
		var cents int64
		err := r.Scan(&b.Day, &cents)
		b.Balance = money.Cents(cents)
		return b, err
	})
	if err != nil {
		return nil, fmt.Errorf("read balances of account %d: %w", accountID, err)
	}
	return out, nil
}

// rateCheckOf runs the rate check of a savings account; a manual account
// gets CheckManual. payments are its interest payments, oldest first.
func rateCheckOf(ctx context.Context, q querier, accountID int64, manual bool, payments []InterestPayment) (RateCheck, error) {
	if manual {
		return RateCheck{Reason: CheckManual}, nil
	}
	rates, err := readSavingsRates(ctx, q, accountID)
	if err != nil {
		return RateCheck{}, err
	}
	var balances []DayBalance
	if prev, newest, _, _, n := lastTwoPaymentDays(payments); n == 2 {
		if balances, err = readDayBalances(ctx, q, accountID, prev, newest); err != nil {
			return RateCheck{}, err
		}
	}
	return checkRate(payments, rates, balances), nil
}

// rateWarnings lists the rate warnings of every synced savings account the
// actor can see that is not hidden (plan decision S9), less the payments the
// actor dismissed, newest interest payment first.
func rateWarnings(ctx context.Context, tx pgx.Tx, actor money.PersonID, today time.Time) ([]Attention, error) {
	list, err := listAccounts(ctx, tx, actor, ViewOurs, false, today)
	if err != nil {
		return nil, err
	}
	dismissed := map[int64]bool{}
	if err := collect(ctx, tx, `select transaction_id from rate_warning_dismissals where person_id = $1`, int64(actor),
		func(r pgx.Rows) error {
			var id int64
			err := r.Scan(&id)
			dismissed[id] = true
			return err
		}); err != nil {
		return nil, fmt.Errorf("read dismissed rate warnings: %w", err)
	}
	out := []Attention{}
	for _, a := range list {
		if a.Kind != KindSavings || a.ConnectionID == nil {
			continue
		}
		payments, err := interestPayments(ctx, tx, a.ID, false)
		if err != nil {
			return nil, err
		}
		c, err := rateCheckOf(ctx, tx, a.ID, false, payments)
		if err != nil {
			return nil, err
		}
		if !c.Warns() || dismissed[c.TransactionID] {
			continue
		}
		id, txID, on, from := a.ID, c.TransactionID, c.InterestOn, c.RateFrom
		out = append(out, Attention{Kind: KindAttentionRate, AccountID: &id, AccountName: a.ShownName(), At: on,
			TransactionID: &txID, InterestOn: &on, RateFrom: &from, ImpliedBP: c.ImpliedBP, TypedBP: c.TypedBP,
			CanEdit: a.Rights.atLeast(RightsEdit)})
	}
	slices.SortStableFunc(out, func(x, y Attention) int {
		return cmp.Or(y.InterestOn.Compare(*x.InterestOn),
			strings.Compare(strings.ToLower(x.AccountName), strings.ToLower(y.AccountName)), cmp.Compare(*x.AccountID, *y.AccountID))
	})
	return out, nil
}

// DismissRateWarning hides the rate warning of one interest payment from
// the actor only (plan decision S9). View rights are enough. A transaction
// not on the account is ErrNotFound. The next payment is checked again.
// Dismissing it again changes nothing.
func (s *Service) DismissRateWarning(ctx context.Context, actor money.PersonID, accountID, transactionID int64) error {
	return s.writeAccount(ctx, actor, accountID, RightsView, func(tx pgx.Tx, _ Rights) error {
		var on int64
		err := tx.QueryRow(ctx, `select account_id from transactions where id = $1`, transactionID).Scan(&on)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && on != accountID {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read transaction %d: %w", transactionID, err)
		}
		if _, err := tx.Exec(ctx, `insert into rate_warning_dismissals (person_id, transaction_id) values ($1, $2)
			on conflict do nothing`, int64(actor), transactionID); err != nil {
			return fmt.Errorf("dismiss rate warning: %w", err)
		}
		return nil
	})
}
