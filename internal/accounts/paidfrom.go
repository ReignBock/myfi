package accounts

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
)

type paidFromRecord struct {
	RecurringBillID int64 `json:"recurringBillId"`
	AccountID       int64 `json:"accountId"`
}

// paidFromMessage refuses an account that cannot pay something.
const paidFromMessage = "Choose a visible checking or savings account in US dollars that you can edit."

// checkPaidFrom checks that an account can pay something for actor (plan
// decision B7): a checking or savings account in US dollars, not hidden,
// that the actor can edit. These are the accounts the pages offer.
// Anything else, an account they cannot see included, is a ValidationError
// on field.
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

// SetRecurringPaidFrom picks the account the actor pays a recurring bill
// from (plan decision B7), or clears the pick when accountID is nil. Only
// the bill's payer can: another member of its group gets ErrForbidden,
// anyone else ErrNotFound. The account must pass checkPaidFrom. The change
// records recurring.paidfrom in the history of the panel of each account
// involved; each record names only that panel's account.
func (s *Service) SetRecurringPaidFrom(ctx context.Context, actor money.PersonID, recurringID int64, accountID *int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := requirePerson(ctx, tx, actor); err != nil {
			return err
		}
		if err := requirePayer(ctx, tx, actor, recurringID, true); err != nil {
			return err
		}
		if accountID != nil {
			if err := checkPaidFrom(ctx, tx, actor, *accountID, "accountId"); err != nil {
				return err
			}
		}
		var cur *int64
		err := tx.QueryRow(ctx, `select account_id from recurring_paid_from where recurring_bill_id = $1 and person_id = $2`,
			recurringID, int64(actor)).Scan(&cur)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read the paying account: %w", err)
		}
		if equalID(cur, accountID) {
			return nil
		}
		if accountID == nil {
			_, err = tx.Exec(ctx, `delete from recurring_paid_from where recurring_bill_id = $1 and person_id = $2`, recurringID, int64(actor))
		} else {
			_, err = tx.Exec(ctx, `insert into recurring_paid_from (recurring_bill_id, person_id, account_id) values ($1, $2, $3)
				on conflict (recurring_bill_id, person_id) do update set account_id = excluded.account_id`, recurringID, int64(actor), *accountID)
		}
		if err != nil {
			return fmt.Errorf("store the paying account: %w", err)
		}
		return recordPaidFrom(ctx, tx, actor, recurringID, cur, accountID)
	})
}

// RecurringPaidFrom returns the account the actor picked to pay a recurring
// bill from, or nil for none. A pick that no longer passes checkPaidFrom
// reads as none (ruling R14). Only the bill's payer can read it: another
// member of its group gets ErrForbidden, anyone else ErrNotFound.
func (s *Service) RecurringPaidFrom(ctx context.Context, actor money.PersonID, recurringID int64) (*int64, error) {
	if actor <= 0 {
		return nil, ErrNotFound
	}
	var out *int64
	err := s.snapshot(ctx, func(tx pgx.Tx) error {
		if err := requirePayer(ctx, tx, actor, recurringID, false); err != nil {
			return err
		}
		var id int64
		err := tx.QueryRow(ctx, `select account_id from recurring_paid_from where recurring_bill_id = $1 and person_id = $2`,
			recurringID, int64(actor)).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read the paying account: %w", err)
		}
		var bad *ValidationError
		if err := checkPaidFrom(ctx, tx, actor, id, "accountId"); errors.As(err, &bad) {
			return nil
		} else if err != nil {
			return err
		}
		out = &id
		return nil
	})
	return out, err
}

// requirePayer checks that actor pays the recurring bill: ErrNotFound when
// there is no such bill or the actor is not in its group, ErrForbidden for
// another member. lock takes the bill's row for an update.
func requirePayer(ctx context.Context, tx pgx.Tx, actor money.PersonID, recurringID int64, lock bool) error {
	sql := `select payer_id, group_id from recurring_bills where id = $1`
	if lock {
		sql += ` for update`
	}
	var payer, group int64
	err := tx.QueryRow(ctx, sql, recurringID).Scan(&payer, &group)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("read recurring bill %d: %w", recurringID, err)
	}
	var member bool
	if err := tx.QueryRow(ctx, `select exists (select 1 from group_members where group_id = $1 and person_id = $2)`,
		group, int64(actor)).Scan(&member); err != nil {
		return fmt.Errorf("check group member: %w", err)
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
