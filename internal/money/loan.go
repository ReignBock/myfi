package money

import (
	"errors"
	"math"
	"time"
)

// MaxLoanMonths is the longest schedule the pages ask for: 100 years.
const MaxLoanMonths = 1200

// ErrBackInterest means the purchase is negative, the rate is outside 0 to
// 10000 basis points, or the end date is before the purchase date.
var ErrBackInterest = errors.New("the purchase must be 0 or more, the rate 0 to 10000 basis points, and the end date not before the purchase date")

// ErrNeverPaid means the payment to the loan does not cover a month's
// interest, so the loan is never paid off.
var ErrNeverPaid = errors.New("the payment does not cover the interest, so the loan is never paid off")

// ErrSchedule means the amount owed or the payment is negative, or the month
// limit is below 1.
var ErrSchedule = errors.New("owed and the payment must be 0 or more and the month limit at least 1")

// ErrCompare means the extra amount is negative.
var ErrCompare = errors.New("the extra amount must be 0 or more")

// ErrOverflow means a savings balance grows past what int64 cents hold.
var ErrOverflow = errors.New("the savings balance grows too large to count")

// BackInterest estimates the interest a lender charges when a promotion ends
// with a balance left: round_half_up(purchase * rate * days / 3650000), with
// days the whole calendar days from the purchase date to the end date.
func BackInterest(purchase Cents, rate RateBP, from, to time.Time) (Cents, error) {
	if purchase < 0 || rate < 0 || rate > MaxRateBP {
		return 0, ErrBackInterest
	}
	days := calendarDays(from, to)
	if days < 0 {
		return 0, ErrBackInterest
	}
	return (purchase*Cents(rate)*Cents(days) + 1825000) / 3650000, nil
}

// calendarDays is the number of calendar days from one date to another, each
// read in its own location, so a daylight saving change adds no hour.
func calendarDays(from, to time.Time) int {
	fy, fm, fd := from.Date()
	ty, tm, td := to.Date()
	f := time.Date(fy, fm, fd, 0, 0, 0, 0, time.UTC)
	t := time.Date(ty, tm, td, 0, 0, 0, 0, time.UTC)
	return int(t.Sub(f) / (24 * time.Hour))
}

// PaymentSplit is one loan payment divided into what lowers the loan, what the lender
// charges, and what goes to escrow.
type PaymentSplit struct {
	Principal, Interest, Escrow Cents
}

// Schedule lists the monthly splits that pay off owed at rate with toLoan
// going to the loan each month. Each month's interest is MonthlyInterest of
// what is owed, and its principal is the rest of toLoan, at most what is
// owed. Escrow stays 0 for the caller to fill. ErrNeverPaid means toLoan does
// not exceed the first month's interest, or the loan outlasts maxMonths.
func Schedule(owed Cents, rate RateBP, toLoan Cents, maxMonths int) ([]PaymentSplit, error) {
	if owed < 0 || toLoan < 0 || maxMonths < 1 {
		return nil, ErrSchedule
	}
	first, err := MonthlyInterest(owed, rate)
	if err != nil {
		return nil, err
	}
	if owed == 0 {
		return nil, nil
	}
	if toLoan <= first {
		return nil, ErrNeverPaid
	}
	var out []PaymentSplit
	for owed > 0 {
		if len(out) == maxMonths {
			return nil, ErrNeverPaid
		}
		interest, _ := MonthlyInterest(owed, rate)
		principal := min(toLoan-interest, owed)
		out = append(out, PaymentSplit{Principal: principal, Interest: interest})
		owed -= principal
	}
	return out, nil
}

// SavingsGrowth is the balance after the deposits, one per month, each 0 or
// more, at apy, an APY. Each month the balance gains PeriodInterest at
// APYPeriodRate(apy, 12), then that month's deposit is added. ErrOverflow
// means the balance outgrows int64 cents.
func SavingsGrowth(deposits []Cents, apy RateBP) (Cents, error) {
	r, err := APYPeriodRate(apy, 12)
	if err != nil {
		return 0, err
	}
	var balance Cents
	for _, d := range deposits {
		interest, _ := PeriodInterest(balance, r)
		if balance > math.MaxInt64-interest-d {
			return 0, ErrOverflow
		}
		balance += interest + d
	}
	return balance, nil
}

// Comparison sets paying a loan faster against saving the same money, on
// the day paying faster ends the loan: the end of month FastMonths. Up to
// then each side spends the regular payment plus the extra every month.
type Comparison struct {
	// BaseMonths and FastMonths are the months to pay off at the regular
	// payment and at the regular payment plus the extra.
	BaseMonths, FastMonths int
	// InterestSaved is the loan interest the faster payment avoids over the
	// whole loan.
	InterestSaved Cents
	// FastSavings is what the fast side's last, smaller payment leaves
	// over. The fast side owes nothing.
	FastSavings Cents
	// SaveSavings and SaveOwed are the save side's savings and what it
	// still owes on the regular schedule. InterestEarned is the part of
	// SaveSavings that is savings interest.
	SaveSavings, SaveOwed, InterestEarned Cents
}

// Compare weighs paying extra on a loan against saving it, on the day
// paying faster ends the loan. The fast side pays toLoan plus extra until
// the loan is gone and keeps what the last payment leaves over. The save
// side pays the regular schedule and saves the rest of toLoan plus extra
// each month, at savingsRate, an APY (SavingsGrowth). A negative extra is
// ErrCompare. ErrOverflow means toLoan plus extra, or the savings balance,
// outgrows int64 cents.
func Compare(owed Cents, rate RateBP, toLoan, extra Cents, savingsRate RateBP) (Comparison, error) {
	if extra < 0 {
		return Comparison{}, ErrCompare
	}
	if toLoan > math.MaxInt64-extra {
		return Comparison{}, ErrOverflow
	}
	base, err := Schedule(owed, rate, toLoan, MaxLoanMonths)
	if err != nil {
		return Comparison{}, err
	}
	fast, err := Schedule(owed, rate, toLoan+extra, MaxLoanMonths)
	if err != nil {
		return Comparison{}, err
	}
	c := Comparison{BaseMonths: len(base), FastMonths: len(fast)}
	for _, s := range base {
		c.InterestSaved += s.Interest
	}
	for _, s := range fast {
		c.InterestSaved -= s.Interest
	}
	if c.FastMonths == 0 {
		return c, nil
	}
	last := fast[c.FastMonths-1]
	c.FastSavings = toLoan + extra - (last.Principal + last.Interest)

	// A faster payment never takes more months, so base covers them all.
	deposits := make([]Cents, c.FastMonths)
	var put Cents
	c.SaveOwed = owed
	for i := range deposits {
		deposits[i] = toLoan + extra - (base[i].Principal + base[i].Interest)
		put += deposits[i]
		c.SaveOwed -= base[i].Principal
	}
	if c.SaveSavings, err = SavingsGrowth(deposits, savingsRate); err != nil {
		return Comparison{}, err
	}
	c.InterestEarned = c.SaveSavings - put
	return c, nil
}
