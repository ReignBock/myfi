package accounts

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/budget"
	"github.com/ReignBock/myfi/internal/money"
)

// Tick runs one scheduler tick, so tests drive the scheduler without sleeping.
func (s *Service) Tick(ctx context.Context) { s.tick(ctx) }

// SyncLockNamespace is the first key of a connection's sync advisory lock.
const SyncLockNamespace = syncLockNamespace

// SuggestAfterSync runs the suggestions that follow a sync of a connection.
func (s *Service) SuggestAfterSync(ctx context.Context, connID int64) error {
	return s.suggestAfterSync(ctx, connID)
}

// EscrowOn is escrowOn, for tests.
var EscrowOn = escrowOn

// RateOn is rateOn, for tests.
var RateOn = rateOn

// InterestPayments is interestPayments, for tests.
func (s *Service) InterestPayments(ctx context.Context, accountID int64, manual bool) ([]InterestPayment, error) {
	return interestPayments(ctx, s.db, accountID, manual)
}

// CheckRate is checkRate, for tests.
var CheckRate = checkRate

// SuggestLinks suggests links for the transactions, as after a sync.
func (s *Service) SuggestLinks(ctx context.Context, ids []int64) error { return s.suggestFor(ctx, ids) }

// ExpectedDates is expectedDates, for tests.
var ExpectedDates = expectedDates

// FollowAmounts is the correction of payments that follows a sync of a connection.
func (s *Service) FollowAmounts(ctx context.Context, connID int64) error {
	return s.followAmounts(ctx, followed{connection: connID})
}

// FollowPayments is FollowAmounts for the payments of cards, loans and promotions.
func (s *Service) FollowPayments(ctx context.Context, connID int64) error {
	return s.followPayments(ctx, followed{connection: connID})
}

// RemoveSQL returns the statements that take away the data of an account.
func RemoveSQL() []string {
	var out []string
	for _, st := range removeSteps {
		out = append(out, st.sql)
	}
	return out
}

// ReadWarningsThen reads the warnings of a person, runs then, and clears the stale dismissals
// that the read found.
func (s *Service) ReadWarningsThen(ctx context.Context, actor money.PersonID, then func()) error {
	var stale staleDismissals
	if err := s.snapshot(ctx, func(tx pgx.Tx) (err error) {
		_, stale, err = s.topWarnings(ctx, tx, actor)
		return err
	}); err != nil {
		return err
	}
	then()
	return s.clearStale(ctx, actor, stale)
}

// TryMark returns what MarkHandled answers for an account's regular payment due on on, and
// changes nothing.
func (s *Service) TryMark(ctx context.Context, actor money.PersonID, accountID int64, on time.Time) error {
	undo := errors.New("only a try")
	err := s.writePaying(ctx, actor, accountID, RightsEdit, func(tx pgx.Tx, _ Rights) error {
		if err := s.mark(ctx, tx, actor, accountID, on, DueItem{}); err != nil {
			return err
		}
		return undo
	})
	if errors.Is(err, undo) {
		return nil
	}
	return err
}

// PayoffAccountOf is payoffAccountOf, for tests.
func (s *Service) PayoffAccountOf(ctx context.Context, accountID int64, promotionID *int64) (*PayoffAccount, bool, error) {
	return payoffAccountOf(ctx, s.db, payoffReads{}, accountID, promotionID)
}

// ReadDeposit is readDeposit, for tests.
func (s *Service) ReadDeposit(ctx context.Context, accountID int64) (*SavingsDeposit, error) {
	return readDeposit(ctx, s.db, accountID)
}

// DepositFigures are the figures of a depositState, for tests.
type DepositFigures struct {
	Arrived, OnWay, ToCome, Allocated money.Cents
	Ticked                            bool
}

// DepositState is depositStateOf today, for tests. It is nil without a deposit.
func (s *Service) DepositState(ctx context.Context, accountID int64) (*DepositFigures, error) {
	d, err := depositStateOf(ctx, s.db, accountID, s.today())
	if err != nil || d == nil {
		return nil, err
	}
	return &DepositFigures{d.Arrived, d.OnWay, d.toCome(), d.allocated(), d.Ticked}, nil
}

// DepositTotals is depositTotals of the last n finished periods of a person, for tests.
func (s *Service) DepositTotals(ctx context.Context, accountID int64, person money.PersonID, n int) ([]money.Cents, []budget.Period, error) {
	days, err := financeDaysOf(ctx, s.db, person)
	if err != nil {
		return nil, nil, err
	}
	periods := finishedPeriods(days, s.today(), n)
	totals, _, err := depositTotals(ctx, s.db, accountID, periods, s.today())
	return totals, periods, err
}

// OutflowsOf is outflowsOf from today through end, for tests: each as its date and
// amount, in date order. inWalk has the days of the payoffs in a walk, by key.
func (s *Service) OutflowsOf(ctx context.Context, accountID int64, inWalk map[string]time.Time, end time.Time) ([]string, error) {
	walked := map[string]walkedPayoff{}
	for key, on := range inWalk {
		walked[key] = walkedPayoff{from: accountID, on: on}
	}
	out := []string{}
	err := s.snapshot(ctx, func(tx pgx.Tx) error {
		outs, err := s.outflowsOf(ctx, tx, accountID, walked, s.newPlanReads(), end)
		for _, o := range outs {
			out = append(out, fmt.Sprintf("%s %d", o.On.Format(time.DateOnly), o.Amount))
		}
		return err
	})
	slices.Sort(out)
	return out, err
}

// WalkCover is CoverageAccount.walk today without a deposit, for tests. predictedOut is the
// day of a predicted $1.00 out of the account, nil for none.
func WalkCover(c CoverageAccount, predictedOut *time.Time, today time.Time) CoverageAccount {
	var outs []outflow
	if predictedOut != nil {
		outs = append(outs, outflow{money.CoverOut{On: *predictedOut, Amount: 100}, true})
	}
	c.walk(money.CoverDeposit{}, outs, today)
	return c
}
