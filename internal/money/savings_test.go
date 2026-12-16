package money_test

import (
	"errors"
	"math"
	"math/big"
	"testing"

	"github.com/ReignBock/myfi/internal/money"
)

func TestAPYPeriodRate(t *testing.T) {
	tests := []struct {
		apy     money.RateBP
		periods int
		want    money.PeriodRate
	}{
		{410, 12, 3354094899},
		{1200, 12, 9488792934},
		{0, 12, 0},
		{10000, 12, 59463094359},
		{410, 1, 41000000000},
	}
	scale := big.NewInt(int64(money.PeriodRateScale))
	for _, tt := range tests {
		got, err := money.APYPeriodRate(tt.apy, tt.periods)
		if err != nil {
			t.Fatalf("APYPeriodRate(%d, %d): %v", tt.apy, tt.periods, err)
		}
		if got != tt.want {
			t.Errorf("APYPeriodRate(%d, %d) = %d, want %d", tt.apy, tt.periods, got, tt.want)
		}
		// (scale+r)^n * 10000 <= (10000+apy) * scale^n < (scale+r+1)^n * 10000
		n := big.NewInt(int64(tt.periods))
		pow := func(r int64) *big.Int {
			b := new(big.Int).Add(scale, big.NewInt(r))
			return b.Mul(b.Exp(b, n, nil), big.NewInt(10000))
		}
		target := new(big.Int).Exp(scale, n, nil)
		target.Mul(target, big.NewInt(10000+int64(tt.apy)))
		if pow(int64(got)).Cmp(target) > 0 || pow(int64(got)+1).Cmp(target) <= 0 {
			t.Errorf("APYPeriodRate(%d, %d) = %d is not the largest r within the APY", tt.apy, tt.periods, got)
		}
	}
	for _, bad := range []struct {
		apy     money.RateBP
		periods int
	}{{10001, 12}, {-1, 12}, {410, 0}} {
		if _, err := money.APYPeriodRate(bad.apy, bad.periods); !errors.Is(err, money.ErrInterest) {
			t.Errorf("APYPeriodRate(%d, %d): got %v, want ErrInterest", bad.apy, bad.periods, err)
		}
	}
}

func TestPeriodInterest(t *testing.T) {
	tests := []struct {
		balance money.Cents
		r       money.PeriodRate
		want    money.Cents
	}{
		{1000000, 3354094899, 3354},
		{10000, 9488792934, 95},
		{1, 500000000000, 1},
		{1, 499999999999, 0},
		{0, 9488792934, 0},
	}
	for _, tt := range tests {
		got, err := money.PeriodInterest(tt.balance, tt.r)
		if err != nil || got != tt.want {
			t.Errorf("PeriodInterest(%d, %d) = %d, %v, want %d", tt.balance, tt.r, got, err, tt.want)
		}
	}

	const r = money.PeriodRate(59463094359)
	got, err := money.PeriodInterest(math.MaxInt64, r)
	if err != nil {
		t.Fatal(err)
	}
	want := new(big.Int).Mul(big.NewInt(math.MaxInt64), big.NewInt(int64(r)))
	want.Add(want, big.NewInt(int64(money.PeriodRateScale)/2))
	want.Quo(want, big.NewInt(int64(money.PeriodRateScale)))
	if big.NewInt(int64(got)).Cmp(want) != 0 {
		t.Errorf("PeriodInterest(MaxInt64) = %d, want %s", got, want)
	}

	for _, bad := range []struct {
		balance money.Cents
		r       money.PeriodRate
	}{{-1, 1}, {1, -1}, {1, money.PeriodRateScale + 1}} {
		if _, err := money.PeriodInterest(bad.balance, bad.r); !errors.Is(err, money.ErrInterest) {
			t.Errorf("PeriodInterest(%d, %d): got %v, want ErrInterest", bad.balance, bad.r, err)
		}
	}
}

func TestImpliedAPY(t *testing.T) {
	// $20,000.00 for 30 days.
	const balanceDays = money.Cents(60000000)
	tests := []struct {
		interest money.Cents
		want     money.RateBP
	}{
		{6210, 385},
		{6440, 400},
		{6439, 399},
		{6772, 421},
		{6771, 420},
		{0, 0},
	}
	for _, tt := range tests {
		got, err := money.ImpliedAPY(tt.interest, balanceDays)
		if err != nil || got != tt.want {
			t.Errorf("ImpliedAPY(%d, %d) = %d, %v, want %d", tt.interest, balanceDays, got, err, tt.want)
		}
	}
	for _, bad := range []struct{ interest, balanceDays money.Cents }{
		{100, 0},
		{100, -1},
		{-1, balanceDays},
		{60000000, balanceDays}, // above 100%
	} {
		if _, err := money.ImpliedAPY(bad.interest, bad.balanceDays); !errors.Is(err, money.ErrImplied) {
			t.Errorf("ImpliedAPY(%d, %d): got %v, want ErrImplied", bad.interest, bad.balanceDays, err)
		}
	}
}

func TestMeanRate(t *testing.T) {
	daily := make([]money.RateBP, 0, 30)
	for range 16 {
		daily = append(daily, 410)
	}
	for range 14 {
		daily = append(daily, 385)
	}
	if got, err := money.MeanRate(daily); err != nil || got != 398 {
		t.Errorf("16 days at 410 and 14 at 385 = %d, %v, want 398", got, err)
	}
	if got, err := money.MeanRate([]money.RateBP{410, 411}); err != nil || got != 411 {
		t.Errorf("410 and 411 = %d, %v, want 411 (half up)", got, err)
	}
	if _, err := money.MeanRate(nil); !errors.Is(err, money.ErrInterest) {
		t.Errorf("empty: got %v, want ErrInterest", err)
	}
	if _, err := money.MeanRate([]money.RateBP{410, 10001}); !errors.Is(err, money.ErrInterest) {
		t.Errorf("a rate above 10000: got %v, want ErrInterest", err)
	}
}
