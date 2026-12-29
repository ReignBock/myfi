// Package bills holds bills and their due dates: the dates a bill's schedule
// gives, and the rows of bills and bill_dues. It runs in the caller's
// transaction and checks no rights. Dates are calendar dates at 00:00 UTC.
package bills

import (
	"time"

	"github.com/ReignBock/myfi/internal/budget"
	"github.com/ReignBock/myfi/internal/months"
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

// dateOf returns the calendar day of t at 00:00 UTC.
func dateOf(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// days returns s with each of its times as a calendar day.
func (s Schedule) days() Schedule {
	s.First = dateOf(s.First)
	for _, t := range []**time.Time{&s.StoppedOn, &s.From} {
		if *t != nil {
			day := dateOf(**t)
			*t = &day
		}
	}
	return s
}

// start is the date before which there is no due date.
func (s Schedule) start() time.Time {
	s = s.days()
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

// Moves returns the day this schedule, when it replaces that of a bill that has
// started, gives a due date of today or later scheduled on on. A bill that repeats takes its new day
// in the due date's own month, or year for Yearly, but only a day of today or
// later that is not before First. Otherwise the due date keeps its date, so a
// change never makes it overdue. For Never it is First, whatever the day.
func (s Schedule) Moves(on, today time.Time) time.Time {
	s, on, today = s.days(), dateOf(on), dateOf(today)
	in := months.Of(on)
	switch s.Repeat {
	case Yearly:
		in.Month = s.First.Month()
	case Never:
		return s.First
	}
	if day := months.DueDate(in, s.First.Day()); !day.Before(today) && !day.Before(s.First) {
		return day
	}
	return on
}

// Dates returns the due dates from from to to, both included, in order.
func (s Schedule) Dates(from, to time.Time) []time.Time {
	s, from, to = s.days(), dateOf(from), dateOf(to)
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
	s = s.days()
	from := dateOf(after).AddDate(0, 0, 1)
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
	first = dateOf(first)
	s.First, s.Repeat, s.From = first, r, nil
	s = s.days()
	if lastKept == nil {
		return s
	}
	next := r.period(dateOf(*lastKept)) // the first day after lastKept's period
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
