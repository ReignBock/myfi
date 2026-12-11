package money_test

import (
	"errors"
	"slices"
	"testing"

	"pgregory.net/rapid"

	"github.com/ReignBock/myfi/internal/money"
)

func TestSplit(t *testing.T) {
	tests := []struct {
		name    string
		amount  money.Cents
		portion []money.Portion
		want    []money.Share
	}{
		{"even", 10000, []money.Portion{{1, 5000}, {2, 5000}}, []money.Share{{1, 5000}, {2, 5000}}},
		{"odd_cent", 1001, []money.Portion{{1, 5000}, {2, 5000}}, []money.Share{{1, 501}, {2, 500}}},
		{"thirds", 100, []money.Portion{{1, 3333}, {2, 3333}, {3, 3334}}, []money.Share{{1, 33}, {2, 33}, {3, 34}}},
		{"largest_remainder", 10, []money.Portion{{1, 3500}, {2, 6500}}, []money.Share{{1, 4}, {2, 6}}},
		{"zero_percent", 999, []money.Portion{{1, 0}, {2, 10000}}, []money.Share{{1, 0}, {2, 999}}},
		{"unordered_input", 1001, []money.Portion{{2, 5000}, {1, 5000}}, []money.Share{{1, 501}, {2, 500}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := money.Split(tt.amount, tt.portion)
			if err != nil {
				t.Fatalf("Split: %v", err)
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("Split = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSplitDoesNotChangeInput(t *testing.T) {
	in := []money.Portion{{2, 5000}, {1, 5000}}
	if _, err := money.Split(1001, in); err != nil {
		t.Fatal(err)
	}
	if in[0].Person != 2 || in[1].Person != 1 {
		t.Fatalf("input was reordered: %v", in)
	}
}

func TestSplitErrors(t *testing.T) {
	ok := []money.Portion{{1, 5000}, {2, 5000}}
	portionCases := []struct {
		name    string
		portion []money.Portion
	}{
		{"sum_9999", []money.Portion{{1, 5000}, {2, 4999}}},
		{"sum_10001", []money.Portion{{1, 5000}, {2, 5001}}},
		{"negative_bp", []money.Portion{{1, -1}, {2, 5000}, {3, 5001}}},
		{"bp_over_whole", []money.Portion{{1, 10001}, {2, -1}}},
		{"duplicate_person", []money.Portion{{1, 5000}, {1, 5000}}},
		{"empty", nil},
	}
	for _, tt := range portionCases {
		t.Run(tt.name, func(t *testing.T) {
			if err := money.ValidatePortions(tt.portion); !errors.Is(err, money.ErrPortions) {
				t.Fatalf("ValidatePortions = %v, want ErrPortions", err)
			}
			if _, err := money.Split(100, tt.portion); !errors.Is(err, money.ErrPortions) {
				t.Fatalf("Split = %v, want ErrPortions", err)
			}
		})
	}
	if err := money.ValidatePortions(ok); err != nil {
		t.Fatalf("ValidatePortions(valid) = %v", err)
	}
	for _, amount := range []money.Cents{0, -1, money.MaxBillCents + 1} {
		if _, err := money.Split(amount, ok); !errors.Is(err, money.ErrAmount) {
			t.Fatalf("Split(%d) = %v, want ErrAmount", amount, err)
		}
	}
	if _, err := money.Split(money.MaxBillCents, ok); err != nil {
		t.Fatalf("Split(MaxBillCents) = %v", err)
	}
}

// validPortions draws 1 to 4 people with distinct IDs and basis points that add up to Whole.
func validPortions() *rapid.Generator[[]money.Portion] {
	return rapid.Custom(func(t *rapid.T) []money.Portion {
		n := rapid.IntRange(1, 4).Draw(t, "people")
		ids := rapid.SliceOfNDistinct(rapid.Int64Range(1, 1000), n, n, func(v int64) int64 { return v }).Draw(t, "ids")
		left := int32(money.Whole)
		out := make([]money.Portion, n)
		for i, id := range ids {
			bp := left
			if i < n-1 {
				bp = rapid.Int32Range(0, left).Draw(t, "bp")
			}
			out[i] = money.Portion{Person: money.PersonID(id), BP: money.BasisPoints(bp)}
			left -= bp
		}
		return out
	})
}

func TestSplitProperties(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		amount := money.Cents(rapid.Int64Range(1, int64(money.MaxBillCents)).Draw(t, "amount"))
		portions := validPortions().Draw(t, "portions")

		shares, err := money.Split(amount, portions)
		if err != nil {
			t.Fatalf("Split: %v", err)
		}
		if len(shares) != len(portions) {
			t.Fatalf("got %d shares for %d portions", len(shares), len(portions))
		}

		var sum money.Cents
		for _, s := range shares {
			sum += s.Amount
		}
		if sum != amount {
			t.Fatalf("shares sum to %d, want %d", sum, amount)
		}

		bpOf := map[money.PersonID]money.BasisPoints{}
		for _, p := range portions {
			bpOf[p.Person] = p.BP
		}
		for i, s := range shares {
			if i > 0 && shares[i-1].Person >= s.Person {
				t.Fatalf("shares not ordered by person: %v", shares)
			}
			// exact = amount*bp/10000; share must be floor or floor+1.
			// amount*bp stays below 1e11*1e4 = 1e15, safe in int64.
			num := int64(amount) * int64(bpOf[s.Person])
			floor := num / int64(money.Whole)
			if int64(s.Amount) != floor && int64(s.Amount) != floor+1 {
				t.Fatalf("person %d share %d, exact %d/10000 (floor %d)", s.Person, s.Amount, num, floor)
			}
		}

		shuffled := rapid.Permutation(portions).Draw(t, "order")
		again, err := money.Split(amount, shuffled)
		if err != nil {
			t.Fatalf("Split shuffled: %v", err)
		}
		if !slices.Equal(shares, again) {
			t.Fatalf("order changed result: %v vs %v", shares, again)
		}
	})
}
