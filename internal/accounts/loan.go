package accounts

import (
	"context"
	"errors"
	"fmt"
	"sort"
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
// today's balance with the bank's sign: negative when owed. BalancePredicted
// is true when it is a manual loan's prediction. Payment is the statement
// payment, escrow included, and Escrow today's escrow. Payments are oldest
// first, past then future. A payment made after the last due date is listed
// on the next due date, and the future starts after it. InterestPaid,
// PaidCount and EstimatedCount cover the past payments with money paid;
// InterestToCome the future ones. EndOn is the last payment's date: the last
// future one, or the last past one with money paid when nothing is owed;
// zero when the loan is never paid off or its balance is unknown.
// EndOnEstimated is true when EndOn is the last future payment, a
// projection. EscrowEntries are the loan's escrow entries, oldest first.
// StatedEndOn is the end the details state, given only when it is in
// another calendar month than EndOn. StartKnown is true when the months
// before myFi had the account come from the original amount. NeverPaid is
// true when the regular payment does not cover the interest: then there are
// no future payments and no comparison, whatever the extra. Otherwise
// Comparison is filled when an extra amount and a savings rate are given.
// SavingsChoices lists the actor's savings accounts with a current rate,
// largest balance first, then name, then ID; it is never nil (plan S10).
type LoanSummary struct {
	AccountID                 int64
	Balance                   money.Cents
	BalancePredicted          bool
	RateBP                    money.RateBP
	Payment, Escrow           money.Cents
	Payments                  []LoanPayment
	InterestPaid              money.Cents
	InterestToCome            money.Cents
	PaidCount, EstimatedCount int
	EndOn                     time.Time
	EndOnEstimated            bool
	EscrowEntries             []Escrow
	StatedEndOn               *time.Time
	StartKnown, NeverPaid     bool
	Comparison                *money.Comparison
	SavingsChoices            []SavingsChoice
}

// SavingsChoice is a savings account the loan comparison can use: one the
// actor sees, not hidden, in US dollars, with a current typed rate (an APY).
type SavingsChoice struct {
	AccountID int64
	Name      string
	Balance   money.Cents
	RateBP    money.RateBP
}

// LoanFor returns a loan's summary. Anyone who can see the account can read
// it. extra, from 1 cent to $999,999,999.99, redraws the future payments
// with that much more principal each month; with savingsRate as well, 0 to
// 10000 basis points and read as an APY, Comparison weighs paying faster
// against saving. A savings rate alone changes nothing. A rate at which the savings outgrow
// int64 cents is a ValidationError on savingsRateBp. An account that is not
// a loan with details is a ConflictError.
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
		if err != nil {
			return err
		}
		out.SavingsChoices, err = savingsChoices(ctx, tx, actor, s.today())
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
	sum := LoanSummary{AccountID: a.id, RateBP: det.RateBP, Payment: *det.PaymentCents, Escrow: escrowOn(escrow, today),
		Payments: []LoanPayment{}, EscrowEntries: escrow}

	pastPayments, startKnown, err := loanPast(ctx, q, a, det, escrow, today)
	if err != nil {
		return LoanSummary{}, err
	}
	sum.StartKnown = startKnown
	// The future starts after the last listed payment: today, or the next due
	// date when a payment made before it is listed.
	from := today
	var lastPaid time.Time
	for _, p := range pastPayments {
		sum.Payments = append(sum.Payments, p)
		if p.On.After(from) {
			from = p.On
		}
		if p.Paid > 0 {
			lastPaid = p.On
			sum.InterestPaid += p.Split.Interest
			sum.PaidCount++
			if p.Estimated {
				sum.EstimatedCount++
			}
		}
	}

	owed, known, predicted, err := owedOn(ctx, q, a, det, nil, today, today)
	if err != nil {
		return LoanSummary{}, err
	}
	sum.Balance, sum.BalancePredicted = -owed, predicted
	regular := toLoan(sum.Payment, sum.Escrow)
	if known && owed > 0 {
		// The regular payment decides whether the loan is ever paid off.
		if _, err := money.Schedule(owed, det.RateBP, regular, money.MaxLoanMonths); errors.Is(err, money.ErrNeverPaid) {
			sum.NeverPaid = true
		} else if err != nil {
			return LoanSummary{}, fmt.Errorf("schedule loan %d: %w", a.id, err)
		}
	}
	if known && owed > 0 && !sum.NeverPaid {
		perMonth := regular
		if extra != nil {
			perMonth += *extra
		}
		sched, err := money.Schedule(owed, det.RateBP, perMonth, money.MaxLoanMonths)
		if err != nil {
			return LoanSummary{}, fmt.Errorf("schedule loan %d: %w", a.id, err)
		}
		on := from
		for _, split := range sched {
			on = nextDueDate(det.DueDay, on)
			split.Escrow = sum.Escrow
			sum.Payments = append(sum.Payments, LoanPayment{On: on, Paid: split.Principal + split.Interest + split.Escrow,
				Split: split, Estimated: true, Future: true})
			sum.InterestToCome += split.Interest
			sum.EndOn, sum.EndOnEstimated = on, true
		}
		if extra != nil && savingsRate != nil {
			c, err := money.Compare(owed, det.RateBP, regular, *extra, *savingsRate)
			if errors.Is(err, money.ErrOverflow) {
				return LoanSummary{}, &ValidationError{Field: "savingsRateBp", Message: "The savings grow too large to count at this rate. Enter a lower rate."}
			}
			if err != nil {
				return LoanSummary{}, fmt.Errorf("compare loan %d: %w", a.id, err)
			}
			sum.Comparison = &c
		}
	}
	if known && owed == 0 {
		sum.EndOn = lastPaid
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
// without one, or when it is in the same calendar month as end. With end
// zero (never paid off) any stated end is given.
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
	if !end.IsZero() && monthNumber(stated) == monthNumber(end) {
		return nil
	}
	return &stated
}

// monthNumber counts calendar months from year 0.
func monthNumber(t time.Time) int { return t.Year()*12 + int(t.Month()) - 1 }

// loanPast lists a loan's past payments, one per due date through today,
// and one on the next due date when payments were made since the last. The
// dates start at FirstPaymentOn, else after the day myFi first has the
// account (since). Dates on or before since come from the schedule of
// OriginalCents, estimated, when both start fields are set (startKnown);
// otherwise they are left out. Later dates use the payments in
// (previous date, date] and the loan's balances; the next due date's use those
// up to today and today's balance.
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
		switch {
		case errors.Is(err, money.ErrNeverPaid):
			startKnown = false
		case err != nil:
			return nil, false, fmt.Errorf("schedule loan %d from its original amount: %w", a.id, err)
		}
	}

	// The next due date takes the payments made after the last one, up to
	// today; it is listed only when there are any.
	next := nextDueDate(det.DueDay, today)
	if det.FirstPaymentOn != nil && det.FirstPaymentOn.After(today) {
		next = dateOf(*det.FirstPaymentOn)
	}
	dates = append(dates, next)
	pending := len(dates) - 1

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

	prevOf := func(i int) time.Time {
		if i > 0 {
			return dates[i-1]
		}
		return previousDueDate(det.DueDay, dates[0])
	}
	paid, err := loanPaymentsIn(ctx, q, a, prevOf(firstOwn), today)
	if err != nil {
		return nil, false, err
	}
	for i := firstOwn; i < len(dates); i++ {
		prev, p := prevOf(i), LoanPayment{On: dates[i]}
		for len(paid) > 0 && !paid[0].on.After(p.On) {
			if paid[0].on.After(prev) {
				p.Paid += paid[0].amount
			}
			paid = paid[1:]
		}
		if i == pending && p.Paid == 0 {
			break
		}
		if p.Paid > 0 {
			// The pending payment's later bound is today's balance.
			through := p.On
			if i == pending {
				through = today
			}
			if p, err = splitPayment(ctx, q, a, det, escrow, p, prev, through, since, today); err != nil {
				return nil, false, err
			}
		}
		out = append(out, p)
	}
	return out, startKnown, nil
}

// splitPayment splits a past payment due on p.On whose previous due date is
// prev. When the loan's balance on prev and on through (p.On, or today for a
// payment made before its due date) is known (a synced balance or a
// confirmed balance on that very day), principal is how much it went down
// and interest the rest after escrow, if that lies between 0 and the payment
// less escrow and within 15% of a month's interest on the balance before.
// Otherwise interest is a month's interest on what was owed at
// the start (on prev, or on since when that is later) and the split is
// estimated.
func splitPayment(ctx context.Context, q querier, a dueAccount, det *Details, escrow []Escrow, p LoanPayment, prev, through, since, today time.Time) (LoanPayment, error) {
	esc := min(escrowOn(escrow, p.On), p.Paid)
	rest := p.Paid - esc
	before, okBefore, err := balanceOnDay(ctx, q, a, prev)
	if err != nil {
		return p, err
	}
	after, okAfter, err := balanceOnDay(ctx, q, a, through)
	if err != nil {
		return p, err
	}
	var interest money.Cents
	exact := false
	if okBefore && okAfter {
		principal := owedOf(before) - owedOf(after)
		interest = rest - principal
		expected, err := money.MonthlyInterest(owedOf(before), det.RateBP)
		if err != nil {
			return p, fmt.Errorf("interest of loan %d: %w", a.id, err)
		}
		exact = interest >= 0 && interest <= rest && plausibleInterest(interest, expected)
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

// plausibleInterest reports whether interest from two balances is within 15%
// of a month's interest on the balance before (milestone 2 ruling). Days in
// a month move real interest by about 10%; a balance that misses a payment
// moves it much further.
func plausibleInterest(interest, expected money.Cents) bool {
	diff := interest - expected
	if diff < 0 {
		diff = -diff
	}
	return diff*100 <= expected*15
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

// savingsChoices lists the savings accounts the actor sees, not hidden, in
// US dollars, that have a typed rate today (plan decision S10): largest
// balance first, then name, then ID. It is empty, never nil, with none.
func savingsChoices(ctx context.Context, q querier, actor money.PersonID, today time.Time) ([]SavingsChoice, error) {
	accts, err := listAccounts(ctx, q, actor, ViewOurs, false, today)
	if err != nil {
		return nil, err
	}
	out := []SavingsChoice{}
	for _, a := range accts {
		if a.Kind != KindSavings || a.Currency != usd {
			continue
		}
		rates, err := readSavingsRates(ctx, q, a.ID)
		if err != nil {
			return nil, err
		}
		bp, ok := rateOn(rates, today)
		if !ok {
			continue
		}
		name := a.Name
		if a.DisplayName != nil && *a.DisplayName != "" {
			name = *a.DisplayName
		}
		out = append(out, SavingsChoice{AccountID: a.ID, Name: name, Balance: a.Balance, RateBP: bp})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Balance != out[j].Balance {
			return out[i].Balance > out[j].Balance
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].AccountID < out[j].AccountID
	})
	return out, nil
}
