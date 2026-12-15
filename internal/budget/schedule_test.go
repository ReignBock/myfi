package budget

import (
	"slices"
	"testing"
	"time"
)

func fmtDates(ds []time.Time) []string {
	out := make([]string, len(ds))
	for i, d := range ds {
		out[i] = d.Format(time.DateOnly)
	}
	return out
}

func TestScheduleDates(t *testing.T) {
	stop := date(2027, time.January, 15)
	tests := []struct {
		name     string
		s        Schedule
		from, to time.Time
		want     []string
	}{
		{"weekly", Schedule{Kind: Weekly, Start: date(2027, time.January, 6)},
			date(2027, time.January, 1), date(2027, time.January, 31),
			[]string{"2027-01-06", "2027-01-13", "2027-01-20", "2027-01-27"}},
		{"weekly from inside", Schedule{Kind: Weekly, Start: date(2026, time.December, 2)},
			date(2027, time.January, 1), date(2027, time.January, 14),
			[]string{"2027-01-06", "2027-01-13"}},
		{"biweekly across a year end", Schedule{Kind: Biweekly, Start: date(2026, time.December, 18)},
			date(2026, time.December, 1), date(2027, time.January, 31),
			[]string{"2026-12-18", "2027-01-01", "2027-01-15", "2027-01-29"}},
		{"biweekly from after start", Schedule{Kind: Biweekly, Start: date(2026, time.December, 18)},
			date(2027, time.January, 2), date(2027, time.February, 11),
			[]string{"2027-01-15", "2027-01-29"}},
		{"biweekly from on a pay date", Schedule{Kind: Biweekly, Start: date(2026, time.December, 18)},
			date(2027, time.January, 1), date(2027, time.January, 1),
			[]string{"2027-01-01"}},
		{"semimonthly", Schedule{Kind: Semimonthly, Day1: 1, Day2: 15, Start: date(2027, time.January, 1)},
			date(2027, time.January, 1), date(2027, time.February, 28),
			[]string{"2027-01-01", "2027-01-15", "2027-02-01", "2027-02-15"}},
		{"semimonthly 15 and 31 in February", Schedule{Kind: Semimonthly, Day1: 15, Day2: 31, Start: date(2027, time.January, 1)},
			date(2027, time.January, 1), date(2027, time.March, 31),
			[]string{"2027-01-15", "2027-01-31", "2027-02-15", "2027-02-28", "2027-03-15", "2027-03-31"}},
		{"semimonthly 15 and 31 in leap February", Schedule{Kind: Semimonthly, Day1: 15, Day2: 31, Start: date(2028, time.January, 1)},
			date(2028, time.February, 1), date(2028, time.February, 29),
			[]string{"2028-02-15", "2028-02-29"}},
		{"semimonthly 30 and 31 in February are two pays", Schedule{Kind: Semimonthly, Day1: 30, Day2: 31, Start: date(2027, time.January, 1)},
			date(2027, time.February, 1), date(2027, time.March, 31),
			[]string{"2027-02-28", "2027-02-28", "2027-03-30", "2027-03-31"}},
		{"semimonthly before start", Schedule{Kind: Semimonthly, Day1: 1, Day2: 15, Start: date(2027, time.January, 10)},
			date(2027, time.January, 1), date(2027, time.January, 31),
			[]string{"2027-01-15"}},
		{"monthly 31", Schedule{Kind: Monthly, Day1: 31, Start: date(2027, time.January, 1)},
			date(2027, time.January, 1), date(2027, time.April, 30),
			[]string{"2027-01-31", "2027-02-28", "2027-03-31", "2027-04-30"}},
		{"monthly across a year end", Schedule{Kind: Monthly, Day1: 5, Start: date(2026, time.November, 1)},
			date(2026, time.December, 1), date(2027, time.January, 31),
			[]string{"2026-12-05", "2027-01-05"}},
		{"stop leaves out its own day and after", Schedule{Kind: Weekly, Start: date(2027, time.January, 1), Stop: &stop},
			date(2027, time.January, 1), date(2027, time.January, 31),
			[]string{"2027-01-01", "2027-01-08"}},
		{"range before start", Schedule{Kind: Monthly, Day1: 1, Start: date(2027, time.June, 1)},
			date(2027, time.January, 1), date(2027, time.March, 31),
			[]string{}},
		{"unknown kind", Schedule{Kind: "daily", Start: date(2027, time.January, 1)},
			date(2027, time.January, 1), date(2027, time.January, 31),
			[]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := fmtDates(tt.s.Dates(tt.from, tt.to))
			if !slices.Equal(got, tt.want) {
				t.Fatalf("Dates = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRepeat(t *testing.T) {
	tests := []struct {
		name     string
		on       time.Time
		kind     string
		from, to time.Time
		want     []string
	}{
		{"none in range", date(2027, time.August, 2), NoRepeat,
			date(2027, time.July, 1), date(2028, time.June, 30), []string{"2027-08-02"}},
		{"none out of range", date(2027, time.August, 2), NoRepeat,
			date(2027, time.September, 1), date(2028, time.June, 30), []string{}},
		{"yearly", date(2027, time.August, 2), Yearly,
			date(2027, time.July, 1), date(2029, time.December, 31), []string{"2027-08-02", "2028-08-02", "2029-08-02"}},
		{"yearly from February 29", date(2028, time.February, 29), Yearly,
			date(2028, time.January, 1), date(2032, time.December, 31),
			[]string{"2028-02-29", "2029-02-28", "2030-02-28", "2031-02-28", "2032-02-29"}},
		{"yearly from February 29 lands on February 28 2029", date(2028, time.February, 29), Yearly,
			date(2029, time.January, 1), date(2029, time.December, 31), []string{"2029-02-28"}},
		{"yearly never before its date", date(2028, time.August, 2), Yearly,
			date(2027, time.January, 1), date(2028, time.December, 31), []string{"2028-08-02"}},
		{"monthly from the 31st", date(2027, time.January, 31), Monthly,
			date(2027, time.January, 1), date(2027, time.April, 30),
			[]string{"2027-01-31", "2027-02-28", "2027-03-31", "2027-04-30"}},
		{"monthly from inside", date(2027, time.January, 10), Monthly,
			date(2027, time.March, 11), date(2027, time.May, 10), []string{"2027-04-10", "2027-05-10"}},
		{"unknown kind", date(2027, time.January, 10), "weekly",
			date(2027, time.January, 1), date(2027, time.December, 31), []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := fmtDates(Repeat(tt.on, tt.kind, tt.from, tt.to))
			if !slices.Equal(got, tt.want) {
				t.Fatalf("Repeat = %v, want %v", got, tt.want)
			}
		})
	}
}
