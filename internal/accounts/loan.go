package accounts

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/financeday"
	"github.com/ReignBock/myfi/internal/money"
)

// LoanPayment is one payment on a loan's page: a past one on a due date, or a
// future one from the schedule. Paid is the whole payment, escrow included,
// positive. Extra is the principal above the schedule's for that month.
// Estimated is true when the split is worked out from the rate rather than
// from the loan's balances; every future payment is estimated. A past due
// date with no payment has Paid 0 and an empty split.
type LoanPayment struct {
	On        time.Time
	Paid      money.Cents
	Split     money.PaymentSplit
	Extra     money.Cents
	Estimated bool
	Future    bool
}

// LoanSummary is what a loan's page shows (plan decision L9). Balance is
// today's balance with the bank's sign: negative when owed. Payment is the
// statement payment, escrow included, and Escrow today's escrow. Payments
// are oldest first, past then future. InterestPaid, PaidCount and
// EstimatedCount cover the past payments with money paid; InterestToCome the
// future ones. EndOn is the last payment's date, zero when the loan is never
// paid off. StatedEndOn is the end the details state, given only when it is
// a month or more from EndOn. StartKnown is true when the months before myFi
// had the account come from the original amount. NeverPaid is true when the
// payment does not cover the interest: then there are no future payments.
// Comparison is filled when an extra amount and a savings rate are given.
type LoanSummary struct {
	AccountID                 int64
	Balance                   money.Cents
	RateBP                    money.RateBP
	Payment, Escrow           money.Cents
	Payments                  []LoanPayment
	InterestPaid              money.Cents
	InterestToCome            money.Cents
	PaidCount, EstimatedCount int
	EndOn                     time.Time
	StatedEndOn               *time.Time
	StartKnown, NeverPaid     bool
	Comparison                *money.Comparison
}

// LoanFor returns a loan's summary. Anyone who can see the account can read
// it. extra, from 1 cent to $999,999,999.99, redraws the future payments
// with that much more principal each month; with savingsRate as well, 0 to
// 10000 basis points, Comparison weighs paying faster against saving. A
// savings rate alone changes nothing. An account that is not a loan with
// details is a ConflictError.
func (s *Service) LoanFor(ctx context.Context, actor money.PersonID, accountID int64, extra *money.Cents, savingsRate *money.RateBP) (LoanSummary, error) {
	if extra != nil && (*extra < 1 || *extra > money.MaxBillCents) {
		return LoanSummary{}, &ValidationError{Field: "extraCents", Message: "Enter an amount from $0.01 to $999,999,999.99."}
	}
	if savingsRate != nil && (*savingsRate < 0 || *savingsRate > money.MaxRateBP) {
		return LoanSummary{}, &ValidationError{Field: "savingsRateBp", Message: "Enter a rate from 0% to 100%."}
	}
	var out LoanSummary
	err := s.readAccount(ctx, actor, accountID, RightsView, func(tx pgx.Tx, _ Rights) error {
		a, err := s.readDueAccount(ctx, tx, accountID)
		if err != nil {
			return err
		}
		if a.kind != KindLoan {
			return &ConflictError{Reason: "Only a loan has a loan summary."}
		}
		det, err := readDetails(ctx, tx, accountID)
		if err != nil {
			return err
		}
		if det == nil || det.PaymentCents == nil {
			return &ConflictError{Reason: "Enter the loan's details first."}
		}
		out, err = loanSummary(ctx, tx, a, det, extra, savingsRate, s.today())
		return err
	})
	if err != nil {
		return LoanSummary{}, err
	}
	return out, nil
}

// loanSummary builds a loan's summary as LoanFor describes.
func loanSummary(ctx context.Context, q querier, a dueAccount, det *Details, extra *money.Cents, savingsRate *money.RateBP, today time.Time) (LoanSummary, error) {
	escrow, err := readEscrow(ctx, q, a.id)
	if err != nil {
		return LoanSummary{}, err
	}
	sum := LoanSummary{AccountID: a.id, RateBP: det.RateBP, Payment: *det.PaymentCents, Escrow: escrowOn(escrow, today), Payments: []LoanPayment{}}

	pastPayments, startKnown, err := loanPast(ctx, q, a, det, escrow, today)
	if err != nil {
		return LoanSummary{}, err
	}
	sum.StartKnown = startKnown
	for _, p := range pastPayments {
		sum.Payments = append(sum.Payments, p)
		if p.Paid > 0 {
			sum.InterestPaid += p.Split.Interest
			sum.PaidCount++
			if p.Estimated {
				sum.EstimatedCount++
			}
		}
	}

	owed, known, _, err := owedOn(ctx, q, a, det, nil, today, today)
	if err != nil {
		return LoanSummary{}, err
	}
	sum.Balance = -owed
	regular := toLoan(sum.Payment, sum.Escrow)
	if known && owed > 0 {
		perMonth := regular
		if extra != nil {
			perMonth += *extra
		}
		sched, err := money.Schedule(owed, det.RateBP, perMonth, money.MaxLoanMonths)
		switch {
		case errors.Is(err, money.ErrNeverPaid):
			sum.NeverPaid = true
		case err != nil:
			return LoanSummary{}, fmt.Errorf("schedule loan %d: %w", a.id, err)
		}
		on := today
		for _, split := range sched {
			on = nextDueDate(det.DueDay, on)
			split.Escrow = sum.Escrow
			sum.Payments = append(sum.Payments, LoanPayment{On: on, Paid: split.Principal + split.Interest + split.Escrow,
				Split: split, Estimated: true, Future: true})
			sum.InterestToCome += split.Interest
		}
		if extra != nil && savingsRate != nil && !sum.NeverPaid {
			c, err := money.Compare(owed, det.RateBP, regular, *extra, *savingsRate)
			if err != nil && !errors.Is(err, money.ErrNeverPaid) {
				return LoanSummary{}, fmt.Errorf("compare loan %d: %w", a.id, err)
			}
			if err == nil {
				sum.Comparison = &c
			}
		}
	}
	if n := len(sum.Payments); n > 0 && !sum.NeverPaid {
		sum.EndOn = sum.Payments[n-1].On
	}
	sum.StatedEndOn = statedEnd(det, sum.EndOn)
	return sum, nil
}

// nextDueDate returns the first due date after day.
func nextDueDate(dueDay int, day time.Time) time.Time {
	if d := financeday.OnDate(dueDay, day.Year(), day.Month()); d.After(day) {
		return d
	}
	n := time.Date(day.Year(), day.Month()+1, 1, 0, 0, 0, 0, time.UTC)
	return financeday.OnDate(dueDay, n.Year(), n.Month())
}

// statedEnd is the last payment date the details state: the term's last
// month counted from the first payment, or the payoff date. It is nil
// without one, or when it is within a month of end. With end zero (never
// paid off) any stated end is given.
func statedEnd(det *Details, end time.Time) *time.Time {
	var stated time.Time
	switch {
	case det.PayoffOn != nil:
		stated = dateOf(*det.PayoffOn)
	case det.TermMonths != nil && det.FirstPaymentOn != nil:
		f := *det.FirstPaymentOn
		m := time.Date(f.Year(), f.Month()+time.Month(*det.TermMonths-1), 1, 0, 0, 0, 0, time.UTC)
		stated = financeday.OnDate(f.Day(), m.Year(), m.Month())
	default:
		return nil
	}
	if !end.IsZero() && stated.After(end.AddDate(0, -1, 0)) && stated.Before(end.AddDate(0, 1, 0)) {
		return nil
	}
	return &stated
}

// loanPast lists a loan's past payments, one per due date through today. The
// dates start at FirstPaymentOn, else after the day myFi first has the
// account (since). Dates on or before since come from the schedule of
// OriginalCents, estimated, when both start fields are set (startKnown);
// otherwise they are left out. Later dates use the payments in
// (previous date, date] and the loan's balances.
func loanPast(ctx context.Context, q querier, a dueAccount, det *Details, escrow []Escrow, today time.Time) ([]LoanPayment, bool, error) {
	since, err := loanSince(ctx, q, a)
	if err != nil {
		return nil, false, err
	}
	var dates []time.Time
	if det.FirstPaymentOn != nil {
		first := dateOf(*det.FirstPaymentOn)
		if !first.After(today) {
			dates = append([]time.Time{first}, dueDatesIn(det.DueDay, first, today)...)
		}
	} else {
		dates = dueDatesIn(det.DueDay, since, today)
	}

	var sched []money.PaymentSplit
	startKnown := det.OriginalCents != nil && det.FirstPaymentOn != nil
	if startKnown {
		first := dateOf(*det.FirstPaymentOn)
		sched, err = money.Schedule(*det.OriginalCents, det.RateBP, toLoan(*det.PaymentCents, escrowOn(escrow, first)), money.MaxLoanMonths)
		if err != nil {
			startKnown = false
		}
	}

	var out []LoanPayment
	firstOwn := -1
	for i, d := range dates {
		if d.After(since) {
			firstOwn = i
			break
		}
		if startKnown && i < len(sched) {
			split := sched[i]
			split.Escrow = escrowOn(escrow, d)
			out = append(out, LoanPayment{On: d, Paid: split.Principal + split.Interest + split.Escrow, Split: split, Estimated: true})
		}
	}
	if firstOwn < 0 {
		return out, startKnown, nil
	}

	own := dates[firstOwn:]
	prevOf := func(i int) time.Time {
		if firstOwn+i > 0 {
			return dates[firstOwn+i-1]
		}
		return previousDueDate(det.DueDay, own[0])
	}
	paid, err := loanPaymentsIn(ctx, q, a, prevOf(0), today)
	if err != nil {
		return nil, false, err
	}
	for i, d := range own {
		prev := prevOf(i)
		var p LoanPayment
		p.On = d
		for len(paid) > 0 && !paid[0].on.After(d) {
			if paid[0].on.After(prev) {
				p.Paid += paid[0].amount
			}
			paid = paid[1:]
		}
		if p.Paid > 0 {
			if p, err = splitPayment(ctx, q, a, det, escrow, p, prev, since, today); err != nil {
				return nil, false, err
			}
		}
		out = append(out, p)
	}
	return out, startKnown, nil
}

// splitPayment splits a past payment due on p.On whose previous due date is
// prev. When the loan's balance on both days is known (a synced balance or a
// confirmed balance on that very day), principal is how much it went down
// and interest the rest after escrow, if that lies between 0 and the payment
// less escrow. Otherwise interest is a month's interest on what was owed at
// the start (on prev, or on since when that is later) and the split is
// estimated.
func splitPayment(ctx context.Context, q querier, a dueAccount, det *Details, escrow []Escrow, p LoanPayment, prev, since, today time.Time) (LoanPayment, error) {
	esc := min(escrowOn(escrow, p.On), p.Paid)
	rest := p.Paid - esc
	before, okBefore, err := balanceOnDay(ctx, q, a, prev)
	if err != nil {
		return p, err
	}
	after, okAfter, err := balanceOnDay(ctx, q, a, p.On)
	if err != nil {
		return p, err
	}
	var interest money.Cents
	exact := false
	if okBefore && okAfter {
		principal := owedOf(before) - owedOf(after)
		interest = rest - principal
		exact = interest >= 0 && interest <= rest
	}
	if !exact {
		start := prev
		if since.After(start) {
			start = since
		}
		owed, _, _, err := owedOn(ctx, q, a, det, nil, start, today)
		if err != nil {
			return p, err
		}
		if interest, err = money.MonthlyInterest(owed, det.RateBP); err != nil {
			return p, fmt.Errorf("interest of loan %d: %w", a.id, err)
		}
		interest = min(interest, rest)
	}
	p.Split = money.PaymentSplit{Principal: rest - interest, Interest: interest, Escrow: esc}
	p.Estimated = !exact
	scheduled := max(0, toLoan(*det.PaymentCents, escrowOn(escrow, p.On))-interest)
	p.Extra = max(0, p.Split.Principal-scheduled)
	return p, nil
}

// loanSince is the first day myFi has the loan: the earlier of the day the
// account was created and its first balance (synced, or confirmed for a
// manual loan).
func loanSince(ctx context.Context, q querier, a dueAccount) (time.Time, error) {
	since := dateOf(a.createdAt)
	sql := `select min(day) from account_balances where account_id = $1`
	if a.manual {
		sql = `select min(on_day) from confirmed_balances where account_id = $1 and promotion_id is null`
	}
	var first *time.Time
	if err := q.QueryRow(ctx, sql, a.id).Scan(&first); err != nil {
		return time.Time{}, fmt.Errorf("read first balance of account %d: %w", a.id, err)
	}
	if first != nil && first.Before(since) {
		since = dateOf(*first)
	}
	return since, nil
}

// balanceOnDay returns the loan's balance with the bank's sign on exactly
// day: the synced balance of that day, or a manual loan's latest balance
// confirmed on that day. ok is false when there is none.
func balanceOnDay(ctx context.Context, q querier, a dueAccount, day time.Time) (money.Cents, bool, error) {
	sql := `select balance_cents from account_balances where account_id = $1 and day = $2`
	if a.manual {
		sql = `select balance_cents from confirmed_balances where account_id = $1 and promotion_id is null and on_day = $2
			order by id desc limit 1`
	}
	var b int64
	err := q.QueryRow(ctx, sql, a.id, day).Scan(&b)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("read balance of account %d on %s: %w", a.id, day.Format("2006-01-02"), err)
	}
	return money.Cents(b), true, nil
}

// loanPaymentsIn returns a loan's payments after the day after, up to and
// including through, oldest first, each positive and escrow included. A
// synced loan's are its own posted positive transactions. A manual loan's
// are its positive moves as readMoves gives them: hand-entered transactions
// and linked payments (plan decision L9).
func loanPaymentsIn(ctx context.Context, q querier, a dueAccount, after, through time.Time) ([]move, error) {
	if a.manual {
		moves, err := readMoves(ctx, q, a.id, nil, after, through)
		if err != nil {
			return nil, err
		}
		var out []move
		for _, m := range moves {
			if m.amount > 0 {
				out = append(out, m)
			}
		}
		return out, nil
	}
	rows, err := q.Query(ctx, `select posted_on, amount_cents from transactions
		where account_id = $1 and source = 'synced' and not pending and amount_cents > 0
		  and posted_on > $2 and posted_on <= $3 order by posted_on, id`, a.id, after, through)
	if err != nil {
		return nil, fmt.Errorf("read payments of account %d: %w", a.id, err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (move, error) {
		var m move
		var amount int64
		err := r.Scan(&m.on, &amount)
		m.amount = money.Cents(amount)
		return m, err
	})
	if err != nil {
		return nil, fmt.Errorf("read payments of account %d: %w", a.id, err)
	}
	return out, nil
}
