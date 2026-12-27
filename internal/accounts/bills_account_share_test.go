package accounts_test

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// splitSynced makes a synced account of Jordan's that owes $1,000, split with Casey
// from from on. It is November 15, and Jordan's finance day is the 17th.
func (f *correctionFixture) splitSynced(kind string, d accounts.Details, from string) (acct, bill int64) {
	f.t.Helper()
	f.sync.bankAccount("l1", "Sofa", -100000)
	f.syncAgain()
	acct = f.scalar(`select id from accounts where simplefin_id = 'l1'`)
	f.exec(`update accounts set created_at = '2026-11-01T00:00:00Z' where id = $1`, acct)
	f.must(f.svc.UpdateAccount(f.ctx, f.jordan, acct, accounts.AccountUpdate{Kind: ptr(kind)}))
	f.days(f.jordan, 17)
	f.check(f.svc.SetDetails(f.ctx, f.jordan, acct, d))
	bill = f.billOf(acct)
	f.split(f.jordan, bill, f.halves(from))
	return acct, bill
}

// play runs events in order: "day 17" moves the clock to that day of November and
// syncs, "days 18" sets Jordan's finance day, "owes 900" is a new balance from the
// bank, "pay 100" links a payment dated today, and "handled 25" marks a due date
// Paid another way.
func (f *correctionFixture) play(acct int64, events string) {
	f.t.Helper()
	for e := range strings.SplitSeq(events, ", ") {
		what, arg, _ := strings.Cut(e, " ")
		n, err := strconv.Atoi(arg)
		f.check(err)
		switch what {
		case "day":
			f.sync.clk.set(time.Date(2026, 11, n, 12, 0, 0, 0, time.UTC))
			f.syncAgain()
			f.generate()
		case "days":
			f.days(f.jordan, n)
		case "owes":
			f.owes(money.Cents(n) * 100)
		case "pay":
			f.pay(acct, f.sync.clk.now().Format(time.DateOnly), money.Cents(n)*100)
		case "handled":
			f.check(f.svc.MarkHandled(f.ctx, f.jordan, acct, time.Date(2026, 11, n, 0, 0, 0, 0, time.UTC), accounts.DueItem{}))
		default:
			f.t.Fatalf("event %q", e)
		}
	}
}

// TestSharedBalanceAndPayments: a payment is linked on one day and the lender's
// balance falls on another. Every order gives the same entries, when the bank has
// caught up and 7 days have passed.
func TestSharedBalanceAndPayments(t *testing.T) {
	loan := accounts.Details{DueDay: 25, RateBP: 600, PaymentCents: ptr(mortgagePayment), TermMonths: ptr(360)}
	payoff := accounts.Details{DueDay: 16, PaymentCents: cents(10000), PromoEndOn: ptr(day("2026-11-30")),
		PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(2)}
	last := accounts.Details{DueDay: 16, RateBP: 600, PaymentCents: cents(60000), TermMonths: ptr(360)}
	lowered := "2026-11-25 70000/70000 Jordan"
	whole := []string{"2026-11-25 100000/100000 Jordan"}
	for _, c := range []struct {
		name, kind string
		details    accounts.Details
		from       string
		want       []string
		casey      money.Cents // what Casey owes for November
		events     []string
	}{
		{"A and B, a payment and the payoff", accounts.KindPromotion, payoff, "2026-11-16",
			[]string{"2026-11-16 10000/10000 Jordan", "2026-11-28 90000/90000 Jordan"}, 50000, []string{
				"day 16, pay 100, day 17, owes 900, day 18, pay 900, owes 0",
				"day 16, pay 100, day 17, owes 900, owes 0, day 18, pay 900",
				"day 16, owes 900, day 17, pay 100, pay 900, day 18, owes 0",
				"day 16, owes 900, day 17, owes 0, day 18, pay 100, pay 900",
			}},
		{"C, two payments of a loan", accounts.KindLoan, last, "2026-11-16",
			[]string{"2026-11-16 60000/60000 Jordan", "2026-12-16 40000/40000 Jordan"}, 30000, []string{
				"day 16, pay 600, day 17, owes 400, day 18, pay 400, owes 0",
				"day 16, owes 400, day 17, pay 600, owes 0, day 18, pay 400",
			}},
		{"D, the lender takes some off", accounts.KindLoan, loan, "2026-11-25", []string{lowered}, 35000, []string{
			"day 17, owes 700, pay 700, day 18, owes 0",
			"day 17, pay 700, owes 700, day 18, owes 0",
			"day 17, owes 700, owes 0, day 18, pay 700",
		}},
		{"D, Paid another way", accounts.KindLoan, loan, "2026-11-25", []string{lowered, "2026-12-25 70000/- Jordan"}, 35000, []string{
			"day 24, owes 700, day 26, handled 25",
		}},
		{"E, the balance falls first", accounts.KindLoan, loan, "2026-11-25", whole, 50000, []string{
			"day 16, owes 400, day 17, pay 600, day 18, pay 400, owes 0",
			"day 16, owes 400, day 17, pay 600, day 18, owes 0, pay 400",
			"day 17, pay 600, day 18, owes 400, pay 400, owes 0",
		}},
		{"F, to nothing", accounts.KindLoan, loan, "2026-11-25", whole, 50000, []string{
			"day 16, owes 0, day 17, pay 1000",
			"day 17, pay 1000, day 18, owes 0",
		}},
		{"G, the finance day moves", accounts.KindLoan, loan, "2026-11-25", whole, 50000, []string{
			"day 17, owes 0, days 18, day 18, pay 1000",
			"day 17, pay 1000, days 18, owes 0, day 18",
		}},
		{"linked after 7 days", accounts.KindLoan, loan, "2026-11-25", whole, 50000, []string{
			"day 17, owes 0, pay 600, day 25, pay 400",
			"day 17, owes 0, day 25, pay 1000",
			"day 17, owes 0, day 25, pay 600, pay 400",
		}},
		{"nothing linked for 7 days", accounts.KindLoan, loan, "2026-11-25", []string{}, 0, []string{
			"day 17, owes 0, day 24",
		}},
		{"a payment from before the split", accounts.KindPromotion, payoff, "2026-11-28",
			[]string{"2026-11-28 90000/90000 Jordan"}, 45000, []string{
				"day 16, pay 100, day 17, owes 900, day 18, pay 900, owes 0",
			}},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, events := range c.events {
				t.Run(events, func(t *testing.T) {
					f := newCorrectionFixture(t)
					acct, bill := f.splitSynced(c.kind, c.details, c.from)
					f.play(acct, events)
					f.sync.clk.set(time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC))
					f.syncAgain()
					f.generate()
					f.wantEntries(bill, c.want...)
					f.wantNet(2026, 11, c.casey, -c.casey)
				})
			}
		})
	}
}

// TestSharedAnyOrder: the order of two payments, of the lender's two balances, and of
// the days and hourly runs between them changes nothing in the end.
func TestSharedAnyOrder(t *testing.T) {
	loan := accounts.Details{DueDay: 25, RateBP: 600, PaymentCents: ptr(mortgagePayment), TermMonths: ptr(360)}
	for seed := range uint64(12) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			rnd := rand.New(rand.NewPCG(seed, 17)) //nolint:gosec // the same orders on every run
			events := []string{"pay 600", "pay 400", "lower 600", "lower 400"}
			rnd.Shuffle(len(events), func(i, j int) { events[i], events[j] = events[j], events[i] })
			f := newCorrectionFixture(t)
			acct, bill := f.splitSynced(accounts.KindLoan, loan, "2026-11-25")
			f.play(acct, "day 17")
			now, owed := 17, 1000
			var ran []string
			for _, e := range events {
				if rnd.IntN(2) == 0 {
					now++
					ran = append(ran, fmt.Sprintf("day %d", now))
				}
				if lower, ok := strings.CutPrefix(e, "lower "); ok {
					n, err := strconv.Atoi(lower)
					f.check(err)
					owed -= n
					e = fmt.Sprintf("owes %d", owed)
				}
				ran = append(ran, e)
			}
			f.play(acct, strings.Join(ran, ", "))
			f.sync.clk.add(shareWait)
			f.syncAgain()
			f.generate()
			if got := f.entryAmounts(bill); !slices.Equal(got, []string{"2026-11-25 100000/100000 Jordan"}) {
				t.Fatalf("%s: entries = %q", strings.Join(ran, ", "), got)
			}
			f.wantNet(2026, 11, 50000, -50000)
		})
	}
}

// TestSharedLastPaymentLate: the last payment of a manual loan, made after its due
// date, is what it owed before that day's interest.
func TestSharedLastPaymentLate(t *testing.T) {
	f := newLinkFixture(t)
	loan, bill := f.splitHomeLoan()
	f.check(f.svc.Confirm(f.ctx, f.jordan, loan, nil, day("2026-12-10"), -100000))
	f.moveTo("2026-12-17")
	f.wantEntries(bill, "2026-12-15 100000/- Jordan")
	f.pay(loan, "2026-12-17", 100000)
	f.wantEntries(bill, "2026-12-15 100000/100000 Jordan")
	f.wantNet(2026, 12, 50000, -50000)
}

// TestSharedTypedBalance: a person types what a manual account owes, and links its
// payments before or after that. The payment of the 16th is dated before, on or after
// the typed balance, and counts once.
func TestSharedTypedBalance(t *testing.T) {
	setup := func(t *testing.T) (f *linkFixture, promo, bill int64, types func(string, money.Cents)) {
		f = newLinkFixture(t)
		promo, bill = f.payoffOf(100000)
		f.moveTo("2026-12-17")
		return f, promo, bill, func(on string, owed money.Cents) {
			f.check(f.svc.Confirm(f.ctx, f.jordan, promo, nil, day(on), -owed))
		}
	}
	const waits = "2026-12-20 100000/- Jordan"
	const paid = "2026-12-20 100000/100000 Jordan"
	for _, typed := range []string{"2026-12-17", "2026-12-16", "2026-12-15"} {
		for _, first := range []string{"type", "link"} {
			for _, rest := range []string{"2026-12-18", "2026-12-28"} {
				t.Run(fmt.Sprintf("$400 of %s, %s first, the rest on %s", typed, first, rest), func(t *testing.T) {
					f, promo, bill, types := setup(t)
					if first == "type" {
						types(typed, 40000)
						f.wantEntries(bill, waits)
					}
					f.pay(promo, "2026-12-16", 60000)
					if first == "link" {
						types(typed, 40000)
					}
					f.wantEntries(bill, waits)
					f.wantNet(2026, 12, 0, 0)
					f.moveTo(rest)
					f.pay(promo, rest, 40000)
					f.wantEntries(bill, paid)
					f.wantNet(2026, 12, 50000, -50000)
					f.moveTo("2026-12-31")
					f.wantEntries(bill, paid)
				})
			}
			t.Run(fmt.Sprintf("$0 of %s, %s first", typed, first), func(t *testing.T) {
				f, promo, bill, types := setup(t)
				if first == "type" {
					types(typed, 0)
					f.wantEntries(bill, waits)
				}
				f.pay(promo, "2026-12-16", 100000)
				if first == "link" {
					types(typed, 0)
				}
				f.wantEntries(bill, paid)
				f.wantNet(2026, 12, 50000, -50000)
				f.moveTo("2026-12-31")
				f.wantEntries(bill, paid)
			})
		}
	}
	t.Run("$0, linked after 7 days", func(t *testing.T) {
		f, promo, bill, types := setup(t)
		types("2026-12-17", 0)
		f.moveTo("2026-12-24")
		f.wantEntries(bill)
		f.pay(promo, "2026-12-16", 100000)
		f.wantEntries(bill, paid)
	})
	t.Run("a correction", func(t *testing.T) {
		f, promo, bill, types := setup(t)
		types("2026-12-17", 80000)
		f.moveTo("2026-12-23")
		f.wantEntries(bill, waits)
		f.moveTo("2026-12-24")
		f.wantEntries(bill, "2026-12-20 80000/- Jordan")
		f.pay(promo, "2026-12-24", 80000)
		f.wantEntries(bill, "2026-12-20 80000/80000 Jordan")
		f.wantNet(2026, 12, 40000, -40000)
	})
	t.Run("a correction, Paid another way", func(t *testing.T) {
		f, promo, bill, types := setup(t)
		types("2026-12-17", 80000)
		f.moveTo("2026-12-21")
		f.wantEntries(bill, waits)
		f.check(f.svc.MarkHandled(f.ctx, f.jordan, promo, day("2026-12-20"), accounts.DueItem{Payoff: true}))
		f.wantEntries(bill, "2026-12-20 80000/80000 Jordan")
	})
	t.Run("more, nothing linked", func(t *testing.T) {
		f, _, bill, types := setup(t)
		types("2026-12-17", 120000)
		f.wantEntries(bill, "2026-12-20 120000/- Jordan")
	})
	t.Run("the payment is not in it yet", func(t *testing.T) {
		f, promo, bill, types := setup(t)
		f.pay(promo, "2026-12-16", 60000)
		types("2026-12-17", 100000)
		f.wantEntries(bill, waits)
		types("2026-12-17", 40000)
		f.pay(promo, "2026-12-17", 40000)
		f.wantEntries(bill, paid)
	})
	t.Run("a credit", func(t *testing.T) {
		// It owed $800: the $900 is $100 too much, and that is not shared.
		f, promo, bill, types := setup(t)
		f.pay(promo, "2026-12-16", 90000)
		types("2026-12-17", -10000)
		f.wantEntries(bill, waits)
		f.moveTo("2026-12-24")
		f.wantEntries(bill, "2026-12-20 80000/80000 Jordan")
		f.wantNet(2026, 12, 40000, -40000)
	})
}
