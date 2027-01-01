package accounts

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
)

// SavingsDeposit is what goes into a savings account on every finance day of Person,
// who set it last, on SetOn. The bank can change the currency of either account after
// that, and a person can hide one: a deposit counts only while both are in US dollars and
// neither is hidden.
type SavingsDeposit struct {
	AccountID, FromAccountID int64
	Amount                   money.Cents
	Person                   money.PersonID
	SetOn                    time.Time
}

// depositRecord is a SavingsDeposit as the history of its savings account stores it.
type depositRecord struct {
	AmountCents   money.Cents    `json:"amountCents"`
	Currency      string         `json:"currency"`
	FromAccountID int64          `json:"fromAccountId"`
	PersonID      money.PersonID `json:"personId"`
}

func (d SavingsDeposit) record() depositRecord {
	return depositRecord{d.Amount, usd, d.FromAccountID, d.Person}
}

func scanDeposit(r pgx.Row) (SavingsDeposit, error) {
	var d SavingsDeposit
	var amount, person int64
	err := r.Scan(&d.AccountID, &d.FromAccountID, &amount, &person, &d.SetOn)
	d.Amount, d.Person = money.Cents(amount), money.PersonID(person)
	return d, err
}

// readDeposit returns the deposit into a savings account, or nil without one.
func readDeposit(ctx context.Context, q querier, accountID int64) (*SavingsDeposit, error) {
	d, err := scanDeposit(q.QueryRow(ctx, `select account_id, from_account_id, amount_cents, person_id, set_on
		from savings_deposits where account_id = $1`, accountID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the savings deposit of account %d: %w", accountID, err)
	}
	return &d, nil
}

// SetSavingsDeposit sets what goes into a savings account on every finance day of the
// actor, and the account it comes from: a checking account in US dollars, not hidden,
// that the actor sees. It needs edit rights on the savings account. The deposit becomes
// the actor's, whoever set it before. A changed deposit loses its ticks, which were for the
// one before. The same deposit again writes nothing.
func (s *Service) SetSavingsDeposit(ctx context.Context, actor money.PersonID, accountID int64, amount money.Cents, fromAccountID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockAccounts(ctx, tx, accountID, fromAccountID); err != nil {
			return err
		}
		return inAccount(ctx, tx, actor, accountID, RightsEdit, func(tx pgx.Tx, _ Rights) error {
			if amount < 1 || amount > money.MaxBillCents {
				return &ValidationError{Field: "amountCents", Message: money.AmountRange}
			}
			var kind, currency string
			if err := tx.QueryRow(ctx, `select kind, currency from accounts where id = $1`, accountID).Scan(&kind, &currency); err != nil {
				return fmt.Errorf("read account %d: %w", accountID, err)
			}
			if kind != KindSavings || currency != usd {
				return &ConflictError{Reason: "Only a savings account in US dollars has a savings deposit."}
			}
			if err := checkDepositFrom(ctx, tx, actor, fromAccountID); err != nil {
				return err
			}
			cur, err := readDeposit(ctx, tx, accountID)
			if err != nil {
				return err
			}
			next := SavingsDeposit{AccountID: accountID, FromAccountID: fromAccountID, Amount: amount, Person: actor, SetOn: s.today()}
			var before *depositRecord
			if cur != nil {
				r := cur.record()
				if r == next.record() {
					return nil
				}
				before = &r
			}
			if _, err := tx.Exec(ctx, `insert into savings_deposits (account_id, from_account_id, amount_cents, person_id, set_on)
				values ($1, $2, $3, $4, $5)
				on conflict (account_id) do update set from_account_id = excluded.from_account_id, amount_cents = excluded.amount_cents,
					person_id = excluded.person_id, set_on = excluded.set_on`,
				accountID, fromAccountID, int64(amount), int64(actor), next.SetOn); err != nil {
				return fmt.Errorf("store the savings deposit: %w", err)
			}
			if _, err := tx.Exec(ctx, `delete from savings_deposit_ticks where account_id = $1`, accountID); err != nil {
				return fmt.Errorf("remove the ticks of the savings deposit: %w", err)
			}
			return record(ctx, tx, accountID, &actor, ActionDepositSet, before, next.record())
		})
	})
}

// checkDepositFrom checks that a deposit of actor can come from an account. Every refusal
// is the same ValidationError, so it tells nothing of an account that the actor does not see.
func checkDepositFrom(ctx context.Context, q querier, actor money.PersonID, accountID int64) error {
	bad := &ValidationError{Field: "fromAccountId", Message: "Choose a checking account in US dollars that is not hidden and that you can see."}
	if _, err := rightsOn(ctx, q, actor, accountID); errors.Is(err, ErrNotFound) {
		return bad
	} else if err != nil {
		return err
	}
	var ok bool
	if err := q.QueryRow(ctx, `select kind = $2 and currency = $3 and not hidden from accounts where id = $1`,
		accountID, KindChecking, usd).Scan(&ok); err != nil {
		return fmt.Errorf("read account %d: %w", accountID, err)
	}
	if !ok {
		return bad
	}
	return nil
}

// RemoveSavingsDeposit removes the deposit into a savings account, with its ticks. It
// needs edit rights. ErrNotFound when the account has none.
func (s *Service) RemoveSavingsDeposit(ctx context.Context, actor money.PersonID, accountID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		return inAccount(ctx, tx, actor, accountID, RightsEdit, func(tx pgx.Tx, _ Rights) error {
			if d, err := readDeposit(ctx, tx, accountID); err != nil {
				return err
			} else if d == nil {
				return ErrNotFound
			}
			return endDeposits(ctx, tx, &actor, accountID, nil)
		})
	})
}

// endDeposits removes the deposits into or from an account with their ticks, all of them
// when person is nil, else those of that person. The history of each savings account
// records it. actor is nil when no person made the change.
func endDeposits(ctx context.Context, tx pgx.Tx, actor *money.PersonID, accountID int64, person *money.PersonID) error {
	rows, err := tx.Query(ctx, `delete from savings_deposits where (account_id = $1 or from_account_id = $1)
		and ($2::bigint is null or person_id = $2) returning account_id, from_account_id, amount_cents, person_id, set_on`,
		accountID, (*int64)(person))
	if err != nil {
		return fmt.Errorf("end the savings deposits of account %d: %w", accountID, err)
	}
	ended, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (SavingsDeposit, error) { return scanDeposit(r) })
	if err != nil {
		return fmt.Errorf("end the savings deposits of account %d: %w", accountID, err)
	}
	for _, d := range ended {
		if err := record(ctx, tx, d.AccountID, actor, ActionDepositRemoved, d.record(), nil); err != nil {
			return err
		}
	}
	return nil
}

// endLostDeposits ends the deposits of each person who can no longer edit the savings
// account or see the account the money comes from, after a change to who sees accountID.
func endLostDeposits(ctx context.Context, tx pgx.Tx, actor money.PersonID, accountID int64) error {
	type use struct {
		person money.PersonID
		into   bool // accountID is the savings account
	}
	var uses []use
	err := collect(ctx, tx, `select distinct person_id, account_id = $1 from savings_deposits
		where account_id = $1 or from_account_id = $1 order by person_id`, accountID, func(r pgx.Rows) error {
		var u use
		var person int64
		err := r.Scan(&person, &u.into)
		u.person = money.PersonID(person)
		uses = append(uses, u)
		return err
	})
	if err != nil {
		return fmt.Errorf("list the savings deposits of account %d: %w", accountID, err)
	}
	for _, u := range uses {
		want := RightsView
		if u.into {
			want = RightsEdit
		}
		have, err := rightsOn(ctx, tx, u.person, accountID)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		if have.atLeast(want) {
			continue
		}
		if err := endDeposits(ctx, tx, &actor, accountID, &u.person); err != nil {
			return err
		}
	}
	return nil
}
