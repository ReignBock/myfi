package accounts

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
)

// Savings rate history actions.
const (
	ActionRateSet     = "rate.set"
	ActionRateRemoved = "rate.removed"
)

// SavingsRate is the APY a savings account's bank states, in basis points,
// from FromOn until the next row.
type SavingsRate struct {
	FromOn time.Time
	RateBP money.RateBP
}

// rateRecord is a SavingsRate as account history stores it.
type rateRecord struct {
	FromOn string       `json:"fromOn"`
	RateBP money.RateBP `json:"rateBp"`
}

func (r SavingsRate) record() rateRecord { return rateRecord{r.FromOn.Format("2006-01-02"), r.RateBP} }

// pickRecord is a savings account's interest pick as account history stores
// it.
type pickRecord struct {
	Description   string `json:"description"`
	TransactionID *int64 `json:"transactionId,omitempty"`
}

// rateOn is the typed rate on day (plan decision S3): the rate of the row
// with the latest FromOn on or before day. It is false before the first row.
// The list may be in any order.
func rateOn(list []SavingsRate, day time.Time) (money.RateBP, bool) {
	var latest *SavingsRate
	for i := range list {
		r := &list[i]
		if !r.FromOn.After(day) && (latest == nil || r.FromOn.After(latest.FromOn)) {
			latest = r
		}
	}
	if latest == nil {
		return 0, false
	}
	return latest.RateBP, true
}

// readSavingsRates returns the account's rate rows, newest first.
func readSavingsRates(ctx context.Context, q querier, accountID int64) ([]SavingsRate, error) {
	out := []SavingsRate{}
	err := collect(ctx, q, `select from_on, rate_bp from savings_rates where account_id = $1 order by from_on desc`, accountID,
		func(r pgx.Rows) error {
			var s SavingsRate
			var bp int32
			err := r.Scan(&s.FromOn, &bp)
			s.RateBP = money.RateBP(bp)
			out = append(out, s)
			return err
		})
	if err != nil {
		return nil, fmt.Errorf("read savings rates of account %d: %w", accountID, err)
	}
	return out, nil
}

// SavingsRates lists a savings account's rate rows, newest first. Anyone who
// can see the account can read them. Other kinds have none.
func (s *Service) SavingsRates(ctx context.Context, actor money.PersonID, accountID int64) ([]SavingsRate, error) {
	var out []SavingsRate
	err := s.readAccount(ctx, actor, accountID, RightsView, func(tx pgx.Tx, _ Rights) (err error) {
		out, err = readSavingsRates(ctx, tx, accountID)
		return err
	})
	return out, err
}

// checkSavings returns a ValidationError on fromOn unless the account is a
// savings account.
func checkSavings(ctx context.Context, tx pgx.Tx, accountID int64) error {
	var kind string
	if err := tx.QueryRow(ctx, `select kind from accounts where id = $1`, accountID).Scan(&kind); err != nil {
		return fmt.Errorf("read account %d: %w", accountID, err)
	}
	if kind != KindSavings {
		return &ValidationError{Field: "fromOn", Message: "Only a savings account has a rate."}
	}
	return nil
}

// SetSavingsRate sets a savings account's rate from fromOn, adding the row
// or replacing the rate of the row on that date. It needs edit rights. A
// change writes a history row; the same rate writes nothing. A future date
// is allowed.
func (s *Service) SetSavingsRate(ctx context.Context, actor money.PersonID, accountID int64, fromOn time.Time, rate money.RateBP) error {
	return s.writeAccount(ctx, actor, accountID, RightsEdit, func(tx pgx.Tx, _ Rights) error {
		if fromOn.IsZero() {
			return &ValidationError{Field: "fromOn", Message: "Enter the date the rate took effect."}
		}
		if rate < 0 || rate > money.MaxRateBP {
			return &ValidationError{Field: "rateBp", Message: "Enter a rate from 0% to 100%."}
		}
		if err := checkSavings(ctx, tx, accountID); err != nil {
			return err
		}
		on := dateOf(fromOn)
		var before *rateRecord
		var cur int32
		err := tx.QueryRow(ctx, `select rate_bp from savings_rates where account_id = $1 and from_on = $2`, accountID, on).Scan(&cur)
		switch {
		case err == nil:
			if money.RateBP(cur) == rate {
				return nil
			}
			r := SavingsRate{on, money.RateBP(cur)}.record()
			before = &r
		case !errors.Is(err, pgx.ErrNoRows):
			return fmt.Errorf("read savings rate: %w", err)
		}
		if _, err := tx.Exec(ctx, `insert into savings_rates (account_id, from_on, rate_bp) values ($1, $2, $3)
			on conflict (account_id, from_on) do update set rate_bp = excluded.rate_bp`, accountID, on, int32(rate)); err != nil {
			return fmt.Errorf("store savings rate: %w", err)
		}
		return record(ctx, tx, accountID, &actor, ActionRateSet, before, SavingsRate{on, rate}.record())
	})
}

// RemoveSavingsRate removes a savings account's rate row from fromOn. It
// needs edit rights. ErrNotFound when there is no row on that date.
func (s *Service) RemoveSavingsRate(ctx context.Context, actor money.PersonID, accountID int64, fromOn time.Time) error {
	return s.writeAccount(ctx, actor, accountID, RightsEdit, func(tx pgx.Tx, _ Rights) error {
		if err := checkSavings(ctx, tx, accountID); err != nil {
			return err
		}
		on := dateOf(fromOn)
		var bp int32
		err := tx.QueryRow(ctx, `delete from savings_rates where account_id = $1 and from_on = $2 returning rate_bp`, accountID, on).Scan(&bp)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("remove savings rate: %w", err)
		}
		return record(ctx, tx, accountID, &actor, ActionRateRemoved, SavingsRate{on, money.RateBP(bp)}.record(), nil)
	})
}

// dropSavings removes a savings account's rate rows, interest pick and
// interest marks, and adds the rows and the pick to rec.
func dropSavings(ctx context.Context, tx pgx.Tx, id int64, rec *kindRecord) error {
	rates, err := readSavingsRates(ctx, tx, id)
	if err != nil {
		return err
	}
	for _, r := range rates {
		rec.SavingsRates = append(rec.SavingsRates, r.record())
	}
	var pick pickRecord
	err = tx.QueryRow(ctx, `select description, transaction_id from savings_interest where account_id = $1`, id).Scan(&pick.Description, &pick.TransactionID)
	switch {
	case err == nil:
		rec.InterestPick = &pick
	case !errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("read interest pick: %w", err)
	}
	for _, st := range []struct{ what, sql string }{
		{"savings rates", `delete from savings_rates where account_id = $1`},
		{"interest pick", `delete from savings_interest where account_id = $1`},
		{"interest marks", `delete from interest_marks where transaction_id in (select id from transactions where account_id = $1)`},
	} {
		if _, err := tx.Exec(ctx, st.sql, id); err != nil {
			return fmt.Errorf("remove %s: %w", st.what, err)
		}
	}
	return nil
}
