package budget

import "time"

// Holiday reports whether US banks are closed on a day for one of the Federal
// Reserve's holidays. One on a Sunday is kept the Monday after. One on a
// Saturday is not moved: banks are open the Friday before.
func Holiday(d time.Time) bool {
	y, m, n := d.Date()
	// The nth given weekday of a month falls in its nth week of 7 days.
	nth := func(month time.Month, w time.Weekday, week int) bool {
		return m == month && d.Weekday() == w && (n-1)/7+1 == week
	}
	switch {
	case nth(time.January, time.Monday, 3), // Martin Luther King Jr. Day
		nth(time.February, time.Monday, 3),                      // Presidents Day
		m == time.May && d.Weekday() == time.Monday && n+7 > 31, // Memorial Day
		nth(time.September, time.Monday, 1),                     // Labor Day
		nth(time.October, time.Monday, 2),                       // Columbus Day
		nth(time.November, time.Thursday, 4):                    // Thanksgiving
		return true
	}
	fixed := func(on time.Time) bool {
		_, m, n := on.Date()
		switch {
		case m == time.January && n == 1, m == time.July && n == 4,
			m == time.November && n == 11, m == time.December && n == 25:
			return true
		case m == time.June && n == 19: // Juneteenth, a bank holiday since 2022
			return y >= 2022
		}
		return false
	}
	return fixed(d) || d.Weekday() == time.Monday && fixed(d.AddDate(0, 0, -1))
}

// BusinessDay reports whether banks move money on a day: not a Saturday, a
// Sunday or a Holiday.
func BusinessDay(d time.Time) bool {
	return d.Weekday() != time.Saturday && d.Weekday() != time.Sunday && !Holiday(d)
}
