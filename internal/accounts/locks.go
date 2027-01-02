package accounts

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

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

// accountUsersSQL reads the accounts that name account $1: the savings accounts whose
// deposit comes from it, and the accounts with a promotion it pays off.
const accountUsersSQL = `select account_id from savings_deposits where from_account_id = $1
	union select account_id from account_details where payoff_account_id = $1
	union select account_id from promotions where payoff_account_id = $1`

// lockWithUsers locks an account with the accounts that name it, in ID order. Naming an
// account takes its lock. So when another one names it while this waits, this lets go of its
// locks and takes them again with that one.
func lockWithUsers(ctx context.Context, tx pgx.Tx, acct int64) error {
	for {
		users, err := collectIDs(ctx, tx, accountUsersSQL, acct)
		if err != nil {
			return err
		}
		attempt, err := tx.Begin(ctx) // a savepoint, which holds the locks
		if err != nil {
			return fmt.Errorf("lock account %d: %w", acct, err)
		}
		if err := lockAccounts(ctx, attempt, append(slices.Collect(maps.Keys(users)), acct)...); err != nil {
			return err
		}
		now, err := collectIDs(ctx, attempt, accountUsersSQL, acct)
		if err != nil {
			return err
		}
		maps.DeleteFunc(now, func(id int64, _ bool) bool { return users[id] })
		if len(now) == 0 {
			return attempt.Commit(ctx)
		}
		if err := attempt.Rollback(ctx); err != nil {
			return fmt.Errorf("let go of account %d: %w", acct, err)
		}
	}
}

// sameCurrency reports whether two accounts are in one currency.
func sameCurrency(ctx context.Context, q querier, a, b int64) (bool, error) {
	var n int
	if err := q.QueryRow(ctx, `select count(distinct currency) from accounts where id in ($1, $2)`, a, b).Scan(&n); err != nil {
		return false, fmt.Errorf("compare the currencies of accounts %d and %d: %w", a, b, err)
	}
	return n <= 1, nil
}
