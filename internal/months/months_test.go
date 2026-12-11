package months

import (
	"testing"
	"time"
	_ "time/tzdata"
)

func date(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func TestParse(t *testing.T) {
	tests := []struct {
		in      string
		want    Month
		wantErr bool
	}{
		{"2026-11", Month{2026, time.November}, false},
		{"2026-13", Month{}, true},
		{"2026-00", Month{}, true},
		{"2026-1", Month{}, true},
		{"26-11", Month{}, true},
		{"", Month{}, true},
		{"2026-11-01", Month{}, true},
		{"0000-01", Month{}, true},
		{"+026-11", Month{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := Parse(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Parse(%q) error = %v, wantErr %v", tt.in, err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("Parse(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestStringNextBeforeOfFirstDay(t *testing.T) {
	m := Month{2026, time.November}
	if got := m.String(); got != "2026-11" {
		t.Errorf("String = %q", got)
	}
	if got := (Month{2026, time.December}).Next(); got != (Month{2027, time.January}) {
		t.Errorf("Next across year = %v", got)
	}
	if got := m.Next(); got != (Month{2026, time.December}) {
		t.Errorf("Next = %v", got)
	}
	if !m.Before(Month{2026, time.December}) || m.Before(m) || m.Before(Month{2025, time.December}) {
		t.Error("Before is wrong")
	}
	if got := Of(date(2026, time.November, 30)); got != m {
		t.Errorf("Of = %v", got)
	}
	if got := m.FirstDay(); !got.Equal(date(2026, time.November, 1)) || got.Location() != time.UTC {
		t.Errorf("FirstDay = %v", got)
	}
}

func TestAssign(t *testing.T) {
	oct, nov, dec, sep := Month{2026, time.October}, Month{2026, time.November}, Month{2026, time.December}, Month{2026, time.September}
	tests := []struct {
		name    string
		date    Month
		settled map[Month]bool
		want    Month
	}{
		{"oct settled", oct, map[Month]bool{oct: true}, nov},
		{"oct and nov settled", oct, map[Month]bool{oct: true, nov: true}, dec},
		{"oct unsettled", oct, map[Month]bool{}, oct},
		{"sep settled oct unsettled", sep, map[Month]bool{sep: true}, oct},
		{"nil map", oct, nil, oct},
		{"false entry", oct, map[Month]bool{oct: false}, oct},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Assign(tt.date, tt.settled); got != tt.want {
				t.Fatalf("Assign = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDueDate(t *testing.T) {
	tests := []struct {
		name string
		m    Month
		day  int
		want time.Time
	}{
		{"feb 2027 day 31", Month{2027, time.February}, 31, date(2027, time.February, 28)},
		{"feb 2028 day 30", Month{2028, time.February}, 30, date(2028, time.February, 29)},
		{"nov day 15", Month{2026, time.November}, 15, date(2026, time.November, 15)},
		{"nov day 31", Month{2026, time.November}, 31, date(2026, time.November, 30)},
		{"dec day 31", Month{2026, time.December}, 31, date(2026, time.December, 31)},
		{"day 0", Month{2026, time.November}, 0, date(2026, time.November, 1)},
		{"negative day", Month{2026, time.November}, -5, date(2026, time.November, 1)},
		{"day 99", Month{2026, time.November}, 99, date(2026, time.November, 30)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DueDate(tt.m, tt.day)
			if !got.Equal(tt.want) || got.Location() != time.UTC {
				t.Fatalf("DueDate = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestToday(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		now  time.Time
		loc  *time.Location
		want time.Time
	}{
		{"new york before midnight", time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC), ny, date(2026, time.November, 30)},
		{"new york same day", time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC), ny, date(2026, time.December, 1)},
		{"dst day before local midnight", time.Date(2026, 3, 8, 4, 59, 0, 0, time.UTC), ny, date(2026, time.March, 7)},
		{"dst day after local midnight", time.Date(2026, 3, 8, 6, 59, 0, 0, time.UTC), ny, date(2026, time.March, 8)},
		{"after dst, before local midnight", time.Date(2026, 3, 9, 3, 59, 0, 0, time.UTC), ny, date(2026, time.March, 8)},
		{"after dst, after local midnight", time.Date(2026, 3, 9, 4, 0, 0, 0, time.UTC), ny, date(2026, time.March, 9)},
		{"utc", time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC), time.UTC, date(2026, time.December, 1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Today(tt.now, tt.loc)
			if !got.Equal(tt.want) || got.Location() != time.UTC {
				t.Fatalf("Today = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestOverdue(t *testing.T) {
	due := date(2026, time.November, 12)
	tests := []struct {
		name      string
		today     time.Time
		hasActual bool
		want      bool
	}{
		{"due day", date(2026, time.November, 12), false, false},
		{"day after", date(2026, time.November, 13), false, true},
		{"day before", date(2026, time.November, 11), false, false},
		{"day after with actual", date(2026, time.November, 13), true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Overdue(due, tt.today, tt.hasActual); got != tt.want {
				t.Fatalf("Overdue = %v, want %v", got, tt.want)
			}
		})
	}
}
