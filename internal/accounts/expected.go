package accounts

import (
	"context"

	"github.com/ReignBock/myfi/internal/money"
)

// AddExpected adds an expected transaction to any account, synced or manual.
// It needs edit rights. It shows in the account's list, marked by its Source,
// and changes no total, amount due, coverage or prediction. UpdateEntry and
// DeleteEntry change and remove it.
func (s *Service) AddExpected(ctx context.Context, actor money.PersonID, accountID int64, in EntryInput) (Transaction, error) {
	return s.addEntry(ctx, actor, accountID, in, SourceExpected)
}
