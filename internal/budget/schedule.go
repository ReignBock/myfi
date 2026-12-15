package budget

import (
	"time"

	"github.com/ReignBock/myfi/internal/financeday"
)

// Schedule kinds (pay sources) and repeat kinds (expected transactions). The
// names match the database values.
const (
	Weekly      = "weekly"
	Biweekly    = "biweekly"
	Semimonthly = "semimonthly"
	Monthly     = "monthly"
	Yearly      = "yearly"
	NoRepeat    = "none"
)

// Schedule says when a pay source pays (plan decision B4).
//
// Weekly and Biweekly pay every 7 or 14 days counted from Start. Semimonthly
// pays on Day1 and Day2 of each month, Monthly on Day1. Days 29 to 31 fall on
// the last day of a shorter month, like finance days. Nothing pays before
// Start. Stop, when set, is the first day without pay: pay dates on or after
// it are left out.
type Schedule struct {
	Kind       string
	Day1, Day2 int
	Start      time.Time
	Stop       *time.Time
}

// Dates returns the pay dates from from to to, both included, in order. An
// unknown Kind has no dates. Semimonthly days that fall on the same date in a
// short month (30 and 31 in February) give that date twice: it is two pays.
func (s Schedule) Dates(from, to time.Time) []time.Time {
	lo, hi := day(from), day(to)
	start := day(s.Start)
	if lo.Before(start) {
		lo = start
	}
	if s.Stop != nil {
		if last := day(*s.Stop).AddDate(0, 0, -1); last.Before(hi) {
			hi = last
		}
	}
	if hi.Before(lo) {
		return nil
	}
	switch s.Kind {
	case Weekly:
		return everyNDays(start, 7, lo, hi)
	case Biweekly:
		return everyNDays(start, 14, lo, hi)
	case Semimonthly:
		return monthDays([]int{min(s.Day1, s.Day2), max(s.Day1, s.Day2)}, lo, hi)
	case Monthly:
		return monthDays([]int{s.Day1}, lo, hi)
	}
	return nil
}

// Repeat returns the dates of an expected transaction dated on with the
// given repeat kind (plan decision B5), from from to to, both included, in
// order. Nothing falls before on. A monthly repeat keeps the day of on, so
// one on the 31st falls on the last day of a shorter month and returns to
// the 31st after it. A yearly repeat on February 29 falls on February 28 in
// other years. NoRepeat gives on itself when it is in range. An unknown kind
// has no dates.
func Repeat(on time.Time, kind string, from, to time.Time) []time.Time {
	on = day(on)
	lo, hi := day(from), day(to)
	if lo.Before(on) {
		lo = on
	}
	if hi.Before(lo) {
		return nil
	}
	var out []time.Time
	switch kind {
	case NoRepeat:
		out = append(out, on)
	case Monthly:
		out = monthDays([]int{on.Day()}, lo, hi)
	case Yearly:
		for y := lo.Year(); y <= hi.Year(); y++ {
			out = append(out, financeday.OnDate(on.Day(), y, on.Month()))
		}
	}
	return inRange(out, lo, hi)
}

// everyNDays returns the dates start + k*n days that fall from lo to hi.
// lo is not before start.
func everyNDays(start time.Time, n int, lo, hi time.Time) []time.Time {
	gap := daysBetween(start, lo)
	first := start.AddDate(0, 0, (gap+n-1)/n*n)
	var out []time.Time
	for d := first; !d.After(hi); d = d.AddDate(0, 0, n) {
		out = append(out, d)
	}
	return out
}

// monthDays returns the given days of each month, clamped to the month's
// end, that fall from lo to hi. days must be sorted.
func monthDays(days []int, lo, hi time.Time) []time.Time {
	var out []time.Time
	y, m := lo.Year(), lo.Month()
	for !time.Date(y, m, 1, 0, 0, 0, 0, time.UTC).After(hi) {
		for _, n := range days {
			out = append(out, financeday.OnDate(n, y, m))
		}
		y, m, _ = time.Date(y, m+1, 1, 0, 0, 0, 0, time.UTC).Date()
	}
	return inRange(out, lo, hi)
}

// inRange keeps the dates from lo to hi, both included.
func inRange(dates []time.Time, lo, hi time.Time) []time.Time {
	out := dates[:0]
	for _, d := range dates {
		if !d.Before(lo) && !d.After(hi) {
			out = append(out, d)
		}
	}
	return out
}

// daysBetween counts the calendar days from a to b. Both are dates at 00:00
// UTC, so every day is 24 hours.
func daysBetween(a, b time.Time) int {
	return int(b.Sub(a) / (24 * time.Hour))
}
