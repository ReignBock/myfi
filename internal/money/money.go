package money

import "errors"

// Cents is an amount of US dollars in integer cents.
type Cents int64

// BasisPoints is a share of a whole in hundredths of a percent. Whole is 100%.
type BasisPoints int32

// PersonID identifies a person.
type PersonID int64

// Portion is the part of a bill one person owes, in basis points.
type Portion struct {
	Person PersonID
	BP     BasisPoints
}

// Share is the part of a bill one person owes, in cents.
type Share struct {
	Person PersonID
	Amount Cents
}

// Whole is 100% in basis points.
const Whole BasisPoints = 10000

// MaxBillCents is the largest bill: $999,999,999.99.
const MaxBillCents Cents = 99_999_999_999

// The words for an amount that is too small or too large. They name no currency: the
// field shows its own.
const (
	AmountLimits    = "0.01 to 999,999,999.99"
	AmountRange     = "Enter an amount from " + AmountLimits + "."
	AmountRangeZero = "Enter an amount from 0 to 999,999,999.99."
)

// ErrPortions means the portions are not valid.
var ErrPortions = errors.New("portions must be 0 to 10000 each, one per person, and add up to 10000")

// ErrAmount means the amount is outside 1 to MaxBillCents.
var ErrAmount = errors.New("amount must be 1 cent to 999999999.99 dollars")
