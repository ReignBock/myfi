package money_test

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/money"
)

const largestCents = money.Cents(math.MaxInt64)

// coverDays are the finance days of the table cases.
func coverDays() []time.Time {
	return []time.Time{day(2026, 1, 15), day(2026, 2, 1), day(2026, 2, 15)}
}

func deposit(amount, rest money.Cents) money.CoverDeposit {
	return money.CoverDeposit{Amount: amount, Rest: rest, Days: coverDays()}
}

func covered(left money.Cents) money.CoverResult { return money.CoverResult{Covered: true, Left: left} }

func short(amount money.Cents) money.CoverResult { return money.CoverResult{Short: amount} }

func TestCoverPayoffs(t *testing.T) {
	jan10, jan20 := day(2026, 1, 10), day(2026, 1, 20)
	feb1, feb20 := day(2026, 2, 1), day(2026, 2, 20)
	tests := []struct {
		name    string
		balance money.Cents
		deposit money.CoverDeposit
		outs    []money.CoverOut
		payoffs []money.CoverPayoff
		want    []money.CoverResult
	}{
		{"no deposit", 120000, deposit(0, 0), nil,
			[]money.CoverPayoff{{On: feb1, Amount: 127040}},
			[]money.CoverResult{short(7040)}},
		{"two deposits", 120000, deposit(20000, 0), nil,
			[]money.CoverPayoff{{On: feb1, Amount: 187040}},
			[]money.CoverResult{short(27040)}},
		{"the rest counts", 120000, deposit(20000, 5000), nil,
			[]money.CoverPayoff{{On: feb1, Amount: 165000}},
			[]money.CoverResult{covered(0)}},
		{"each day once", 120000, deposit(20000, 0), nil,
			[]money.CoverPayoff{{On: jan20, Amount: 100000}, {On: feb20, Amount: 90000}},
			[]money.CoverResult{covered(40000), short(10000)}},
		{"money out", 120000, deposit(20000, 0),
			[]money.CoverOut{{On: jan20, Amount: 30000}},
			[]money.CoverPayoff{{On: feb1, Amount: 130000}},
			[]money.CoverResult{covered(0)}},
		{"out on the day", 10000, deposit(0, 0),
			[]money.CoverOut{{On: feb1, Amount: 1}},
			[]money.CoverPayoff{{On: feb1, Amount: 10000}},
			[]money.CoverResult{short(1)}},
		{"below zero carries", 0, deposit(50000, 0),
			[]money.CoverOut{{On: day(2026, 1, 2), Amount: 50000}},
			[]money.CoverPayoff{{On: jan20, Amount: 50000}},
			[]money.CoverResult{short(50000)}},
		{"short by more than the payoff", 0, deposit(0, 0),
			[]money.CoverOut{{On: jan10, Amount: 300}},
			[]money.CoverPayoff{{On: jan20, Amount: 200}},
			[]money.CoverResult{short(500)}},
		{"outs in any order", 100000, deposit(0, 0),
			[]money.CoverOut{{On: feb20, Amount: 40000}, {On: jan10, Amount: 30000}},
			[]money.CoverPayoff{{On: jan20, Amount: 50000}, {On: feb20, Amount: 20000}},
			[]money.CoverResult{covered(20000), short(40000)}},
		{"after a short one", 50000, deposit(20000, 0), nil,
			[]money.CoverPayoff{{On: jan10, Amount: 200000}, {On: feb1, Amount: 40000}},
			[]money.CoverResult{short(150000), covered(0)}},
		{"two on one day", 50000, deposit(0, 0), nil,
			[]money.CoverPayoff{{On: feb1, Amount: 60000}, {On: feb1, Amount: 10000}},
			[]money.CoverResult{short(10000), short(10000)}},
		{"unknown", 50000, deposit(0, 0), nil,
			[]money.CoverPayoff{{On: jan10, Unknown: true}, {On: feb1, Amount: 50000}},
			[]money.CoverResult{{}, covered(0)}},
		{"no payoffs", 50000, deposit(0, 0), nil, nil, []money.CoverResult{}},
		{"more than the largest amount is there", largestCents, deposit(largestCents, largestCents), nil,
			[]money.CoverPayoff{{On: feb20, Amount: largestCents}, {On: feb20, Amount: largestCents}},
			[]money.CoverResult{covered(largestCents), covered(largestCents)}},
		{"money out brings a large sum back in range", largestCents, deposit(0, 10),
			[]money.CoverOut{{On: jan10, Amount: 20}},
			[]money.CoverPayoff{{On: jan20, Amount: 1}},
			[]money.CoverResult{covered(largestCents - 11)}},
		{"short by more than the largest amount", 0, deposit(0, 0),
			[]money.CoverOut{{On: jan10, Amount: largestCents}, {On: jan10, Amount: largestCents}},
			[]money.CoverPayoff{{On: jan20, Amount: 1}},
			[]money.CoverResult{short(largestCents)}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			outs := slices.Clone(test.outs)
			got := money.CoverPayoffs(test.balance, test.deposit, test.outs, test.payoffs)
			if !slices.Equal(got, test.want) {
				t.Errorf("CoverPayoffs = %+v, want %+v", got, test.want)
			}
			if !slices.Equal(outs, test.outs) {
				t.Errorf("outs changed to %+v", test.outs)
			}
		})
	}
}

func TestSmallestDeposit(t *testing.T) {
	jan10, jan20 := day(2026, 1, 10), day(2026, 1, 20)
	feb1, feb20 := day(2026, 2, 1), day(2026, 2, 20)
	tests := []struct {
		name    string
		balance money.Cents
		deposit money.CoverDeposit
		outs    []money.CoverOut
		payoffs []money.CoverPayoff
		want    money.Cents
		ok      bool
	}{
		{"two deposits", 120000, deposit(20000, 0), nil,
			[]money.CoverPayoff{{On: feb1, Amount: 187040}}, 34000, true},
		{"each day once", 120000, deposit(20000, 0), nil,
			[]money.CoverPayoff{{On: jan20, Amount: 100000}, {On: feb20, Amount: 90000}}, 23500, true},
		{"after a short one", 50000, deposit(20000, 0), nil,
			[]money.CoverPayoff{{On: jan10, Amount: 200000}, {On: feb1, Amount: 41000}}, 20500, true},
		{"the rest counts", 120000, deposit(20000, 5000), nil,
			[]money.CoverPayoff{{On: feb1, Amount: 165000}}, 0, false},
		{"no day before the short one", 50000, deposit(20000, 0), nil,
			[]money.CoverPayoff{{On: jan10, Amount: 60000}}, 0, false},
		{"a day on the payoff's day", 0, deposit(0, 0), nil,
			[]money.CoverPayoff{{On: day(2026, 1, 15), Amount: 1}}, 500, true},
		{"no days", 0, money.CoverDeposit{}, nil,
			[]money.CoverPayoff{{On: feb1, Amount: 1}}, 0, false},
		{"unknown", 0, deposit(0, 0), nil,
			[]money.CoverPayoff{{On: feb1, Unknown: true}}, 0, false},
		{"money out", 0, deposit(0, 0),
			[]money.CoverOut{{On: jan20, Amount: 1000}},
			[]money.CoverPayoff{{On: feb1, Amount: 1000}}, 1000, true},
		{"the largest multiple of $5", 0, deposit(0, 0), nil,
			[]money.CoverPayoff{{On: jan20, Amount: largestCents / 500 * 500}}, largestCents / 500 * 500, true},
		{"no multiple of $5 is enough", 0, deposit(0, 0), nil,
			[]money.CoverPayoff{{On: jan20, Amount: largestCents}}, largestCents, true},
		{"more than the largest amount is needed", 0, deposit(0, 0),
			[]money.CoverOut{{On: jan10, Amount: largestCents}},
			[]money.CoverPayoff{{On: jan20, Amount: largestCents}}, largestCents, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := money.SmallestDeposit(test.balance, test.deposit, test.outs, test.payoffs)
			if got != test.want || ok != test.ok {
				t.Errorf("SmallestDeposit = %d, %v, want %d, %v", got, ok, test.want, test.ok)
			}
		})
	}
}

// Two payoffs of the largest bill, and a deposit of the same on 400 days.
func TestCoverLargestBills(t *testing.T) {
	var days []time.Time
	for i := range 400 {
		days = append(days, day(2026, 1, 1).AddDate(0, 0, i))
	}
	deposit := money.CoverDeposit{Amount: money.MaxBillCents, Days: days}
	payoffs := []money.CoverPayoff{
		{On: days[399], Amount: money.MaxBillCents},
		{On: days[399], Amount: money.MaxBillCents},
	}
	want := []money.CoverResult{covered(399 * money.MaxBillCents), covered(398 * money.MaxBillCents)}
	if got := money.CoverPayoffs(0, deposit, nil, payoffs); !slices.Equal(got, want) {
		t.Errorf("CoverPayoffs = %+v, want %+v", got, want)
	}
}

func TestSmallestDepositProperties(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // the same cases on every run
	start := day(2026, 1, 1)
	// dates gives count dates in order, which may repeat.
	dates := func(count int) []time.Time {
		offsets := make([]int, count)
		for i := range offsets {
			offsets[i] = random.IntN(120)
		}
		slices.Sort(offsets)
		result := make([]time.Time, count)
		for i, offset := range offsets {
			result[i] = start.AddDate(0, 0, offset)
		}
		return result
	}
	amount := func(limit int) money.Cents { return money.Cents(random.IntN(limit)) }

	answers := 0
	for number := range 2000 {
		balance := amount(200000)
		deposit := money.CoverDeposit{Amount: amount(30000), Rest: amount(10000), Days: slices.Compact(dates(random.IntN(8)))}
		var outs []money.CoverOut
		for _, on := range dates(random.IntN(4)) {
			outs = append(outs, money.CoverOut{On: on, Amount: 1 + amount(50000)})
		}
		random.Shuffle(len(outs), func(i, j int) { outs[i], outs[j] = outs[j], outs[i] })
		var payoffs []money.CoverPayoff
		for _, on := range dates(1 + random.IntN(4)) {
			payoffs = append(payoffs, money.CoverPayoff{On: on, Amount: 1 + amount(200000), Unknown: random.IntN(8) == 0})
		}

		// anyShort says whether a payoff that a deposit can help is not covered.
		anyShort := func(each money.Cents) bool {
			with := deposit
			with.Amount = each
			for i, result := range money.CoverPayoffs(balance, with, outs, payoffs) {
				helped := len(deposit.Days) > 0 && !deposit.Days[0].After(payoffs[i].On)
				if helped && !payoffs[i].Unknown && !result.Covered {
					return true
				}
			}
			return false
		}

		got, ok := money.SmallestDeposit(balance, deposit, outs, payoffs)
		switch {
		case ok != anyShort(deposit.Amount):
			t.Fatalf("case %d: ok = %v, short now = %v", number, ok, anyShort(deposit.Amount))
		case !ok:
			continue
		case got%500 != 0:
			t.Fatalf("case %d: %d is not a multiple of $5", number, got)
		case anyShort(got):
			t.Fatalf("case %d: a deposit of %d leaves a payoff short", number, got)
		case !anyShort(got - 500):
			t.Fatalf("case %d: a deposit of %d already covers", number, got-500)
		}
		answers++
	}
	if answers < 200 {
		t.Errorf("only %d cases had an answer", answers)
	}
}
