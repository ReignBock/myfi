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

// EscrowOn is escrowOn, for tests of plan decision L3.
var EscrowOn = escrowOn

// RateOn is rateOn, for tests of plan decision S3.
var RateOn = rateOn

// InterestPayments is interestPayments, for tests of plan decision S6.
func (s *Service) InterestPayments(ctx context.Context, accountID int64, manual bool) ([]InterestPayment, error) {
	return interestPayments(ctx, s.db, accountID, manual)
}

// CheckRate is checkRate, for tests of plan decision S8.
var CheckRate = checkRate

// CoverageOf is coverageOf, for tests of plan decision S14.
var CoverageOf = coverageOf

// SuggestLinks suggests links for the transactions, as after a sync.
func (s *Service) SuggestLinks(ctx context.Context, ids []int64) error { return s.suggestFor(ctx, ids) }
