// Package budget holds the money math of the finance day: finance-day
// periods, pay and repeat schedules, what counts as spending, and the
// look-ahead with its lowest point.
//
// It is pure: callers gather accounts, transactions and settings, and pass
// them in. Amounts are integer cents. Transactions and look-ahead items keep
// the bank's sign: positive is money into the account.
//
// A date is a time.Time at 00:00 UTC that stands for a calendar date, as in
// package months. Functions drop any time of day from the dates they are
// given.
package budget

import "time"

// day returns the calendar date of t at 00:00 UTC.
func day(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}
