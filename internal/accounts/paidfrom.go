package accounts

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// paidFromRecord is what a new paying account of a split bill records. The bill is
// under recurringBillId, the name that older rows have too.
type paidFromRecord struct {
	BillID    int64 `json:"recurringBillId"`
	AccountID int64 `json:"accountId"`
}

// paidFromMessage refuses an account that cannot pay something.
const paidFromMessage = "Choose a visible checking or savings account in US dollars that you can edit."

// checkPaidFrom checks that an account can pay something for actor: a checking
// or savings account in US dollars, not hidden, that the actor can edit. These
// are the accounts the pages offer. Anything else, an account they cannot see
// included, is a ValidationError on field.
func checkPaidFrom(ctx context.Context, q querier, actor money.PersonID, accountID int64, field string) error {
	bad := &ValidationError{Field: field, Message: paidFromMessage}
	have, err := rightsOn(ctx, q, actor, accountID)
	if errors.Is(err, ErrNotFound) {
		return bad
	}
	if err != nil {
		return err
	}
	if !have.atLeast(RightsEdit) {
		return bad
	}
	var kind, currency string
	var hidden bool
	if err := q.QueryRow(ctx, `select kind, currency, hidden from accounts where id = $1`, accountID).Scan(&kind, &currency, &hidden); err != nil {
		return fmt.Errorf("read account %d: %w", accountID, err)
	}
	if kind != KindChecking && kind != KindSavings || currency != usd || hidden {
		return bad
	}
	return nil
}

// pickPaying gives the running split sp, locked with its bill, the account its
// payer, the actor, pays from: nil for none. The account must pass
// checkPaidFrom, which names field.
func pickPaying(ctx context.Context, tx pgx.Tx, actor money.PersonID, sp *splits.Split, accountID *int64, field string) error {
	if accountID != nil {
		// checkPaidFrom refuses an account that is gone.
		if err := lockAccount(ctx, tx, *accountID); err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		if err := checkPaidFrom(ctx, tx, actor, *accountID, field); err != nil {
			return err
		}
	}
	cur := sp.PaidFrom
	if money.Same(cur, accountID) {
		return nil
	}
	if err := storePaying(ctx, tx, sp, accountID); err != nil {
		return err
	}
	return recordPaidFrom(ctx, tx, actor, sp.BillID, cur, accountID)
}

// keepPaying gives the new split sp the account its payer paid the bill from
// before, unless a split cannot be paid from it. Nothing changes for the payer,
// so no history has it.
func keepPaying(ctx context.Context, tx pgx.Tx, sp *splits.Split, accountID int64) error {
	if err := lockAccount(ctx, tx, accountID); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	var bad *ValidationError
	if err := checkPaidFrom(ctx, tx, sp.Payer, accountID, "paidFromAccountId"); errors.As(err, &bad) {
		return nil
	} else if err != nil {
		return err
	}
	return storePaying(ctx, tx, sp, &accountID)
}

// storePaying stores the paying account of a running split.
func storePaying(ctx context.Context, tx pgx.Tx, sp *splits.Split, accountID *int64) error {
	if _, err := tx.Exec(ctx, `update bill_splits set paid_from_account_id = $2 where id = $1`, sp.ID, accountID); err != nil {
		return fmt.Errorf("store the paying account: %w", err)
	}
	sp.PaidFrom = accountID
	return nil
}

// recordPaidFrom records a split bill's change of paying account from old to
// new. Accounts in one panel give one record with both; accounts in
// two panels give each panel a record with only its own account.
func recordPaidFrom(ctx context.Context, tx pgx.Tx, actor money.PersonID, billID int64, oldID, newID *int64) error {
	rec := func(id *int64) any {
		if id == nil {
			return nil
		}
		return paidFromRecord{billID, *id}
	}
	var oldSet, newSet []money.PersonID
	var err error
	if oldID != nil {
		if oldSet, err = membersOfAccount(ctx, tx, *oldID); err != nil {
			return err
		}
	}
	if newID != nil {
		if newSet, err = membersOfAccount(ctx, tx, *newID); err != nil {
			return err
		}
	}
	if oldID != nil && newID != nil && slices.Equal(oldSet, newSet) {
		return recordBudget(ctx, tx, newSet, actor, ActionBillPaidFrom, rec(oldID), rec(newID))
	}
	if oldID != nil {
		if err := recordBudget(ctx, tx, oldSet, actor, ActionBillPaidFrom, rec(oldID), nil); err != nil {
			return err
		}
	}
	if newID != nil {
		return recordBudget(ctx, tx, newSet, actor, ActionBillPaidFrom, nil, rec(newID))
	}
	return nil
}
