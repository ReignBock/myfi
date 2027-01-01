package accounts

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// lockAccount locks an account for a change myFi makes by itself.
func lockAccount(ctx context.Context, tx pgx.Tx, acct int64) error {
	var locked int64
	err := tx.QueryRow(ctx, `select id from accounts where id = $1 and removed_at is null for update`, acct).Scan(&locked)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lock account %d: %w", acct, err)
	}
	return nil
}

// lockAccounts locks accounts in ID order. It checks no rights. One that is gone or
// removed is no error.
func lockAccounts(ctx context.Context, tx pgx.Tx, ids ...int64) error {
	if _, err := tx.Exec(ctx, `select 1 from accounts where id = any($1) order by id for update`, ids); err != nil {
		return fmt.Errorf("lock accounts %v: %w", ids, err)
	}
	return nil
}

// sameCurrency reports whether two accounts are in one currency.
func sameCurrency(ctx context.Context, q querier, a, b int64) (bool, error) {
	var n int
	if err := q.QueryRow(ctx, `select count(distinct currency) from accounts where id in ($1, $2)`, a, b).Scan(&n); err != nil {
		return false, fmt.Errorf("compare the currencies of accounts %d and %d: %w", a, b, err)
	}
	return n <= 1, nil
}
