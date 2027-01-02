package accounts

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/budget"
	"github.com/ReignBock/myfi/internal/financeday"
	"github.com/ReignBock/myfi/internal/money"
)

// A savings deposit repeats on each finance day of its person. The money in to the
// savings account from one finance day up to the day before the next counts toward the
// deposit of that period (moneyInto). The person can also tick the period Done before the
// money arrives.

// depositState is a deposit in the current period of its person's finance days.
// Arrived is the money in that counts. OnWay is a typed transfer that the bank has yet to
// report. Ticked means the person marked the period Done. Without Days the deposit counts
// nothing, and stopped has the reason.
type depositState struct {
	SavingsDeposit
	Days           financeday.Days
	Period         budget.Period
	Arrived, OnWay money.Cents
	Ticked         bool
	stopped        string
}

// Why a savings deposit counts nothing for now.
const (
	DepositNoFinanceDays = "no-finance-days" // its person has no finance days
	DepositOtherCurrency = "other-currency"  // one of its accounts is not in US dollars
	DepositNoAccess      = "no-access"       // its person lost access to myFi
	DepositHidden        = "hidden"          // one of its accounts is hidden
)

// stoppedMessage says each reason to the person who ticks the deposit.
var stoppedMessage = map[string]string{
	DepositNoFinanceDays: "Set your finance days first.",
	DepositOtherCurrency: "A savings deposit counts only while both accounts are in US dollars.",
	DepositNoAccess:      "A savings deposit counts only while its person has access.",
	DepositHidden:        "A savings deposit counts only while neither account is hidden.",
}

// toCome is what the savings account still gets in this period. A tick does not change
// it: the money is on its way then.
func (d depositState) toCome() money.Cents {
	if len(d.Days) == 0 {
		return 0
	}
	return max(0, d.Amount-d.Arrived)
}

// allocated is what the person still has to set aside in the From account for this
// period. A typed transfer has left that account already.
func (d depositState) allocated() money.Cents {
	if len(d.Days) == 0 || d.Ticked {
		return 0
	}
	return max(0, d.Amount-d.Arrived-d.OnWay)
}

// depositStateOf returns the deposit into a savings account as it is today, or nil
// without one. Whether a viewer may see it is for the caller to check.
func depositStateOf(ctx context.Context, q querier, accountID int64, today time.Time) (*depositState, error) {
	d, err := readDeposit(ctx, q, accountID)
	if err != nil || d == nil {
		return nil, err
	}
	out := &depositState{SavingsDeposit: *d}
	if out.stopped, err = depositStopped(ctx, q, *d); err != nil {
		return nil, err
	}
	if out.stopped != "" {
		return out, nil
	}
	if out.Days, err = financeDaysOf(ctx, q, d.Person); err != nil {
		return nil, err
	}
	period, ok := budget.PeriodOf(today, out.Days)
	if !ok {
		out.stopped = DepositNoFinanceDays
		return out, nil
	}
	out.Period = period
	interest, err := interestOf(ctx, q, accountID)
	if err != nil {
		return nil, err
	}
	in, err := moneyInto(ctx, q, accountID, interest, period, today)
	if err != nil {
		return nil, err
	}
	for _, a := range in {
		out.Arrived += a.amount
	}
	if out.OnWay, err = onWayInto(ctx, q, accountID, interest, period, today); err != nil {
		return nil, err
	}
	if err := q.QueryRow(ctx, `select exists (select 1 from savings_deposit_ticks where account_id = $1 and on_day between $2 and $3)`,
		accountID, period.Start, period.End).Scan(&out.Ticked); err != nil {
		return nil, fmt.Errorf("read the ticks of account %d: %w", accountID, err)
	}
	return out, nil
}

// ownDeposit is a deposit of one person that counts today, with the names of its accounts.
// typed are the transfers into the savings account that wait for the bank. Only the finance
// day reads them.
type ownDeposit struct {
	depositState
	name, from string
	typed      []typedTransfer
}

// typedTransfer is one date of a transfer that a person typed in one account, while the
// bank has yet to report its other side in another. The other side is an expected
// transaction. in is the half that reaches the savings account. A transfer of which that
// half was typed for a later day, and that has its other side, has in alone.
type typedTransfer struct {
	typed, expected, in transferHalf
}

// transferHalf is one side of a transfer. id is its transaction.
type transferHalf struct {
	id      int64
	account int64
	on      time.Time
	amount  money.Cents
}

// typedInto adds up the typed transfers that reach the savings account after today in the
// period of the finance day on. What was to arrive by today is on its way, and allocated
// leaves it out already.
func (d ownDeposit) typedInto(on, today time.Time) money.Cents {
	var sum money.Cents
	for _, t := range d.typed {
		if d.arrivesIn(t, on, today) {
			sum += t.in.amount
		}
	}
	return sum
}

func (d ownDeposit) arrivesIn(t typedTransfer, on, today time.Time) bool {
	p, ok := budget.PeriodOf(on, d.Days)
	return ok && t.in.on.After(today) && !t.in.on.Before(p.Start) && !t.in.on.After(p.End)
}

// move is what the deposit itself moves on today or on a later finance day: what is still to
// set aside for that period, less the typed transfers of it.
func (d ownDeposit) move(on, today time.Time) money.Cents {
	amount := d.Amount
	if on.Equal(today) {
		amount = d.allocated()
	}
	return max(0, amount-d.typedInto(on, today))
}

// typedTransfers lists the typed transfers into a savings account through end, whichever of
// the two accounts they were typed in, and those typed for a later day in it. The expected
// side can repeat: each later date is a transfer on that day. Once the bank reports a date,
// the next one is an expected transaction of its own and no transfer (closeExpected).
func typedTransfers(ctx context.Context, q querier, accountID int64, today, end time.Time) ([]typedTransfer, error) {
	rows, err := q.Query(ctx, `select e.id, e.account_id, e.posted_on, e.amount_cents, e.repeat, e.repeat_anchor, h.id, h.account_id, h.posted_on, h.amount_cents
		from transactions e join transactions h on h.id = e.other_side_id
		where e.account_id = $1 and e.amount_cents > 0 or h.account_id = $1 and h.amount_cents > 0 order by e.posted_on, e.id`, accountID)
	if err != nil {
		return nil, fmt.Errorf("list the typed transfers into account %d: %w", accountID, err)
	}
	var out []typedTransfer
	var side Transaction
	var half transferHalf
	if _, err := pgx.ForEachRow(rows, []any{&side.ID, &side.AccountID, &side.PostedOn, &side.Amount, &side.Repeat, &side.RepeatAnchor,
		&half.id, &half.account, &half.on, &half.amount}, func() error {
		for _, on := range expectedDates(side, today, end) {
			t := typedTransfer{typed: half, expected: transferHalf{side.ID, side.AccountID, on, side.Amount}}
			if !on.Equal(side.PostedOn) {
				t.typed.on = on
			}
			t.in = t.expected
			if t.typed.amount > 0 {
				t.in = t.typed
			}
			out = append(out, t)
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("list the typed transfers into account %d: %w", accountID, err)
	}
	rows, err = q.Query(ctx, `select t.id, t.account_id, t.posted_on, t.amount_cents from transactions t join transfer_pairs p on p.in_transaction_id = t.id
		where t.account_id = $1 and t.source = 'manual' and t.posted_on > $2 and t.posted_on <= $3 order by t.posted_on, t.id`, accountID, today, end)
	if err != nil {
		return nil, fmt.Errorf("list the transfers typed ahead into account %d: %w", accountID, err)
	}
	if _, err := pgx.ForEachRow(rows, []any{&half.id, &half.account, &half.on, &half.amount}, func() error {
		out = append(out, typedTransfer{in: half})
		return nil
	}); err != nil {
		return nil, fmt.Errorf("list the transfers typed ahead into account %d: %w", accountID, err)
	}
	return out, nil
}

// step is the deposit as a step of the current finance day.
func (d ownDeposit) step() DepositStep {
	left := d.allocated()
	return DepositStep{AccountID: d.AccountID, AccountName: d.name, FromAccountID: d.FromAccountID, FromName: d.from,
		Amount: d.Amount, Left: left, Done: left == 0, Ticked: d.Ticked, Arrived: d.toCome() == 0}
}

// depositsOf lists the deposits of a person that count today, by the name of the savings
// account. Each has the finance days of that person.
func depositsOf(ctx context.Context, q querier, person money.PersonID, today time.Time) ([]ownDeposit, error) {
	rows, err := q.Query(ctx, `select d.account_id, coalesce(a.display_name, a.name), coalesce(f.display_name, f.name)
		from savings_deposits d join accounts a on a.id = d.account_id join accounts f on f.id = d.from_account_id
		where d.person_id = $1 order by lower(coalesce(a.display_name, a.name)), a.id`, int64(person))
	if err != nil {
		return nil, fmt.Errorf("list savings deposits: %w", err)
	}
	all, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ownDeposit, error) {
		var d ownDeposit
		err := r.Scan(&d.AccountID, &d.name, &d.from)
		return d, err
	})
	if err != nil {
		return nil, fmt.Errorf("list savings deposits: %w", err)
	}
	var out []ownDeposit
	for _, d := range all {
		state, err := depositStateOf(ctx, q, d.AccountID, today)
		if err != nil {
			return nil, err
		}
		if state != nil && len(state.Days) > 0 {
			d.depositState = *state
			out = append(out, d)
		}
	}
	return out, nil
}

// depositStopped returns why a stored deposit counts nothing for now, whatever the finance
// days are, or "" when it counts.
func depositStopped(ctx context.Context, q querier, d SavingsDeposit) (string, error) {
	var dollars, hidden, access bool
	if err := q.QueryRow(ctx, `select (select bool_and(currency = $3) from accounts where id in ($1, $2)),
			(select bool_or(hidden) from accounts where id in ($1, $2)),
			(select access_removed_at is null from people where id = $4)`,
		d.AccountID, d.FromAccountID, usd, int64(d.Person)).Scan(&dollars, &hidden, &access); err != nil {
		return "", fmt.Errorf("check the savings deposit of account %d: %w", d.AccountID, err)
	}
	switch {
	case !access:
		return DepositNoAccess, nil
	case !dollars:
		return DepositOtherCurrency, nil
	case hidden:
		return DepositHidden, nil
	}
	return "", nil
}

// finishedPeriods returns the last n periods that ended before today, newest first, or
// nothing without finance days.
func finishedPeriods(days financeday.Days, today time.Time, n int) []budget.Period {
	p, ok := budget.PeriodOf(today, days)
	if !ok || n < 1 {
		return nil
	}
	periods := make([]budget.Period, n)
	for i := range periods {
		p, _ = budget.PeriodOf(p.Start.AddDate(0, 0, -1), days)
		periods[i] = p
	}
	return periods
}

// depositTotals adds the money in of each of the periods, which follow one another, newest
// first. It needs no deposit. ids are the transactions that it added. Whether a viewer may see
// them, and the currency, are for the caller to check.
func depositTotals(ctx context.Context, q querier, accountID int64, periods []budget.Period, today time.Time) (totals []money.Cents, ids []int64, err error) {
	if len(periods) == 0 {
		return nil, nil, nil
	}
	interest, err := interestOf(ctx, q, accountID)
	if err != nil {
		return nil, nil, err
	}
	in, err := moneyInto(ctx, q, accountID, interest, budget.Period{Start: periods[len(periods)-1].Start, End: periods[0].End}, today)
	if err != nil {
		return nil, nil, err
	}
	totals = make([]money.Cents, len(periods))
	for _, a := range in {
		i := slices.IndexFunc(periods, func(p budget.Period) bool { return !a.on.Before(p.Start) })
		totals[i] += a.amount
		ids = append(ids, a.id)
	}
	return totals, ids, nil
}

// interestOf returns the IDs of a savings account's interest payments.
func interestOf(ctx context.Context, q querier, accountID int64) (map[int64]bool, error) {
	manual, err := savingsKind(ctx, q, accountID)
	if err != nil {
		return nil, err
	}
	payments, err := interestPayments(ctx, q, accountID, manual)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]bool, len(payments))
	for _, p := range payments {
		out[p.TransactionID] = true
	}
	return out, nil
}

// arrival is money in that counts toward a deposit. id is its transaction.
type arrival struct {
	id     int64
	on     time.Time
	amount money.Cents
}

// moneyInto lists the money in to a savings account in a period that counts toward its
// deposit: posted, and in no link but that of a transfer. So pay, an expected deposit
// that arrived, and a refund linked to a bill or a payment do not count. Interest does
// not either. The other side of a typed transfer counts, also when it is stored as a
// match (matchExpected). Money that a person typed for a day to come is not in the
// balance yet.
func moneyInto(ctx context.Context, q querier, accountID int64, interest map[int64]bool, p budget.Period, today time.Time) ([]arrival, error) {
	rows, err := q.Query(ctx, `select t.id, t.posted_on, t.amount_cents from transactions t
		where t.account_id = $1 and t.amount_cents > 0 and not t.pending
		  and (t.source = 'synced' or t.source = 'manual' and t.posted_on <= $4)
		  and t.posted_on between $2 and $3
		  and not exists (select 1 from bill_links l where l.transaction_id = t.id)
		  and not exists (select 1 from payment_links l where l.transaction_id = t.id)
		  and not exists (select 1 from expected_matches m where m.transaction_id = t.id and m.other_side_id is null)
		order by t.posted_on, t.id`, accountID, p.Start, p.End, today)
	if err != nil {
		return nil, fmt.Errorf("list the money in to account %d: %w", accountID, err)
	}
	var out []arrival
	var id, amount int64
	var on time.Time
	if _, err := pgx.ForEachRow(rows, []any{&id, &on, &amount}, func() error {
		if !interest[id] {
			out = append(out, arrival{id, on, money.Cents(amount)})
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("list the money in to account %d: %w", accountID, err)
	}
	return out, nil
}

// onWayInto adds the transfers into a savings account that a person typed in another
// account, dated in a period and not after today, and that the bank has yet to report. A
// record of the bank in no link that fits one (fitsExpected) stands for it until a person
// answers, so the money counts once. Each record stands for one: of the same amount, else
// the nearest day, else the lower ID.
func onWayInto(ctx context.Context, q querier, accountID int64, interest map[int64]bool, p budget.Period, today time.Time) (money.Cents, error) {
	rows, err := q.Query(ctx, `select `+transactionColumns+` from transactions
		where account_id = $1 and other_side_id is not null and amount_cents > 0 order by id`, accountID)
	if err != nil {
		return 0, fmt.Errorf("list the transfers on their way to account %d: %w", accountID, err)
	}
	awaited, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Transaction, error) { return scanTransaction(r) })
	if err != nil {
		return 0, fmt.Errorf("list the transfers on their way to account %d: %w", accountID, err)
	}
	if len(awaited) == 0 {
		return 0, nil
	}
	records, err := openDeposits(ctx, q, []int64{accountID}, p.Start.AddDate(0, 0, -expectedDays), p.End.AddDate(0, 0, expectedDays))
	if err != nil {
		return 0, err
	}
	rejected, err := rejectedSides(ctx, q, accountID)
	if err != nil {
		return 0, err
	}
	for _, t := range records {
		if t.Source != SourceSynced || interest[t.ID] {
			continue
		}
		best := -1
		for i, e := range awaited {
			if !fitsExpected(t.Transaction, e) || rejected[[2]int64{t.ID, e.ID}] {
				continue
			}
			if best < 0 || closerSide(t.Transaction, e, awaited[best]) {
				best = i
			}
		}
		if best >= 0 {
			awaited = slices.Delete(awaited, best, best+1)
		}
	}
	var sum money.Cents
	for _, e := range awaited {
		if !e.PostedOn.Before(p.Start) && !e.PostedOn.After(p.End) && !e.PostedOn.After(today) {
			sum += e.Amount
		}
	}
	return sum, nil
}

// closerSide reports whether the bank's record t is more likely the other side a than b.
func closerSide(t, a, b Transaction) bool {
	if exact := a.Amount == t.Amount; exact != (b.Amount == t.Amount) {
		return exact
	}
	return daysBetween(t.PostedOn, a.PostedOn) < daysBetween(t.PostedOn, b.PostedOn)
}

// rejectedSides returns the pairs of a bank's record on an account and an expected
// transaction that a person said are not the same.
func rejectedSides(ctx context.Context, q querier, accountID int64) (map[[2]int64]bool, error) {
	out := map[[2]int64]bool{}
	err := collect(ctx, q, `select s.transaction_id, s.target_id from suggestions s join transactions t on t.id = s.transaction_id
		where t.account_id = $1 and s.target_kind = '`+TargetExpected+`' and s.state = 'rejected'`, accountID, func(r pgx.Rows) error {
		var pair [2]int64
		err := r.Scan(&pair[0], &pair[1])
		out[pair] = true
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("read the rejected suggestions of account %d: %w", accountID, err)
	}
	return out, nil
}

// TickSavingsDeposit marks the deposit into a savings account Done for the current
// period, before the money arrives, or takes that back. Only the deposit's person can:
// anyone else who sees the account gets ErrForbidden. ErrNotFound when the account has no
// deposit. A deposit that counts nothing is a ConflictError.
func (s *Service) TickSavingsDeposit(ctx context.Context, actor money.PersonID, accountID int64, done bool) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		return inAccount(ctx, tx, actor, accountID, RightsView, func(tx pgx.Tx, _ Rights) error {
			d, err := readDeposit(ctx, tx, accountID)
			if err != nil {
				return err
			}
			if d == nil {
				return ErrNotFound
			}
			if d.Person != actor {
				return ErrForbidden
			}
			if stopped, err := depositStopped(ctx, tx, *d); err != nil {
				return err
			} else if stopped != "" {
				return &ConflictError{Reason: stoppedMessage[stopped]}
			}
			days, err := financeDaysOf(ctx, tx, actor)
			if err != nil {
				return err
			}
			today := s.today()
			p, ok := budget.PeriodOf(today, days)
			if !ok {
				return &ConflictError{Reason: stoppedMessage[DepositNoFinanceDays]}
			}
			// The day of the tick stays in the period that holds today, whatever finance
			// days the person sets next. The first day of the period would not.
			sql, args := `insert into savings_deposit_ticks (account_id, on_day, person_id) values ($1, $2, $3) on conflict do nothing`,
				[]any{accountID, today, int64(actor)}
			if !done {
				sql, args = `delete from savings_deposit_ticks where account_id = $1 and on_day between $2 and $3`, []any{accountID, p.Start, p.End}
			}
			if _, err := tx.Exec(ctx, sql, args...); err != nil {
				return fmt.Errorf("tick the savings deposit of account %d: %w", accountID, err)
			}
			return nil
		})
	})
}
