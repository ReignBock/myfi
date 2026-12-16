// Package match scores how well a bank transaction fits a link target: a
// recurring bill's expected bill, a payment to a card or loan, a transfer,
// or an expected transaction (design 7, "Suggestions and auto-confirm"). It
// is pure: the accounts service gathers the candidates and decides what to
// store or link.
//
// A score is 0 to 100 and adds three signals:
//
//   - Amount: the exact expected amount gives 50; anything else in the
//     candidate's range gives 40.
//   - Date: the same day as the candidate's date gives 30; at most 7 days
//     apart gives 20.
//   - Description: the same description as a transaction linked to the
//     target before gives 30; else a shared word with the target's name
//     gives 20. A word is 3 or more letters, compared in lower case.
//
// The total stops at 100. A candidate is worth suggesting at Threshold or
// more. Only a candidate whose amount is in range may be linked
// automatically, so an amount outside the range, which scores at most 60,
// never is.
package match

import (
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/ReignBock/myfi/internal/money"
)

// Threshold is the lowest score worth suggesting.
const Threshold = 60

// The points each signal gives.
const (
	pointsExactAmount     = 50
	pointsAmountInRange   = 40
	pointsSameDay         = 30
	pointsNearDay         = 20
	pointsPastDescription = 30
	pointsNameWord        = 20
	maxScore              = 100
)

// nearDays is the most days apart that still score for the date.
const nearDays = 7

// minWordLetters is the shortest word that counts.
const minWordLetters = 3

// Candidate is a link target. Amounts are positive cents: the size of the
// money the target expects. Low and High bound the amounts that fit, both
// included. On is the date the money is expected, as 00:00 UTC; zero when
// there is none. PastDescriptions are the descriptions of transactions
// linked to the same target before.
type Candidate struct {
	Kind             string
	ID               int64
	Name             string
	Expected         money.Cents
	Low, High        money.Cents
	On               time.Time
	PastDescriptions []string
}

// Txn is the transaction to match. Amount is its size, positive.
type Txn struct {
	Amount      money.Cents
	On          time.Time
	Description string
}

// Score returns how well t fits c, from 0 to 100.
func Score(t Txn, c Candidate) int {
	score := 0
	switch {
	case t.Amount == c.Expected:
		score += pointsExactAmount
	case InRange(t, c):
		score += pointsAmountInRange
	}
	if !c.On.IsZero() {
		switch d := daysApart(t.On, c.On); {
		case d == 0:
			score += pointsSameDay
		case d <= nearDays:
			score += pointsNearDay
		}
	}
	switch {
	case pastMatch(t.Description, c.PastDescriptions):
		score += pointsPastDescription
	case shareWord(t.Description, c.Name):
		score += pointsNameWord
	}
	return min(score, maxScore)
}

// InRange reports whether t's amount is in c's range.
func InRange(t Txn, c Candidate) bool {
	return t.Amount == c.Expected || (t.Amount >= c.Low && t.Amount <= c.High)
}

// DescriptionMatches reports whether t's description gives a signal for c:
// the same as a past linked description, or a word shared with c's name.
func DescriptionMatches(t Txn, c Candidate) bool {
	return pastMatch(t.Description, c.PastDescriptions) || shareWord(t.Description, c.Name)
}

// PastDescriptionMatches reports whether t's description is the same as one
// linked to c before, ignoring case and outer spaces. A word shared with c's
// name does not count.
func PastDescriptionMatches(t Txn, c Candidate) bool {
	return pastMatch(t.Description, c.PastDescriptions)
}

// Around returns the range of bp basis points either side of expected,
// rounded outward to whole cents: the low end down, the high end up.
func Around(expected money.Cents, bp money.BasisPoints) (low, high money.Cents) {
	w := int64(money.Whole)
	e := int64(expected)
	lowN := e * (w - int64(bp))
	highN := e * (w + int64(bp))
	return money.Cents(lowN / w), money.Cents((highN + w - 1) / w)
}

// Words splits s on everything that is not a letter and returns its words
// of 3 or more letters, in lower case, in order.
func Words(s string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) }) {
		if len([]rune(w)) >= minWordLetters {
			out = append(out, strings.ToLower(w))
		}
	}
	return out
}

func daysApart(a, b time.Time) int {
	da := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, time.UTC)
	db := time.Date(b.Year(), b.Month(), b.Day(), 0, 0, 0, 0, time.UTC)
	d := int(da.Sub(db).Hours() / 24)
	if d < 0 {
		return -d
	}
	return d
}

func pastMatch(desc string, past []string) bool {
	d := strings.TrimSpace(desc)
	for _, p := range past {
		if strings.EqualFold(d, strings.TrimSpace(p)) {
			return true
		}
	}
	return false
}

func shareWord(desc, name string) bool {
	names := Words(name)
	for _, w := range Words(desc) {
		for _, n := range names {
			if w == n {
				return true
			}
		}
	}
	return false
}

// SameWords reports whether a and b have the same Words in the same order,
// and at least one. Digits and punctuation do not count, so
// "INTEREST PAID 11/30" and "Interest paid 12/31" are the same.
func SameWords(a, b string) bool {
	wa := Words(a)
	return len(wa) > 0 && slices.Equal(wa, Words(b))
}
