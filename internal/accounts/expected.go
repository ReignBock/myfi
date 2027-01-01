package accounts

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/budget"
	"github.com/ReignBock/myfi/internal/money"
)

// The repeats of an expected transaction. They match the database values.
const (
	RepeatNone    = budget.NoRepeat
	RepeatMonthly = budget.Monthly
	RepeatYearly  = budget.Yearly
)

// ActionExpectedHandled records an expected transaction marked handled
// without a match.
const ActionExpectedHandled = "expected.handled"

// AddExpected adds money expected on any account, synced or manual. It needs edit
// rights. It shows in the account's list, marked by its Source, and changes no
// total, amount due, coverage or prediction. UpdateEntry and DeleteEntry change and remove it.
//
// Money out is a ValidationError: it is a bill (CreateBill). Only the other side of
// a manually added transaction is expected money out (AddEntryBetween).
func (s *Service) AddExpected(ctx context.Context, actor money.PersonID, accountID int64, in EntryInput) (Transaction, error) {
	have, err := rightsOn(ctx, s.db, actor, accountID)
	if err != nil {
		return Transaction{}, err
	}
	if err := need(have, RightsEdit); err != nil {
		return Transaction{}, err
	}
	if in.Amount < 0 {
		return Transaction{}, &ValidationError{Field: "amountCents", Message: "Money out is a bill. Add a bill for it."}
	}
	t, err := s.addEntry(ctx, actor, accountID, in, SourceExpected)
	if err != nil {
		return Transaction{}, err
	}
	s.matchAfterExpected(ctx, t)
	return t, nil
}

// expectedHandledRecord is what expected.handled records after the change:
// the next date of a repeating expected transaction. A one-off one records
// nothing after it.
type expectedHandledRecord struct {
	NextOn string `json:"nextOn"`
}

// MarkExpectedHandled closes an expected transaction that will not be
// matched to a real one. A one-off one is removed; a repeating one moves to
// its next date. It needs edit rights on the account. Any other transaction
// is a ValidationError.
func (s *Service) MarkExpectedHandled(ctx context.Context, actor money.PersonID, txID int64) error {
	return s.writeEntry(ctx, actor, txID, func(tx pgx.Tx, cur Transaction) error {
		if cur.Source != SourceExpected {
			return &ValidationError{Field: "transactionId", Message: "Only an expected transaction can be marked paid another way."}
		}
		next, err := closeExpected(ctx, tx, cur)
		if err != nil {
			return err
		}
		var after any
		if next != nil {
			after = expectedHandledRecord{NextOn: next.Format(time.DateOnly)}
		}
		return record(ctx, tx, cur.AccountID, &actor, ActionExpectedHandled, cur.record(), after)
	})
}

// closeExpected removes the expected transaction e, or moves it to its next
// date when it repeats, and returns that date. Suggestions that name it as
// their target go: they were made for the date it leaves. A rejection of the other side of
// a manually added payment stays, for that payment.
func closeExpected(ctx context.Context, tx pgx.Tx, e Transaction) (*time.Time, error) {
	if err := keepRejections(ctx, tx, e.ID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `delete from suggestions where target_kind = $1 and target_id = $2`, TargetExpected, e.ID); err != nil {
		return nil, fmt.Errorf("remove suggestions to the expected transaction: %w", err)
	}
	next, ok := nextRepeat(e)
	if !ok {
		if _, err := tx.Exec(ctx, `delete from transactions where id = $1`, e.ID); err != nil {
			return nil, fmt.Errorf("remove expected transaction: %w", err)
		}
		return nil, nil
	}
	if _, err := tx.Exec(ctx, `update transactions set posted_on = $2, other_side_id = null where id = $1`, e.ID, next); err != nil {
		return nil, fmt.Errorf("move expected transaction: %w", err)
	}
	return &next, nil
}

// nextRepeat returns the first date after its date that the repeating
// expected transaction e falls on, counted from its anchor. It reports
// false when e does not repeat.
func nextRepeat(e Transaction) (time.Time, bool) {
	if e.Repeat == RepeatNone {
		return time.Time{}, false
	}
	anchor := e.PostedOn
	if e.RepeatAnchor != nil {
		anchor = *e.RepeatAnchor
	}
	from := e.PostedOn.AddDate(0, 0, 1)
	dates := budget.Repeat(anchor, e.Repeat, from, from.AddDate(1, 1, 0))
	if len(dates) == 0 {
		return time.Time{}, false
	}
	return dates[0], true
}
