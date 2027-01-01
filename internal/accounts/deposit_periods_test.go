package accounts_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// depositFixture is a link fixture on January 16, 2027. Jordan's finance days are the 1st
// and the 15th, and $200.00 goes from the manual account Wallet into the synced savings
// account Rainy day on each. Casey can edit Rainy day and does not see Wallet.
type depositFixture struct {
	*linkFixture
	savings, wallet int64
}

func newDepositFixture(t *testing.T) *depositFixture {
	t.Helper()
	f := &depositFixture{linkFixture: newLinkFixture(t)}
	f.today("2027-01-16")
	f.days(f.jordan, 1, 15)
	f.savings = f.syncedAccount(f.jordan, accounts.KindSavings, "Rainy day")
	f.wallet = f.checking(f.jordan, "Wallet")
	f.share(f.savings, f.casey, accounts.RightsEdit)
	f.check(f.svc.SetSavingsDeposit(f.ctx, f.jordan, f.savings, 20000, f.wallet))
	return f
}

// arrives stores money that the bank reports in Rainy day, and lets myFi link it as after
// a sync.
func (f *depositFixture) arrives(on string, amount money.Cents) int64 {
	f.t.Helper()
	tx := f.tx(f.savings, on, amount, "TRANSFER")
	f.check(f.svc.SuggestLinks(f.ctx, []int64{tx}))
	return tx
}

// typed adds a transfer of $200.00 from Wallet into Rainy day, as typed in Wallet.
func (f *depositFixture) typed(on string) accounts.Transaction {
	f.t.Helper()
	out, err := f.svc.AddEntryBetween(f.ctx, f.jordan, f.wallet, f.savings, accounts.EntryInput{PostedOn: day(on), Amount: -20000, Description: "To savings"})
	f.check(err)
	return out
}

func (f *depositFixture) tick(done bool) {
	f.t.Helper()
	f.check(f.svc.TickSavingsDeposit(f.ctx, f.jordan, f.savings, done))
}

func (f *depositFixture) ticked() bool {
	f.t.Helper()
	d, err := f.svc.DepositState(f.ctx, f.savings)
	f.check(err)
	return d.Ticked
}

// wantState checks, in dollars, what arrived, what is on its way, what is still to come
// and what stays allocated.
func (f *depositFixture) wantState(when string, arrived, onWay, toCome, allocated money.Cents) {
	f.t.Helper()
	d, err := f.svc.DepositState(f.ctx, f.savings)
	f.check(err)
	if d == nil {
		f.t.Fatalf("%s: no deposit", when)
	}
	got := [4]money.Cents{d.Arrived, d.OnWay, d.ToCome, d.Allocated}
	if want := [4]money.Cents{arrived * 100, onWay * 100, toCome * 100, allocated * 100}; got != want {
		f.t.Fatalf("%s: arrived, on its way, to come, allocated = %v, want %v", when, got, want)
	}
}

func TestDepositState(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name                              string
		moves                             func(f *depositFixture)
		arrived, onWay, toCome, allocated money.Cents
	}{
		{"none", func(*depositFixture) {}, 0, 0, 200, 200},
		{"two that add up", func(f *depositFixture) { f.arrives("2027-01-15", 15000); f.arrives("2027-01-16", 5000) }, 200, 0, 0, 0},
		{"a part", func(f *depositFixture) { f.arrives("2027-01-16", 5000) }, 50, 0, 150, 150},
		{"the day before the finance day", func(f *depositFixture) { f.arrives("2027-01-14", 20000) }, 0, 0, 200, 200},
		{"on the finance day", func(f *depositFixture) { f.arrives("2027-01-15", 20000) }, 200, 0, 0, 0},
		{"more than the deposit", func(f *depositFixture) { f.arrives("2027-01-15", 50000) }, 500, 0, 0, 0},
		{"interest", func(f *depositFixture) {
			f.check(f.svc.MarkInterest(f.ctx, f.jordan, f.arrives("2027-01-16", 400), true))
		}, 0, 0, 200, 200},
		{"pay", func(f *depositFixture) {
			p, err := f.svc.AddPaySource(f.ctx, f.jordan, f.savings, accounts.PaySourceInput{Name: "Salary", Amount: 200000, Schedule: "monthly", Day1: 15,
				StartOn: day("2027-01-15")})
			f.check(err)
			tx := f.tx(f.savings, "2027-01-15", 200000, "ACME PAYROLL")
			f.wantState("pay not linked yet", 2000, 0, 0, 0)
			f.check(f.svc.AnswerPay(f.ctx, f.jordan, p.ID, accounts.PayAnswer{On: day("2027-01-15"), TransactionID: &tx}))
		}, 0, 0, 200, 200},
		{"pending", func(f *depositFixture) {
			f.exec(`update transactions set pending = true where id = $1`, f.tx(f.savings, "2027-01-16", 20000, "TRANSFER"))
		}, 0, 0, 200, 200},
		{"an expected deposit", func(f *depositFixture) { f.expected(f.savings, "2027-01-16", 20000, "Tax refund", accounts.RepeatNone) }, 0, 0, 200, 200},
		{"an expected deposit that arrived", func(f *depositFixture) {
			f.expected(f.savings, "2027-01-16", 20000, "Tax refund", accounts.RepeatNone)
			f.check(f.svc.Accept(f.ctx, f.jordan, f.only(f.jordan, f.arrives("2027-01-16", 20000)).ID))
		}, 0, 0, 200, 200},
		{"money out", func(f *depositFixture) { f.arrives("2027-01-16", -5000) }, 0, 0, 200, 200},
		{"a transfer from another account", func(f *depositFixture) {
			out := f.tx(f.everyday, "2027-01-15", -20000, "TO SAVINGS")
			f.check(f.svc.LinkTransfer(f.ctx, f.jordan, out, f.tx(f.savings, "2027-01-16", 20000, "TRANSFER")))
		}, 200, 0, 0, 0},
		{"ticked", func(f *depositFixture) { f.tick(true) }, 0, 0, 200, 0},
		{"ticked, then a part arrives", func(f *depositFixture) { f.tick(true); f.arrives("2027-01-16", 5000) }, 50, 0, 150, 0},
		{"ticked, then all arrives", func(f *depositFixture) { f.tick(true); f.arrives("2027-01-16", 20000) }, 200, 0, 0, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newDepositFixture(t)
			c.moves(f)
			f.wantState(c.name, c.arrived, c.onWay, c.toCome, c.allocated)
		})
	}
	f := newDepositFixture(t)
	if d, err := f.svc.DepositState(f.ctx, f.everyday); err != nil || d != nil {
		t.Fatalf("an account without a deposit = %+v, %v", d, err)
	}
}

// TestTypedTransferCountsOnce: a transfer typed in one account and the bank's record of
// it are the same money, whichever comes first.
func TestTypedTransferCountsOnce(t *testing.T) {
	t.Parallel()
	run := func(name string, fn func(f *depositFixture)) {
		t.Run(name, func(t *testing.T) { t.Parallel(); fn(newDepositFixture(t)) })
	}
	run("the bank's record comes later", func(f *depositFixture) {
		f.typed("2027-01-15")
		f.wantState("typed", 0, 200, 200, 0)
		pending := f.tx(f.savings, "2027-01-16", 20000, "TRANSFER")
		f.exec(`update transactions set pending = true where id = $1`, pending)
		f.wantState("pending", 0, 200, 200, 0)
		f.exec(`delete from transactions where id = $1`, pending)
		tx := f.arrives("2027-01-16", 20000)
		f.wantState("arrived", 200, 0, 0, 0)
		f.check(f.svc.Unlink(f.ctx, f.jordan, tx))
		f.wantState("taken apart", 200, 0, 0, 0)
	})
	run("the bank's record comes first", func(f *depositFixture) {
		f.arrives("2027-01-16", 20000)
		f.typed("2027-01-15")
		f.wantState("typed", 200, 0, 0, 0)
	})
	run("linked by a person", func(f *depositFixture) {
		out := f.typed("2027-01-15")
		tx := f.tx(f.savings, "2027-01-16", 20000, "TRANSFER")
		f.wantState("not linked yet", 200, 0, 0, 0)
		f.check(f.svc.LinkTransfer(f.ctx, f.jordan, out.ID, tx))
		f.wantState("linked", 200, 0, 0, 0)
	})
	run("another amount, accepted", func(f *depositFixture) {
		f.typed("2027-01-15")
		tx := f.arrives("2027-01-16", 19500)
		f.wantState("asked", 195, 0, 5, 5)
		f.check(f.svc.Accept(f.ctx, f.jordan, f.only(f.jordan, tx).ID))
		f.wantState("accepted", 195, 0, 5, 5)
		f.check(f.svc.Unlink(f.ctx, f.jordan, tx))
		f.wantState("taken apart", 195, 0, 5, 5)
	})
	run("another amount, accepted by a person who does not see the other account", func(f *depositFixture) {
		out := f.typed("2027-01-15")
		tx := f.arrives("2027-01-16", 19500)
		f.check(f.svc.Accept(f.ctx, f.casey, f.only(f.casey, tx).ID))
		if n := f.count(`expected_matches where transaction_id = $1`, tx); n != 1 {
			f.t.Fatalf("%d matches, want 1", n)
		}
		f.wantState("accepted", 195, 0, 5, 5)
		f.check(f.svc.Unlink(f.ctx, f.casey, tx))
		f.wantState("undone", 195, 0, 5, 5)
		f.check(f.svc.Accept(f.ctx, f.casey, f.only(f.casey, tx).ID))
		f.wantState("accepted again", 195, 0, 5, 5)
		f.check(f.svc.DeleteEntry(f.ctx, f.jordan, out.ID))
		f.wantState("the typed side deleted", 195, 0, 5, 5)
		f.check(f.svc.Unlink(f.ctx, f.casey, tx))
		f.wantState("undone without the typed side", 195, 0, 5, 5)
	})
	run("another amount, rejected", func(f *depositFixture) {
		f.check(f.svc.SetSavingsDeposit(f.ctx, f.jordan, f.savings, 50000, f.wallet))
		f.typed("2027-01-15")
		tx := f.arrives("2027-01-16", 19500)
		f.wantState("asked", 195, 0, 305, 305)
		f.check(f.svc.Reject(f.ctx, f.jordan, f.only(f.jordan, tx).ID))
		f.wantState("two transfers", 195, 200, 305, 105)
	})
	run("two typed, one arrives in another amount", func(f *depositFixture) {
		f.check(f.svc.SetSavingsDeposit(f.ctx, f.jordan, f.savings, 50000, f.wallet))
		f.typed("2027-01-15")
		f.typed("2027-01-16")
		f.arrives("2027-01-16", 19500)
		f.wantState("one stands for one", 195, 200, 305, 105)
	})
	run("two typed, the bank's record is not linked yet", func(f *depositFixture) {
		f.check(f.svc.SetSavingsDeposit(f.ctx, f.jordan, f.savings, 50000, f.wallet))
		f.typed("2027-01-15")
		f.must(f.svc.AddEntryBetween(f.ctx, f.jordan, f.wallet, f.savings, accounts.EntryInput{PostedOn: day("2027-01-16"), Amount: -21000, Description: "To savings"}))
		f.tx(f.savings, "2027-01-16", 20000, "TRANSFER")
		f.wantState("it stands for the one of its amount", 200, 210, 300, 90)
	})
	run("two typed, one in the period before", func(f *depositFixture) {
		f.typed("2027-01-14")
		f.typed("2027-01-16")
		f.arrives("2027-01-16", 19500)
		f.wantState("it stands for the nearest day", 195, 0, 5, 5)
	})
	run("another amount, dated in the period before", func(f *depositFixture) {
		f.typed("2027-01-15")
		f.arrives("2027-01-14", 19500)
		f.wantState("it counts where it arrived", 0, 0, 200, 200)
	})
	run("interest is not the other side", func(f *depositFixture) {
		f.typed("2027-01-15")
		f.check(f.svc.MarkInterest(f.ctx, f.jordan, f.tx(f.savings, "2027-01-16", 19500, "INTEREST"), true))
		f.wantState("interest", 0, 200, 200, 0)
	})
	run("typed for a day to come", func(f *depositFixture) {
		f.typed("2027-01-18")
		f.wantState("before that day", 0, 0, 200, 200)
		f.today("2027-01-18")
		f.wantState("on that day", 0, 200, 200, 0)
	})
	run("typed in the period before", func(f *depositFixture) {
		f.typed("2027-01-14")
		f.wantState("not reported", 0, 0, 200, 200)
		f.arrives("2027-01-16", 20000)
		f.wantState("arrived", 200, 0, 0, 0)
	})
	run("typed in the savings account", func(f *depositFixture) {
		jar := f.linkFixture.savings(f.jordan, "Jar")
		f.check(f.svc.SetSavingsDeposit(f.ctx, f.jordan, jar, 20000, f.everyday))
		f.savings = jar
		f.must(f.svc.AddEntryBetween(f.ctx, f.jordan, jar, f.everyday, accounts.EntryInput{PostedOn: day("2027-01-15"), Amount: 20000, Description: "From checking"}))
		f.wantState("typed", 200, 0, 0, 0)
		tx := f.tx(f.everyday, "2027-01-16", -20000, "TO SAVINGS")
		f.check(f.svc.SuggestLinks(f.ctx, []int64{tx}))
		f.wantState("the bank's side arrived", 200, 0, 0, 0)
		f.check(f.svc.Unlink(f.ctx, f.jordan, tx))
		f.wantState("taken apart", 200, 0, 0, 0)
		f.entry(jar, "2027-01-20", 5000, "Later")
		f.wantState("one typed for a day to come", 200, 0, 0, 0)
	})
}

// TestLinkedRefundIsNoDeposit: money that a bank turned into money in stays what it is
// linked to.
func TestLinkedRefundIsNoDeposit(t *testing.T) {
	t.Parallel()
	f := newDepositFixture(t)
	refund := func(tx int64) {
		t.Helper()
		f.exec(`update transactions set amount_cents = -amount_cents where id = $1`, tx)
		if n := f.scalar(`select (select count(*) from bill_links where transaction_id = $1) + (select count(*) from payment_links where transaction_id = $1)`, tx); n != 1 {
			t.Fatalf("%d links, want 1", n)
		}
	}
	bill := f.addBill(f.jordan, f.paidFrom(phone("2027-01-16"), f.savings))
	tx := f.tx(f.savings, "2027-01-16", -6500, "PHONE CO")
	f.linkDue(f.jordan, tx, bill.ID, "2027-01-16")
	refund(tx)
	f.wantState("of a bill", 0, 0, 200, 200)

	tx = f.tx(f.savings, "2027-01-16", -7000, "VISA")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, f.syncedAccount(f.jordan, accounts.KindCard, "Visa"), nil))
	refund(tx)
	f.wantState("of a payment", 0, 0, 200, 200)
}

// TestDepositCountsNothing: a deposit that cannot count stays stored, and counts again
// once what stops it is over.
func TestDepositCountsNothing(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, reason string
		stop, resume func(f *depositFixture)
	}{
		{"no finance days", "Set your finance days first.",
			func(f *depositFixture) { f.days(f.jordan) }, func(f *depositFixture) { f.days(f.jordan, 1, 15) }},
		{"savings account in euros", "A savings deposit counts only while both accounts are in US dollars.",
			func(f *depositFixture) { f.exec(`update accounts set currency = 'EUR' where id = $1`, f.savings) },
			func(f *depositFixture) { f.exec(`update accounts set currency = 'USD' where id = $1`, f.savings) }},
		{"From account in euros", "A savings deposit counts only while both accounts are in US dollars.",
			func(f *depositFixture) { f.exec(`update accounts set currency = 'EUR' where id = $1`, f.wallet) },
			func(f *depositFixture) { f.exec(`update accounts set currency = 'USD' where id = $1`, f.wallet) }},
		{"access removed", "A savings deposit counts only while its person has access.",
			func(f *depositFixture) {
				f.exec(`update people set access_removed_at = now() where id = $1`, int64(f.jordan))
			},
			func(f *depositFixture) {
				f.exec(`update people set access_removed_at = null where id = $1`, int64(f.jordan))
			}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newDepositFixture(t)
			f.arrives("2027-01-16", 5000)
			f.tick(true)
			c.stop(f)
			f.wantState("stopped", 0, 0, 0, 0)
			for _, done := range []bool{true, false} {
				if got := conflictReason(f.svc.TickSavingsDeposit(f.ctx, f.jordan, f.savings, done)); got != c.reason {
					t.Errorf("ticking %v = %q, want %q", done, got, c.reason)
				}
			}
			c.resume(f)
			f.wantState("resumed", 50, 0, 150, 0)
		})
	}
}

func TestTickSavingsDeposit(t *testing.T) {
	t.Parallel()
	f := newDepositFixture(t)
	f.check(f.svc.Share(f.ctx, f.jordan, f.savings, f.riley, accounts.RightsView))
	stranger := f.person("Morgan")
	for name, c := range map[string]struct {
		who  money.PersonID
		acct int64
		want error
	}{
		"a person who can edit":        {f.casey, f.savings, accounts.ErrForbidden},
		"a person who can view":        {f.riley, f.savings, accounts.ErrForbidden},
		"a person who does not see it": {stranger, f.savings, accounts.ErrNotFound},
		"an administrator":             {0, f.savings, accounts.ErrNotFound},
		"an account without a deposit": {f.jordan, f.everyday, accounts.ErrNotFound},
	} {
		for _, done := range []bool{true, false} {
			if err := f.svc.TickSavingsDeposit(f.ctx, c.who, c.acct, done); !errors.Is(err, c.want) {
				t.Errorf("%s, %v = %v, want %v", name, done, err, c.want)
			}
		}
	}
	if f.ticked() {
		t.Fatal("ticked by a refused person")
	}
	for range 2 { // a second time changes nothing
		f.tick(true)
		if !f.ticked() {
			t.Fatal("not ticked")
		}
	}
	for range 2 {
		f.tick(false)
		if f.ticked() {
			t.Fatal("still ticked after it was taken back")
		}
	}

	f.tick(true)
	f.days(f.jordan, 1, 10)
	if !f.ticked() {
		t.Error("changed finance days lost the tick")
	}
	f.days(f.jordan, 1, 16) // the period starts on the day of the tick
	if !f.ticked() {
		t.Error("a finance day on the day of the tick lost it")
	}
	f.days(f.jordan, 1, 15)
	f.today("2027-01-31")
	if !f.ticked() {
		t.Error("the tick does not last to the end of its period")
	}
	f.today("2027-02-01")
	f.wantState("the next period", 0, 0, 200, 200)
	f.tick(false)
	if n := f.scalar(`select count(*) from savings_deposit_ticks`); n != 1 {
		t.Errorf("%d ticks, want the one of January", n)
	}
}

// TestChangedDepositLosesItsTicks: a tick says that the deposit as it was is made.
func TestChangedDepositLosesItsTicks(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		change func(f *depositFixture) error
		stays  bool
	}{
		{"nothing", func(f *depositFixture) error {
			return f.svc.SetSavingsDeposit(f.ctx, f.jordan, f.savings, 20000, f.wallet)
		}, true},
		{"amount", func(f *depositFixture) error {
			return f.svc.SetSavingsDeposit(f.ctx, f.jordan, f.savings, 25000, f.wallet)
		}, false},
		{"From account", func(f *depositFixture) error {
			return f.svc.SetSavingsDeposit(f.ctx, f.jordan, f.savings, 20000, f.everyday)
		}, false},
		{"person", func(f *depositFixture) error {
			f.share(f.wallet, f.casey, accounts.RightsView)
			return f.svc.SetSavingsDeposit(f.ctx, f.casey, f.savings, 20000, f.wallet)
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newDepositFixture(t)
			f.days(f.casey, 1, 15)
			f.tick(true)
			f.check(c.change(f))
			if got := f.ticked(); got != c.stays {
				t.Fatalf("ticked = %v, want %v", got, c.stays)
			}
			if c.name == "person" {
				if err := f.svc.TickSavingsDeposit(f.ctx, f.jordan, f.savings, true); !errors.Is(err, accounts.ErrForbidden) {
					t.Errorf("Jordan ticks Casey's deposit = %v, want forbidden", err)
				}
				f.check(f.svc.TickSavingsDeposit(f.ctx, f.casey, f.savings, true))
				if !f.ticked() {
					t.Error("Casey's tick on the same day does not count")
				}
			}
		})
	}
}

func TestDepositTotals(t *testing.T) {
	t.Parallel()
	f := newDepositFixture(t)
	f.arrives("2026-11-30", 90000) // before the three
	f.arrives("2026-12-01", 10000)
	f.arrives("2026-12-14", 5000)
	f.arrives("2027-01-01", 15000)
	f.check(f.svc.MarkInterest(f.ctx, f.jordan, f.arrives("2027-01-02", 300), true))
	f.arrives("2027-01-15", 70000) // the current one
	totals, periods, err := f.svc.DepositTotals(f.ctx, f.savings, f.jordan, 3)
	f.check(err)
	if want := []money.Cents{15000, 0, 15000}; !slices.Equal(totals, want) {
		t.Errorf("totals = %v, want %v", totals, want)
	}
	var got []string
	for _, p := range periods {
		got = append(got, p.Start.Format("2006-01-02")+" "+p.End.Format("2006-01-02"))
	}
	if want := []string{"2027-01-01 2027-01-14", "2026-12-15 2026-12-31", "2026-12-01 2026-12-14"}; !slices.Equal(got, want) {
		t.Errorf("periods = %v, want %v", got, want)
	}
	if totals, periods, err := f.svc.DepositTotals(f.ctx, f.savings, f.casey, 3); err != nil || len(totals) != 0 || len(periods) != 0 {
		t.Errorf("without finance days = %v, %v, %v", totals, periods, err)
	}
}
