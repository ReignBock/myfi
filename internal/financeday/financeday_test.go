package financeday

import (
	"reflect"
	"testing"
	"time"
)

func date(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func TestParse(t *testing.T) {
	tests := []struct {
		name    string
		in      []int
		want    Days
		wantErr bool
	}{
		{"sorts", []int{15, 1}, Days{1, 15}, false},
		{"one", []int{31}, Days{31}, false},
		{"empty", nil, Days{}, false},
		{"zero", []int{0}, nil, true},
		{"negative", []int{-1}, nil, true},
		{"thirty two", []int{32}, nil, true},
		{"duplicate", []int{1, 15, 1}, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Parse(%v) error = %v, wantErr %v", tt.in, err, tt.wantErr)
			}
			if !tt.wantErr && (got == nil || !reflect.DeepEqual(got, tt.want)) {
				t.Fatalf("Parse(%v) = %#v, want %#v", tt.in, got, tt.want)
			}
		})
	}
}

func TestOnDate(t *testing.T) {
	tests := []struct {
		day   int
		year  int
		month time.Month
		want  time.Time
	}{
		{15, 2026, time.December, date(2026, time.December, 15)},
		{31, 2026, time.February, date(2026, time.February, 28)},
		{31, 2028, time.February, date(2028, time.February, 29)},
		{30, 2026, time.April, date(2026, time.April, 30)},
		{31, 2026, time.April, date(2026, time.April, 30)},
	}
	for _, tt := range tests {
		if got := OnDate(tt.day, tt.year, tt.month); !got.Equal(tt.want) {
			t.Errorf("OnDate(%d, %d, %v) = %v, want %v", tt.day, tt.year, tt.month, got, tt.want)
		}
	}
}

func TestFor(t *testing.T) {
	tests := []struct {
		name   string
		days   Days
		due    time.Time
		want   time.Time
		wantOK bool
	}{
		{"mid month", Days{1, 15}, date(2026, time.December, 10), date(2026, time.December, 1), true},
		{"due on a finance day", Days{1, 15}, date(2026, time.December, 15), date(2026, time.December, 1), true},
		{"after second day", Days{1, 15}, date(2026, time.December, 16), date(2026, time.December, 15), true},
		{"due on the first", Days{1, 15}, date(2026, time.December, 1), date(2026, time.November, 15), true},
		{"year boundary", Days{1, 15}, date(2027, time.January, 1), date(2026, time.December, 15), true},
		{"31 clamps in February", Days{31}, date(2026, time.March, 1), date(2026, time.February, 28), true},
		{"31 clamps in leap February", Days{31}, date(2028, time.March, 1), date(2028, time.February, 29), true},
		{"30 clamps in February", Days{30}, date(2026, time.February, 28), date(2026, time.January, 30), true},
		{"31 reaches back over a short month", Days{31}, date(2026, time.May, 1), date(2026, time.April, 30), true},
		{"unsorted days", Days{15, 1}, date(2026, time.December, 16), date(2026, time.December, 15), true},
		{"due with a time of day", Days{1, 15}, time.Date(2026, time.December, 15, 10, 0, 0, 0, time.UTC), date(2026, time.December, 1), true},
		{"empty", Days{}, date(2026, time.December, 10), time.Time{}, false},
		{"nil", nil, date(2026, time.December, 10), time.Time{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := For(tt.due, tt.days)
			if ok != tt.wantOK || !got.Equal(tt.want) {
				t.Fatalf("For(%v, %v) = %v, %v; want %v, %v", tt.due, tt.days, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestCurrent(t *testing.T) {
	tests := []struct {
		name   string
		days   Days
		today  time.Time
		want   time.Time
		wantOK bool
	}{
		{"between", Days{1, 15}, date(2026, time.December, 12), date(2026, time.December, 1), true},
		{"on a finance day", Days{1, 15}, date(2026, time.December, 15), date(2026, time.December, 15), true},
		{"before the first", Days{15}, date(2026, time.December, 3), date(2026, time.November, 15), true},
		{"clamped day today", Days{31}, date(2026, time.February, 28), date(2026, time.February, 28), true},
		{"empty", Days{}, date(2026, time.December, 12), time.Time{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := Current(tt.today, tt.days)
			if ok != tt.wantOK || !got.Equal(tt.want) {
				t.Fatalf("Current(%v, %v) = %v, %v; want %v, %v", tt.today, tt.days, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestNext(t *testing.T) {
	tests := []struct {
		name  string
		days  Days
		after time.Time
		want  time.Time
	}{
		{"between", Days{1, 15}, date(2026, time.December, 10), date(2026, time.December, 15)},
		{"on a finance day", Days{1, 15}, date(2026, time.December, 15), date(2027, time.January, 1)},
		{"year boundary", Days{15}, date(2026, time.December, 20), date(2027, time.January, 15)},
		{"31 clamps in February", Days{31}, date(2027, time.February, 1), date(2027, time.February, 28)},
		{"31 clamps in leap February", Days{31}, date(2028, time.February, 1), date(2028, time.February, 29)},
		{"after clamped day", Days{31}, date(2027, time.February, 28), date(2027, time.March, 31)},
		{"15 and 31 in February", Days{15, 31}, date(2027, time.February, 15), date(2027, time.February, 28)},
		{"15 and 31 after February", Days{15, 31}, date(2027, time.February, 28), date(2027, time.March, 15)},
		{"with a time of day", Days{1, 15}, time.Date(2026, time.December, 15, 10, 0, 0, 0, time.UTC), date(2027, time.January, 1)},
		{"empty", Days{}, date(2026, time.December, 10), time.Time{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Next(tt.after, tt.days); !got.Equal(tt.want) {
				t.Fatalf("Next(%v, %v) = %v, want %v", tt.after, tt.days, got, tt.want)
			}
		})
	}
}
