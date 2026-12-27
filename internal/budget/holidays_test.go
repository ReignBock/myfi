package budget

import (
	"slices"
	"testing"
	"time"
)

func holidaysOf(year int) []string {
	var out []string
	for d := date(year, time.January, 1); d.Year() == year; d = d.AddDate(0, 0, 1) {
		if Holiday(d) {
			out = append(out, d.Format(time.DateOnly))
		}
	}
	return out
}

func TestHoliday(t *testing.T) {
	tests := []struct {
		name string
		year int
		want []string
	}{
		// July 4 is a Saturday: banks are open on Friday the 3rd.
		{"2026", 2026, []string{"2026-01-01", "2026-01-19", "2026-02-16", "2026-05-25", "2026-06-19", "2026-07-04",
			"2026-09-07", "2026-10-12", "2026-11-11", "2026-11-26", "2026-12-25"}},
		// July 4 is a Sunday, so Monday the 5th is closed too.
		{"2027", 2027, []string{"2027-01-01", "2027-01-18", "2027-02-15", "2027-05-31", "2027-06-19", "2027-07-04",
			"2027-07-05", "2027-09-06", "2027-10-11", "2027-11-11", "2027-11-25", "2027-12-25"}},
		{"before Juneteenth", 2021, []string{"2021-01-01", "2021-01-18", "2021-02-15", "2021-05-31", "2021-07-04",
			"2021-07-05", "2021-09-06", "2021-10-11", "2021-11-11", "2021-11-25", "2021-12-25"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := holidaysOf(tt.year); !slices.Equal(got, tt.want) {
				t.Fatalf("holidays = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestScheduleClosedDays(t *testing.T) {
	weekly := func(start time.Time, closed string) Schedule {
		return Schedule{Kind: Weekly, Start: start, ClosedDay: closed}
	}
	stop := date(2027, time.January, 3)
	tests := []struct {
		name     string
		s        Schedule
		from, to time.Time
		want     []string
	}{
		{"Sunday to Friday", Schedule{Kind: Monthly, Day1: 20, Start: date(2026, time.December, 1), ClosedDay: ClosedBefore},
			date(2026, time.December, 1), date(2026, time.December, 31), []string{"2026-12-18"}},
		{"Sunday past a Friday holiday to Thursday", weekly(date(2026, time.December, 27), ClosedBefore),
			date(2026, time.December, 20), date(2026, time.December, 30), []string{"2026-12-24"}},
		{"a holiday on a weekday", weekly(date(2026, time.November, 26), ClosedBefore),
			date(2026, time.November, 20), date(2026, time.November, 30), []string{"2026-11-25"}},
		{"after: a holiday Friday to Monday", weekly(date(2026, time.December, 25), ClosedAfter),
			date(2026, time.December, 20), date(2026, time.December, 31), []string{"2026-12-28"}},
		{"after: Saturday past a Monday holiday to Tuesday", weekly(date(2027, time.July, 3), ClosedAfter),
			date(2027, time.July, 1), date(2027, time.July, 9), []string{"2027-07-06"}},
		{"keep", weekly(date(2026, time.December, 27), ClosedKeep),
			date(2026, time.December, 20), date(2026, time.December, 31), []string{"2026-12-27"}},
		{"moves into the range from after it", Schedule{Kind: Monthly, Day1: 1, Start: date(2026, time.October, 1), ClosedDay: ClosedBefore},
			date(2026, time.October, 30), date(2026, time.October, 31), []string{"2026-10-30"}},
		{"moves out of the range", Schedule{Kind: Monthly, Day1: 1, Start: date(2026, time.November, 1), ClosedDay: ClosedBefore},
			date(2026, time.November, 1), date(2026, time.November, 30), []string{}},
		{"the first pay date itself moves", weekly(date(2027, time.January, 2), ClosedBefore),
			date(2026, time.December, 28), date(2027, time.January, 1), []string{"2026-12-31"}},
		{"weekly pay counts from the date before it moved", weekly(date(2026, time.December, 25), ClosedBefore),
			date(2026, time.December, 20), date(2027, time.January, 15), []string{"2026-12-24", "2026-12-31", "2027-01-08", "2027-01-15"}},
		{"stop is compared before moving", Schedule{Kind: Monthly, Day1: 3, Start: date(2026, time.December, 1), Stop: &stop, ClosedDay: ClosedBefore},
			date(2026, time.December, 1), date(2027, time.January, 31), []string{"2026-12-03"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fmtDates(tt.s.Dates(tt.from, tt.to)); !slices.Equal(got, tt.want) {
				t.Fatalf("Dates = %v, want %v", got, tt.want)
			}
		})
	}
	got := weekly(date(2026, time.December, 27), ClosedBefore).Pays(date(2026, time.December, 24), date(2026, time.December, 24))
	if len(got) != 1 || !got[0].Planned.Equal(date(2026, time.December, 27)) {
		t.Fatalf("Pays = %v, want one planned for 2026-12-27", got)
	}
}

// Moving never changes how many times pay arrives, lands on a closed day, or
// moves a date by a week.
func TestClosedDayProperties(t *testing.T) {
	from, to := date(2000, time.January, 1), date(2060, time.December, 31)
	for _, closed := range []string{ClosedBefore, ClosedAfter} {
		s := Schedule{Kind: Weekly, ClosedDay: closed}
		for i := range 7 {
			s.Start = from.AddDate(0, 0, 7+i)
			kept := s
			kept.ClosedDay = ClosedKeep
			end := to.AddDate(0, 0, -7+i)
			got, plain := s.Pays(from, to), kept.Dates(from, end.AddDate(0, 0, 14))
			for j, p := range got {
				if !BusinessDay(p.On) || !p.Planned.Equal(plain[j]) {
					t.Fatalf("%s: pay %d is %v planned %v, want a business day planned %v", closed, j, p.On, p.Planned, plain[j])
				}
				if n := daysBetween(p.Planned, p.On); n < -maxMove || n > maxMove {
					t.Fatalf("%s: %v moved %d days", closed, p.Planned, n)
				}
			}
		}
	}
}
