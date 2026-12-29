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
	"github.com/ReignBock/myfi/internal/months"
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
	f.details = d
	f.check(f.svc.SetDetails(f.ctx, f.jordan, acct, d))
	bill = f.billOf(acct)
	f.split(f.jordan, bill, f.halves(from))
	return acct, bill
}

// play runs events in order: "day 17" moves the clock to that day of November and
// syncs, and "dec 2" to one of December. "days 18" sets Jordan's finance day, "owes 900"
// is a new balance from the bank, "details 1" saves a rate that is 0.01% higher, and
// "again 16" splits the bill again from the 16th. "pay 100" links a payment dated today,
// "pay 100 2026-11-16" one of that day, and "handled 25" marks a due date Paid another
// way.
func (f *correctionFixture) play(acct int64, events string) {
	f.t.Helper()
	for e := range strings.SplitSeq(events, ", ") {
		what, arg, _ := strings.Cut(e, " ")
		arg, on, dated := strings.Cut(arg, " ")
		n, err := strconv.Atoi(arg)
		f.check(err)
		switch what {
		case "day", "dec":
			month := time.November
			if what == "dec" {
				month = time.December
			}
			f.sync.clk.set(time.Date(2026, month, n, 12, 0, 0, 0, time.UTC))
			f.syncAgain()
			f.generate()
		case "days":
			f.days(f.jordan, n)
		case "owes":
			f.owes(money.Cents(n) * 100)
		case "pay":
			if !dated {
				on = f.sync.clk.now().Format(time.DateOnly)
			}
			f.pay(acct, on, money.Cents(n)*100)
		case "details":
			if f.details.RateBP++; f.details.PostPromoRateBP != nil {
				f.details.PostPromoRateBP = ptr(*f.details.PostPromoRateBP + 1)
			}
			f.check(f.svc.SetDetails(f.ctx, f.jordan, acct, f.details))
		case "again": // the split ends, and is made again from that day of November
			f.must(f.svc.EndBillSplit(f.ctx, f.jordan, f.billOf(acct)))
			f.split(f.jordan, f.billOf(acct), f.halves(fmt.Sprintf("2026-11-%d", n)))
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
	t.Parallel()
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
		{"D, Paid another way", accounts.KindLoan, loan, "2026-11-25", []string{lowered}, 35000, []string{
			"day 24, owes 700, pay 700, owes 0, day 26, handled 25",
		}},
		{"D, Paid another way with nothing linked", accounts.KindLoan, loan, "2026-11-25",
			[]string{whole[0], "2026-12-25 70000/- Jordan"}, 50000, []string{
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
		// It closes with the amount the person sees.
		types("2026-12-17", 80000)
		f.moveTo("2026-12-21")
		f.wantEntries(bill, waits)
		f.check(f.svc.MarkHandled(f.ctx, f.jordan, promo, day("2026-12-20"), accounts.DueItem{Payoff: true}))
		f.wantEntries(bill, paid)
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

// TestSharedLinkedLate: the lender has taken off a regular payment that nobody has
// linked yet. It is not taken off the next due date a second time.
func TestSharedLinkedLate(t *testing.T) {
	t.Parallel()
	promo := func(due int, end string) accounts.Details {
		return accounts.Details{DueDay: due, PaymentCents: cents(10000), PromoEndOn: ptr(day(end)), PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(2)}
	}
	loan := func(due int, payment money.Cents) accounts.Details {
		return accounts.Details{DueDay: due, RateBP: 600, PaymentCents: &payment, TermMonths: ptr(360)}
	}
	for _, c := range []struct {
		name, kind         string
		details            accounts.Details
		from               string
		want               []string
		november, december money.Cents // what Casey owes
		events             []string
	}{
		{"1, the payoff next month", accounts.KindPromotion, promo(29, "2026-12-22"), "2026-11-29",
			[]string{"2026-11-29 10000/10000 Jordan", "2026-12-20 90000/90000 Jordan"}, 5000, 45000, []string{
				"day 29, owes 900, dec 1, dec 2, pay 100 2026-11-29, dec 17, pay 900, owes 0",
				"day 29, owes 900, dec 1, dec 2, pay 100 2026-11-29, dec 17, owes 0, dec 18, pay 900",
				"day 29, owes 900, dec 1, dec 17, pay 100 2026-11-29, pay 900, owes 0",
			}},
		{"2, the last payment of a loan", accounts.KindLoan, loan(29, 40000), "2026-11-29",
			[]string{"2026-11-29 40000/40000 Jordan", "2026-12-29 40000/40000 Jordan"}, 20000, 20000, []string{
				"day 29, owes 600, dec 1, dec 2, pay 400 2026-11-29, dec 17, pay 400, owes 200",
				"day 29, owes 600, dec 12, dec 17, pay 400 2026-11-29, pay 400, owes 200",
			}},
		{"3, 8 days late", accounts.KindPromotion, promo(16, "2026-11-30"), "2026-11-16",
			[]string{"2026-11-16 10000/10000 Jordan", "2026-11-28 90000/90000 Jordan"}, 50000, 0, []string{
				"day 16, owes 900, day 24, pay 100 2026-11-16, pay 900, owes 0",
				"day 16, owes 900, day 24, pay 100 2026-11-16, owes 0, pay 900",
				"day 16, owes 900, day 24, owes 0, day 25, pay 100 2026-11-16, pay 900 2026-11-24",
				"day 16, owes 900, day 17, owes 0, day 26, pay 100 2026-11-16, pay 900 2026-11-17",
				"day 17, owes 900, owes 0, day 26, pay 100 2026-11-17, pay 900",
			}},
		{"4, a loan, 8 days late", accounts.KindLoan, loan(16, 60000), "2026-11-16",
			[]string{"2026-11-16 60000/60000 Jordan", "2026-12-16 40000/40000 Jordan"}, 30000, 20000, []string{
				"day 16, owes 400, day 24, pay 600 2026-11-16, pay 400, owes 0",
				"day 16, owes 400, day 24, pay 600 2026-11-16, owes 0, pay 400",
				"day 16, owes 400, day 17, owes 0, day 26, pay 600 2026-11-16, pay 400 2026-11-17",
				"day 17, owes 400, owes 0, day 26, pay 600 2026-11-17, pay 400",
			}},
		{"5, Paid another way", accounts.KindLoan, loan(16, 60000), "2026-11-16",
			[]string{"2026-11-16 60000/60000 Jordan", "2026-12-16 40000/- Jordan"}, 30000, 0, []string{
				"day 16, owes 400, day 18, handled 16",
			}},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, events := range c.events {
				t.Run(events, func(t *testing.T) {
					f := newCorrectionFixture(t)
					acct, bill := f.splitSynced(c.kind, c.details, c.from)
					f.play(acct, events+", dec 30")
					f.wantEntries(bill, c.want...)
					f.wantNet(2026, 11, c.november, -c.november)
					f.wantNet(2026, 12, c.december, -c.december)
				})
			}
		})
	}
	t.Run("the amount comes back after 7 days", func(t *testing.T) {
		f := newCorrectionFixture(t)
		acct, bill := f.splitSynced(accounts.KindPromotion, promo(29, "2026-12-22"), "2026-11-29")
		f.play(acct, "day 29, owes 900, dec 1, dec 2, pay 100 2026-11-29, dec 8")
		f.wantEntries(bill, "2026-11-29 10000/10000 Jordan", "2026-12-20 80000/- Jordan")
		f.play(acct, "dec 9")
		f.wantEntries(bill, "2026-11-29 10000/10000 Jordan", "2026-12-20 90000/- Jordan")
	})
	t.Run("from a second person", func(t *testing.T) {
		f := newCorrectionFixture(t)
		acct, bill := f.splitSynced(accounts.KindLoan, loan(25, mortgagePayment), "2026-11-25")
		f.share(acct, f.casey, accounts.RightsEdit)
		joint := f.syncedAccount(f.casey, accounts.KindChecking, "Joint")
		f.play(acct, "day 17, owes 700, pay 700, owes 0, day 24")
		f.wantEntries(bill, "2026-11-25 70000/70000 Jordan")
		tx := f.tx(joint, "2026-11-24", -20000, "HOME LENDER")
		f.check(f.svc.LinkPayment(f.ctx, f.casey, tx, acct, nil))
		f.wantEntries(bill, "2026-11-25 70000/70000 Jordan")
		f.wantNet(2026, 11, 35000, -35000)
		if n := f.count(`payment_links where transaction_id = $1 and bill_due_id is null`, tx); n != 1 {
			t.Fatalf("%d links that pay no shared due date, want 1", n)
		}
	})
}

// owesJordan returns what Casey owes Jordan over all months.
func (f *linkFixture) owesJordan() money.Cents {
	f.t.Helper()
	var n money.Cents
	for m := (months.Month{Year: 2026, Month: time.October}); m != (months.Month{Year: 2027, Month: time.March}); m = m.Next() {
		for _, b := range f.month(m.Year, m.Month).Balances {
			if b.Person == f.casey {
				n -= b.Net
			}
		}
	}
	return n
}

// TestSharedEndOfLoan: the last payments of a loan or promotion share what the lender
// asked for, whatever is paid beyond it, linked weeks late, or done in between.
func TestSharedEndOfLoan(t *testing.T) {
	t.Parallel()
	promo := func(due int, end string) accounts.Details {
		return accounts.Details{DueDay: due, PaymentCents: cents(10000), PromoEndOn: ptr(day(end)), PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(2)}
	}
	monthly := accounts.Details{DueDay: 25, RateBP: 600, PaymentCents: cents(60000), TermMonths: ptr(360)}
	extra := accounts.Details{DueDay: 16, RateBP: 600, PaymentCents: cents(40000), TermMonths: ptr(360)}
	interest := []string{"2026-11-25 40500/40500 Jordan"}
	last := []string{"2026-11-16 40000/40000 Jordan", "2026-12-16 40000/40000 Jordan", "2027-01-16 20000/20000 Jordan"}
	both := []string{"2026-11-16 10000/10000 Jordan", "2026-11-28 90000/90000 Jordan"}
	payoff := func(amount string) []string { return []string{"2026-11-28 " + amount + "/" + amount + " Jordan"} }
	for name, c := range map[string]struct {
		kind    string
		details accounts.Details
		from    string
		events  string
		want    []string
	}{
		"overpaid, before the lender takes it off": {accounts.KindPromotion, promo(16, "2026-11-30"), "2026-11-16",
			"day 17, pay 100 2026-11-16, pay 1000, day 19, owes -100", both},
		"overpaid, weeks late": {accounts.KindPromotion, promo(16, "2026-11-30"), "2026-11-16",
			"day 16, owes 900, day 17, owes -100, day 27, pay 100 2026-11-16, pay 1000 2026-11-17", both},
		"the lender takes more, not linked": {accounts.KindPromotion, promo(16, "2026-11-30"), "2026-11-16",
			"day 16, owes 900, pay 100, day 17, owes 0, pay 900, dec 10, owes -100", both},
		"the lender takes more, linked": {accounts.KindPromotion, promo(16, "2026-11-30"), "2026-11-16",
			"day 16, owes 900, pay 100, day 17, owes 0, pay 900, dec 10, owes -100, pay 100", both},
		"overpaid after a refund": {accounts.KindPromotion, promo(10, "2026-11-30"), "2026-11-28",
			"day 17, owes 700, day 25, pay 1000, day 26, owes -300", payoff("70000")},
		"overpaid after a payment from before the finance day": {accounts.KindPromotion, promo(10, "2026-11-30"), "2026-11-28",
			"day 16, pay 300, owes 700, day 25, pay 1000, day 26, owes -300", payoff("70000")},
		"the details change while the bank shows $0": {accounts.KindPromotion, promo(10, "2026-11-30"), "2026-11-28",
			"day 16, owes 0, day 18, details 1, day 20, pay 1000 2026-11-17", payoff("100000")},
		"the split made again after a part": {accounts.KindPromotion, promo(10, "2026-11-30"), "2026-11-28",
			"day 17, owes 700, day 19, again 28, day 27, pay 300 2026-11-17, pay 700, owes 0", payoff("100000")},
		"interest paid a month later, linked together": {accounts.KindLoan, monthly, "2026-11-25",
			"day 16, owes 400, day 24, day 26, owes 5, dec 14, dec 25, dec 26, owes 0, pay 400 2026-11-26, pay 5 2026-12-26", interest},
		"interest paid a month later, linked weeks late": {accounts.KindLoan, monthly, "2026-11-25",
			"day 16, owes 400, day 24, day 26, owes 5, dec 14, dec 25, dec 26, owes 0, dec 38, pay 400 2026-11-26, pay 5 2026-12-26", interest},
		"two extra payments, weeks late": {accounts.KindLoan, extra, "2026-11-16",
			"day 16, owes 600, dec 12, dec 16, owes 200, dec 17, owes 0, dec 28, pay 400 2026-11-16, pay 400 2026-12-16, pay 200 2026-12-17", last},
		"the last payment linked first, weeks late": {accounts.KindLoan, extra, "2026-11-16",
			"day 16, owes 600, dec 12, dec 16, owes 200, dec 17, owes 0, dec 28, pay 200 2026-12-17, pay 400 2026-11-16, pay 400 2026-12-16", last},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCorrectionFixture(t)
			acct, bill := f.splitSynced(c.kind, c.details, c.from)
			f.play(acct, c.events+", dec 40")
			f.wantEntries(bill, c.want...)
			var shared money.Cents
			for _, e := range c.want {
				var on, payer string
				var asked, paid money.Cents
				f.must(fmt.Sscanf(e, "%s %d/%d %s", &on, &asked, &paid, &payer))
				shared += paid
			}
			if got := f.owesJordan(); got != shared/2 {
				t.Fatalf("Casey owes %d, want half of %d", got, shared)
			}
		})
	}
}
