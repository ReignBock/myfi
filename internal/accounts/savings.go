package accounts

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/match"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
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

func (r SavingsRate) record() rateRecord { return rateRecord{r.FromOn.Format(time.DateOnly), r.RateBP} }

// pickRecord is a savings account's interest pick as account history stores
// it.
type pickRecord struct {
	Description   string `json:"description"`
	TransactionID *int64 `json:"transactionId,omitempty"`
}

// rateOn is the typed rate on day: the rate of the row with the latest FromOn
// on or before day. It is false before the first row. The list may be in any
// order.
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
		on := months.DateOf(fromOn)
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
		on := months.DateOf(fromOn)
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

// dropSavings removes a savings account's rate rows, interest pick, interest
// marks and dismissed deposit suggestions, and adds the rows and the pick to rec.
// It is no longer the payoff account of any promotion.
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
		{"deposit dismissals", `delete from deposit_dismissals where account_id = $1`},
		{"payoff account of promotion accounts", `update account_details set payoff_account_id = null where payoff_account_id = $1`},
		{"payoff account of promotions", `update promotions set payoff_account_id = null where payoff_account_id = $1`},
	} {
		if _, err := tx.Exec(ctx, st.sql, id); err != nil {
			return fmt.Errorf("remove %s: %w", st.what, err)
		}
	}
	return nil
}

// Interest pick and interest mark history actions.
const (
	ActionInterestPicked   = "interest.picked"
	ActionInterestCleared  = "interest.cleared"
	ActionInterestMarked   = "interest.marked"
	ActionInterestUnmarked = "interest.unmarked"
)

// The first year SavingsFor reads.
const firstSavingsYear = 2000

// InterestPayment is one interest payment of a savings account. Amount is
// positive.
type InterestPayment struct {
	TransactionID int64
	On            time.Time
	Amount        money.Cents
	Description   string
}

// InterestPick is a synced savings account's interest pick: the description
// of the transaction the person picked, that transaction while it exists,
// and the newest interest payment, nil without one.
type InterestPick struct {
	Description   string
	TransactionID *int64
	Latest        *InterestPayment
}

// InterestMonth is the interest a savings account earned in one calendar
// month. Future is a month after the current one; Pending is the current
// month while its interest has not come and myFi knows what to look for.
type InterestMonth struct {
	Month           time.Month
	Amount          money.Cents
	Pending, Future bool
}

// Savings is a savings account's savings details for one calendar year:
// its rate rows (newest first) and the current one, the interest pick (nil
// on a manual account and before a pick), the interest earned each month
// (12 months, January first) and in the year, and every year with
// interest, newest first, always with the current year. Deposit is its savings
// deposit, nil without one.
type Savings struct {
	AccountID int64
	Manual    bool
	Rates     []SavingsRate
	Current   *SavingsRate
	Pick      *InterestPick
	Year      int
	Months    []InterestMonth
	YearTotal money.Cents
	Years     []int
	Check     RateCheck
	Deposit   *DepositDetails
}

// pickedRecord is an interest pick as the interest.picked and
// interest.cleared records store it. The transaction fields are absent once
// the picked transaction is removed.
type pickedRecord struct {
	Description   string       `json:"description"`
	TransactionID *int64       `json:"transactionId,omitempty"`
	PostedOn      string       `json:"postedOn,omitempty"`
	AmountCents   *money.Cents `json:"amountCents,omitempty"`
}

// markRecord is an interest mark as account history stores it.
type markRecord struct {
	TransactionID int64       `json:"transactionId"`
	PostedOn      string      `json:"postedOn"`
	AmountCents   money.Cents `json:"amountCents"`
	Description   string      `json:"description"`
	Interest      bool        `json:"interest"`
}

// isInterest reports whether a transaction is an interest payment. Only money
// in that is not expected or pending can be interest: sync replaces a pending
// row, mark and all. A mark decides either way. Without one, a synced
// transaction is interest when its description has the same words as the pick;
// a manual account has no pick.
func isInterest(source string, pending bool, amount money.Cents, description string, mark *bool, pick string, manual bool) bool {
	if amount <= 0 || source == SourceExpected || pending {
		return false
	}
	if mark != nil {
		return *mark
	}
	return !manual && pick != "" && source == SourceSynced && match.SameWords(description, pick)
}

// interestPayments lists a savings account's interest payments, oldest
// first. manual says the account is a manual one.
func interestPayments(ctx context.Context, q querier, accountID int64, manual bool) ([]InterestPayment, error) {
	var pick string
	if !manual {
		err := q.QueryRow(ctx, `select description from savings_interest where account_id = $1`, accountID).Scan(&pick)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("read interest pick: %w", err)
		}
	}
	rows, err := q.Query(ctx, `select t.id, t.posted_on, t.amount_cents, t.description, t.source, t.pending, m.interest
		from transactions t left join interest_marks m on m.transaction_id = t.id
		where t.account_id = $1 and t.amount_cents > 0 and t.source <> 'expected'
		order by t.posted_on, t.id`, accountID)
	if err != nil {
		return nil, fmt.Errorf("list interest payments: %w", err)
	}
	out := []InterestPayment{}
	var p InterestPayment
	var source string
	var pending bool
	var amount int64
	var mark *bool
	_, err = pgx.ForEachRow(rows, []any{&p.TransactionID, &p.On, &amount, &p.Description, &source, &pending, &mark}, func() error {
		p.Amount = money.Cents(amount)
		if isInterest(source, pending, p.Amount, p.Description, mark, pick, manual) {
			out = append(out, p)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list interest payments: %w", err)
	}
	return out, nil
}

// savingsKind reads whether an account is a manual one, and returns a
// ValidationError on transactionId unless it is a savings account.
func savingsKind(ctx context.Context, q querier, accountID int64) (manual bool, err error) {
	var kind string
	if err := q.QueryRow(ctx, `select kind, connection_id is null from accounts where id = $1`, accountID).Scan(&kind, &manual); err != nil {
		return false, fmt.Errorf("read account %d: %w", accountID, err)
	}
	if kind != KindSavings {
		return manual, &ValidationError{Field: "transactionId", Message: "Only a savings account has interest."}
	}
	return manual, nil
}

// fillInterest sets the Interest of each transaction of a savings account
// that is an interest payment. Other kinds are left alone.
func fillInterest(ctx context.Context, q querier, accountID int64, ts []Transaction) error {
	if len(ts) == 0 {
		return nil
	}
	manual, err := savingsKind(ctx, q, accountID)
	var v *ValidationError
	if errors.As(err, &v) {
		return nil
	}
	if err != nil {
		return err
	}
	payments, err := interestPayments(ctx, q, accountID, manual)
	if err != nil {
		return err
	}
	is := make(map[int64]bool, len(payments))
	for _, p := range payments {
		is[p.TransactionID] = true
	}
	for i := range ts {
		ts[i].Interest = is[ts[i].ID]
	}
	return nil
}

// readPick returns a savings account's pick as history stores it, nil
// without one.
func readPick(ctx context.Context, q querier, accountID int64) (*pickedRecord, error) {
	var r pickedRecord
	var on *time.Time
	var amount *int64
	err := q.QueryRow(ctx, `select s.description, t.id, t.posted_on, t.amount_cents
		from savings_interest s left join transactions t on t.id = s.transaction_id
		where s.account_id = $1`, accountID).Scan(&r.Description, &r.TransactionID, &on, &amount)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read interest pick: %w", err)
	}
	if on != nil {
		r.PostedOn = on.Format(time.DateOnly)
	}
	if amount != nil {
		c := money.Cents(*amount)
		r.AmountCents = &c
	}
	return &r, nil
}

// SetInterestPick picks a synced savings account's interest payment: a
// transaction on the account that is synced, posted and money in, whose
// description has words to match. It needs edit rights. A change writes a
// history row; picking the same transaction again writes nothing.
func (s *Service) SetInterestPick(ctx context.Context, actor money.PersonID, accountID, transactionID int64) error {
	return s.writeAccount(ctx, actor, accountID, RightsEdit, func(tx pgx.Tx, _ Rights) error {
		manual, err := savingsKind(ctx, tx, accountID)
		if err != nil {
			return err
		}
		if manual {
			return &ValidationError{Field: "transactionId", Message: "On a manual account, mark each interest payment."}
		}
		var acct, amount int64
		var on time.Time
		var desc, source string
		var pending bool
		err = tx.QueryRow(ctx, `select account_id, posted_on, amount_cents, description, source, pending from transactions where id = $1`,
			transactionID).Scan(&acct, &on, &amount, &desc, &source, &pending)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && acct != accountID {
			return &ValidationError{Field: "transactionId", Message: "Pick a transaction on this account."}
		}
		if err != nil {
			return fmt.Errorf("read transaction %d: %w", transactionID, err)
		}
		switch {
		case source != SourceSynced:
			return &ValidationError{Field: "transactionId", Message: "Pick a transaction the bank sent."}
		case pending:
			return &ValidationError{Field: "transactionId", Message: "Pick a transaction that has posted."}
		case amount <= 0:
			return &ValidationError{Field: "transactionId", Message: "Only money in can be interest."}
		case len(match.Words(desc)) == 0:
			return &ValidationError{Field: "transactionId", Message: "This description has nothing to match. Mark each interest payment instead."}
		}
		before, err := readPick(ctx, tx, accountID)
		if err != nil {
			return err
		}
		if before != nil && before.Description == desc && before.TransactionID != nil && *before.TransactionID == transactionID {
			return nil
		}
		if _, err := tx.Exec(ctx, `insert into savings_interest (account_id, description, transaction_id, picked_by, at)
			values ($1, $2, $3, $4, $5)
			on conflict (account_id) do update set description = excluded.description, transaction_id = excluded.transaction_id,
				picked_by = excluded.picked_by, at = excluded.at`,
			accountID, desc, transactionID, int64(actor), s.now()); err != nil {
			return fmt.Errorf("store interest pick: %w", err)
		}
		c := money.Cents(amount)
		after := pickedRecord{Description: desc, TransactionID: &transactionID, PostedOn: on.Format(time.DateOnly), AmountCents: &c}
		return record(ctx, tx, accountID, &actor, ActionInterestPicked, before, after)
	})
}

// ClearInterestPick removes a savings account's interest pick. It needs edit
// rights. ErrNotFound when there is no pick.
func (s *Service) ClearInterestPick(ctx context.Context, actor money.PersonID, accountID int64) error {
	return s.writeAccount(ctx, actor, accountID, RightsEdit, func(tx pgx.Tx, _ Rights) error {
		before, err := readPick(ctx, tx, accountID)
		if err != nil {
			return err
		}
		if before == nil {
			return ErrNotFound
		}
		if _, err := tx.Exec(ctx, `delete from savings_interest where account_id = $1`, accountID); err != nil {
			return fmt.Errorf("remove interest pick: %w", err)
		}
		return record(ctx, tx, accountID, &actor, ActionInterestCleared, before, nil)
	})
}

// readMark returns a transaction and its interest mark as history stores
// it, whether it is pending, and ok false when it has no mark.
func readMark(ctx context.Context, q querier, transactionID int64) (rec markRecord, source string, pending, ok bool, err error) {
	var on time.Time
	var amount int64
	var mark *bool
	err = q.QueryRow(ctx, `select t.posted_on, t.amount_cents, t.description, t.source, t.pending, m.interest
		from transactions t left join interest_marks m on m.transaction_id = t.id where t.id = $1`, transactionID).
		Scan(&on, &amount, &rec.Description, &source, &pending, &mark)
	if err != nil {
		return rec, "", false, false, fmt.Errorf("read transaction %d: %w", transactionID, err)
	}
	rec.TransactionID, rec.PostedOn, rec.AmountCents = transactionID, on.Format(time.DateOnly), money.Cents(amount)
	if mark != nil {
		rec.Interest = *mark
	}
	return rec, source, pending, mark != nil, nil
}

// MarkInterest marks a savings account's transaction as interest (true) or not
// interest (false), whatever the pick matches. It needs edit rights on the
// account. A pending transaction cannot be marked either way. Only money in
// that is not expected can be marked true. A change writes a history row; the
// same mark again writes nothing.
func (s *Service) MarkInterest(ctx context.Context, actor money.PersonID, transactionID int64, interest bool) error {
	acct, err := accountOfTransaction(ctx, s.db, transactionID)
	if err != nil {
		return err
	}
	return s.writeAccount(ctx, actor, acct, RightsEdit, func(tx pgx.Tx, _ Rights) error {
		// The transaction may have gone while we waited for the lock.
		if got, err := accountOfTransaction(ctx, tx, transactionID); err != nil || got != acct {
			return ErrNotFound
		}
		if _, err := savingsKind(ctx, tx, acct); err != nil {
			return err
		}
		cur, source, pending, marked, err := readMark(ctx, tx, transactionID)
		if err != nil {
			return err
		}
		// Sync replaces a pending row, so a mark on one would vanish.
		if pending {
			return &ValidationError{Field: "transactionId", Message: "Wait until this transaction has posted."}
		}
		if interest && (cur.AmountCents <= 0 || source == SourceExpected) {
			return &ValidationError{Field: "transactionId", Message: "Only money in can be interest."}
		}
		if marked && cur.Interest == interest {
			return nil
		}
		var before *markRecord
		if marked {
			b := cur
			before = &b
		}
		if _, err := tx.Exec(ctx, `insert into interest_marks (transaction_id, interest, marked_by, at) values ($1, $2, $3, $4)
			on conflict (transaction_id) do update set interest = excluded.interest, marked_by = excluded.marked_by, at = excluded.at`,
			transactionID, interest, int64(actor), s.now()); err != nil {
			return fmt.Errorf("store interest mark: %w", err)
		}
		after := cur
		after.Interest = interest
		return record(ctx, tx, acct, &actor, ActionInterestMarked, before, after)
	})
}

// ClearInterestMark removes a transaction's interest mark, so the pick
// decides again. It needs edit rights on the account. ErrNotFound when the
// transaction has no mark.
func (s *Service) ClearInterestMark(ctx context.Context, actor money.PersonID, transactionID int64) error {
	acct, err := accountOfTransaction(ctx, s.db, transactionID)
	if err != nil {
		return err
	}
	return s.writeAccount(ctx, actor, acct, RightsEdit, func(tx pgx.Tx, _ Rights) error {
		if got, err := accountOfTransaction(ctx, tx, transactionID); err != nil || got != acct {
			return ErrNotFound
		}
		cur, _, _, marked, err := readMark(ctx, tx, transactionID)
		if err != nil {
			return err
		}
		if !marked {
			return ErrNotFound
		}
		if _, err := tx.Exec(ctx, `delete from interest_marks where transaction_id = $1`, transactionID); err != nil {
			return fmt.Errorf("remove interest mark: %w", err)
		}
		return record(ctx, tx, acct, &actor, ActionInterestUnmarked, cur, nil)
	})
}

// SavingsFor returns a savings account's savings details for a calendar year, 0
// meaning the current one. Anyone who can see the account can read them. A year
// before 2000 or after the current year is a ValidationError on year; other
// kinds are a ConflictError. Check is the rate check of the newest interest
// payment.
func (s *Service) SavingsFor(ctx context.Context, actor money.PersonID, accountID int64, year int) (Savings, error) {
	today := s.today()
	if year == 0 {
		year = today.Year()
	}
	var out Savings
	err := s.readAccount(ctx, actor, accountID, RightsView, func(tx pgx.Tx, _ Rights) error {
		if year < firstSavingsYear || year > today.Year() {
			return &ValidationError{Field: "year", Message: fmt.Sprintf("Pick a year from %d to %d.", firstSavingsYear, today.Year())}
		}
		manual, err := savingsKind(ctx, tx, accountID)
		var v *ValidationError
		if errors.As(err, &v) {
			return &ConflictError{Reason: "Only a savings account has savings details."}
		}
		if err != nil {
			return err
		}
		out = Savings{AccountID: accountID, Manual: manual, Year: year}
		if out.Rates, err = readSavingsRates(ctx, tx, accountID); err != nil {
			return err
		}
		// The current rate is rateOn today. Rates are newest first, so the
		// first that has started is current.
		for i := range out.Rates {
			if !out.Rates[i].FromOn.After(today) {
				r := out.Rates[i]
				out.Current = &r
				break
			}
		}
		payments, err := interestPayments(ctx, tx, accountID, manual)
		if err != nil {
			return err
		}
		if out.Deposit, err = depositDetails(ctx, tx, actor, accountID, today); err != nil {
			return err
		}
		if out.Check, err = rateCheckOf(ctx, tx, accountID, manual, payments); err != nil {
			return err
		}
		lookFor := false
		if !manual {
			pick, err := readPick(ctx, tx, accountID)
			if err != nil {
				return err
			}
			if pick != nil {
				lookFor = true
				out.Pick = &InterestPick{Description: pick.Description, TransactionID: pick.TransactionID}
				if n := len(payments); n > 0 {
					latest := payments[n-1]
					out.Pick.Latest = &latest
				}
			}
		}
		if !lookFor {
			if err := tx.QueryRow(ctx, `select exists (select 1 from interest_marks m join transactions t on t.id = m.transaction_id
				where t.account_id = $1 and m.interest)`, accountID).Scan(&lookFor); err != nil {
				return fmt.Errorf("read interest marks: %w", err)
			}
		}
		out.Months = make([]InterestMonth, 12)
		paid := make([]bool, 12)
		years := map[int]bool{today.Year(): true}
		for _, p := range payments {
			years[p.On.Year()] = true
			if p.On.Year() == year {
				out.Months[p.On.Month()-1].Amount += p.Amount
				paid[p.On.Month()-1] = true
				out.YearTotal += p.Amount
			}
		}
		for i := range out.Months {
			m := &out.Months[i]
			m.Month = time.Month(i + 1)
			if year == today.Year() {
				m.Future = m.Month > today.Month()
				m.Pending = m.Month == today.Month() && !paid[i] && lookFor
			}
		}
		for y := range years {
			out.Years = append(out.Years, y)
		}
		slices.Sort(out.Years)
		slices.Reverse(out.Years)
		return nil
	})
	if err != nil {
		return Savings{}, err
	}
	return out, nil
}
