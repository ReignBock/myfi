package accounts

import "context"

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

// CoverageOf is coverageOf, for tests.
var CoverageOf = coverageOf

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
