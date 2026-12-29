package accounts

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// Escrow history actions.
const (
	ActionEscrowSet     = "escrow.set"
	ActionEscrowRemoved = "escrow.removed"
)

// Escrow is the part of each loan payment that goes to escrow, positive,
// for payments from FromOn until the next entry.
type Escrow struct {
	FromOn time.Time
	Amount money.Cents
}

// escrowRecord is an Escrow as account history stores it.
type escrowRecord struct {
	FromOn string      `json:"fromOn"`
	Amount money.Cents `json:"amountCents"`
}

func (e Escrow) record() escrowRecord { return escrowRecord{e.FromOn.Format("2006-01-02"), e.Amount} }

// escrowOn is the escrow of a payment on day: the amount of the latest entry
// from on or before day, else the earliest entry's amount, else 0. The list may
// be in any order.
func escrowOn(list []Escrow, day time.Time) money.Cents {
	var latest, earliest *Escrow
	for i := range list {
		e := &list[i]
		if !e.FromOn.After(day) && (latest == nil || e.FromOn.After(latest.FromOn)) {
			latest = e
		}
		if earliest == nil || e.FromOn.Before(earliest.FromOn) {
			earliest = e
		}
	}
	switch {
	case latest != nil:
		return latest.Amount
	case earliest != nil:
		return earliest.Amount
	}
	return 0
}

// toLoan is the part of a loan payment that lowers the balance: the payment
// less escrow, never below 0.
func toLoan(payment, escrow money.Cents) money.Cents { return max(0, payment-escrow) }

// readEscrow returns the account's escrow entries, oldest first.
func readEscrow(ctx context.Context, q querier, accountID int64) ([]Escrow, error) {
	out := []Escrow{}
	err := collect(ctx, q, `select from_on, amount_cents from loan_escrow where account_id = $1 order by from_on`, accountID,
		func(r pgx.Rows) error {
			var e Escrow
			var amount int64
			err := r.Scan(&e.FromOn, &amount)
			e.Amount = money.Cents(amount)
			out = append(out, e)
			return err
		})
	if err != nil {
		return nil, fmt.Errorf("read escrow of account %d: %w", accountID, err)
	}
	return out, nil
}

// EscrowFor lists a loan's escrow entries, oldest first. Anyone who can see
// the account can read them. Other kinds have none.
func (s *Service) EscrowFor(ctx context.Context, actor money.PersonID, accountID int64) ([]Escrow, error) {
	var out []Escrow
	err := s.readAccount(ctx, actor, accountID, RightsView, func(tx pgx.Tx, _ Rights) (err error) {
		out, err = readEscrow(ctx, tx, accountID)
		return err
	})
	return out, err
}

// checkLoan returns a ValidationError on fromOn unless the account is a
// loan.
func checkLoan(ctx context.Context, tx pgx.Tx, accountID int64) error {
	var kind string
	if err := tx.QueryRow(ctx, `select kind from accounts where id = $1`, accountID).Scan(&kind); err != nil {
		return fmt.Errorf("read account %d: %w", accountID, err)
	}
	if kind != KindLoan {
		return &ValidationError{Field: "fromOn", Message: "Only a loan has escrow."}
	}
	return nil
}

// SetEscrow sets a loan's escrow amount for payments from fromOn, adding the
// entry or replacing the amount of one on that date. It needs edit rights. A
// change writes a history row; the same amount writes nothing.
func (s *Service) SetEscrow(ctx context.Context, actor money.PersonID, accountID int64, fromOn time.Time, amount money.Cents) error {
	return s.writeOwed(ctx, actor, accountID, RightsEdit, startAnew, func(tx pgx.Tx) (bool, error) {
		if fromOn.IsZero() {
			return false, &ValidationError{Field: "fromOn", Message: "Enter the date the amount starts."}
		}
		if amount < 1 || amount > money.MaxBillCents {
			return false, &ValidationError{Field: "amountCents", Message: "Enter an amount from $0.01 to $999,999,999.99."}
		}
		if err := checkLoan(ctx, tx, accountID); err != nil {
			return false, err
		}
		on := months.DateOf(fromOn)
		var before *escrowRecord
		var cur int64
		err := tx.QueryRow(ctx, `select amount_cents from loan_escrow where account_id = $1 and from_on = $2`, accountID, on).Scan(&cur)
		switch {
		case err == nil:
			if money.Cents(cur) == amount {
				return false, nil
			}
			r := Escrow{on, money.Cents(cur)}.record()
			before = &r
		case !errors.Is(err, pgx.ErrNoRows):
			return false, fmt.Errorf("read escrow: %w", err)
		}
		if _, err := tx.Exec(ctx, `insert into loan_escrow (account_id, from_on, amount_cents) values ($1, $2, $3)
			on conflict (account_id, from_on) do update set amount_cents = excluded.amount_cents`, accountID, on, int64(amount)); err != nil {
			return false, fmt.Errorf("store escrow: %w", err)
		}
		return true, record(ctx, tx, accountID, &actor, ActionEscrowSet, before, Escrow{on, amount}.record())
	})
}

// RemoveEscrow removes a loan's escrow entry from fromOn. It needs edit
// rights. ErrNotFound when there is no entry on that date.
func (s *Service) RemoveEscrow(ctx context.Context, actor money.PersonID, accountID int64, fromOn time.Time) error {
	return s.writeOwed(ctx, actor, accountID, RightsEdit, startAnew, func(tx pgx.Tx) (bool, error) {
		if err := checkLoan(ctx, tx, accountID); err != nil {
			return false, err
		}
		on := months.DateOf(fromOn)
		var amount int64
		err := tx.QueryRow(ctx, `delete from loan_escrow where account_id = $1 and from_on = $2 returning amount_cents`, accountID, on).Scan(&amount)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrNotFound
		}
		if err != nil {
			return false, fmt.Errorf("remove escrow: %w", err)
		}
		return true, record(ctx, tx, accountID, &actor, ActionEscrowRemoved, Escrow{on, money.Cents(amount)}.record(), nil)
	})
}
