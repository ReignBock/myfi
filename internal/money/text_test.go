package money_test

import (
	"errors"
	"testing"

	"pgregory.net/rapid"

	"github.com/ReignBock/myfi/internal/money"
)

func TestParseDollars(t *testing.T) {
	tests := []struct {
		in   string
		want money.Cents
	}{
		{"1,234.5", 123450},
		{"$50", 5000},
		{"0", 0},
		{"0.01", 1},
		{" 12.99 ", 1299},
		{"1234.56", 123456},
		{"1,234,567.89", 123456789},
		{"999999999.99", 99_999_999_999},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := money.ParseDollars(tt.in)
			if err != nil {
				t.Fatalf("ParseDollars(%q): %v", tt.in, err)
			}
			if got != tt.want {
				t.Errorf("got %d, want %d", got, tt.want)
			}
		})
	}
}

func TestParseDollarsRejects(t *testing.T) {
	for _, in := range []string{"", "50.005", "-50", "+5", "1e3", "1,23", "1,2345", ",123", "12.", ".5", "abc", "1.2.3", "1000000000", "1000000000.00", "99999999999999999999", "$ 5", "$$5"} {
		t.Run(in, func(t *testing.T) {
			if _, err := money.ParseDollars(in); !errors.Is(err, money.ErrDollars) {
				t.Errorf("ParseDollars(%q): got %v, want ErrDollars", in, err)
			}
		})
	}
}

func TestDollarsErrorText(t *testing.T) {
	_, err := money.ParseDollars("-50")
	want := "Write the amount in dollars, like 1234.56, without a sign."
	if err == nil || err.Error() != want {
		t.Errorf("got %v, want %q", err, want)
	}
}

func TestFormatDollars(t *testing.T) {
	tests := []struct {
		in   money.Cents
		want string
	}{
		{0, "0.00"}, {1, "0.01"}, {5000, "50.00"}, {123456, "1234.56"},
		{-123456, "-1234.56"}, {-5, "-0.05"}, {money.MaxBillCents, "999999999.99"},
	}
	for _, tt := range tests {
		if got := money.FormatDollars(tt.in); got != tt.want {
			t.Errorf("FormatDollars(%d) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestDollarsRoundTrip(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		c := money.Cents(rapid.Int64Range(0, int64(money.MaxBillCents)).Draw(t, "cents"))
		got, err := money.ParseDollars(money.FormatDollars(c))
		if err != nil || got != c {
			t.Fatalf("round trip of %d: got %d, %v", c, got, err)
		}
	})
}

func TestParsePercent(t *testing.T) {
	tests := []struct {
		in   string
		want money.RateBP
	}{
		{" 12.99% ", 1299}, {"12.99", 1299}, {"0", 0}, {"5", 500}, {"5.5", 550},
		{"100", 10000}, {"100.00%", 10000}, {"24.99", 2499},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := money.ParsePercent(tt.in)
			if err != nil {
				t.Fatalf("ParsePercent(%q): %v", tt.in, err)
			}
			if got != tt.want {
				t.Errorf("got %d, want %d", got, tt.want)
			}
		})
	}
}

func TestParsePercentRejects(t *testing.T) {
	for _, in := range []string{"", "100.01", "101", "-5", "1e1", "12.345", "12.", ".5", "1,5", "%", "5%%", "1000"} {
		t.Run(in, func(t *testing.T) {
			if _, err := money.ParsePercent(in); !errors.Is(err, money.ErrPercent) {
				t.Errorf("ParsePercent(%q): got %v, want ErrPercent", in, err)
			}
		})
	}
}

func TestFormatPercent(t *testing.T) {
	tests := []struct {
		in   money.RateBP
		want string
	}{{0, "0.00"}, {1299, "12.99"}, {500, "5.00"}, {10000, "100.00"}, {5, "0.05"}}
	for _, tt := range tests {
		if got := money.FormatPercent(tt.in); got != tt.want {
			t.Errorf("FormatPercent(%d) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestPercentRoundTrip(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		r := money.RateBP(rapid.Int32Range(0, int32(money.MaxRateBP)).Draw(t, "rate"))
		got, err := money.ParsePercent(money.FormatPercent(r))
		if err != nil || got != r {
			t.Fatalf("round trip of %d: got %d, %v", r, got, err)
		}
	})
}
