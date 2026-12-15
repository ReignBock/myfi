package money

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ErrDollars means a dollar amount is not written as dollars and cents.
var ErrDollars = errors.New("Write the amount in dollars, like 1234.56, without a sign.") //nolint:revive,staticcheck // the text is shown to the person as written

// ErrPercent means a rate is not written as a percent.
var ErrPercent = errors.New("Write the rate as a percent, like 12.99, from 0 to 100.") //nolint:revive,staticcheck // the text is shown to the person as written

// ParseDollars reads a dollar amount such as "1,234.5" or "$50" into cents.
// It takes one optional leading $, digits (with correctly placed commas) and
// at most two decimals, from 0 to MaxBillCents. It refuses a sign, an
// exponent and a third decimal.
func ParseDollars(s string) (Cents, error) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "$")
	whole, frac, ok := splitDecimal(s, true)
	if !ok || len(whole) > 12 {
		return 0, ErrDollars
	}
	dollars, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return 0, ErrDollars
	}
	c := Cents(dollars*100 + frac)
	if c > MaxBillCents {
		return 0, ErrDollars
	}
	return c, nil
}

// FormatDollars writes cents as dollars with two decimals, such as
// "1234.56": no $ and no commas. A negative amount gets a leading "-".
func FormatDollars(c Cents) string {
	if c < 0 {
		// Negate the parts, not c, so the lowest int64 does not overflow.
		return fmt.Sprintf("-%d.%02d", -(c / 100), -(c % 100))
	}
	return fmt.Sprintf("%d.%02d", c/100, c%100)
}

// ParsePercent reads a percent such as "12.99%" or "5" into basis points,
// from 0 to 100.00. The % sign is optional.
func ParsePercent(s string) (RateBP, error) {
	s = strings.TrimSuffix(strings.TrimSpace(s), "%")
	whole, frac, ok := splitDecimal(s, false)
	if !ok || len(whole) > 3 {
		return 0, ErrPercent
	}
	n, err := strconv.ParseInt(whole, 10, 32)
	if err != nil {
		return 0, ErrPercent
	}
	hundredths := n*100 + frac
	if hundredths > int64(MaxRateBP) {
		return 0, ErrPercent
	}
	return RateBP(hundredths), nil //nolint:gosec // checked against MaxRateBP above
}

// FormatPercent writes a rate in basis points as a percent with two
// decimals, such as "12.99".
func FormatPercent(r RateBP) string {
	return fmt.Sprintf("%d.%02d", r/100, r%100)
}

// splitDecimal splits "1,234.5" into the whole digits "1234" and the
// fraction in hundredths (50). With commas, they must group the whole part
// in threes. ok is false for anything else, including an empty part.
func splitDecimal(s string, commas bool) (whole string, hundredths int64, ok bool) {
	whole, fracText, hasFrac := strings.Cut(s, ".")
	if hasFrac {
		if len(fracText) < 1 || len(fracText) > 2 || !digits(fracText) {
			return "", 0, false
		}
		hundredths = int64(fracText[0]-'0') * 10
		if len(fracText) == 2 {
			hundredths += int64(fracText[1] - '0')
		}
	}
	if commas && strings.Contains(whole, ",") {
		groups := strings.Split(whole, ",")
		if len(groups[0]) < 1 || len(groups[0]) > 3 {
			return "", 0, false
		}
		for _, g := range groups[1:] {
			if len(g) != 3 {
				return "", 0, false
			}
		}
		whole = strings.Join(groups, "")
	}
	if whole == "" || !digits(whole) {
		return "", 0, false
	}
	return whole, hundredths, true
}

func digits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
