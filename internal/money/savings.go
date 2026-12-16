package money

import (
	"errors"
	"math/big"
	"math/bits"
)

// PeriodRate is an interest rate for one period, in units of 10^-12.
type PeriodRate int64

// PeriodRateScale is a period rate of 100%.
const PeriodRateScale PeriodRate = 1_000_000_000_000

// RateMarginBP is how far an implied APY may be from the typed APY before the
// two differ: they differ when they are more than this many basis points apart.
const RateMarginBP RateBP = 10

// ErrImplied means the balance over the period is not positive, the interest
// is negative, or the implied APY is above 100%.
var ErrImplied = errors.New("the balance days must be above 0, the interest 0 or more, and the APY at most 10000 basis points")

// APYPeriodRate is the rate for one of periods equal periods in a year that
// compounds to apy over the year: the largest r with
// (scale + r)^periods * 10000 <= (10000 + apy) * scale^periods, so the floor
// of ((1 + APY)^(1/periods) - 1) * 10^12. ErrInterest means apy is outside 0
// to 10000 or periods is below 1.
func APYPeriodRate(apy RateBP, periods int) (PeriodRate, error) {
	if apy < 0 || apy > MaxRateBP || periods < 1 {
		return 0, ErrInterest
	}
	scale := big.NewInt(int64(PeriodRateScale))
	n := big.NewInt(int64(periods))
	target := new(big.Int).Exp(scale, n, nil)
	target.Mul(target, big.NewInt(int64(Whole)+int64(apy)))
	whole := big.NewInt(int64(Whole))
	fits := func(r int64) bool {
		v := new(big.Int).Add(scale, big.NewInt(r))
		v.Exp(v, n, nil).Mul(v, whole)
		return v.Cmp(target) <= 0
	}
	// fits(0) always holds, and r is at most scale: 100% over one period.
	lo, hi := int64(0), int64(PeriodRateScale)
	for lo < hi {
		mid := lo + (hi-lo+1)/2
		if fits(mid) {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return PeriodRate(lo), nil
}

// PeriodInterest is one period of interest on balance at r:
// round_half_up(balance * r / 10^12) cents, computed in 128 bits so no
// balance overflows. ErrInterest means the balance is negative or r is
// outside 0 to PeriodRateScale.
func PeriodInterest(balance Cents, r PeriodRate) (Cents, error) {
	if balance < 0 || r < 0 || r > PeriodRateScale {
		return 0, ErrInterest
	}
	hi, lo := bits.Mul64(uint64(balance), uint64(r))
	lo, carry := bits.Add64(lo, uint64(PeriodRateScale/2), 0)
	hi += carry
	// hi < PeriodRateScale, since balance < 2^63 and r <= PeriodRateScale.
	q, _ := bits.Div64(hi, lo, uint64(PeriodRateScale))
	return Cents(q), nil //nolint:gosec // at most balance, which fits int64
}

// ImpliedAPY is the APY that pays interest on balanceDays, the sum of a
// period's daily balances, compounding daily over 365 days:
// (1 + interest/balanceDays)^365 - 1, rounded half up to a basis point.
// ErrImplied means balanceDays is not positive, interest is negative, or
// the APY is above 100%.
func ImpliedAPY(interest, balanceDays Cents) (RateBP, error) {
	if balanceDays <= 0 || interest < 0 {
		return 0, ErrImplied
	}
	days := big.NewInt(365)
	b := big.NewInt(int64(balanceDays))
	den := new(big.Int).Exp(b, days, nil)
	num := new(big.Int).Add(b, big.NewInt(int64(interest)))
	num.Exp(num, days, nil).Sub(num, den)
	// round_half_up(10000 * num / den) = (20000 * num + den) / (2 * den)
	num.Mul(num, big.NewInt(2*int64(Whole))).Add(num, den)
	q := num.Quo(num, den.Lsh(den, 1))
	if q.Cmp(big.NewInt(int64(MaxRateBP))) > 0 {
		return 0, ErrImplied
	}
	return RateBP(q.Int64()), nil //nolint:gosec // at most MaxRateBP
}

// MeanRate is the mean of a period's daily rates, round_half_up(sum / days),
// so each rate counts by its days. ErrInterest means there are no days or a
// rate is outside 0 to 10000.
func MeanRate(daily []RateBP) (RateBP, error) {
	if len(daily) == 0 {
		return 0, ErrInterest
	}
	var sum int64
	for _, r := range daily {
		if r < 0 || r > MaxRateBP {
			return 0, ErrInterest
		}
		sum += int64(r)
	}
	n := int64(len(daily))
	return RateBP((2*sum + n) / (2 * n)), nil //nolint:gosec // a mean of rates within 0 to MaxRateBP
}
