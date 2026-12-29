package accounts

import (
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/money"
)

// TestShareAmountNext: the amount a group shares after new facts.
func TestShareAmountNext(t *testing.T) {
	t.Parallel()
	on := func(d int) time.Time { return time.Date(2026, 11, d, 0, 0, 0, 0, time.UTC) }
	today := on(20)
	for _, c := range []struct {
		name            string
		amount, highest money.Cents // highest -1: start anew
		lower, higher   int         // the day it was lower or higher first, 0 for none
		most            money.Cents // 0: the result
		result, linked  money.Cents
		owed            money.Cents // it was 1000
		exact, wasPaid  bool
		typed           bool        // a balance typed with payments linked
		unraised        money.Cents // the amount before a payment raised it, 0 for none
		overpaid, limit money.Cents
		early           money.Cents

		want, wantHighest money.Cents
		wantLower         int
		wantHigher        int
		wantUnraised      money.Cents
	}{
		{name: "nothing new", amount: 1000, highest: 1000, result: 1000, owed: 1000, want: 1000, wantHighest: 1000},
		{name: "owes more", amount: 1000, highest: 1000, result: 1200, owed: 1200, want: 1200, wantHighest: 1200},
		{name: "owes more, below the highest", amount: 700, highest: 1000, result: 800, owed: 1100, want: 800, wantHighest: 1000},
		{name: "higher by another due date's payment", amount: 900, highest: 900, result: 1000, owed: 1000, want: 900, wantHighest: 900, wantHigher: 20},
		{name: "a payment the lender has not taken", amount: 1000, highest: 1000, result: 1600, linked: 600, owed: 1000, want: 1000, wantHighest: 1000},
		{name: "owes more with a payment", amount: 1000, highest: 1000, result: 1200, linked: 100, owed: 1100, want: 1000, wantHighest: 1000},
		{name: "owes more with a payment, exact", amount: 900, highest: 900, result: 950, linked: 100, owed: 1050, exact: true, want: 950, wantHighest: 950},
		{name: "typed, without the payment", amount: 1000, highest: 1000, result: 1600, linked: 600, owed: 1000, exact: true, typed: true, want: 1000, wantHighest: 1000},
		{name: "lower, the first day", amount: 1000, highest: 1000, result: 700, owed: 700, want: 1000, wantHighest: 1000, wantLower: 20},
		{name: "lower, the sixth day after", amount: 1000, highest: 1000, lower: 14, result: 700, owed: 700, want: 1000, wantHighest: 1000, wantLower: 14},
		{name: "lower, the seventh day after", amount: 1000, highest: 1000, lower: 13, result: 700, owed: 700, want: 700, wantHighest: 1000},
		{name: "lower by another amount", amount: 1000, highest: 1000, lower: 14, result: 900, linked: 500, owed: 400, want: 1000, wantHighest: 1000, wantLower: 14},
		{name: "no longer lower", amount: 1000, highest: 1000, lower: 14, result: 1000, linked: 600, owed: 400, want: 1000, wantHighest: 1000},
		{name: "nothing owed for 7 days", amount: 1000, highest: 1000, lower: 13, want: 0, wantHighest: 1000},
		{name: "overpaid for 7 days", amount: 1000, highest: 1000, lower: 13, result: -100, owed: -100, want: 0, wantHighest: 1000},
		{name: "nothing owed for 7 days, with a payment", amount: 1000, highest: 1000, lower: 13, linked: 100, owed: -100, want: 1000, wantHighest: 1000},
		{name: "gone, owes again", highest: 1000, result: 300, owed: 1300, want: 300, wantHighest: 1000},
		{name: "gone, stays", highest: 1000, result: 300, owed: 300, want: 0, wantHighest: 1000, wantHigher: 20},
		{name: "paid", amount: 1000, highest: 1000, lower: 13, result: 1200, linked: 1000, owed: 1200, want: 1000, wantHighest: 1000},
		{name: "higher, the seventh day after", amount: 800, highest: 900, higher: 13, result: 900, owed: 900, want: 900, wantHighest: 900},
		{name: "gone, higher for 7 days", highest: 600, higher: 13, result: 400, owed: 400, want: 400, wantHighest: 600},
		{name: "higher, then lower", amount: 800, highest: 900, higher: 13, result: 700, owed: 700, want: 800, wantHighest: 900, wantLower: 20},
		{name: "higher for 7 days, with a payment the lender has not taken", amount: 800, highest: 1000, higher: 13, result: 1000, linked: 100, owed: 1000, want: 800, wantHighest: 1000},
		{name: "a payment raises it", amount: 800, highest: 1000, result: 1000, linked: 900, owed: 900, want: 900, wantHighest: 1000, wantUnraised: 800},
		{name: "a payment raises it to the highest", amount: 400, highest: 600, result: 600, linked: 700, owed: 400, want: 600, wantHighest: 600, wantUnraised: 400, wantHigher: 20},
		{name: "a payment raises it to what was owed", amount: 700, highest: 1000, result: 800, linked: 900, owed: -100, want: 800, wantHighest: 1000, wantUnraised: 700, wantHigher: 20},
		{name: "a payment from before raises it past the highest", amount: 700, highest: 700, result: 1000, linked: 1000, early: 300, want: 1000, wantHighest: 700, wantUnraised: 700, wantHigher: 20},
		{name: "raised, overpaid, the first day", amount: 1000, highest: 1000, unraised: 700, result: 700, linked: 1000, overpaid: 300, owed: -300, wasPaid: true, want: 1000, wantHighest: 1000, wantLower: 20, wantUnraised: 700},
		{name: "raised, overpaid for 7 days", amount: 1000, highest: 1000, unraised: 700, lower: 13, result: 700, linked: 1000, overpaid: 300, owed: -300, wasPaid: true, want: 700, wantHighest: 1000},
		{name: "raised, overpaid by more than the raise", amount: 1000, highest: 1000, unraised: 700, lower: 13, result: 500, linked: 1000, overpaid: 500, owed: -500, wasPaid: true, want: 700, wantHighest: 1000},
		{name: "raised, right for 7 days", amount: 1000, highest: 1000, unraised: 700, higher: 13, result: 1000, linked: 1000, wasPaid: true, want: 1000, wantHighest: 1000},
		{name: "never raised, overpaid for 7 days", amount: 1000, highest: 1000, lower: 13, result: 700, linked: 1000, overpaid: 300, owed: -300, wasPaid: true, want: 1000, wantHighest: 1000},
		{name: "anew, less than the most", amount: 1000, highest: -1, most: 900, result: 800, owed: 900, want: 800, wantHighest: 900},
		{name: "anew, lower", amount: 1000, highest: -1, lower: 14, result: 700, owed: 700, want: 700, wantHighest: 700},
		{name: "anew, higher", amount: 1000, highest: -1, result: 1200, owed: 1000, want: 1200, wantHighest: 1200},
		{name: "anew, nothing owed", amount: 1000, highest: -1, limit: 600, want: 0, wantHighest: 600},
		{name: "anew, paid before", amount: 1000, highest: -1, result: 1200, linked: 1000, wasPaid: true, owed: 1000, want: 1000, wantHighest: -1},
		{name: "anew, a first payment", amount: 400, highest: -1, result: 900, linked: 500, owed: 400, want: 900, wantHighest: 900},
	} {
		t.Run(c.name, func(t *testing.T) {
			before := money.Cents(1000)
			a := shareAmount{amount: c.amount, owed: &before}
			if c.typed {
				a.owed = nil
			}
			if c.highest >= 0 {
				a.highest = &c.highest
			}
			if c.lower > 0 {
				d := on(c.lower)
				a.lowerOn = &d
			}
			if c.higher > 0 {
				d := on(c.higher)
				a.higherOn = &d
			}
			if c.unraised > 0 {
				a.unraised = &c.unraised
			}
			got := a.next(shareFacts{result: c.result, most: max(c.most, c.result), linked: c.linked, early: c.early, owed: c.owed,
				overpaid: c.overpaid, limit: c.limit, exact: c.exact, wasPaid: c.wasPaid, today: today})
			want := shareAmount{amount: c.want, owed: &c.owed}
			if c.wantHighest >= 0 {
				want.highest = &c.wantHighest
				if c.highest < 0 {
					want.highestOn = &today
				}
			}
			if c.wantUnraised > 0 {
				want.unraised = &c.wantUnraised
			}
			if c.wantLower > 0 {
				d := on(c.wantLower)
				want.lowerOn = &d
			}
			if c.wantHigher > 0 {
				d := on(c.wantHigher)
				want.higherOn = &d
			}
			if !got.same(want) {
				t.Fatalf("next = %+v, want %+v", got, want)
			}
		})
	}
}
