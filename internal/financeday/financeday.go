// Package financeday decides which finance day pays each due date.
//
// A finance day is a day of the month on which a person does their finances.
// A card or loan payment belongs to the last finance day strictly before its
// due date. A finance day on the 29th to 31st falls on the last day of a
// shorter month.
//
// A date is a time.Time at 00:00 UTC that stands for a calendar date, as in
// package months.
package financeday

import (
	"fmt"
	"slices"
	"time"
)

// Days are the days of the month, 1 to 31, sorted and unique. Empty is valid:
// the person has not set finance days.
type Days []int

// Parse checks the days and returns them sorted. It rejects a day outside 1 to
// 31 and a repeated day. An empty input gives empty Days.
func Parse(days []int) (Days, error) {
	out := make(Days, 0, len(days))
	for _, d := range days {
		if d < 1 || d > 31 {
			return nil, fmt.Errorf("finance day %d: want 1 to 31", d)
		}
		out = append(out, d)
	}
	slices.Sort(out)
	for i := 1; i < len(out); i++ {
		if out[i] == out[i-1] {
			return nil, fmt.Errorf("finance day %d: listed twice", out[i])
		}
	}
	return out, nil
}

// OnDate returns the date of a finance day in a month. Days 29 to 31 clamp to
// the last day of the month.
func OnDate(day int, year int, month time.Month) time.Time {
	last := time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
	return time.Date(year, month, min(day, last), 0, 0, 0, 0, time.UTC)
}

// For returns the last finance day strictly before due. It reports false when
// d is empty.
func For(due time.Time, d Days) (time.Time, bool) {
	return latestBefore(due, d, false)
}

// Current returns the latest finance day on or before today. It reports false
// when d is empty.
func Current(today time.Time, d Days) (time.Time, bool) {
	return latestBefore(today, d, true)
}

// Next returns the first finance day strictly after the given day. It returns
// the zero time when d is empty.
func Next(after time.Time, d Days) time.Time {
	if len(d) == 0 {
		return time.Time{}
	}
	year, month, dd := after.Date()
	after = time.Date(year, month, dd, 0, 0, 0, 0, time.UTC)
	// The month of after or the month after always holds one: every day of
	// the next month is later than after.
	for {
		var best time.Time
		found := false
		for _, n := range d {
			c := OnDate(n, year, month)
			if c.After(after) && (!found || c.Before(best)) {
				best, found = c, true
			}
		}
		if found {
			return best
		}
		year, month, _ = time.Date(year, month+1, 1, 0, 0, 0, 0, time.UTC).Date()
	}
}

// latestBefore finds the latest finance day before day, or on it when
// inclusive. The month of day or the month before always holds one: every
// day of the previous month is earlier than day.
func latestBefore(day time.Time, d Days, inclusive bool) (time.Time, bool) {
	if len(d) == 0 {
		return time.Time{}, false
	}
	year, month, dd := day.Date()
	day = time.Date(year, month, dd, 0, 0, 0, 0, time.UTC)
	var best time.Time
	found := false
	for i := 0; i < 2; i++ {
		for _, n := range d {
			c := OnDate(n, year, month)
			if !c.Before(day) && (!inclusive || !c.Equal(day)) {
				continue
			}
			if !found || c.After(best) {
				best, found = c, true
			}
		}
		if found {
			return best, true
		}
		year, month, _ = time.Date(year, month-1, 1, 0, 0, 0, 0, time.UTC).Date()
	}
	return time.Time{}, false
}
