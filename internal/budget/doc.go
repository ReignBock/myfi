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
