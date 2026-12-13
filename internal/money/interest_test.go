package money_test

import (
	"errors"
	"testing"

	"pgregory.net/rapid"

	"github.com/ReignBock/myfi/internal/money"
)

func TestMonthlyInterest(t *testing.T) {
	tests := []struct {
		name string
		owed money.Cents
		rate money.RateBP
		want money.Cents
	}{
		{"half_up", 100000, 2499, 2083},
		{"rounds_down", 1000, 1000, 8},
		{"zero_owed", 0, 2499, 0},
		{"zero_rate", 100000, 0, 0},
		{"full_rate", 120000, 10000, 10000},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := money.MonthlyInterest(tt.owed, tt.rate)
			if err != nil {
				t.Fatalf("MonthlyInterest: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %d, want %d", got, tt.want)
			}
		})
	}
}

func TestMonthlyInterestRejects(t *testing.T) {
	if _, err := money.MonthlyInterest(100000, 10001); !errors.Is(err, money.ErrInterest) {
		t.Errorf("rate 10001: got %v, want ErrInterest", err)
	}
	if _, err := money.MonthlyInterest(100000, -1); !errors.Is(err, money.ErrInterest) {
		t.Errorf("rate -1: got %v, want ErrInterest", err)
	}
	if _, err := money.MonthlyInterest(-1, 2499); !errors.Is(err, money.ErrInterest) {
		t.Errorf("owed -1: got %v, want ErrInterest", err)
	}
}

func TestPredictBalance(t *testing.T) {
	tests := []struct {
		name                    string
		last, charges, payments money.Cents
		rate                    money.RateBP
		accrues                 bool
		want                    money.Cents
	}{
		{"with_interest", 841200, 0, 33430, 600, true, 811809},
		{"no_interest", 841200, 0, 33430, 600, false, 807770},
		{"overpaid", 10000, 0, 50000, 2499, true, 0},
		{"charges_add", 10000, 5000, 0, 0, true, 15000},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := money.PredictBalance(tt.last, tt.charges, tt.payments, tt.rate, tt.accrues)
			if err != nil {
				t.Fatalf("PredictBalance: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %d, want %d", got, tt.want)
			}
		})
	}
}

func TestPredictBalanceRejectsRate(t *testing.T) {
	if _, err := money.PredictBalance(1000, 0, 0, 10001, true); !errors.Is(err, money.ErrInterest) {
		t.Errorf("got %v, want ErrInterest", err)
	}
}

func TestPredictBalanceProperties(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		amt := func(name string) money.Cents {
			return money.Cents(rapid.Int64Range(0, int64(money.MaxBillCents)).Draw(t, name))
		}
		last, charges, payments := amt("last"), amt("charges"), amt("payments")
		rate := money.RateBP(rapid.Int32Range(0, 10000).Draw(t, "rate"))

		with, err := money.PredictBalance(last, charges, payments, rate, true)
		if err != nil {
			t.Fatalf("accrues: %v", err)
		}
		without, err := money.PredictBalance(last, charges, payments, rate, false)
		if err != nil {
			t.Fatalf("no accrual: %v", err)
		}
		if with < 0 || without < 0 {
			t.Fatalf("negative result: %d, %d", with, without)
		}
		if without > with {
			t.Fatalf("without interest %d exceeds with interest %d", without, with)
		}
	})
}
