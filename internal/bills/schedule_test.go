package bills

import (
	"slices"
	"testing"
	"time"
)

func date(s string) time.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return t
}

func dayPtr(s string) *time.Time {
	t := date(s)
	return &t
}

func texts(dates []time.Time) []string {
	var out []string
	for _, d := range dates {
		out = append(out, d.Format(time.DateOnly))
	}
	return out
}

func TestDates(t *testing.T) {
	tests := []struct {
		name     string
		s        Schedule
		from, to string
		want     []string
	}{
		{
			name: "monthly on the 31st",
			s:    Schedule{First: date("2027-01-31"), Repeat: Monthly},
			from: "2027-01-01", to: "2027-04-30",
			want: []string{"2027-01-31", "2027-02-28", "2027-03-31", "2027-04-30"},
		},
		{
			name: "yearly on February 29",
			s:    Schedule{First: date("2028-02-29"), Repeat: Yearly},
			from: "2029-01-01", to: "2032-12-31",
			want: []string{"2029-02-28", "2030-02-28", "2031-02-28", "2032-02-29"},
		},
		{
			name: "monthly on the 31st, first in February",
			s:    Schedule{First: date("2027-02-28"), Day: 31, Repeat: Monthly},
			from: "2027-01-01", to: "2027-04-30",
			want: []string{"2027-02-28", "2027-03-31", "2027-04-30"},
		},
		{
			name: "yearly on the 31st in February",
			s:    Schedule{First: date("2027-02-28"), Day: 31, Repeat: Yearly},
			from: "2027-01-01", to: "2029-12-31",
			want: []string{"2027-02-28", "2028-02-29", "2029-02-28"},
		},
		{
			name: "never",
			s:    Schedule{First: date("2027-03-10"), Repeat: Never},
			from: "2027-01-01", to: "2028-12-31",
			want: []string{"2027-03-10"},
		},
		{
			name: "never, read from after it",
			s:    Schedule{First: date("2027-03-10"), Repeat: Never},
			from: "2027-03-11", to: "2028-12-31",
		},
		{
			name: "both ends included",
			s:    Schedule{First: date("2027-01-15"), Repeat: Monthly},
			from: "2027-02-15", to: "2027-03-15",
			want: []string{"2027-02-15", "2027-03-15"},
		},
		{
			name: "nothing on or after the stop",
			s:    Schedule{First: date("2027-01-31"), Repeat: Monthly, StoppedOn: dayPtr("2027-03-31")},
			from: "2027-01-01", to: "2027-12-31",
			want: []string{"2027-01-31", "2027-02-28"},
		},
		{
			name: "nothing before From, days still counted from First",
			s:    Schedule{First: date("2027-01-31"), Repeat: Monthly, From: dayPtr("2027-02-01")},
			from: "2027-01-01", to: "2027-04-30",
			want: []string{"2027-02-28", "2027-03-31", "2027-04-30"},
		},
		{
			name: "stopped before First",
			s:    Schedule{First: date("2027-03-10"), Repeat: Monthly, StoppedOn: dayPtr("2027-02-01")},
			from: "2027-01-01", to: "2027-12-31",
		},
		{
			name: "From after the stop",
			s:    Schedule{First: date("2027-01-10"), Repeat: Monthly, From: dayPtr("2027-05-01"), StoppedOn: dayPtr("2027-03-01")},
			from: "2027-01-01", to: "2027-12-31",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := texts(tt.s.Dates(date(tt.from), date(tt.to)))
			if !slices.Equal(got, tt.want) {
				t.Errorf("Dates = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNext(t *testing.T) {
	tests := []struct {
		name  string
		s     Schedule
		after string
		want  string // empty when there is none
	}{
		{
			name:  "the date itself is not next",
			s:     Schedule{First: date("2027-01-15"), Repeat: Monthly},
			after: "2027-01-15", want: "2027-02-15",
		},
		{
			name:  "first date far ahead",
			s:     Schedule{First: date("2030-06-01"), Repeat: Monthly},
			after: "2027-01-01", want: "2030-06-01",
		},
		{
			name:  "From far ahead",
			s:     Schedule{First: date("2027-01-31"), Repeat: Monthly, From: dayPtr("2029-02-01")},
			after: "2027-01-01", want: "2029-02-28",
		},
		{
			name:  "yearly February 29, a leap year on",
			s:     Schedule{First: date("2024-02-29"), Repeat: Yearly},
			after: "2027-02-28", want: "2028-02-29",
		},
		{
			name:  "yearly February 29, from the leap day",
			s:     Schedule{First: date("2028-02-29"), Repeat: Yearly},
			after: "2028-02-29", want: "2029-02-28",
		},
		{
			name:  "never, before its date",
			s:     Schedule{First: date("2027-03-10"), Repeat: Never},
			after: "2027-03-09", want: "2027-03-10",
		},
		{
			name:  "never, after its date",
			s:     Schedule{First: date("2027-03-10"), Repeat: Never},
			after: "2027-03-10",
		},
		{
			name:  "stopped",
			s:     Schedule{First: date("2027-01-15"), Repeat: Monthly, StoppedOn: dayPtr("2027-02-01")},
			after: "2027-01-15",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := tt.s.Next(date(tt.after))
			if tt.want == "" {
				if ok {
					t.Errorf("Next = %s, want none", got.Format(time.DateOnly))
				}
				return
			}
			if !ok || !got.Equal(date(tt.want)) {
				t.Errorf("Next = %s, %t, want %s", got.Format(time.DateOnly), ok, tt.want)
			}
		})
	}
}

// TestScheduleCountsDays: the time of day and the zone of a time never matter, only its
// calendar day.
func TestScheduleCountsDays(t *testing.T) {
	west := time.FixedZone("west", -5*60*60)
	at := func(s string, hour int) time.Time {
		d := date(s)
		return time.Date(d.Year(), d.Month(), d.Day(), hour, 30, 0, 0, west)
	}
	stop, from := at("2027-04-15", 23), at("2027-02-15", 23)
	s := Schedule{First: at("2027-01-15", 23), Repeat: Monthly, From: &from, StoppedOn: &stop}
	if got, want := texts(s.Dates(at("2027-01-01", 1), at("2027-12-31", 1))), []string{"2027-02-15", "2027-03-15"}; !slices.Equal(got, want) {
		t.Errorf("Dates = %v, want %v", got, want)
	}
	if got, want := texts(s.Dates(at("2027-02-15", 1), at("2027-04-14", 1))), []string{"2027-02-15", "2027-03-15"}; !slices.Equal(got, want) {
		t.Errorf("Dates = %v, want %v", got, want)
	}
	if got, ok := s.Next(at("2027-02-15", 23)); !ok || !got.Equal(date("2027-03-15")) {
		t.Errorf("Next = %v, %t", got, ok)
	}
	if got := s.start(); !got.Equal(date("2027-02-15")) {
		t.Errorf("start = %v", got)
	}
	today := at("2027-03-15", 23)
	if got := s.Moves(date("2027-03-20"), today); !got.Equal(date("2027-03-15")) {
		t.Errorf("Moves = %v, want today", got)
	}
	kept := at("2027-03-31", 23)
	moved := s.Moved(at("2027-04-01", 1), Monthly, &kept)
	if !moved.First.Equal(date("2027-04-01")) || moved.From != nil {
		t.Errorf("Moved = %+v, want April 1 and no From", moved)
	}
}

func TestMoved(t *testing.T) {
	old := Schedule{First: date("2026-10-05"), Repeat: Monthly, From: dayPtr("2026-11-01")}
	tests := []struct {
		name     string
		first    string
		repeat   Repeat
		lastKept *time.Time
		from, to string
		want     []string
	}{
		{
			name:  "monthly waits for the next month",
			first: "2026-12-20", repeat: Monthly, lastKept: dayPtr("2026-12-05"),
			from: "2026-01-01", to: "2027-02-28",
			want: []string{"2027-01-20", "2027-02-20"},
		},
		{
			name:  "nothing kept starts at first",
			first: "2026-12-20", repeat: Monthly,
			from: "2026-01-01", to: "2027-01-31",
			want: []string{"2026-12-20", "2027-01-20"},
		},
		{
			name:  "first after the kept month starts at first",
			first: "2027-01-01", repeat: Monthly, lastKept: dayPtr("2026-12-31"),
			from: "2026-01-01", to: "2027-02-28",
			want: []string{"2027-01-01", "2027-02-01"},
		},
		{
			name:  "the 31st stays the 31st",
			first: "2027-01-31", repeat: Monthly, lastKept: dayPtr("2027-01-15"),
			from: "2027-01-01", to: "2027-04-30",
			want: []string{"2027-02-28", "2027-03-31", "2027-04-30"},
		},
		{
			name:  "yearly waits for the next year",
			first: "2027-09-01", repeat: Yearly, lastKept: dayPtr("2027-03-05"),
			from: "2027-01-01", to: "2029-12-31",
			want: []string{"2028-09-01", "2029-09-01"},
		},
		{
			name:  "yearly, first past the kept year, starts at first",
			first: "2028-02-01", repeat: Yearly, lastKept: dayPtr("2027-03-05"),
			from: "2027-01-01", to: "2029-12-31",
			want: []string{"2028-02-01", "2029-02-01"},
		},
		{
			name:  "never, later in the kept month, keeps its date",
			first: "2026-12-20", repeat: Never, lastKept: dayPtr("2026-12-05"),
			from: "2026-01-01", to: "2027-12-31",
			want: []string{"2026-12-20"},
		},
		{
			name:  "never, on the kept day, has no date",
			first: "2026-12-05", repeat: Never, lastKept: dayPtr("2026-12-05"),
			from: "2026-01-01", to: "2027-12-31",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := old.Moved(date(tt.first), tt.repeat, tt.lastKept)
			if !s.First.Equal(date(tt.first)) || s.Repeat != tt.repeat {
				t.Errorf("Moved = %s %s, want %s %s", s.First.Format(time.DateOnly), s.Repeat, tt.first, tt.repeat)
			}
			got := texts(s.Dates(date(tt.from), date(tt.to)))
			if !slices.Equal(got, tt.want) {
				t.Errorf("Dates = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMovedStaysStopped(t *testing.T) {
	s := Schedule{First: date("2027-01-05"), Repeat: Monthly, StoppedOn: dayPtr("2027-03-01")}
	got := texts(s.Moved(date("2027-01-20"), Monthly, nil).Dates(date("2027-01-01"), date("2027-12-31")))
	want := []string{"2027-01-20", "2027-02-20"}
	if !slices.Equal(got, want) {
		t.Errorf("Dates = %v, want %v", got, want)
	}
}
