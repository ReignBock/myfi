package accounts_test

import (
	"errors"
	"fmt"
	"math/rand"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
)

// orders returns every order of the numbers below n.
func orders(n int) [][]int {
	if n == 0 {
		return [][]int{{}}
	}
	var out [][]int
	for _, o := range orders(n - 1) {
		for i := range n {
			out = append(out, slices.Insert(slices.Clone(o), i, n-1))
		}
	}
	return out
}

// TestSharedLinkOrder: people link the payments of a split account in any order, and
// the entries and the settle totals are the same.
func TestSharedLinkOrder(t *testing.T) {
	payoff := accounts.Details{DueDay: 16, PaymentCents: cents(10000), PromoEndOn: ptr(day("2026-11-30")),
		PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(2)}
	last := accounts.Details{DueDay: 16, RateBP: 600, PaymentCents: cents(60000), TermMonths: ptr(360)}
	third := accounts.Details{DueDay: 16, RateBP: 600, PaymentCents: cents(40000), TermMonths: ptr(360)}
	both := []string{"2026-11-16 10000/10000 Jordan", "2026-11-28 90000/90000 Jordan"}
	two := []string{"2026-11-16 60000/60000 Jordan", "2026-12-16 40000/40000 Jordan"}
	for _, c := range []struct {
		name, kind         string
		details            accounts.Details
		before             string // what the lender does
		pays               []string
		want               []string
		november, december money.Cents // what Casey owes
	}{
		{"a payment and the payoff", accounts.KindPromotion, payoff, "day 16, owes 900, day 17, owes 0, day 26",
			[]string{"100 2026-11-16", "900 2026-11-17"}, both, 50000, 0},
		{"of one date", accounts.KindPromotion, payoff, "day 17, owes 900, owes 0, day 26",
			[]string{"100 2026-11-17", "900 2026-11-17"}, both, 50000, 0},
		{"of one date, the larger one first", accounts.KindPromotion, payoff, "day 17, owes 0, day 26",
			[]string{"900 2026-11-17", "100 2026-11-17"}, both, 50000, 0},
		{"within 3 days", accounts.KindPromotion, payoff, "day 16, owes 900, day 17, owes 0, day 19",
			[]string{"100 2026-11-16", "900 2026-11-17"}, both, 50000, 0},
		{"before the lender takes them off", accounts.KindPromotion, payoff, "day 18",
			[]string{"100 2026-11-16", "900 2026-11-17"}, both, 50000, 0},
		{"the payoff in two parts", accounts.KindPromotion, payoff, "day 16, owes 900, day 18, owes 0, day 26",
			[]string{"100 2026-11-16", "500 2026-11-17", "400 2026-11-18"}, both, 50000, 0},
		{"a loan", accounts.KindLoan, last, "day 16, owes 400, day 17, owes 0, day 26",
			[]string{"600 2026-11-16", "400 2026-11-17"}, two, 30000, 20000},
		{"a loan, of one date", accounts.KindLoan, last, "day 17, owes 0, day 26",
			[]string{"400 2026-11-17", "600 2026-11-17"}, two, 30000, 20000},
		{"a loan, within 3 days", accounts.KindLoan, last, "day 16, owes 400, day 17, owes 0, day 19",
			[]string{"600 2026-11-16", "400 2026-11-17"}, two, 30000, 20000},
		{"a loan, a month apart", accounts.KindLoan, last, "day 16, owes 400, dec 16, owes 0, dec 26",
			[]string{"600 2026-11-16", "400 2026-12-16"}, two, 30000, 20000},
		{"the last three payments of a loan", accounts.KindLoan, third,
			"day 16, owes 600, day 20, day 28, dec 5, dec 12, dec 16, owes 200, dec 24, dec 35, dec 47, owes 0, dec 57",
			[]string{"400 2026-11-16", "400 2026-12-16", "200 2027-01-16"},
			[]string{"2026-11-16 40000/40000 Jordan", "2026-12-16 40000/40000 Jordan", "2027-01-16 20000/20000 Jordan"}, 20000, 20000},
	} {
		for _, o := range orders(len(c.pays)) {
			t.Run(fmt.Sprintf("%s/%v", c.name, o), func(t *testing.T) {
				f := newCorrectionFixture(t)
				acct, bill := f.splitSynced(c.kind, c.details, "2026-11-16")
				events := []string{c.before}
				for _, i := range o {
					events = append(events, "pay "+c.pays[i])
				}
				if c.name == "before the lender takes them off" {
					events = append(events, "owes 0")
				}
				f.play(acct, strings.Join(events, ", "))
				f.sync.clk.set(time.Date(2027, 2, 5, 12, 0, 0, 0, time.UTC))
				f.syncAgain()
				f.generate()
				f.wantEntries(bill, c.want...)
				f.wantNet(2026, 11, c.november, -c.november)
				f.wantNet(2026, 12, c.december, -c.december)
			})
		}
	}
}

// autumnLoan makes Jordan's home loan split from October 15 on.
func (f *linkFixture) autumnLoan() (loan, bill int64) {
	f.t.Helper()
	loan = f.homeLoan()
	f.exec(`update accounts set created_at = '2026-09-20T00:00:00Z' where id = $1`, loan)
	bill = f.billOf(loan)
	f.split(f.jordan, bill, f.halves("2026-10-15"))
	f.wantEntries(bill, "2026-10-15 185000/- Jordan", "2026-11-15 185000/- Jordan", "2026-12-15 185000/- Jordan")
	return loan, bill
}

// wantPays checks which due date each payment of an account names, in the order of
// the payments' dates.
func (f *linkFixture) wantPays(account int64, want ...string) {
	f.t.Helper()
	rows, err := f.db.Query(f.ctx, `select l.snap_posted_on, d.scheduled_on from payment_links l left join bill_dues d on d.id = l.bill_due_id
		where l.target_account_id = $1 order by 1, l.transaction_id`, account)
	f.check(err)
	defer rows.Close()
	got := []string{}
	for rows.Next() {
		var on time.Time
		var due *time.Time
		f.check(rows.Scan(&on, &due))
		to := "none"
		if due != nil {
			to = due.Format(time.DateOnly)
		}
		got = append(got, on.Format(time.DateOnly)+" for "+to)
	}
	f.check(rows.Err())
	if !slices.Equal(got, want) {
		f.t.Fatalf("payments = %q, want %q", got, want)
	}
}

// TestSharedMonthsLinkOrder: ordinary months, linked in every order. A payment that
// moves to another due date writes no history of its account.
func TestSharedMonthsLinkOrder(t *testing.T) {
	pays := []string{"2026-10-14", "2026-11-14", "2026-12-14"}
	for _, o := range orders(len(pays)) {
		t.Run(fmt.Sprint(o), func(t *testing.T) {
			f := newLinkFixture(t)
			loan, bill := f.autumnLoan()
			for _, i := range o {
				f.pay(loan, pays[i], mortgagePayment)
			}
			f.wantEntries(bill, "2026-10-15 185000/185000 Jordan", "2026-11-15 185000/185000 Jordan", "2026-12-15 185000/185000 Jordan")
			f.wantPays(loan, "2026-10-14 for 2026-10-15", "2026-11-14 for 2026-11-15", "2026-12-14 for 2026-12-15")
			got := slices.DeleteFunc(f.actions(loan), func(a string) bool { return a != accounts.ActionLink && a != accounts.ActionUnlink })
			if want := []string{accounts.ActionLink, accounts.ActionLink, accounts.ActionLink}; !slices.Equal(got, want) {
				t.Fatalf("history = %q, want %q", got, want)
			}
		})
	}
}

// TestSharedUnlinkMiddle: without the middle payment, the later one pays the due date
// that it paid.
func TestSharedUnlinkMiddle(t *testing.T) {
	for _, o := range orders(3) {
		t.Run(fmt.Sprint(o), func(t *testing.T) {
			f := newLinkFixture(t)
			loan, bill := f.autumnLoan()
			var middle int64
			for _, i := range o {
				tx := f.pay(loan, []string{"2026-10-14", "2026-11-14", "2026-12-14"}[i], mortgagePayment)
				if i == 1 {
					middle = tx
				}
			}
			f.check(f.svc.Unlink(f.ctx, f.jordan, middle))
			f.wantEntries(bill, "2026-10-15 185000/185000 Jordan", "2026-11-15 185000/185000 Jordan", "2026-12-15 185000/- Jordan")
			f.wantPays(loan, "2026-10-14 for 2026-10-15", "2026-12-14 for 2026-11-15")
		})
	}
	t.Run("a payment that found no due date", func(t *testing.T) {
		f := newLinkFixture(t)
		promo, bill := f.payoffPromo()
		f.moveTo("2026-12-16")
		wrong := f.pay(promo, "2026-12-15", 90000)
		f.pay(promo, "2026-12-16", 90000)
		f.wantPays(promo, "2026-12-15 for 2026-12-20", "2026-12-16 for none")
		f.check(f.svc.Unlink(f.ctx, f.jordan, wrong))
		f.wantPays(promo, "2026-12-16 for 2026-12-20")
		f.wantEntries(bill, "2026-12-20 90000/90000 Jordan")
	})
}

// TestSharedSettledMonthBetween: the payment of a settled month stays, while the ones
// before and after it are given out again.
func TestSharedSettledMonthBetween(t *testing.T) {
	f := newLinkFixture(t)
	loan, bill := f.autumnLoan()
	wrong := f.pay(loan, "2026-10-13", mortgagePayment)
	f.pay(loan, "2026-11-14", mortgagePayment)
	f.settleMonth(2026, time.October)
	f.settleMonth(2026, time.November)
	f.exec(`delete from settled_months where month = '2026-10-01'`)
	f.check(f.svc.Unlink(f.ctx, f.jordan, wrong))
	const settled = "2026-11-15 185000/185000 Jordan"
	f.wantEntries(bill, "2026-10-15 185000/- Jordan", settled, "2026-12-15 185000/- Jordan")
	f.pay(loan, "2026-12-14", mortgagePayment)
	f.wantPays(loan, "2026-11-14 for 2026-11-15", "2026-12-14 for 2026-10-15")
	f.pay(loan, "2026-10-14", mortgagePayment)
	f.wantPays(loan, "2026-10-14 for 2026-10-15", "2026-11-14 for 2026-11-15", "2026-12-14 for 2026-12-15")
	f.wantEntries(bill, "2026-10-15 185000/185000 Jordan", settled, "2026-12-15 185000/185000 Jordan")
	f.wantNet(2026, 10, 92500, -92500)
	f.wantNet(2026, 12, 92500, -92500)
}

// TestSharedLinkOrderKeeps: what stays when payments are given out again.
func TestSharedLinkOrderKeeps(t *testing.T) {
	setup := func(t *testing.T) (f *linkFixture, loan, bill int64, casey func(on string, amount money.Cents) (int64, error)) {
		f = newLinkFixture(t)
		loan, bill = f.autumnLoan()
		f.share(loan, f.casey, accounts.RightsEdit)
		joint := f.syncedAccount(f.casey, accounts.KindChecking, "Joint")
		return f, loan, bill, func(on string, amount money.Cents) (int64, error) {
			tx := f.tx(joint, on, -amount, "HOME LENDER")
			return tx, f.svc.LinkPayment(f.ctx, f.casey, tx, loan, nil)
		}
	}
	t.Run("each due date has its payer", func(t *testing.T) {
		f, loan, bill, casey := setup(t)
		f.pay(loan, "2026-11-14", mortgagePayment)
		_, err := casey("2026-10-14", mortgagePayment)
		f.check(err)
		f.wantEntries(bill, "2026-10-15 185000/185000 Casey", "2026-11-15 185000/185000 Jordan", "2026-12-15 185000/- Jordan")
	})
	t.Run("two people for one due date, in both orders", func(t *testing.T) {
		f, loan, _, casey := setup(t)
		_, err := casey("2026-10-13", 90000)
		f.check(err)
		tx := f.tx(f.everyday, "2026-10-14", -95000, "HOME LENDER")
		if r := conflictReason(f.svc.LinkPayment(f.ctx, f.jordan, tx, loan, nil)); r != splits.ReasonOneOwner {
			t.Fatalf("reason = %q", r)
		}
		f, loan, _, casey = setup(t)
		f.pay(loan, "2026-10-14", 95000)
		if _, err := casey("2026-10-13", 90000); conflictReason(err) != splits.ReasonOneOwner {
			t.Fatalf("err = %v", err)
		}
		f.wantPays(loan, "2026-10-14 for 2026-10-15")
	})
	t.Run("a small older payment of a second person counts for nobody", func(t *testing.T) {
		f, loan, bill, casey := setup(t)
		f.pay(loan, "2026-10-14", mortgagePayment)
		f.pay(loan, "2026-11-14", mortgagePayment)
		extra, err := casey("2026-10-05", 10000)
		f.check(err)
		paid := []string{"2026-10-15 185000/185000 Jordan", "2026-11-15 185000/185000 Jordan"}
		f.wantPays(loan, "2026-10-05 for none", "2026-10-14 for 2026-10-15", "2026-11-14 for 2026-11-15")
		f.wantEntries(bill, append(paid, "2026-12-15 185000/- Jordan")...)
		// It stands in nobody's way.
		december := f.pay(loan, "2026-12-10", mortgagePayment)
		f.wantEntries(bill, append(paid, "2026-12-15 185000/185000 Jordan")...)
		f.check(f.svc.Unlink(f.ctx, f.jordan, december))
		f.wantPays(loan, "2026-10-05 for none", "2026-10-14 for 2026-10-15", "2026-11-14 for 2026-11-15")
		f.wantEntries(bill, append(paid, "2026-12-15 185000/- Jordan")...)
		f.check(f.svc.Unlink(f.ctx, f.casey, extra))
		f.wantEntries(bill, append(paid, "2026-12-15 185000/- Jordan")...)
	})
	t.Run("an unlinked month gets its payer back", func(t *testing.T) {
		f, loan, bill, casey := setup(t)
		october, err := casey("2026-10-14", mortgagePayment)
		f.check(err)
		f.wantEntries(bill, "2026-10-15 185000/185000 Casey", "2026-11-15 185000/- Jordan", "2026-12-15 185000/- Jordan")
		f.check(f.svc.Unlink(f.ctx, f.casey, october))
		f.wantEntries(bill, "2026-10-15 185000/- Jordan", "2026-11-15 185000/- Jordan", "2026-12-15 185000/- Jordan")
		f.check(f.svc.MarkHandled(f.ctx, f.jordan, loan, day("2026-10-15"), accounts.DueItem{}))
		f.wantNet(2026, 10, 92500, -92500)
	})
	t.Run("a payer someone typed comes back", func(t *testing.T) {
		f, _, bill, _ := setup(t)
		f.must(f.changeDue(f.jordan, bill, "2026-10-15", accounts.DueInput{Split: splits.EntryChange{Payer: &f.casey}}))
		october := f.pay(f.scalar(`select account_id from bills where id = $1`, bill), "2026-10-14", mortgagePayment)
		f.wantEntries(bill, "2026-10-15 185000/185000 Jordan", "2026-11-15 185000/- Jordan", "2026-12-15 185000/- Jordan")
		f.check(f.svc.Unlink(f.ctx, f.jordan, october))
		f.wantEntries(bill, "2026-10-15 185000/- Casey", "2026-11-15 185000/- Jordan", "2026-12-15 185000/- Jordan")
	})
	t.Run("an unlink is never refused", func(t *testing.T) {
		f, loan, _, casey := setup(t)
		first := f.pay(loan, "2026-10-14", mortgagePayment)
		_, err := casey("2026-11-14", 90000)
		f.check(err)
		_, err = casey("2026-11-15", 95000)
		f.check(err)
		f.pay(loan, "2026-12-14", mortgagePayment)
		_, err = casey("2026-12-15", 100)
		f.check(err)
		f.check(f.svc.Unlink(f.ctx, f.jordan, first))
		f.wantPays(loan, "2026-11-14 for 2026-10-15", "2026-11-15 for 2026-10-15", "2026-12-14 for 2026-11-15", "2026-12-15 for 2026-12-15")
	})
	t.Run("a part for November, October paid late", func(t *testing.T) {
		f, loan, bill, casey := setup(t)
		f.pay(loan, "2026-11-10", mortgagePayment)
		_, err := casey("2026-11-09", 100000)
		f.check(err)
		f.wantPays(loan, "2026-11-09 for 2026-11-15", "2026-11-10 for 2026-10-15")
		_, err = casey("2026-11-11", 85000)
		f.check(err)
		f.pay(loan, "2026-12-10", mortgagePayment)
		f.wantPays(loan, "2026-11-09 for 2026-11-15", "2026-11-10 for 2026-10-15", "2026-11-11 for 2026-11-15", "2026-12-10 for 2026-12-15")
		f.wantEntries(bill, "2026-10-15 185000/185000 Jordan", "2026-11-15 185000/185000 Casey", "2026-12-15 185000/185000 Jordan")
	})
	t.Run("an unlink leaves the other payments, and linking again restores it", func(t *testing.T) {
		f, loan, bill, casey := setup(t)
		first := f.pay(loan, "2026-10-14", 100000)
		f.pay(loan, "2026-10-16", 85000)
		_, err := casey("2026-11-14", mortgagePayment)
		f.check(err)
		_, err = casey("2026-10-05", 10000)
		f.check(err)
		pays := []string{"2026-10-05 for none", "2026-10-14 for 2026-10-15", "2026-10-16 for 2026-10-15", "2026-11-14 for 2026-11-15"}
		f.wantPays(loan, pays...)
		f.check(f.svc.Unlink(f.ctx, f.jordan, first))
		f.wantPays(loan, "2026-10-05 for none", "2026-10-16 for 2026-10-15", "2026-11-14 for 2026-11-15")
		f.check(f.svc.LinkPayment(f.ctx, f.jordan, first, loan, nil))
		f.wantPays(loan, pays...)
		f.wantEntries(bill, "2026-10-15 185000/185000 Jordan", "2026-11-15 185000/185000 Casey", "2026-12-15 185000/- Jordan")
	})
	t.Run("a left-over payment gives the month back", func(t *testing.T) {
		f, loan, bill, casey := setup(t)
		october := f.pay(loan, "2026-10-14", mortgagePayment)
		_, err := casey("2026-10-05", 10000)
		f.check(err)
		f.check(f.svc.Unlink(f.ctx, f.jordan, october))
		f.wantPays(loan, "2026-10-05 for 2026-10-15")
		f.check(f.svc.LinkPayment(f.ctx, f.jordan, october, loan, nil))
		f.wantPays(loan, "2026-10-05 for none", "2026-10-14 for 2026-10-15")
		f.wantEntries(bill, "2026-10-15 185000/185000 Jordan", "2026-11-15 185000/- Jordan", "2026-12-15 185000/- Jordan")
	})
	t.Run("a new payment takes nothing from a left-over one", func(t *testing.T) {
		for _, amount := range []money.Cents{10000, 85000, mortgagePayment} {
			f, loan, bill, casey := setup(t)
			_, err := casey("2026-10-14", mortgagePayment)
			f.check(err)
			_, err = casey("2026-11-14", mortgagePayment)
			f.check(err)
			_, err = casey("2026-12-14", mortgagePayment)
			f.check(err)
			extra := f.pay(loan, "2026-10-05", 100000)
			f.wantPays(loan, "2026-10-05 for none", "2026-10-14 for 2026-10-15", "2026-11-14 for 2026-11-15", "2026-12-14 for 2026-12-15")
			f.check(f.svc.Unlink(f.ctx, f.casey, f.scalar(`select transaction_id from payment_links where snap_posted_on = '2026-10-14'`)))
			left := []string{"2026-10-05 for 2026-10-15", "2026-11-14 for 2026-11-15", "2026-12-14 for 2026-12-15"}
			f.wantPays(loan, left...)
			if _, err := casey("2026-10-15", amount); conflictReason(err) != splits.ReasonOneOwner {
				t.Fatalf("a new payment of %d: %v", amount, err)
			}
			f.wantPays(loan, left...)
			f.wantEntries(bill, "2026-10-15 185000/- Jordan", "2026-11-15 185000/185000 Casey", "2026-12-15 185000/185000 Casey")
			f.check(f.svc.Unlink(f.ctx, f.jordan, extra))
		}
	})
	t.Run("one that counts for nobody can be linked again", func(t *testing.T) {
		f, loan, bill, casey := setup(t)
		october := f.pay(loan, "2026-10-14", mortgagePayment)
		extra, err := casey("2026-10-05", 10000)
		f.check(err)
		f.exec(`update transactions set amount_cents = -100000 where id = $1`, october)
		f.check(f.svc.FollowPayments(f.ctx, f.scalar(`select connection_id from accounts where id = $1`, f.everyday)))
		pays := []string{"2026-10-05 for none", "2026-10-14 for 2026-10-15"}
		f.wantPays(loan, pays...)
		f.check(f.svc.Unlink(f.ctx, f.casey, extra))
		f.check(f.svc.LinkPayment(f.ctx, f.casey, extra, loan, nil))
		f.wantPays(loan, pays...)
		// Also after more was linked.
		f.check(f.svc.Unlink(f.ctx, f.casey, extra))
		f.pay(loan, "2026-10-16", 10000)
		f.check(f.svc.LinkPayment(f.ctx, f.casey, extra, loan, nil))
		f.wantPays(loan, append(pays, "2026-10-16 for 2026-10-15")...)
		f.wantEntries(bill, "2026-10-15 185000/- Jordan", "2026-11-15 185000/- Jordan", "2026-12-15 185000/- Jordan")
		// A due date that is open to it takes it.
		f.check(f.svc.Unlink(f.ctx, f.casey, extra))
		f.exec(`update transactions set posted_on = '2026-11-02' where id = $1`, extra)
		f.check(f.svc.LinkPayment(f.ctx, f.casey, extra, loan, nil))
		f.wantPays(loan, "2026-10-14 for 2026-10-15", "2026-10-16 for 2026-10-15", "2026-11-02 for 2026-11-15")
	})
	t.Run("one of two parts", func(t *testing.T) {
		f, loan, _, casey := setup(t)
		first := f.pay(loan, "2026-10-14", 100000)
		f.pay(loan, "2026-10-16", 85000)
		extra, err := casey("2026-10-05", 10000)
		f.check(err)
		f.check(f.svc.Unlink(f.ctx, f.jordan, first))
		f.check(f.svc.Unlink(f.ctx, f.casey, extra))
		f.check(f.svc.LinkPayment(f.ctx, f.casey, extra, loan, nil))
		f.wantPays(loan, "2026-10-05 for none", "2026-10-16 for 2026-10-15")
	})
	t.Run("one person's payments go by date when the other's last one goes", func(t *testing.T) {
		f, loan, bill, casey := setup(t)
		october := f.pay(loan, "2026-10-14", mortgagePayment)
		part, err := casey("2026-11-05", 10000)
		f.check(err)
		before := []string{"2026-10-14 for 2026-10-15", "2026-11-05 for 2026-11-15"}
		f.wantPays(loan, before...)
		f.check(f.svc.Unlink(f.ctx, f.jordan, october))
		f.wantPays(loan, "2026-11-05 for 2026-10-15")
		f.check(f.svc.Unlink(f.ctx, f.casey, part))
		f.check(f.svc.LinkPayment(f.ctx, f.casey, part, loan, nil))
		f.wantPays(loan, "2026-11-05 for 2026-10-15")
		f.wantEntries(bill, "2026-10-15 185000/- Casey", "2026-11-15 185000/- Jordan", "2026-12-15 185000/- Jordan")
	})
	t.Run("and come back when it is linked again", func(t *testing.T) {
		f, loan, _, casey := setup(t)
		october := f.pay(loan, "2026-10-14", mortgagePayment)
		_, err := casey("2026-11-05", 10000)
		f.check(err)
		f.check(f.svc.Unlink(f.ctx, f.jordan, october))
		f.check(f.svc.LinkPayment(f.ctx, f.jordan, october, loan, nil))
		f.wantPays(loan, "2026-10-14 for 2026-10-15", "2026-11-05 for 2026-11-15")
	})
	t.Run("an unlink lets a left-over payment in by date", func(t *testing.T) {
		f, loan, _, casey := setup(t)
		first, err := casey("2026-10-06", 100000)
		f.check(err)
		_, err = casey("2026-11-05", 85000)
		f.check(err)
		_, err = casey("2026-11-06", mortgagePayment)
		f.check(err)
		_, err = casey("2026-12-05", mortgagePayment)
		f.check(err)
		f.pay(loan, "2026-10-05", mortgagePayment)
		before := []string{"2026-10-05 for none", "2026-10-06 for 2026-10-15", "2026-11-05 for 2026-10-15", "2026-11-06 for 2026-11-15", "2026-12-05 for 2026-12-15"}
		f.wantPays(loan, before...)
		f.check(f.svc.Unlink(f.ctx, f.casey, first))
		f.wantPays(loan, "2026-10-05 for 2026-10-15", "2026-11-05 for 2026-11-15", "2026-11-06 for 2026-11-15", "2026-12-05 for 2026-12-15")
		f.check(f.svc.LinkPayment(f.ctx, f.casey, first, loan, nil))
		f.wantPays(loan, before...)
	})
	// moved has Jordan's $850, which counts for nobody, and his $100 on November, beside
	// Casey's October. Without hers, both of his pay October.
	moved := func(t *testing.T) (f *linkFixture, loan int64, hers, small int64, before []string) {
		f, loan, _, casey := setup(t)
		hers, err := casey("2026-10-14", mortgagePayment)
		f.check(err)
		f.pay(loan, "2026-10-05", 85000)
		small = f.pay(loan, "2026-12-05", 10000)
		before = []string{"2026-10-05 for none", "2026-10-14 for 2026-10-15", "2026-12-05 for 2026-11-15"}
		f.wantPays(loan, before...)
		f.check(f.svc.Unlink(f.ctx, f.casey, hers))
		f.wantPays(loan, "2026-10-05 for 2026-10-15", "2026-12-05 for 2026-10-15")
		return f, loan, hers, small, before
	}
	t.Run("a payment that moved gives the month back, also in a new month", func(t *testing.T) {
		f, loan, hers, _, before := moved(t)
		f.moveTo("2027-01-02")
		f.check(f.svc.LinkPayment(f.ctx, f.casey, hers, loan, nil))
		f.wantPays(loan, before...)
	})
	t.Run("and after its owner linked one more", func(t *testing.T) {
		f, loan, hers, _, before := moved(t)
		f.moveTo("2027-01-02")
		f.pay(loan, "2026-12-10", 20000)
		f.wantPays(loan, "2026-10-05 for 2026-10-15", "2026-12-05 for 2026-10-15", "2026-12-10 for 2026-10-15")
		f.check(f.svc.LinkPayment(f.ctx, f.casey, hers, loan, nil))
		f.wantPays(loan, append(before, "2026-12-10 for 2026-11-15")...)
	})
	t.Run("and after its owner linked it again", func(t *testing.T) {
		for _, month := range []string{"", "2027-01-02"} {
			f, loan, hers, small, before := moved(t)
			f.check(f.svc.Unlink(f.ctx, f.jordan, small))
			if month != "" {
				f.moveTo(month)
			}
			f.check(f.svc.LinkPayment(f.ctx, f.jordan, small, loan, nil))
			f.wantPays(loan, "2026-10-05 for 2026-10-15", "2026-12-05 for 2026-10-15")
			f.check(f.svc.LinkPayment(f.ctx, f.casey, hers, loan, nil))
			f.wantPays(loan, before...)
		}
	})
	t.Run("a payment linked since that finds no other month keeps it", func(t *testing.T) {
		f, loan, hers, _, _ := moved(t)
		f.moveTo("2027-01-02")
		f.pay(loan, "2026-10-20", 20000)
		f.check(f.svc.LinkPayment(f.ctx, f.casey, hers, loan, nil))
		f.wantPays(loan, "2026-10-05 for 2026-10-15", "2026-10-14 for none", "2026-10-20 for 2026-10-15", "2026-12-05 for 2026-10-15")
	})
	t.Run("two unlinks undone in either order", func(t *testing.T) {
		for _, first := range []int{0, 1} {
			f, loan, bill, casey := setup(t)
			hers, err := casey("2026-10-14", mortgagePayment)
			f.check(err)
			f.pay(loan, "2026-10-05", 85000)
			his := f.pay(loan, "2026-11-14", mortgagePayment)
			before := []string{"2026-10-05 for none", "2026-10-14 for 2026-10-15", "2026-11-14 for 2026-11-15"}
			f.wantPays(loan, before...)
			f.check(f.svc.Unlink(f.ctx, f.casey, hers))
			f.check(f.svc.Unlink(f.ctx, f.jordan, his))
			f.wantPays(loan, "2026-10-05 for 2026-10-15")
			again := []func() error{
				func() error { return f.svc.LinkPayment(f.ctx, f.casey, hers, loan, nil) },
				func() error { return f.svc.LinkPayment(f.ctx, f.jordan, his, loan, nil) },
			}
			f.check(again[first]())
			f.check(again[1-first]())
			f.wantPays(loan, before...)
			f.wantEntries(bill, "2026-10-15 185000/185000 Casey", "2026-11-15 185000/185000 Jordan", "2026-12-15 185000/- Jordan")
		}
	})
	t.Run("a left-over payment that its owner linked again keeps the month", func(t *testing.T) {
		f, loan, _, casey := setup(t)
		hers, err := casey("2026-10-14", mortgagePayment)
		f.check(err)
		his := f.pay(loan, "2026-10-05", 85000)
		f.wantPays(loan, "2026-10-05 for none", "2026-10-14 for 2026-10-15")
		f.check(f.svc.Unlink(f.ctx, f.casey, hers))
		f.wantPays(loan, "2026-10-05 for 2026-10-15")
		// Jordan links his own payment again: it is on October by his link now.
		f.check(f.svc.Unlink(f.ctx, f.jordan, his))
		f.check(f.svc.LinkPayment(f.ctx, f.jordan, his, loan, nil))
		f.rename(loan, "Cabin loan")
		f.check(f.svc.LinkPayment(f.ctx, f.casey, hers, loan, nil))
		f.wantPays(loan, "2026-10-05 for 2026-10-15", "2026-10-14 for none")
	})
	t.Run("a due date keeps the loan's new name when its payment is linked again", func(t *testing.T) {
		f, loan, bill, _ := setup(t)
		f.pay(loan, "2026-10-14", mortgagePayment)
		november := f.pay(loan, "2026-11-14", mortgagePayment)
		f.check(f.svc.Unlink(f.ctx, f.jordan, november))
		f.rename(loan, "Cabin loan")
		f.check(f.svc.LinkPayment(f.ctx, f.jordan, november, loan, nil))
		// October was paid under the old name, and keeps it.
		var got string
		f.check(f.db.QueryRow(f.ctx, `select string_agg(coalesce(name, '-'), ', ' order by scheduled_on) from bill_dues where bill_id = $1`, bill).Scan(&got))
		if want := "Mortgage, Cabin loan, -"; got != want {
			t.Fatalf("names = %q, want %q", got, want)
		}
	})
	t.Run("a payment linked to another loan by mistake gets its month back", func(t *testing.T) {
		f, loan, _, casey := setup(t)
		twin := f.manualOf(f.jordan, accounts.KindLoan, "Cabin", -25000000, "2026-11-20")
		f.exec(`update accounts set created_at = '2026-09-20T00:00:00Z' where id = $1`, twin)
		f.check(f.svc.SetDetails(f.ctx, f.jordan, twin, mortgageTerms))
		f.split(f.jordan, f.billOf(twin), f.halves("2026-10-15"))
		f.share(twin, f.casey, accounts.RightsEdit)
		hers, err := casey("2026-10-14", mortgagePayment)
		f.check(err)
		f.pay(loan, "2026-10-05", 85000)
		before := []string{"2026-10-05 for none", "2026-10-14 for 2026-10-15"}
		f.wantPays(loan, before...)
		f.check(f.svc.Unlink(f.ctx, f.casey, hers))
		f.wantPays(loan, "2026-10-05 for 2026-10-15")
		f.check(f.svc.LinkPayment(f.ctx, f.casey, hers, twin, nil))
		f.wantPays(twin, "2026-10-14 for 2026-10-15")
		f.check(f.svc.Unlink(f.ctx, f.casey, hers))
		f.rename(loan, "Home loan")
		f.check(f.svc.LinkPayment(f.ctx, f.casey, hers, loan, nil))
		f.wantPays(loan, before...)
	})
	t.Run("a payment linked in its place stays", func(t *testing.T) {
		f, loan, _, casey := setup(t)
		wrong := f.pay(loan, "2026-10-14", mortgagePayment)
		f.check(f.svc.Unlink(f.ctx, f.jordan, wrong))
		_, err := casey("2026-10-13", mortgagePayment)
		f.check(err)
		f.check(f.svc.LinkPayment(f.ctx, f.jordan, wrong, loan, nil))
		f.wantPays(loan, "2026-10-13 for 2026-10-15", "2026-10-14 for none")
	})
	t.Run("Paid another way", func(t *testing.T) {
		f, loan, bill, _ := setup(t)
		f.check(f.svc.MarkHandled(f.ctx, f.jordan, loan, day("2026-10-15"), accounts.DueItem{}))
		f.pay(loan, "2026-12-14", mortgagePayment)
		f.pay(loan, "2026-11-14", mortgagePayment)
		f.wantPays(loan, "2026-11-14 for 2026-11-15", "2026-12-14 for 2026-12-15")
		f.wantEntries(bill, "2026-10-15 185000/185000 Jordan", "2026-11-15 185000/185000 Jordan", "2026-12-15 185000/185000 Jordan")
	})
}

// TestSharedTwoPayers: two people link, unlink and link again payments of a split loan
// at random. The bank corrects them, months begin, and months are settled and opened
// again. After every step:
//
//  1. A payment counts for nobody only when no due date is open to it.
//  2. One person pays each due date.
//  3. An unlink or a correction leaves every payment of the other person on a due date.
//     When the other's last payment goes, one person has as many paid in full as before.
//  4. A payment that was linked before is never refused. It takes a due date only from a
//     payment that counted for nobody and got one when it came free.
//  5. A new payment leaves every payment of the other person on a due date.
//  6. Payments that are unlinked and linked again, in any order, give the state before.
//  7. A settled month stays.
//
// MYFI_TEST_TWO_PAYER_RUNS sets how many orders run. The orders that found a fault once
// always run.
func TestSharedTwoPayers(t *testing.T) {
	runs := int64(40)
	if n, err := strconv.ParseInt(os.Getenv("MYFI_TEST_TWO_PAYER_RUNS"), 10, 64); err == nil {
		runs = n
	}
	for seed := range runs {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { sharedTwoPayers(t, seed) })
	}
	for _, seed := range []int64{902, 1075, 1887, 2107} {
		if seed >= runs {
			t.Run(fmt.Sprint(seed), func(t *testing.T) { sharedTwoPayers(t, seed) })
		}
	}
}

func sharedTwoPayers(t *testing.T, seed int64) {
	dates := []string{"2026-10-05", "2026-10-14", "2026-10-20", "2026-11-05", "2026-11-14", "2026-12-05"}
	amounts := []money.Cents{10000, 85000, 100000, mortgagePayment}
	toSettle := []months.Month{{Year: 2026, Month: time.October}, {Year: 2026, Month: time.November}}
	toBegin := []string{"2027-01-02", "2027-02-02"}
	type payment struct {
		tx, from int64
		who      money.PersonID
		linked   bool
		ever     bool // it was linked before
		spare    bool // it counted for nobody, and got its due date when that came free
	}
	r := rand.New(rand.NewSource(seed)) //nolint:gosec // the same orders on every run
	f := newLinkFixture(t)
	loan, bill := f.autumnLoan()
	f.share(loan, f.casey, accounts.RightsEdit)
	joint := f.syncedAccount(f.casey, accounts.KindChecking, "Joint")
	ends := seed%4 == 3 // the loan ends with these payments, so they change what is due
	if ends {
		f.exec(`update confirmed_balances set balance_cents = -450000 where account_id = $1`, loan)
		f.generate()
	}
	var log, kept []string
	fail := func(format string, args ...any) {
		t.Helper()
		t.Fatalf("%s\nlog %s", fmt.Sprintf(format, args...), strings.Join(log, "\n    "))
	}
	text := func(sql string, args ...any) []string {
		t.Helper()
		rows, err := f.db.Query(f.ctx, sql, args...)
		f.check(err)
		out, err := pgx.CollectRows(rows, pgx.RowTo[string])
		f.check(err)
		return out
	}
	inSettled := func() []string {
		return text(`select concat_ws(' ', e.id, e.month, e.expected_cents, e.actual_cents, e.payer_id, e.revision,
				(select string_agg(concat_ws(' ', l.transaction_id, l.counted_cents), ', ' order by l.transaction_id) from payment_links l where l.bill_due_id = e.bill_due_id))
			from split_entries e join settled_months m on m.group_id = e.group_id and m.month = e.month where e.deleted_at is null order by 1`)
	}
	state := func() []string {
		t.Helper()
		out := append(text(`select concat_ws(' ', l.transaction_id, l.snap_posted_on, l.counted_cents, a.owner_id, coalesce(d.scheduled_on::text, 'none'))
			from payment_links l join transactions t on t.id = l.transaction_id join accounts a on a.id = t.account_id
			left join bill_dues d on d.id = l.bill_due_id where l.target_account_id = $1 order by l.transaction_id`, loan), f.entryAmounts(bill)...)
		for fault, sql := range map[string]string{
			// The finance days are the 1st and the 15th: a due date counts payments of its month.
			"a payment counts for nobody with a due date open": `payment_links l join transactions t on t.id = l.transaction_id join accounts a on a.id = t.account_id
				join bill_dues d on d.bill_id = $1 and d.actual_cents is null and l.snap_posted_on >= date_trunc('month', d.scheduled_on)
				where l.bill_due_id is null and not exists (select 1 from payment_links o join transactions ot on ot.id = o.transaction_id
					join accounts oa on oa.id = ot.account_id where o.bill_due_id = d.id and oa.owner_id <> a.owner_id)`,
			"two people pay one due date": `(select l.bill_due_id from payment_links l join transactions t on t.id = l.transaction_id join accounts a on a.id = t.account_id
				join bill_dues d on d.id = l.bill_due_id where d.bill_id = $1 group by 1 having count(distinct a.owner_id) > 1) x`,
			"an entry differs from its due date": `split_entries e join bill_dues d on d.id = e.bill_due_id cross join lateral
				(select coalesce(sum(counted_cents), 0) as paid from payment_links l where l.bill_due_id = d.id) l
				where d.bill_id = $1 and e.deleted_at is null and (e.actual_cents is distinct from d.actual_cents or (l.paid >= d.expected_cents) <> (d.actual_cents is not null))`,
			"an entry has another payer": `split_entries e join bill_dues d on d.id = e.bill_due_id left join payment_links l on l.bill_due_id = d.id
				left join transactions t on t.id = l.transaction_id left join accounts a on a.id = t.account_id
				where d.bill_id = $1 and e.deleted_at is null and e.payer_id <> coalesce(a.owner_id, (select owner_id from bills where id = $1))`,
			"a group shares more than was paid": `split_entries e join bill_dues d on d.id = e.bill_due_id where d.bill_id = $1 and e.deleted_at is null
				and e.actual_cents > (select coalesce(sum(counted_cents), 0) from payment_links l where l.bill_due_id = d.id)`,
		} {
			if n := f.count(sql, bill); n != 0 {
				fail("%s\nstate %q", fault, out)
			}
		}
		if now := inSettled(); !slices.Equal(now, kept) {
			fail("a settled month changed\nwas %q\nnow %q", kept, now)
		}
		return out
	}
	var ps []*payment
	// While payments are unlinked to be linked again, those that counted for nobody
	// before: they do so again in the end.
	var hadNone map[int64]bool
	// dueOf returns the due date of each linked payment that has one.
	dueOf := func() map[int64]string {
		out := map[int64]string{}
		for _, row := range text(`select concat_ws(' ', l.transaction_id, d.scheduled_on) from payment_links l join bill_dues d on d.id = l.bill_due_id
			where l.target_account_id = $1`, loan) {
			var tx int64
			var on string
			_, err := fmt.Sscan(row, &tx, &on)
			f.check(err)
			out[tx] = on
		}
		return out
	}
	// paidBy returns the due dates that the other person than who paid in full.
	paidBy := func(who money.PersonID) []string {
		return text(`select distinct d.scheduled_on::text from bill_dues d join payment_links l on l.bill_due_id = d.id
			join transactions t on t.id = l.transaction_id join accounts a on a.id = t.account_id
			where d.bill_id = $1 and d.actual_cents is not null and a.owner_id <> $2`, bill, int64(who))
	}
	var settled []months.Month
	// try makes a change to the payment p and checks what it did to the other payments.
	// again says that p is linked and was linked before.
	try := func(p *payment, name string, again bool, act func() error) error {
		t.Helper()
		was, paid := dueOf(), paidBy(p.who)
		err := act()
		var conflict *accounts.ConflictError
		if err != nil && !errors.As(err, &conflict) {
			t.Fatal(err)
		}
		log = append(log, fmt.Sprintf("%s %d: %v => %q", name, p.tx, err, state()))
		now := dueOf()
		// A payment on a settled due date stays there, and is not given out with the others.
		alone := f.count(`payment_links l join transactions t on t.id = l.transaction_id join accounts a on a.id = t.account_id
			where l.target_account_id = $1 and a.owner_id = $2 and not exists (select 1 from split_entries e
				join settled_months m on m.group_id = e.group_id and m.month = e.month where e.bill_due_id = l.bill_due_id)`,
			loan, int64(p.who)) == 0
		for _, q := range ps {
			switch {
			case q == p:
			case was[q.tx] == "" && now[q.tx] != "":
				q.spare = true
			case now[q.tx] == "":
				lost := was[q.tx] != "" && q.who != p.who && !alone && (!again || !q.spare && !hadNone[q.tx])
				if q.spare = false; lost {
					fail("payment %d lost its due date", q.tx)
				}
			}
		}
		if strings.HasPrefix(name, "link") {
			p.spare = false // it has its due date by a person's link now
		}
		// One person's payments start over by date: they can move to an older due date,
		// and one can be more than is due.
		if got := paidBy(p.who); alone && len(got) < len(paid) {
			fail("paid in full: %q, before %q", got, paid)
		}
		return err
	}
	link := func(p *payment) {
		t.Helper()
		again := p.ever
		err := try(p, "link", again, func() error { return f.svc.LinkPayment(f.ctx, p.who, p.tx, loan, nil) })
		if p.linked = err == nil; again && err != nil {
			fail("payment %d is refused when it is linked again: %v", p.tx, err)
		}
		p.ever = p.ever || p.linked
	}
	unlink := func(p *payment) {
		t.Helper()
		p.linked = try(p, "unlink", false, func() error { return f.svc.Unlink(f.ctx, p.who, p.tx) }) != nil
	}
	// trip unlinks up to n payments and links them again, each in any order.
	trip := func(n int) {
		t.Helper()
		before, due := state(), dueOf()
		hadNone = map[int64]bool{}
		for _, p := range ps {
			hadNone[p.tx] = p.linked && due[p.tx] == ""
		}
		spare := map[*payment]bool{}
		for _, p := range ps {
			spare[p] = p.spare
		}
		defer func() {
			hadNone = nil
			for _, p := range ps {
				p.spare = spare[p]
			}
		}()
		var off []*payment
		for _, i := range r.Perm(len(ps)) {
			if p := ps[i]; p.linked && len(off) < n {
				if unlink(p); !p.linked { // else its month is settled
					off = append(off, p)
				}
			}
		}
		r.Shuffle(len(off), func(i, j int) { off[i], off[j] = off[j], off[i] })
		for _, p := range off {
			link(p)
		}
		if after := state(); !slices.Equal(after, before) {
			fail("%d payments linked again\nbefore %q\nafter %q", len(off), before, after)
		}
	}
	follow := func(from int64) error {
		return f.svc.FollowPayments(f.ctx, f.scalar(`select connection_id from accounts where id = $1`, from))
	}
	for range 16 {
		n := r.Intn(15)
		if n < 5 || len(ps) == 0 {
			p := &payment{who: f.jordan, from: f.everyday}
			if r.Intn(2) == 0 {
				p.who, p.from = f.casey, joint
			}
			on, amount := dates[r.Intn(len(dates))], amounts[r.Intn(len(amounts))]
			p.tx = f.tx(p.from, on, -amount, "HOME LENDER")
			log = append(log, fmt.Sprintf("%d is %d of %s by %d", p.tx, amount, on, p.who))
			ps = append(ps, p)
			link(p)
			continue
		}
		p := ps[r.Intn(len(ps))]
		switch {
		case n < 8 && p.linked:
			unlink(p)
		case n < 8:
			link(p)
		case n < 10 && p.linked:
			amount := amounts[r.Intn(len(amounts))]
			f.exec(`update transactions set amount_cents = $2 where id = $1`, p.tx, -int64(amount))
			if err := try(p, fmt.Sprint("correct to ", amount), false, func() error { return follow(p.from) }); err != nil {
				t.Fatal(err)
			}
		case n == 10 && len(settled) < len(toSettle):
			m := toSettle[len(settled)]
			if _, err := f.sp.SettleMonth(f.ctx, f.jordan, f.group, m, f.month(m.Year, m.Month).Version); err == nil {
				settled = append(settled, m)
				log = append(log, fmt.Sprint("settle ", m))
			}
			kept = inSettled()
		case n == 11 && len(settled) > 0:
			m := settled[len(settled)-1]
			settled = settled[:len(settled)-1]
			_, err := f.sp.ReopenMonth(f.ctx, f.jordan, f.group, m)
			f.check(err)
			log = append(log, fmt.Sprint("open ", m))
			kept = inSettled()
		case n == 12 && len(toBegin) > 0:
			f.moveTo(toBegin[0])
			log = append(log, "today is "+toBegin[0])
			toBegin = toBegin[1:]
		case n > 12:
			trip(1 + r.Intn(4))
		}
	}
	for range 3 {
		trip(1 + r.Intn(len(ps)))
	}
}

// TestSharedPaidMonthKeepsItsPayment: the finance days that decide change after a
// month was paid. Its payment is now dated before the month's first day, and still
// pays it when another payment is linked or unlinked.
func TestSharedPaidMonthKeepsItsPayment(t *testing.T) {
	const oct, nov, dec = "2026-10-15 185000/185000 Jordan", "2026-11-15 185000/185000 Jordan", "2026-12-15 185000/185000 Jordan"
	settles := func(f *linkFixture, october, november, december money.Cents) {
		f.t.Helper()
		f.wantNet(2026, 10, october, -october)
		f.wantNet(2026, 11, november, -november)
		f.wantNet(2026, 12, december, -december)
	}
	t.Run("two months paid", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, bill := f.autumnLoan()
		f.pay(loan, "2026-10-03", mortgagePayment)
		f.pay(loan, "2026-11-03", mortgagePayment)
		f.days(f.jordan, 5, 20)
		f.pay(loan, "2026-12-10", mortgagePayment)
		f.wantPays(loan, "2026-10-03 for 2026-10-15", "2026-11-03 for 2026-11-15", "2026-12-10 for 2026-12-15")
		f.wantEntries(bill, oct, nov, dec)
		settles(f, 92500, 92500, 92500)
	})
	t.Run("unlinked and linked again", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, bill := f.autumnLoan()
		october := f.pay(loan, "2026-10-03", mortgagePayment)
		f.pay(loan, "2026-11-03", mortgagePayment)
		f.days(f.jordan, 5, 20)
		f.check(f.svc.Unlink(f.ctx, f.jordan, october))
		f.check(f.svc.LinkPayment(f.ctx, f.jordan, october, loan, nil))
		f.wantPays(loan, "2026-10-03 for 2026-10-15", "2026-11-03 for 2026-11-15")
		f.wantEntries(bill, oct, nov, "2026-12-15 185000/- Jordan")
	})
	t.Run("a second finance day, October settled", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, bill := f.autumnLoan()
		f.days(f.jordan, 1)
		f.pay(loan, "2026-10-05", mortgagePayment)
		f.settleMonth(2026, time.October)
		f.pay(loan, "2026-11-05", mortgagePayment)
		f.days(f.jordan, 1, 10)
		f.pay(loan, "2026-12-10", mortgagePayment)
		f.wantPays(loan, "2026-10-05 for 2026-10-15", "2026-11-05 for 2026-11-15", "2026-12-10 for 2026-12-15")
		f.wantEntries(bill, oct, nov, dec)
		settles(f, 92500, 92500, 92500)
	})
	t.Run("an extra payment", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, bill := f.splitHomeLoan()
		f.pay(loan, "2026-12-03", mortgagePayment)
		f.days(f.jordan, 5, 20)
		f.pay(loan, "2026-12-10", 10000)
		f.wantPays(loan, "2026-12-03 for 2026-12-15", "2026-12-10 for none")
		f.wantEntries(bill, dec)
		settles(f, 0, 0, 92500)
	})
	t.Run("another payer", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, bill := f.autumnLoan()
		f.days(f.casey, 5, 20)
		f.pay(loan, "2026-10-03", mortgagePayment)
		f.pay(loan, "2026-11-03", mortgagePayment)
		in := f.halves("2026-10-15")
		in.Payer = f.casey
		f.split(f.jordan, bill, in)
		f.pay(loan, "2026-12-10", mortgagePayment)
		f.wantPays(loan, "2026-10-03 for 2026-10-15", "2026-11-03 for 2026-11-15", "2026-12-10 for 2026-12-15")
		f.wantEntries(bill, oct, nov, dec)
		settles(f, 92500, 92500, 92500)
	})
	t.Run("an unlink", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, bill := f.autumnLoan()
		f.pay(loan, "2026-10-03", mortgagePayment)
		f.pay(loan, "2026-11-03", mortgagePayment)
		last := f.pay(loan, "2026-12-03", mortgagePayment)
		f.days(f.jordan, 5, 20)
		f.check(f.svc.Unlink(f.ctx, f.jordan, last))
		f.wantPays(loan, "2026-10-03 for 2026-10-15", "2026-11-03 for 2026-11-15")
		f.wantEntries(bill, oct, nov, "2026-12-15 185000/- Jordan")
		settles(f, 92500, 92500, 0)
	})
}
