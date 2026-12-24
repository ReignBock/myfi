package budget

import (
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/financeday"
)

func date(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func TestPeriodOf(t *testing.T) {
	tests := []struct {
		name string
		days financeday.Days
		day  time.Time
		want Period
	}{
		{"1 and 15, first half of February", financeday.Days{1, 15}, date(2027, time.February, 10),
			Period{date(2027, time.February, 1), date(2027, time.February, 14)}},
		{"1 and 15, on the 15th", financeday.Days{1, 15}, date(2027, time.February, 15),
			Period{date(2027, time.February, 15), date(2027, time.February, 28)}},
		{"1 and 15, leap February", financeday.Days{1, 15}, date(2028, time.February, 20),
			Period{date(2028, time.February, 15), date(2028, time.February, 29)}},
		{"31, mid February", financeday.Days{31}, date(2027, time.February, 15),
			Period{date(2027, time.January, 31), date(2027, time.February, 27)}},
		{"31, on February 28", financeday.Days{31}, date(2027, time.February, 28),
			Period{date(2027, time.February, 28), date(2027, time.March, 30)}},
		{"31, leap February 28", financeday.Days{31}, date(2028, time.February, 28),
			Period{date(2028, time.January, 31), date(2028, time.February, 28)}},
		{"31, leap February 29", financeday.Days{31}, date(2028, time.February, 29),
			Period{date(2028, time.February, 29), date(2028, time.March, 30)}},
		{"15 and 31, early February", financeday.Days{15, 31}, date(2027, time.February, 1),
			Period{date(2027, time.January, 31), date(2027, time.February, 14)}},
		{"15 and 31, late February", financeday.Days{15, 31}, date(2027, time.February, 27),
			Period{date(2027, time.February, 15), date(2027, time.February, 27)}},
		{"15 and 31, February 28", financeday.Days{15, 31}, date(2027, time.February, 28),
			Period{date(2027, time.February, 28), date(2027, time.March, 14)}},
		{"15 and 31, leap February 28", financeday.Days{15, 31}, date(2028, time.February, 28),
			Period{date(2028, time.February, 15), date(2028, time.February, 28)}},
		{"15 and 31, leap February 29", financeday.Days{15, 31}, date(2028, time.February, 29),
			Period{date(2028, time.February, 29), date(2028, time.March, 14)}},
		{"with a time of day", financeday.Days{1, 15}, time.Date(2027, time.February, 10, 18, 30, 0, 0, time.UTC),
			Period{date(2027, time.February, 1), date(2027, time.February, 14)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := PeriodOf(tt.day, tt.days)
			if !ok || !got.Start.Equal(tt.want.Start) || !got.End.Equal(tt.want.End) {
				t.Fatalf("PeriodOf(%v, %v) = %v to %v, %v; want %v to %v",
					tt.day.Format(time.DateOnly), tt.days, got.Start.Format(time.DateOnly), got.End.Format(time.DateOnly), ok,
					tt.want.Start.Format(time.DateOnly), tt.want.End.Format(time.DateOnly))
			}
		})
	}
}

func TestPeriodOfNoFinanceDays(t *testing.T) {
	if p, ok := PeriodOf(date(2027, time.February, 10), nil); ok {
		t.Fatalf("PeriodOf with no finance days = %v, true; want false", p)
	}
}

// TestPeriodOverAShortMonth: a finance day on the 31st falls on the last day
// of February, which ends one period and starts the next.
func TestPeriodOverAShortMonth(t *testing.T) {
	d := financeday.Days{15, 31}
	for on, want := range map[time.Time]Period{
		date(2027, time.February, 27): {date(2027, time.February, 15), date(2027, time.February, 27)},
		date(2027, time.February, 28): {date(2027, time.February, 28), date(2027, time.March, 14)},
	} {
		got, ok := PeriodOf(on, d)
		if !ok || !got.Start.Equal(want.Start) || !got.End.Equal(want.End) {
			t.Fatalf("PeriodOf(%v) = %v, %v, want %v", on, got, ok, want)
		}
	}
}

// TestPeriodsCoverEveryDayOnce walks two years of periods across both
// Februaries and checks that every day falls in exactly one period.
func TestPeriodsCoverEveryDayOnce(t *testing.T) {
	for _, d := range []financeday.Days{{1, 15}, {31}, {15, 31}, {29, 30}, {5}} {
		p, ok := PeriodOf(date(2027, time.January, 1), d)
		if !ok {
			t.Fatalf("days %v: no period", d)
		}
		for day := date(2027, time.January, 1); day.Before(date(2029, time.January, 1)); day = day.AddDate(0, 0, 1) {
			if day.After(p.End) {
				n, _ := PeriodOf(p.End.AddDate(0, 0, 1), d)
				if !n.Start.Equal(p.End.AddDate(0, 0, 1)) {
					t.Fatalf("days %v: gap or overlap after %v: next starts %v", d, p.End, n.Start)
				}
				p = n
			}
			if day.Before(p.Start) || day.After(p.End) {
				t.Fatalf("days %v: %v outside %v to %v", d, day, p.Start, p.End)
			}
			got, _ := PeriodOf(day, d)
			if !got.Start.Equal(p.Start) || !got.End.Equal(p.End) {
				t.Fatalf("days %v: PeriodOf(%v) = %v, walking gives %v", d, day, got, p)
			}
		}
	}
}
