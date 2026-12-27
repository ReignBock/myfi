// Package bills holds bills and their due dates: the dates a bill's schedule
// gives, and the rows of bills and bill_dues. It runs in the caller's
// transaction and checks no rights. Dates are calendar dates at 00:00 UTC.
package bills

import (
	"time"

	"github.com/ReignBock/myfi/internal/budget"
)

// Repeat is how often a bill is due.
type Repeat string

// The repeats of a bill.
const (
	Never   Repeat = "never"
	Monthly Repeat = "monthly"
	Yearly  Repeat = "yearly"
)

// Schedule is when a bill is due. First is its first due date and the day
// its repeats count from. No date is before From or on or after StoppedOn.
// A monthly date on a day its month lacks falls on the last day of the month.
type Schedule struct {
	First     time.Time
	Repeat    Repeat
	StoppedOn *time.Time
	From      *time.Time
}

// start is the date before which there is no due date.
func (s Schedule) start() time.Time {
	if s.From != nil && s.From.After(s.First) {
		return *s.From
	}
	return s.First
}

// period returns the first day of the period of d, in which a bill with this
// repeat has one due date: the month, the year, or for Never the day.
func (r Repeat) period(d time.Time) time.Time {
	switch r {
	case Monthly:
		return time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, time.UTC)
	case Yearly:
		return time.Date(d.Year(), time.January, 1, 0, 0, 0, 0, time.UTC)
	}
	return d
}

// Dates returns the due dates from from to to, both included, in order.
func (s Schedule) Dates(from, to time.Time) []time.Time {
	if s.From != nil && from.Before(*s.From) {
		from = *s.From
	}
	if s.StoppedOn != nil {
		if last := s.StoppedOn.AddDate(0, 0, -1); last.Before(to) {
			to = last
		}
	}
	kind := string(s.Repeat)
	if s.Repeat == Never {
		kind = budget.NoRepeat
	}
	return budget.Repeat(s.First, kind, from, to)
}

// Next returns the first due date after after, if there is one.
func (s Schedule) Next(after time.Time) (time.Time, bool) {
	from := after.AddDate(0, 0, 1)
	// The search starts where the dates do, however far ahead that is.
	if from.Before(s.First) {
		from = s.First
	}
	if s.From != nil && from.Before(*s.From) {
		from = *s.From
	}
	// Repeating dates are at most 366 days apart.
	dates := s.Dates(from, from.AddDate(1, 0, 1))
	if len(dates) == 0 {
		return time.Time{}, false
	}
	return dates[0], true
}

// Moved returns s with a new day and repeat, starting after the period of
// lastKept: a monthly bill never gets two due dates in one month, nor a
// yearly one two in a year. The new repeat decides the period, which is the
// day of lastKept for Never. A nil lastKept starts at first.
func (s Schedule) Moved(first time.Time, r Repeat, lastKept *time.Time) Schedule {
	s.First, s.Repeat, s.From = first, r, nil
	if lastKept == nil {
		return s
	}
	next := r.period(*lastKept) // the first day after lastKept's period
	switch r {
	case Monthly:
		next = next.AddDate(0, 1, 0)
	case Yearly:
		next = next.AddDate(1, 0, 0)
	default:
		next = next.AddDate(0, 0, 1)
	}
	if first.Before(next) {
		s.From = &next
	}
	return s
}
