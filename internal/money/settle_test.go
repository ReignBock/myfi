package money

import (
	"errors"
	"slices"
	"testing"

	"pgregory.net/rapid"
)

func TestHouseholdMonth(t *testing.T) {
	half := []Portion{{1, 5000}, {2, 5000}}
	bills := []BillSplit{
		{Payer: 1, Amount: 500000, Portions: half},
		{Payer: 1, Amount: 21200, Portions: half},
		{Payer: 2, Amount: 1000000, Portions: half},
	}
	got, err := Balances([]PersonID{2, 1}, bills)
	if err != nil {
		t.Fatal(err)
	}
	want := []Balance{{1, 521200, 760600, -239400}, {2, 1000000, 760600, 239400}}
	if !slices.Equal(got, want) {
		t.Fatalf("balances = %v, want %v", got, want)
	}
	tr, err := FewestTransfers(got)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(tr, []Transfer{{1, 2, 239400}}) {
		t.Fatalf("transfers = %v", tr)
	}
}

func TestBalancesIncludesMembersAndParticipants(t *testing.T) {
	bills := []BillSplit{{Payer: 5, Amount: 1000, Portions: []Portion{{3, 10000}}}}
	got, err := Balances([]PersonID{9, 1}, bills)
	if err != nil {
		t.Fatal(err)
	}
	want := []Balance{{1, 0, 0, 0}, {3, 0, 1000, -1000}, {5, 1000, 0, 1000}, {9, 0, 0, 0}}
	if !slices.Equal(got, want) {
		t.Fatalf("balances = %v, want %v", got, want)
	}
}

func TestBalancesEmpty(t *testing.T) {
	got, err := Balances(nil, nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestBalancesInvalidBill(t *testing.T) {
	_, err := Balances([]PersonID{1}, []BillSplit{{Payer: 1, Amount: 0, Portions: []Portion{{1, 10000}}}})
	if !errors.Is(err, ErrAmount) {
		t.Fatalf("err = %v, want ErrAmount", err)
	}
	_, err = Balances([]PersonID{1}, []BillSplit{{Payer: 1, Amount: 100, Portions: []Portion{{1, 9000}}}})
	if !errors.Is(err, ErrPortions) {
		t.Fatalf("err = %v, want ErrPortions", err)
	}
}

func nets(m map[PersonID]Cents) []Balance {
	var b []Balance
	for p, n := range m {
		b = append(b, Balance{Person: p, Net: n})
	}
	slices.SortFunc(b, func(x, y Balance) int { return int(x.Person - y.Person) })
	return b
}

func TestFewestTransfersTable(t *testing.T) {
	cases := []struct {
		name string
		in   map[PersonID]Cents
		want []Transfer
	}{
		{"two blocks", map[PersonID]Cents{1: -100, 2: 100, 3: -50, 4: 50},
			[]Transfer{{1, 2, 100}, {3, 4, 50}}},
		{"one debtor three creditors", map[PersonID]Cents{1: -300, 2: 100, 3: 100, 4: 100},
			[]Transfer{{1, 2, 100}, {1, 3, 100}, {1, 4, 100}}},
		{"all zero", map[PersonID]Cents{1: 0, 2: 0}, nil},
		{"zero member hidden", map[PersonID]Cents{1: -100, 2: 0, 3: 100},
			[]Transfer{{1, 3, 100}}},
		{"tie goes to lower id", map[PersonID]Cents{1: -100, 2: -100, 3: 100, 4: 100},
			[]Transfer{{1, 3, 100}, {2, 4, 100}}},
		{"largest pairs first", map[PersonID]Cents{1: -50, 2: -150, 3: 120, 4: 80},
			[]Transfer{{2, 3, 120}, {1, 4, 50}, {2, 4, 30}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := FewestTransfers(nets(c.in))
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(c.want) || (len(got) > 0 && !slices.Equal(got, c.want)) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
	if got, err := FewestTransfers(nil); err != nil || len(got) != 0 {
		t.Fatalf("nil input: %v, %v", got, err)
	}
}

func TestFewestTransfersRejectsUnbalanced(t *testing.T) {
	_, err := FewestTransfers([]Balance{{Person: 1, Net: -100}, {Person: 2, Net: 99}})
	if !errors.Is(err, ErrUnbalanced) {
		t.Fatalf("err = %v, want ErrUnbalanced", err)
	}
}

func TestFewestTransfersRejectsTooMany(t *testing.T) {
	// Balanced with 10 non-zero people.
	var c []Balance
	for i := PersonID(1); i <= 10; i++ {
		n := Cents(5)
		if i%2 == 0 {
			n = -5
		}
		c = append(c, Balance{Person: i, Net: n})
	}
	if _, err := FewestTransfers(c); !errors.Is(err, ErrTooManyPeople) {
		t.Fatalf("err = %v, want ErrTooManyPeople", err)
	}
	// Nine non-zero people, balanced, is also over the limit.
	var nine []Balance
	for i, n := range []Cents{2, 2, 2, 2, 2, -3, -3, -2, -2} {
		nine = append(nine, Balance{Person: PersonID(i + 1), Net: n})
	}
	if _, err := FewestTransfers(nine); !errors.Is(err, ErrTooManyPeople) {
		t.Fatalf("9 people: err = %v, want ErrTooManyPeople", err)
	}
	// Balanced with exactly 8 is fine.
	if got, err := FewestTransfers(c[:8]); err != nil || len(got) != 4 {
		t.Fatalf("8 people: %v, %v", got, err)
	}
}

// maxZeroSumBlocks tries every assignment of people to labels and returns the
// most labels in use where each used label's group sums to zero.
func maxZeroSumBlocks(v []Cents) int {
	n := len(v)
	if n == 0 {
		return 0
	}
	assign := make([]int, n)
	best := 0
	var rec func(i int)
	rec = func(i int) {
		if i == n {
			sums := make([]Cents, n)
			used := make([]bool, n)
			for j, l := range assign {
				sums[l] += v[j]
				used[l] = true
			}
			count := 0
			for l := range sums {
				if used[l] {
					if sums[l] != 0 {
						return
					}
					count++
				}
			}
			best = max(best, count)
			return
		}
		for l := 0; l < n; l++ {
			assign[i] = l
			rec(i + 1)
		}
	}
	rec(0)
	return best
}

func TestFewestTransfersProperties(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(2, 4).Draw(t, "people")
		bal := make([]Balance, n)
		var sum Cents
		for i := 0; i < n; i++ {
			bal[i].Person = PersonID(i + 1)
			if i < n-1 {
				bal[i].Net = Cents(rapid.IntRange(-5, 5).Draw(t, "net"))
				sum += bal[i].Net
			}
		}
		bal[n-1].Net = -sum

		got, err := FewestTransfers(bal)
		if err != nil {
			t.Fatal(err)
		}

		state := map[PersonID]Cents{}
		var nonzero []Cents
		for _, b := range bal {
			state[b.Person] = b.Net
			if b.Net != 0 {
				nonzero = append(nonzero, b.Net)
			}
		}
		for _, tr := range got {
			if tr.Amount <= 0 {
				t.Fatalf("amount %d", tr.Amount)
			}
			state[tr.From] += tr.Amount
			state[tr.To] -= tr.Amount
		}
		for p, v := range state {
			if v != 0 {
				t.Fatalf("person %d left with %d after %v", p, v, got)
			}
		}
		if want := len(nonzero) - maxZeroSumBlocks(nonzero); len(got) != want {
			t.Fatalf("%d transfers, want %d for %v", len(got), want, bal)
		}

		shuffled := rapid.Permutation(bal).Draw(t, "shuffled")
		again, err := FewestTransfers(shuffled)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, again) {
			t.Fatalf("order changed output: %v vs %v", got, again)
		}
	})
}
