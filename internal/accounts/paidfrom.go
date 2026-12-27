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

type paidFromRecord struct {
	RecurringBillID int64 `json:"recurringBillId"`
	AccountID       int64 `json:"accountId"`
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

// SetRecurringPaidFrom picks the account the actor pays a recurring bill from,
// or clears the pick when accountID is nil. Only the bill's payer can: another
// member of its group gets ErrForbidden, anyone else ErrNotFound. The account
// must pass checkPaidFrom. The change records recurring.paidfrom in the history
// of the panel of each account involved; each record names only that panel's
// account.
func (s *Service) SetRecurringPaidFrom(ctx context.Context, actor money.PersonID, recurringID int64, accountID *int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := requirePerson(ctx, tx, actor); err != nil {
			return err
		}
		_, sp, changed := splits.LockBill(ctx, tx, recurringID)
		if changed != nil && !errors.Is(changed, splits.ErrSplitChanged) {
			return fromBills(changed)
		}
		if err := requirePayer(ctx, tx, actor, recurringID); err != nil {
			return err
		}
		if changed != nil {
			return fromBills(changed)
		}
		return pickPaying(ctx, tx, actor, sp, accountID, "accountId")
	})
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
	if equalID(cur, accountID) {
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

// RecurringPaidFrom returns the account the actor picked to pay a recurring
// bill from, or nil for none. A pick that no longer passes checkPaidFrom reads
// as none. Only the bill's payer can read it: another member of its group gets
// ErrForbidden, anyone else ErrNotFound.
func (s *Service) RecurringPaidFrom(ctx context.Context, actor money.PersonID, recurringID int64) (*int64, error) {
	if actor <= 0 {
		return nil, ErrNotFound
	}
	var out *int64
	err := s.snapshot(ctx, func(tx pgx.Tx) error {
		if err := requirePayer(ctx, tx, actor, recurringID); err != nil {
			return err
		}
		var id *int64
		if err := tx.QueryRow(ctx, pickedAccount, recurringID).Scan(&id); err != nil {
			return fmt.Errorf("read the paying account: %w", err)
		}
		if id == nil {
			return nil
		}
		var bad *ValidationError
		if err := checkPaidFrom(ctx, tx, actor, *id, "accountId"); errors.As(err, &bad) {
			return nil
		} else if err != nil {
			return err
		}
		out = id
		return nil
	})
	return out, err
}

// pickedAccount reads the paying account picked on a bill's running split.
const pickedAccount = `select paid_from_account_id from bill_splits where bill_id = $1 and ended_on is null`

// requirePayer checks that actor pays the recurring bill: ErrNotFound when
// there is no such bill or the actor is not in its group, ErrForbidden for
// another member.
func requirePayer(ctx context.Context, tx pgx.Tx, actor money.PersonID, recurringID int64) error {
	var payer, group int64
	err := tx.QueryRow(ctx, `select sp.payer_id, sp.group_id from bills b join bill_splits sp on sp.bill_id = b.id and sp.ended_on is null
		where b.id = $1 and b.repeat <> 'never' and b.account_id is null`, recurringID).Scan(&payer, &group)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("read recurring bill %d: %w", recurringID, err)
	}
	member, err := inGroup(ctx, tx, actor, group)
	if err != nil {
		return err
	}
	if !member {
		return ErrNotFound
	}
	if payer != int64(actor) {
		return ErrForbidden
	}
	return nil
}

// recordPaidFrom records a recurring bill's change of paying account from
// old to new. Accounts in one panel give one record with both; accounts in
// two panels give each panel a record with only its own account.
func recordPaidFrom(ctx context.Context, tx pgx.Tx, actor money.PersonID, recurringID int64, oldID, newID *int64) error {
	rec := func(id *int64) any {
		if id == nil {
			return nil
		}
		return paidFromRecord{recurringID, *id}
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
		return recordBudget(ctx, tx, newSet, actor, ActionRecurringPaidFrom, rec(oldID), rec(newID))
	}
	if oldID != nil {
		if err := recordBudget(ctx, tx, oldSet, actor, ActionRecurringPaidFrom, rec(oldID), nil); err != nil {
			return err
		}
	}
	if newID != nil {
		return recordBudget(ctx, tx, newSet, actor, ActionRecurringPaidFrom, nil, rec(newID))
	}
	return nil
}
