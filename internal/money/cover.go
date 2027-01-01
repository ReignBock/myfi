package money

import (
	"math"
	"math/big"
	"slices"
	"time"
)

// depositStep is what SmallestDeposit counts in: $5.
const depositStep Cents = 500

// CoverDeposit is what still goes into an account. Rest is what is left of the
// current period's deposit. Days are the finance days after today, in order.
// Amount goes in on each of them.
type CoverDeposit struct {
	Amount, Rest Cents
	Days         []time.Time
}

// CoverOut is money that leaves the account on a day. Amount is positive.
type CoverOut struct {
	On     time.Time
	Amount Cents
}

// CoverPayoff is a payoff the account has to hold on a day. An Unknown payoff
// has no amount.
type CoverPayoff struct {
	On      time.Time
	Amount  Cents
	Unknown bool
}

// CoverResult says whether the account holds one payoff. A covered payoff has
// what is Left after it. One that is not has what it is Short by. Both are
// false and 0 for an unknown payoff.
type CoverResult struct {
	Covered     bool
	Left, Short Cents
}

// CoverPayoffs walks the payoffs, which are in order of their days, and gives
// one result for each. The balance and Rest are there from the start. Deposits
// and money out count through the payoff's own day, each of them once. The
// outs are in any order.
//
// Money out can take what is available below 0, and that carries on. A covered
// payoff takes its amount. A short one leaves 0. An unknown one takes nothing.
//
// The sums are exact. A Left or Short too large for Cents is the largest
// Cents.
func CoverPayoffs(balance Cents, deposit CoverDeposit, outs []CoverOut, payoffs []CoverPayoff) []CoverResult {
	outs = slices.Clone(outs)
	slices.SortFunc(outs, func(a, b CoverOut) int { return a.On.Compare(b.On) })

	// Sums of several amounts can pass int64 and come back, so they are big.
	available := big.NewInt(int64(balance))
	available.Add(available, big.NewInt(int64(deposit.Rest)))
	each := big.NewInt(int64(deposit.Amount))
	var amount, rest big.Int

	days := deposit.Days
	results := make([]CoverResult, len(payoffs))
	for i, payoff := range payoffs {
		for len(days) > 0 && !days[0].After(payoff.On) {
			available.Add(available, each)
			days = days[1:]
		}
		for len(outs) > 0 && !outs[0].On.After(payoff.On) {
			available.Sub(available, amount.SetInt64(int64(outs[0].Amount)))
			outs = outs[1:]
		}
		if payoff.Unknown {
			continue
		}
		rest.Sub(available, amount.SetInt64(int64(payoff.Amount)))
		if rest.Sign() >= 0 {
			results[i] = CoverResult{Covered: true, Left: clampCents(&rest)}
			available.Set(&rest)
		} else {
			results[i] = CoverResult{Short: clampCents(rest.Neg(&rest))}
			available.SetInt64(0)
		}
	}
	return results
}

// clampCents gives a sum that is 0 or more as Cents, at most the largest.
func clampCents(sum *big.Int) Cents {
	if !sum.IsInt64() {
		return math.MaxInt64
	}
	return Cents(sum.Int64())
}

// SmallestDeposit is the smallest multiple of $5 that, as the deposit's
// Amount, covers every payoff a deposit can help: one with a finance day on or
// before it. Rest stays as it is. ok is false when the deposit as it is leaves
// none of those short. When no multiple of $5 in Cents is enough, it gives the
// largest Cents.
func SmallestDeposit(balance Cents, deposit CoverDeposit, outs []CoverOut, payoffs []CoverPayoff) (Cents, bool) {
	covers := func(amount Cents) bool {
		with := deposit
		with.Amount = amount
		for i, result := range CoverPayoffs(balance, with, outs, payoffs) {
			helped := len(deposit.Days) > 0 && !deposit.Days[0].After(payoffs[i].On)
			if helped && !payoffs[i].Unknown && !result.Covered {
				return false
			}
		}
		return true
	}
	if covers(deposit.Amount) {
		return 0, false
	}
	// A larger deposit never covers less, so halve the range of steps.
	low, high := Cents(0), Cents(math.MaxInt64)/depositStep
	if !covers(high * depositStep) {
		return math.MaxInt64, true
	}
	for low < high {
		middle := low + (high-low)/2
		if covers(middle * depositStep) {
			high = middle
		} else {
			low = middle + 1
		}
	}
	return low * depositStep, true
}
