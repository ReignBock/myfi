package money_test

import (
	"testing"

	"github.com/ReignBock/myfi/internal/money"
)

func TestWithin(t *testing.T) {
	tests := []struct {
		name             string
		actual, expected money.Cents
		want             bool
	}{
		{"exact", -12000, -12000, true},
		{"slightly more", -12043, -12000, true},
		{"exactly 1% more", -12120, -12000, true},
		{"just over 1% more", -12121, -12000, false},
		{"exactly 1% less", -11880, -12000, true},
		{"just over 1% less", -11879, -12000, false},
		{"zero expected, zero actual", 0, 0, true},
		{"zero expected, one cent", -1, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := money.Within(tt.actual, tt.expected, money.BasisPoints(100)); got != tt.want {
				t.Errorf("Within(%d, %d, 100) = %v, want %v", tt.actual, tt.expected, got, tt.want)
			}
		})
	}
}
