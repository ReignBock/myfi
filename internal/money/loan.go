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
// more. Each month the balance gains MonthlyInterest, then that month's
// deposit is added. ErrOverflow means the balance outgrows int64 cents.
func SavingsGrowth(deposits []Cents, rate RateBP) (Cents, error) {
	if rate < 0 || rate > MaxRateBP {
		return 0, ErrInterest
	}
	var balance Cents
	for _, d := range deposits {
		// MonthlyInterest multiplies the balance by the rate, then adds 60000.
		if rate > 0 && balance > (math.MaxInt64-60000)/Cents(rate) {
			return 0, ErrOverflow
		}
		interest, _ := MonthlyInterest(balance, rate)
		if balance > math.MaxInt64-interest-d {
			return 0, ErrOverflow
		}
		balance += interest + d
	}
	return balance, nil
}

// Comparison sets paying a loan faster against saving the same money.
type Comparison struct {
	// BaseMonths and FastMonths are the months to pay off at the regular
	// payment and at the regular payment plus the extra.
	BaseMonths, FastMonths int
	// InterestSaved is the loan interest the faster payment avoids.
	InterestSaved Cents
	// SaveSide and FastSide are the savings balances after BaseMonths months.
	SaveSide, FastSide Cents
}

// Compare weighs two choices over BaseMonths months, each spending toLoan
// plus extra every month. The save side keeps paying toLoan and deposits
// extra every month, plus, in the regular schedule's last month, what that
// month's smaller payment leaves of toLoan. The fast side pays toLoan plus
// extra until the loan is gone, deposits what that last payment leaves of
// toLoan plus extra, then deposits toLoan plus extra every month. A negative
// extra is ErrCompare. ErrOverflow means toLoan plus extra, or a savings
// balance, outgrows int64 cents.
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

	save := make([]Cents, c.BaseMonths)
	fastDeposits := make([]Cents, c.BaseMonths)
	for i := range save {
		save[i] = extra
	}
	if c.BaseMonths > 0 {
		last := base[c.BaseMonths-1]
		save[c.BaseMonths-1] += toLoan - (last.Principal + last.Interest)
	}
	if c.FastMonths > 0 {
		last := fast[c.FastMonths-1]
		fastDeposits[c.FastMonths-1] = toLoan + extra - (last.Principal + last.Interest)
		for i := c.FastMonths; i < c.BaseMonths; i++ {
			fastDeposits[i] = toLoan + extra
		}
	}
	if c.SaveSide, err = SavingsGrowth(save, savingsRate); err != nil {
		return Comparison{}, err
	}
	if c.FastSide, err = SavingsGrowth(fastDeposits, savingsRate); err != nil {
		return Comparison{}, err
	}
	return c, nil
}
