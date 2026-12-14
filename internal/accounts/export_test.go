package accounts

import "context"

// Tick runs one scheduler tick, so tests drive the scheduler without sleeping.
func (s *Service) Tick(ctx context.Context) { s.tick(ctx) }

// SyncLockNamespace is the first key of a connection's sync advisory lock.
const SyncLockNamespace = syncLockNamespace
