package accounts

import (
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/money"
)

// TestShareAmountNext: the amount a group shares after new facts.
func TestShareAmountNext(t *testing.T) {
	on := func(d int) time.Time { return time.Date(2026, 11, d, 0, 0, 0, 0, time.UTC) }
	today := on(20)
	for _, c := range []struct {
		name            string
		amount, highest money.Cents // highest -1: start anew
		lower           int         // the day it was lower first, 0 for none
		result, linked  money.Cents
		owed            money.Cents // it was 1000
		exact, wasPaid  bool
		typed           bool // a balance typed with payments linked

		want, wantHighest money.Cents
		wantLower         int
	}{
		{name: "nothing new", amount: 1000, highest: 1000, result: 1000, owed: 1000, want: 1000, wantHighest: 1000},
		{name: "owes more", amount: 1000, highest: 1000, result: 1200, owed: 1200, want: 1200, wantHighest: 1200},
		{name: "owes more, below the highest", amount: 700, highest: 1000, result: 800, owed: 1100, want: 800, wantHighest: 1000},
		{name: "higher by another due date's payment", amount: 900, highest: 900, result: 1000, owed: 1000, want: 900, wantHighest: 900},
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
		{name: "gone, stays", highest: 1000, result: 300, owed: 300, want: 0, wantHighest: 1000},
		{name: "paid", amount: 1000, highest: 1000, lower: 13, result: 1200, linked: 1000, owed: 1200, want: 1000, wantHighest: 1000},
		{name: "anew, lower", amount: 1000, highest: -1, lower: 14, result: 700, owed: 700, want: 700, wantHighest: 700},
		{name: "anew, higher", amount: 1000, highest: -1, result: 1200, owed: 1000, want: 1200, wantHighest: 1200},
		{name: "anew, nothing owed", amount: 1000, highest: -1, want: 0, wantHighest: 0},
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
			got := a.next(shareFacts{result: c.result, linked: c.linked, owed: c.owed, exact: c.exact, wasPaid: c.wasPaid, today: today})
			want := shareAmount{amount: c.want, owed: &c.owed}
			if c.wantHighest >= 0 {
				want.highest = &c.wantHighest
			}
			if c.wantLower > 0 {
				d := on(c.wantLower)
				want.lowerOn = &d
			}
			if !got.same(want) {
				t.Fatalf("next = %+v, want %+v", got, want)
			}
		})
	}
}
