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

func periodFrom(start time.Time, d financeday.Days) Period {
	return Period{Start: start, End: financeday.Next(start, d).AddDate(0, 0, -1)}
}
