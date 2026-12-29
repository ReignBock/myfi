// Package months holds the month type and the date rules for shared bills.
//
// A date is a time.Time at 00:00 UTC that stands for a calendar date. It has
// no time zone meaning. Today converts a moment into the install's time zone
// and returns that calendar date in this form.
package months

import (
	"fmt"
	"time"
)

// Month is a calendar month.
type Month struct {
	Year  int
	Month time.Month
}

// Parse reads a month written as YYYY-MM.
func Parse(s string) (Month, error) {
	if len(s) != 7 || s[4] != '-' {
		return Month{}, fmt.Errorf("month %q: want YYYY-MM", s)
	}
	for i := 0; i < 7; i++ {
		if i != 4 && (s[i] < '0' || s[i] > '9') {
			return Month{}, fmt.Errorf("month %q: want YYYY-MM", s)
		}
	}
	year := int(s[0]-'0')*1000 + int(s[1]-'0')*100 + int(s[2]-'0')*10 + int(s[3]-'0')
	mon := int(s[5]-'0')*10 + int(s[6]-'0')
	if year < 1 {
		return Month{}, fmt.Errorf("month %q: year out of range", s)
	}
	if mon < 1 || mon > 12 {
		return Month{}, fmt.Errorf("month %q: month out of range", s)
	}
	return Month{Year: year, Month: time.Month(mon)}, nil
}

// String returns the month as YYYY-MM.
func (m Month) String() string {
	return fmt.Sprintf("%04d-%02d", m.Year, int(m.Month))
}

// Next returns the following month.
func (m Month) Next() Month {
	if m.Month == time.December {
		return Month{Year: m.Year + 1, Month: time.January}
	}
	return Month{Year: m.Year, Month: m.Month + 1}
}

// Before reports whether m is earlier than o.
func (m Month) Before(o Month) bool {
	if m.Year != o.Year {
		return m.Year < o.Year
	}
	return m.Month < o.Month
}

// Of returns the month of a date.
func Of(d time.Time) Month {
	d = d.UTC()
	return Month{Year: d.Year(), Month: d.Month()}
}

// FirstDay returns the first day of the month.
func (m Month) FirstDay() time.Time {
	return time.Date(m.Year, m.Month, 1, 0, 0, 0, 0, time.UTC)
}

// Today returns the calendar date of now in loc, as 00:00 UTC.
func Today(now time.Time, loc *time.Location) time.Time {
	return DateOf(now.In(loc))
}

// DateOf returns the calendar date that t shows, as 00:00 UTC.
func DateOf(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// Assign returns the first unsettled month on or after dateMonth.
// A nil settled map means no month is settled.
func Assign(dateMonth Month, settled map[Month]bool) Month {
	m := dateMonth
	for settled[m] {
		m = m.Next()
	}
	return m
}

// DueDate returns the due date of a monthly bill. A day past the end of the
// month falls on the last day. A day below 1 falls on the first day.
func DueDate(m Month, dayOfMonth int) time.Time {
	last := m.Next().FirstDay().AddDate(0, 0, -1).Day()
	day := min(max(dayOfMonth, 1), last)
	return time.Date(m.Year, m.Month, day, 0, 0, 0, 0, time.UTC)
}

// Overdue reports whether an expected bill with no actual bill is past due.
func Overdue(due, today time.Time, hasActual bool) bool {
	return !hasActual && today.After(due)
}
