package accounts

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/budget"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// PaySource is pay that arrives in a checking or savings account on a schedule.
// Schedule is weekly, biweekly, semimonthly or monthly. Day1 is the day of the
// month for monthly and semimonthly pay and Day2 the second day of semimonthly
// pay, Day1 before Day2; unused days are 0. StoppedOn, when set, is the first
// day without pay. ClosedDay is what a pay date on a weekend or bank holiday
// does: budget.ClosedBefore, ClosedAfter or ClosedKeep. Amount is positive. AskFrom is the first pay date myFi asks
// about when no deposit arrives.
type PaySource struct {
	ID         int64
	AccountID  int64
	Name       string
	Amount     money.Cents
	Schedule   string
	Day1, Day2 int
	StartOn    time.Time
	StoppedOn  *time.Time
	ClosedDay  string
	AskFrom    time.Time
}

// PayDates returns the schedule the pay source pays on.
func (p PaySource) PayDates() budget.Schedule {
	return budget.Schedule{Kind: p.Schedule, Day1: p.Day1, Day2: p.Day2, Start: p.StartOn, Stop: p.StoppedOn, ClosedDay: p.ClosedDay}
}

// PaySourceInput adds or changes a pay source. Its fields are those of
// PaySource. Semimonthly days may come in either order. An empty ClosedDay is
// budget.ClosedBefore.
type PaySourceInput struct {
	Name       string
	Amount     money.Cents
	Schedule   string
	Day1, Day2 int
	StartOn    time.Time
	StoppedOn  *time.Time
	ClosedDay  string
}

// minPayStart is the earliest first pay date. It keeps the schedule's day
// counts in range (budget.daysBetween counts with a Duration).
var minPayStart = time.Date(2000, time.January, 1, 0, 0, 0, 0, time.UTC)

func (in PaySourceInput) validate() (PaySourceInput, error) {
	bad := func(field, msg string) (PaySourceInput, error) {
		return PaySourceInput{}, &ValidationError{Field: field, Message: msg}
	}
	in.Name = strings.TrimSpace(in.Name)
	if n := utf8.RuneCountInString(in.Name); n < 1 || n > maxName {
		return bad("name", "A name is 1 to 60 characters.")
	}
	if in.Amount < 1 || in.Amount > money.MaxBillCents {
		return bad("amountCents", "Enter an amount from $0.01 to $999,999,999.99.")
	}
	validDay := func(d int) bool { return d >= 1 && d <= 31 }
	switch in.Schedule {
	case budget.Weekly, budget.Biweekly:
		if in.Day1 != 0 {
			return bad("day1", "Pay every week or every two weeks takes no day of the month.")
		}
		if in.Day2 != 0 {
			return bad("day2", "Pay every week or every two weeks takes no day of the month.")
		}
	case budget.Monthly:
		if !validDay(in.Day1) {
			return bad("day1", "Choose a day from 1 to 31.")
		}
		if in.Day2 != 0 {
			return bad("day2", "Monthly pay takes one day.")
		}
	case budget.Semimonthly:
		if !validDay(in.Day1) {
			return bad("day1", "Choose a day from 1 to 31.")
		}
		if !validDay(in.Day2) || in.Day2 == in.Day1 {
			return bad("day2", "Choose a second, different day from 1 to 31.")
		}
		in.Day1, in.Day2 = min(in.Day1, in.Day2), max(in.Day1, in.Day2)
	default:
		return bad("schedule", "Choose weekly, biweekly, semimonthly, or monthly.")
	}
	if in.StartOn.IsZero() {
		return bad("startOn", "Enter the first pay date.")
	}
	in.StartOn = months.DateOf(in.StartOn)
	if in.StartOn.Before(minPayStart) {
		return bad("startOn", "Enter a first pay date in 2000 or later.")
	}
	in.StoppedOn = dateOfPtr(in.StoppedOn)
	if in.StoppedOn != nil && !in.StoppedOn.After(in.StartOn) {
		return bad("stoppedOn", "The stop date comes after the start date.")
	}
	switch in.ClosedDay {
	case "":
		in.ClosedDay = budget.ClosedBefore
	case budget.ClosedBefore, budget.ClosedAfter, budget.ClosedKeep:
	default:
		return bad("closedDay", "Choose before, after, or keep.")
	}
	return in, nil
}

// payRecord is a pay source as budget history stores it.
type payRecord struct {
	ID        int64       `json:"id"`
	AccountID int64       `json:"accountId"`
	Name      string      `json:"name"`
	Amount    money.Cents `json:"amountCents"`
	Schedule  string      `json:"schedule"`
	Day1      int         `json:"day1,omitempty"`
	Day2      int         `json:"day2,omitempty"`
	StartOn   string      `json:"startOn"`
	StoppedOn *string     `json:"stoppedOn,omitempty"`
	ClosedDay string      `json:"closedDay"`
}

func (p PaySource) record() payRecord {
	return payRecord{p.ID, p.AccountID, p.Name, p.Amount, p.Schedule, p.Day1, p.Day2, p.StartOn.Format("2006-01-02"), dateString(p.StoppedOn), p.ClosedDay}
}

// paySourcesOf returns the pay sources of the given accounts, by name.
func paySourcesOf(ctx context.Context, q querier, accountIDs []int64) ([]PaySource, error) {
	rows, err := q.Query(ctx, `select `+payColumns+` from pay_sources where account_id = any($1) order by lower(name), id`, accountIDs)
	if err != nil {
		return nil, fmt.Errorf("list pay sources: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (PaySource, error) { return scanPaySource(r) })
	if err != nil {
		return nil, fmt.Errorf("list pay sources: %w", err)
	}
	return out, nil
}

const payColumns = `id, account_id, name, amount_cents, schedule, coalesce(day1, 0), coalesce(day2, 0), start_on, stopped_on, closed_day, ask_from`

func scanPaySource(row pgx.Row) (PaySource, error) {
	var p PaySource
	var amount int64
	err := row.Scan(&p.ID, &p.AccountID, &p.Name, &amount, &p.Schedule, &p.Day1, &p.Day2, &p.StartOn, &p.StoppedOn, &p.ClosedDay, &p.AskFrom)
	p.Amount = money.Cents(amount)
	return p, err
}

// AddPaySource adds a pay source to a checking or savings account. It needs
// edit rights on the account, and records pay.added in the history of the
// account's panel.
func (s *Service) AddPaySource(ctx context.Context, actor money.PersonID, accountID int64, in PaySourceInput) (PaySource, error) {
	var out PaySource
	err := s.writeAccount(ctx, actor, accountID, RightsEdit, func(tx pgx.Tx, _ Rights) error {
		v, err := in.validate()
		if err != nil {
			return err
		}
		if err := checkPayAccount(ctx, tx, accountID); err != nil {
			return err
		}
		out, err = scanPaySource(tx.QueryRow(ctx, `insert into pay_sources (account_id, name, amount_cents, schedule, day1, day2, start_on, stopped_on, closed_day, ask_from)
			values ($1, $2, $3, $4, nullif($5, 0), nullif($6, 0), $7, $8, $9, $10) returning `+payColumns,
			accountID, v.Name, int64(v.Amount), v.Schedule, v.Day1, v.Day2, v.StartOn, v.StoppedOn, v.ClosedDay, s.today().AddDate(0, 0, -payLateDays)))
		if err != nil {
			return fmt.Errorf("add pay source: %w", err)
		}
		return recordPay(ctx, tx, actor, accountID, ActionPayAdded, nil, &out)
	})
	if err != nil {
		return PaySource{}, err
	}
	s.matchAfterPay(ctx, accountID)
	return out, nil
}

// checkPayAccount checks that pay can arrive in an account: checking or
// savings, not hidden, in US dollars. Anything else is a ValidationError on
// accountId, as no panel would show the pay.
func checkPayAccount(ctx context.Context, q querier, accountID int64) error {
	var kind, currency string
	var hidden bool
	if err := q.QueryRow(ctx, `select kind, currency, hidden from accounts where id = $1`, accountID).Scan(&kind, &currency, &hidden); err != nil {
		return fmt.Errorf("read account %d: %w", accountID, err)
	}
	if kind != KindChecking && kind != KindSavings {
		return &ValidationError{Field: "accountId", Message: "Pay arrives in a checking or savings account."}
	}
	if hidden || currency != usd {
		return &ValidationError{Field: "accountId", Message: "Pay arrives in a US dollar account that is not hidden."}
	}
	return nil
}

// UpdatePaySource changes a pay source. It stays in its account, which must
// still take pay (checkPayAccount); when it no longer does, the refusal says
// to remove the pay source. It needs edit rights on the account. A
// change records pay.updated; the same values record nothing.
func (s *Service) UpdatePaySource(ctx context.Context, actor money.PersonID, id int64, in PaySourceInput) (PaySource, error) {
	var out PaySource
	err := s.writePay(ctx, actor, id, func(tx pgx.Tx, cur PaySource) error {
		v, err := in.validate()
		if err != nil {
			return err
		}
		if err := checkPayAccount(ctx, tx, cur.AccountID); err != nil {
			// The pay counts in no panel now, so a change cannot help.
			if ve := (*ValidationError)(nil); errors.As(err, &ve) {
				return &ValidationError{Field: ve.Field, Message: "This account no longer takes pay: it is hidden, " +
					"not in US dollars, or not checking or savings. Remove the pay source."}
			}
			return err
		}
		out = PaySource{ID: cur.ID, AccountID: cur.AccountID, Name: v.Name, Amount: v.Amount, Schedule: v.Schedule,
			Day1: v.Day1, Day2: v.Day2, StartOn: v.StartOn, StoppedOn: v.StoppedOn, ClosedDay: v.ClosedDay, AskFrom: cur.AskFrom}
		if reflect.DeepEqual(out.record(), cur.record()) {
			out = cur
			return nil
		}
		out, err = scanPaySource(tx.QueryRow(ctx, `update pay_sources set name = $2, amount_cents = $3, schedule = $4,
				day1 = nullif($5, 0), day2 = nullif($6, 0), start_on = $7, stopped_on = $8, closed_day = $9
			where id = $1 returning `+payColumns, id, v.Name, int64(v.Amount), v.Schedule, v.Day1, v.Day2, v.StartOn, v.StoppedOn, v.ClosedDay))
		if err != nil {
			return fmt.Errorf("change pay source: %w", err)
		}
		return recordPay(ctx, tx, actor, cur.AccountID, ActionPayUpdated, &cur, &out)
	})
	if err != nil {
		return PaySource{}, err
	}
	s.matchAfterPay(ctx, out.AccountID)
	return out, nil
}

// RemovePaySource removes a pay source. Deposits matched to it keep their
// match. It needs edit rights on the account,
// and records pay.removed.
func (s *Service) RemovePaySource(ctx context.Context, actor money.PersonID, id int64) error {
	return s.writePay(ctx, actor, id, func(tx pgx.Tx, cur PaySource) error {
		if _, err := tx.Exec(ctx, `delete from suggestions where target_kind = $1 and target_id = $2`, TargetPay, id); err != nil {
			return fmt.Errorf("remove pay suggestions: %w", err)
		}
		if _, err := tx.Exec(ctx, `delete from pay_sources where id = $1`, id); err != nil {
			return fmt.Errorf("remove pay source: %w", err)
		}
		return recordPay(ctx, tx, actor, cur.AccountID, ActionPayRemoved, &cur, nil)
	})
}

// writePay runs fn on a pay source holding its account's lock, after checking
// edit rights there. A missing pay source, or one the actor cannot see, is
// ErrNotFound.
func (s *Service) writePay(ctx context.Context, actor money.PersonID, id int64, fn func(tx pgx.Tx, cur PaySource) error) error {
	var acct int64
	err := s.db.QueryRow(ctx, `select account_id from pay_sources where id = $1`, id).Scan(&acct)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("find pay source %d: %w", id, err)
	}
	return s.writeAccount(ctx, actor, acct, RightsEdit, func(tx pgx.Tx, _ Rights) error {
		cur, err := scanPaySource(tx.QueryRow(ctx, `select `+payColumns+` from pay_sources where id = $1 and account_id = $2`, id, acct))
		if errors.Is(err, pgx.ErrNoRows) {
			// It went while we waited for the lock.
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read pay source %d: %w", id, err)
		}
		return fn(tx, cur)
	})
}

// recordPay records a pay source change in the history of the panel its
// account is in now.
func recordPay(ctx context.Context, tx pgx.Tx, actor money.PersonID, accountID int64, action string, before, after *PaySource) error {
	set, err := membersOfAccount(ctx, tx, accountID)
	if err != nil {
		return err
	}
	var b, a any
	if before != nil {
		b = before.record()
	}
	if after != nil {
		a = after.record()
	}
	return recordBudget(ctx, tx, set, actor, action, b, a)
}
