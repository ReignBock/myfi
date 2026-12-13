package money

import "errors"

// RateBP is an annual interest rate in basis points: 2499 is 24.99%.
type RateBP int32

// MaxRateBP is the highest rate accepted: 100%.
const MaxRateBP RateBP = 10000

// ErrInterest means the owed amount is negative or the rate is outside 0 to 10000.
var ErrInterest = errors.New("owed must be 0 or more and the rate 0 to 10000 basis points")

// MonthlyInterest estimates one month of interest on the amount owed. It is
// round_half_up(owed * rate / 120000) cents: the annual rate over 12 months.
func MonthlyInterest(owed Cents, rate RateBP) (Cents, error) {
	if owed < 0 || rate < 0 || rate > MaxRateBP {
		return 0, ErrInterest
	}
	return (owed*Cents(rate) + 60000) / 120000, nil
}

// PredictBalance estimates the amount owed at the end of a period. Positive
// means owed. The owed amount after payments is lastConfirmed + charges -
// payments, never below 0. When accrues is true, one month of interest on that
// amount is added. A 0% promotion passes accrues as false before its end date.
func PredictBalance(lastConfirmed, charges, payments Cents, rate RateBP, accrues bool) (Cents, error) {
	owed := max(0, lastConfirmed+charges-payments)
	interest, err := MonthlyInterest(owed, rate)
	if err != nil {
		return 0, err
	}
	if !accrues {
		return owed, nil
	}
	return owed + interest, nil
}
