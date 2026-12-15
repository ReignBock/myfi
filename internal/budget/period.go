package budget

import (
	"time"

	"github.com/ReignBock/myfi/internal/financeday"
)

// Period is a finance-day period: from one finance day up to the day before
// the next one. Both ends are included.
type Period struct {
	Start, End time.Time
}

// PeriodOf returns the period that holds the given day: it starts on the
// latest finance day on or before it. It reports false when d is empty.
func PeriodOf(on time.Time, d financeday.Days) (Period, bool) {
	start, ok := financeday.Current(on, d)
	if !ok {
		return Period{}, false
	}
	return periodFrom(start, d), true
}

// Next returns the period after p. It returns the zero Period when d is
// empty.
func Next(p Period, d financeday.Days) Period {
	if len(d) == 0 {
		return Period{}
	}
	return periodFrom(financeday.Next(p.Start, d), d)
}

// periodFrom returns the period that starts on the finance day start.
func periodFrom(start time.Time, d financeday.Days) Period {
	return Period{Start: start, End: financeday.Next(start, d).AddDate(0, 0, -1)}
}
