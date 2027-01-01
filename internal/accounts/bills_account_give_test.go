package accounts_test

import (
	"errors"
	"fmt"
	"maps"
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
	t.Parallel()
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
				t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	// removeHers removes the account that Casey pays from.
	removeHers := func(f *linkFixture) {
		f.t.Helper()
		f.check(f.svc.RemoveAccount(f.ctx, f.casey, f.scalar(`select id from accounts where owner_id = $1`, f.casey)))
	}
	t.Run("a payment that moves after its account is removed", func(t *testing.T) {
		f, loan, bill, casey := setup(t)
		october := f.pay(loan, "2026-10-14", mortgagePayment)
		f.must(casey("2026-11-14", mortgagePayment))
		paid := []string{"2026-10-15 185000/185000 Jordan", "2026-11-15 185000/185000 Casey", "2026-12-15 185000/- Jordan"}
		f.wantEntries(bill, paid...)
		removeHers(f)
		f.wantEntries(bill, paid...)
		f.check(f.svc.Unlink(f.ctx, f.jordan, october))
		f.wantEntries(bill, "2026-10-15 185000/185000 Casey", "2026-11-15 185000/- Jordan", "2026-12-15 185000/- Jordan")
		f.wantNet(2026, 10, -92500, 92500)
		f.check(f.svc.LinkPayment(f.ctx, f.jordan, october, loan, nil))
		f.wantEntries(bill, paid...)
	})
	t.Run("a part payment from a removed account", func(t *testing.T) {
		f, loan, bill, casey := setup(t)
		f.must(casey("2026-10-13", 100000))
		removeHers(f)
		tx := f.tx(f.everyday, "2026-10-14", -85000, "HOME LENDER")
		if r := conflictReason(f.svc.LinkPayment(f.ctx, f.jordan, tx, loan, nil)); r != splits.ReasonOneOwner {
			t.Fatalf("reason = %q", r)
		}
		f.wantEntries(bill, "2026-10-15 185000/- Casey", "2026-11-15 185000/- Jordan", "2026-12-15 185000/- Jordan")
	})
	t.Run("a payment whose payer nobody knows", func(t *testing.T) {
		f, loan, bill, casey := setup(t)
		october := f.pay(loan, "2026-10-14", mortgagePayment)
		f.must(casey("2026-11-14", 100000))
		removeHers(f)
		f.exec(`update payment_links set payer_id = null where transaction_id is null`)
		// It stays where it is, and nobody adds to it.
		f.check(f.svc.Unlink(f.ctx, f.jordan, october))
		f.wantPays(loan, "2026-11-14 for 2026-11-15")
		f.check(f.svc.LinkPayment(f.ctx, f.jordan, october, loan, nil))
		tx := f.tx(f.everyday, "2026-11-16", -85000, "HOME LENDER")
		if r := conflictReason(f.svc.LinkPayment(f.ctx, f.jordan, tx, loan, nil)); r != splits.ReasonOneOwner {
			t.Fatalf("reason = %q", r)
		}
		f.wantEntries(bill, "2026-10-15 185000/185000 Jordan", "2026-11-15 185000/- Casey", "2026-12-15 185000/- Jordan")
	})
	t.Run("a payment that nobody knows the payer of, when the split starts", func(t *testing.T) {
		f := newLinkFixture(t)
		loan := f.homeLoan()
		f.pay(loan, "2026-12-10", mortgagePayment)
		f.exec(`update payment_links set payer_id = null, transaction_id = null`)
		bill := f.billOf(loan)
		f.split(f.jordan, bill, f.halves("2026-12-15"))
		f.wantPays(loan, "2026-12-10 for none")
		f.wantEntries(bill, "2026-12-15 185000/- Jordan")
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
	t.Run("a part payment keeps its month, though a left-over payment could pay it in full", func(t *testing.T) {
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
		// November is paid, so her $850 would count for nobody there.
		f.wantPays(loan, "2026-10-05 for none", "2026-11-05 for 2026-10-15", "2026-11-06 for 2026-11-15", "2026-12-05 for 2026-12-15")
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
	t.Run("but not after its owner linked one more to that month", func(t *testing.T) {
		f, loan, hers, _, _ := moved(t)
		f.moveTo("2027-01-02")
		f.pay(loan, "2026-12-10", 20000)
		f.wantPays(loan, "2026-10-05 for 2026-10-15", "2026-12-05 for 2026-10-15", "2026-12-10 for 2026-10-15")
		f.check(f.svc.LinkPayment(f.ctx, f.casey, hers, loan, nil))
		f.wantPays(loan, "2026-10-05 for 2026-10-15", "2026-10-14 for none", "2026-12-05 for 2026-10-15", "2026-12-10 for 2026-10-15")
	})
	t.Run("and after its owner linked it again, while nothing else changed", func(t *testing.T) {
		f, loan, hers, small, before := moved(t)
		f.check(f.svc.Unlink(f.ctx, f.jordan, small))
		f.check(f.svc.LinkPayment(f.ctx, f.jordan, small, loan, nil))
		f.wantPays(loan, "2026-10-05 for 2026-10-15", "2026-12-05 for 2026-10-15")
		f.check(f.svc.LinkPayment(f.ctx, f.casey, hers, loan, nil))
		f.wantPays(loan, before...)
	})
	t.Run("but not after its owner linked it again in a new month", func(t *testing.T) {
		f, loan, hers, small, _ := moved(t)
		f.check(f.svc.Unlink(f.ctx, f.jordan, small))
		f.moveTo("2027-01-02")
		f.check(f.svc.LinkPayment(f.ctx, f.jordan, small, loan, nil))
		f.wantPays(loan, "2026-10-05 for 2026-10-15", "2026-12-05 for 2026-10-15")
		// His $100 has October by his link now.
		f.check(f.svc.LinkPayment(f.ctx, f.casey, hers, loan, nil))
		f.wantPays(loan, "2026-10-05 for 2026-10-15", "2026-10-14 for none", "2026-12-05 for 2026-10-15")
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
	t.Run("a new payment linked on the way ends what the payments paid before", func(t *testing.T) {
		f, loan, _, casey := setup(t)
		hers, err := casey("2026-10-14", mortgagePayment)
		f.check(err)
		his := f.pay(loan, "2026-10-05", 85000)
		f.check(f.svc.Unlink(f.ctx, f.casey, hers))
		f.check(f.svc.Unlink(f.ctx, f.jordan, his))
		extra := f.pay(loan, "2026-10-16", 10000)
		f.check(f.svc.Unlink(f.ctx, f.jordan, extra))
		// The same two payments as at the start are linked again, but more happened than
		// their unlinks: his $850 has October by his link now.
		f.check(f.svc.LinkPayment(f.ctx, f.jordan, his, loan, nil))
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
	t.Run("a payment linked again takes no month that the other person linked a payment to", func(t *testing.T) {
		f, loan, bill, casey := setup(t)
		small, err := casey("2026-11-05", 10000)
		f.check(err)
		f.wantPays(loan, "2026-11-05 for 2026-10-15")
		f.check(f.svc.Unlink(f.ctx, f.casey, small))
		f.pay(loan, "2026-11-05", mortgagePayment)
		f.pay(loan, "2026-11-14", 85000)
		his := []string{"2026-11-05 for 2026-10-15", "2026-11-14 for 2026-11-15"}
		f.wantPays(loan, his...)
		f.check(f.svc.LinkPayment(f.ctx, f.casey, small, loan, nil))
		f.wantPays(loan, append([]string{"2026-11-05 for none"}, his...)...)
		f.wantEntries(bill, "2026-10-15 185000/185000 Jordan", "2026-11-15 185000/- Jordan", "2026-12-15 185000/- Jordan")
	})
	t.Run("a payment linked again takes no credit from the other person", func(t *testing.T) {
		f, loan, bill, casey := setup(t)
		hers, err := casey("2026-10-14", mortgagePayment)
		f.check(err)
		f.pay(loan, "2026-12-02", mortgagePayment)
		f.check(f.svc.Unlink(f.ctx, f.casey, hers))
		// His payment moved to October. Her next one pays November, and his next December.
		_, err = casey("2026-12-03", mortgagePayment)
		f.check(err)
		f.pay(loan, "2026-12-05", mortgagePayment)
		paid := []string{"2026-12-02 for 2026-10-15", "2026-12-03 for 2026-11-15", "2026-12-05 for 2026-12-15"}
		f.wantPays(loan, paid...)
		// October back for her would send his payment to November, which she pays now.
		f.check(f.svc.LinkPayment(f.ctx, f.casey, hers, loan, nil))
		f.wantPays(loan, append([]string{"2026-10-14 for none"}, paid...)...)
		f.wantEntries(bill, "2026-10-15 185000/185000 Jordan", "2026-11-15 185000/185000 Casey", "2026-12-15 185000/185000 Jordan")
	})
	// Jordan pays October and December, and Casey November. Her payment of the 20th is left
	// over, and gets December free when he unlinks it. Only December linked again takes it
	// back.
	t.Run("nor when a payment of theirs got another month free", func(t *testing.T) {
		for _, day := range []string{"2026-11-20", "2026-12-10"} {
			f, loan, bill, casey := setup(t)
			must := func(tx int64, err error) int64 {
				t.Helper()
				f.check(err)
				return tx
			}
			october := f.pay(loan, "2026-10-14", mortgagePayment)
			must(casey("2026-11-14", mortgagePayment))
			december := f.pay(loan, "2026-12-14", mortgagePayment)
			must(casey("2026-12-20", mortgagePayment))
			f.wantPays(loan, "2026-10-14 for 2026-10-15", "2026-11-14 for 2026-11-15", "2026-12-14 for 2026-12-15", "2026-12-20 for none")
			f.check(f.svc.Unlink(f.ctx, f.jordan, december))
			f.check(f.svc.Unlink(f.ctx, f.jordan, october))
			must(casey(day, mortgagePayment))
			hers := []string{"2026-10-15 185000/185000 Casey", "2026-11-15 185000/185000 Casey", "2026-12-15 185000/185000 Casey"}
			f.wantEntries(bill, hers...)
			f.check(f.svc.LinkPayment(f.ctx, f.jordan, october, loan, nil))
			if got := f.entryAmounts(bill); !slices.Equal(got, hers) {
				t.Fatalf("her third payment of %s: entries = %q", day, got)
			}
		}
	})
	t.Run("a payment that gives way goes to a month that is open", func(t *testing.T) {
		f, loan, bill, casey := setup(t)
		first, err := casey("2026-10-05", 100000)
		f.check(err)
		second, err := casey("2026-10-14", 85000)
		f.check(err)
		his := f.pay(loan, "2026-11-05", 100000)
		f.check(f.svc.Unlink(f.ctx, f.jordan, his))
		f.check(f.svc.Unlink(f.ctx, f.casey, first))
		f.check(f.svc.Unlink(f.ctx, f.casey, second))
		_, err = casey("2026-12-05", mortgagePayment)
		f.check(err)
		f.check(f.svc.LinkPayment(f.ctx, f.casey, first, loan, nil))
		f.check(f.svc.LinkPayment(f.ctx, f.casey, second, loan, nil))
		// Her $1,850 moved to November. October, where it came from, is paid.
		f.wantPays(loan, "2026-10-05 for 2026-10-15", "2026-10-14 for 2026-10-15", "2026-12-05 for 2026-11-15")
		f.check(f.svc.LinkPayment(f.ctx, f.jordan, his, loan, nil))
		f.wantPays(loan, "2026-10-05 for 2026-10-15", "2026-10-14 for 2026-10-15", "2026-11-05 for 2026-11-15", "2026-12-05 for 2026-12-15")
		f.wantEntries(bill, "2026-10-15 185000/185000 Casey", "2026-11-15 185000/- Jordan", "2026-12-15 185000/185000 Casey")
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
	t.Run("paid months stay paid when going by date pays less", func(t *testing.T) {
		for _, then := range []string{"a correction by 1 cent", "a new payment", "an unlink in a new month"} {
			f, loan, bill, casey := setup(t)
			must := func(tx int64, err error) int64 {
				t.Helper()
				f.check(err)
				return tx
			}
			his := f.pay(loan, "2026-12-20", mortgagePayment)
			must(casey("2026-12-14", mortgagePayment))
			part := must(casey("2026-12-14", 100000))
			must(casey("2026-12-05", 85000))
			// Her $1,850 pays October, and her $1,000 and $850 December. By date, the $850
			// would go to October too, and no month would have the $1,000 in full.
			paid := []string{"2026-12-05 for 2026-12-15", "2026-12-14 for 2026-10-15", "2026-12-14 for 2026-12-15"}
			f.wantPays(loan, append(paid, "2026-12-20 for 2026-11-15")...)
			f.check(f.svc.Unlink(f.ctx, f.jordan, his))
			f.wantPays(loan, paid...)
			november := "2026-11-15 185000/- Jordan"
			switch then {
			case "a correction by 1 cent":
				f.exec(`update transactions set amount_cents = -100001 where id = $1`, part)
				f.check(f.svc.FollowPayments(f.ctx, f.scalar(`select a.connection_id from accounts a join transactions t on t.account_id = a.id where t.id = $1`, part)))
			case "a new payment":
				must(casey("2026-12-21", 10000))
				paid, november = append(paid, "2026-12-21 for 2026-11-15"), "2026-11-15 185000/- Casey"
			case "an unlink in a new month":
				extra := must(casey("2026-12-21", 10000))
				f.moveTo("2027-01-02")
				f.check(f.svc.Unlink(f.ctx, f.casey, extra))
			}
			f.wantPays(loan, paid...)
			if got := f.entryAmounts(bill)[:3]; !slices.Equal(got, []string{"2026-10-15 185000/185000 Casey", november, "2026-12-15 185000/185000 Casey"}) {
				t.Fatalf("%s: entries = %q", then, got)
			}
		}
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
// at random. The bank corrects their amounts and dates, months begin, and months are settled and opened
// again. In some orders the loan's payment changes in the middle. A person's credit is what their payments pay of the amounts due: for each due
// date the total of their payments on it, at most its amount. After every step:
//
//  1. A payment counts for nobody only when no due date is open to it.
//  2. One person pays each due date.
//  3. No step lowers the other person's credit, or how many due dates they paid in full.
//  4. Only an unlink or a correction to a lower amount lowers a person's own credit, by
//     no more than the payment paid where it was.
//  5. A new payment that is refused changes nothing. One linked before is never refused.
//  6. Payments that are unlinked and linked again, or linked and unlinked, in any order,
//     give the state before.
//  7. A settled month stays.
//
// The exceptions to 3 and 4, each with its reason:
//
//   - A payment that is linked again takes back the due date it was unlinked from, and
//     other payments go back too. A payment that counted for nobody, and since the unlink
//     got a due date that another payment had right before it, gives way. So after that
//     step the other person has at least what their other payments paid before.
//   - A link or unlink that leaves the payments of an earlier moment, with only unlinks and
//     links since, gives the state of that moment (rule 6). A new payment ends all moments
//     but the one before its link.
//     Nobody has less than at that moment, but a person can have less than one step ago:
//     a payment that counted for nobody at that moment does so again.
//   - A correction to a lower amount waits while its month is settled (rule 7). It counts
//     when the month is opened again, so that step can lower a person's credit by it.
//   - When the loan's payment gets lower, a due date that is not paid yet takes less.
//     That step can lower a person's credit to the new amount. So can a later step that
//     leaves a due date, which was paid with its old amount, not paid in full: it then
//     takes the new amount too.
//   - When the loan ends with these payments, the balance lowers the last amounts due,
//     and they follow the payments. A payment then can go by date from a due date that
//     it paid in full to an older one that it pays in part, for the same credit. The
//     same holds after the loan's payment changed, since the due dates then differ in
//     amount. So these orders check the credit, and not how many due dates are paid in
//     full.
//   - The orders with marks also mark due dates Paid another way and take that back. An
//     undo moves the payments that its preview names, and no others. Followed by the same
//     mark, it leaves every payment, credit and due date as it was. Neither lowers what
//     anyone pays of the due dates that are not marked. A refused mark changes nothing,
//     and one that the account offers is never refused.
//
// MYFI_TEST_TWO_PAYER_RUNS sets how many orders run, each once without and once with
// corrected dates, and once with marks. MYFI_TEST_TWO_PAYER_PART, as "2/8", runs every 8th of them from the
// third on, so several processes can share them. The orders that found a fault once
// always run.
func TestSharedTwoPayers(t *testing.T) {
	t.Parallel()
	runs, part, parts := int64(40), int64(0), int64(1)
	if n, err := strconv.ParseInt(os.Getenv("MYFI_TEST_TWO_PAYER_RUNS"), 10, 64); err == nil {
		runs = n
	}
	if _, err := fmt.Sscanf(os.Getenv("MYFI_TEST_TWO_PAYER_PART"), "%d/%d", &part, &parts); err != nil {
		part, parts = 0, 1
	}
	seeds := []int64{302, 408, 455, 507, 562, 636, 684, 711, 902, 916, 1065, 1075, 1378, 1649, 1887, 2071, 2107, 2516, 2794, 2974, 3918}
	for seed := range runs {
		if !slices.Contains(seeds, seed) {
			seeds = append(seeds, seed)
		}
	}
	for _, seed := range seeds {
		if seed%parts == part {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				sharedTwoPayers(t, seed, false, false)
			})
		}
	}
	dated := []int64{796, 3563}
	for seed := range runs {
		if !slices.Contains(dated, seed) {
			dated = append(dated, seed)
		}
	}
	for _, seed := range dated {
		if seed%parts == part {
			t.Run(fmt.Sprint(seed, " with dates"), func(t *testing.T) {
				t.Parallel()
				sharedTwoPayers(t, seed, true, false)
			})
		}
	}
	marking := []int64{119, 2942, 3049, 3520, 3594, 3668, 3999}
	for seed := range runs {
		if !slices.Contains(marking, seed) {
			marking = append(marking, seed)
		}
	}
	for _, seed := range marking {
		if seed%parts == part {
			t.Run(fmt.Sprint(seed, " with marks"), func(t *testing.T) {
				t.Parallel()
				sharedTwoPayers(t, seed, seed%2 == 1, true)
			})
		}
	}
}

// twoPayerPayment is a payment in an order of TestSharedTwoPayers.
type twoPayerPayment struct {
	tx, from int64
	who      money.PersonID
	linked   bool
	ever     bool            // it was linked before
	got      string          // how it got its due date, if not by a person's link: free or moved
	wasOn    int64           // the due date it was unlinked from, 0 for none
	then     map[int64]int64 // the due date of each payment right before that
	linkedAt int             // the step of its last link
}

// twoPayerLinks is what the payments of the loan pay at one moment.
type twoPayerLinks struct {
	who    map[int64]money.PersonID
	amount map[int64]money.Cents
	due    map[int64]int64       // by payment, 0 for none
	owed   map[int64]money.Cents // the amount of each due date
}

// without leaves out the payments of the due dates dues.
func (l twoPayerLinks) without(dues []string) twoPayerLinks {
	l.due = maps.Clone(l.due)
	maps.DeleteFunc(l.due, func(_, due int64) bool { return slices.Contains(dues, fmt.Sprint(due)) })
	return l
}

// credit returns what the payments of who pay of the amounts due, and how many due
// dates they pay in full. only leaves payments out.
func (l twoPayerLinks) credit(who money.PersonID, only func(tx int64) bool) (credit money.Cents, full int) {
	paid := map[int64]money.Cents{}
	for tx, due := range l.due {
		if due != 0 && l.who[tx] == who && (only == nil || only(tx)) {
			paid[due] += l.amount[tx]
		}
	}
	for due, n := range paid {
		credit += min(n, l.owed[due])
		if n >= l.owed[due] {
			full++
		}
	}
	return credit, full
}

// sharedTwoPayers runs the order of a seed. With redate set, the bank also corrects the
// dates of payments between its steps. With marking set, Jordan also marks due dates Paid
// another way there, and takes that back.
func sharedTwoPayers(t *testing.T, seed int64, redate, marking bool) {
	dates := []string{"2026-10-05", "2026-10-14", "2026-10-20", "2026-11-05", "2026-11-14", "2026-12-05"}
	amounts := []money.Cents{10000, 85000, 100000, mortgagePayment}
	toSettle := []months.Month{{Year: 2026, Month: time.October}, {Year: 2026, Month: time.November}}
	toBegin := []string{"2027-01-02", "2027-02-02"}
	r := rand.New(rand.NewSource(seed))      //nolint:gosec // the same orders on every run
	dater := rand.New(rand.NewSource(seed))  //nolint:gosec // of its own, so the steps are the same without it
	marker := rand.New(rand.NewSource(seed)) //nolint:gosec // like dater
	f := newLinkFixture(t)
	loan, bill := f.autumnLoan()
	f.share(loan, f.casey, accounts.RightsEdit)
	joint := f.syncedAccount(f.casey, accounts.KindChecking, "Joint")
	ends := seed%4 == 3 // the loan ends with these payments, so they change what is due
	if ends {
		f.exec(`update confirmed_balances set balance_cents = -450000 where account_id = $1`, loan)
		f.generate()
	}
	uneven := ends // the due dates do not all have the same amount
	lower := false // the loan's payment got lower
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
			"a payment has another date than its transaction": `payment_links l join transactions t on t.id = l.transaction_id left join bill_dues d on d.id = l.bill_due_id
				where l.snap_posted_on <> t.posted_on and coalesce(d.bill_id, $1) = $1 and not exists (select 1 from split_entries e
					join settled_months m on m.group_id = e.group_id and m.month = e.month where e.bill_due_id = l.bill_due_id and e.deleted_at is null)`,
			// The finance days are the 1st and the 15th: a due date counts payments of its month.
			"a payment counts for nobody with a due date open": `payment_links l join transactions t on t.id = l.transaction_id join accounts a on a.id = t.account_id
				join bill_dues d on d.bill_id = $1 and d.actual_cents is null and l.snap_posted_on >= date_trunc('month', d.scheduled_on)
				where l.bill_due_id is null and not exists (select 1 from payment_links o join transactions ot on ot.id = o.transaction_id
					join accounts oa on oa.id = ot.account_id where o.bill_due_id = d.id and oa.owner_id <> a.owner_id)`,
			"two people pay one due date": `(select l.bill_due_id from payment_links l join transactions t on t.id = l.transaction_id join accounts a on a.id = t.account_id
				join bill_dues d on d.id = l.bill_due_id where d.bill_id = $1 group by 1 having count(distinct a.owner_id) > 1) x`,
			"an entry differs from its due date": `split_entries e join bill_dues d on d.id = e.bill_due_id cross join lateral
				(select coalesce(sum(counted_cents), 0) as paid from payment_links l where l.bill_due_id = d.id) l
				where d.bill_id = $1 and e.deleted_at is null and (e.actual_cents is distinct from d.actual_cents or (l.paid >= d.expected_cents or d.closed_at is not null) <> (d.actual_cents is not null))`,
			"an entry has another payer": `split_entries e join bill_dues d on d.id = e.bill_due_id left join payment_links l on l.bill_due_id = d.id
				left join transactions t on t.id = l.transaction_id left join accounts a on a.id = t.account_id
				where d.bill_id = $1 and e.deleted_at is null and e.payer_id <> coalesce(a.owner_id, (select owner_id from bills where id = $1))`,
			"a group shares more than was paid": `split_entries e join bill_dues d on d.id = e.bill_due_id where d.bill_id = $1 and e.deleted_at is null and d.closed_at is null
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
	links := func() twoPayerLinks {
		t.Helper()
		out := twoPayerLinks{who: map[int64]money.PersonID{}, amount: map[int64]money.Cents{}, due: map[int64]int64{}, owed: map[int64]money.Cents{}}
		rows, err := f.db.Query(f.ctx, `select l.transaction_id, a.owner_id, l.counted_cents, coalesce(l.bill_due_id, 0), coalesce(d.expected_cents, 0)
			from payment_links l join transactions t on t.id = l.transaction_id join accounts a on a.id = t.account_id
			left join bill_dues d on d.id = l.bill_due_id where l.target_account_id = $1`, loan)
		f.check(err)
		defer rows.Close()
		for rows.Next() {
			var tx, due int64
			var who money.PersonID
			var amount, owed money.Cents
			f.check(rows.Scan(&tx, &who, &amount, &due, &owed))
			out.who[tx], out.amount[tx], out.due[tx], out.owed[due] = who, amount, due, owed
		}
		f.check(rows.Err())
		return out
	}
	// A moment is the state before a link or an unlink, by the payments linked then. It holds
	// while nothing happens but unlinks and links of those payments.
	type moment struct {
		state []string
		got   map[int64]string // how each payment had its due date
		at    int              // the step
		may   bool             // a quiet step since left the state as it was: it can hold no longer
	}
	moments := map[string]moment{}
	linkedNow := func(l twoPayerLinks) string {
		return fmt.Sprint(slices.Sorted(maps.Keys(l.due)))
	}
	var ps []*twoPayerPayment
	steps := 0
	other := func(who money.PersonID) money.PersonID {
		if who == f.jordan {
			return f.casey
		}
		return f.jordan
	}
	// noLess fails when who has less credit in now than in was, or fewer due dates paid
	// in full. only leaves payments of was out.
	noLess := func(what string, who money.PersonID, was, now twoPayerLinks, only func(tx int64) bool) {
		t.Helper()
		credit, full := was.credit(who, only)
		got, gotFull := now.credit(who, nil)
		if gotFull < full && !uneven || got < credit {
			fail("%s: person %d has %d on %d due dates paid in full, before %d on %d", what, who, got, gotFull, credit, full)
		}
	}
	// change makes one change to the payment p, and checks what it did to each person's
	// payments. to is its new amount after a correction.
	change := func(p *twoPayerPayment, name string, to money.Cents, act func() error) error {
		t.Helper()
		before, was := state(), links()
		err := act()
		var conflict *accounts.ConflictError
		if err != nil && !errors.As(err, &conflict) {
			t.Fatal(err)
		}
		steps++
		after, now := state(), links()
		for due, owed := range now.owed {
			if _, had := was.owed[due]; had && lower {
				was.owed[due] = min(was.owed[due], owed)
			}
		}
		log = append(log, fmt.Sprintf("%s %d to %d: %v => %q", name, p.tx, to, err, after))
		if err != nil {
			if !slices.Equal(after, before) {
				fail("a refused change left its mark")
			}
			return err
		}
		firm := func(tx int64) bool {
			q := ps[slices.IndexFunc(ps, func(q *twoPayerPayment) bool { return q.tx == tx })]
			due := was.due[tx]
			others := false // another payment had it before the unlink
			for o, had := range p.then {
				others = others || o != tx && had == due
			}
			return q.got != "free" || now.due[tx] == due || !others || p.then[tx] == due
		}
		note := func() {
			for _, q := range ps {
				switch a, b := was.due[q.tx], now.due[q.tx]; {
				case q == p && name == "link", b == 0:
					q.got = ""
				case a == b:
				case a == 0 || q.got == "free":
					q.got = "free"
				default:
					q.got = "moved"
				}
			}
		}
		remember := func() {
			m := moment{state: before, got: map[int64]string{}, at: steps}
			for _, q := range ps {
				if _, linked := was.due[q.tx]; linked {
					m.got[q.tx] = q.got
				}
			}
			moments[linkedNow(was)] = m
		}
		// again reports whether the payments are those of an earlier moment, and checks that
		// the state is too.
		again := func() bool {
			m, ok := moments[linkedNow(now)]
			if !ok {
				return false
			}
			if !slices.Equal(after, m.state) {
				if m.may {
					return false
				}
				fail("the payments are those of step %d again\nthen %q\nnow %q", m.at, m.state, after)
			}
			for _, q := range ps {
				switch q.got = m.got[q.tx]; {
				case name == "unlink" && was.due[q.tx] == 0 && now.due[q.tx] != 0:
					q.got = "free"
				case q.linkedAt > m.at:
					q.got = ""
				}
			}
			return true
		}
		mine := was
		switch name {
		case "unlink":
			remember()
			p.wasOn, p.then = was.due[p.tx], was.due
			mine = twoPayerLinks{who: was.who, amount: was.amount, owed: was.owed, due: maps.Clone(was.due)}
			delete(mine.due, p.tx)
			if again() {
				return nil
			}
		case "correct":
			if now.amount[p.tx] != was.amount[p.tx] {
				clear(moments)
			}
			mine = twoPayerLinks{who: was.who, due: was.due, owed: was.owed, amount: maps.Clone(was.amount)}
			mine.amount[p.tx] = min(to, was.amount[p.tx])
		case "date":
			if !slices.Equal(after, before) {
				clear(moments)
			}
		case "link":
			p.linkedAt = steps
			// A payment that was not unlinked since an earlier moment ends them all.
			if !slices.ContainsFunc(slices.Collect(maps.Values(moments)), func(m moment) bool { _, ok := m.got[p.tx]; return ok }) {
				clear(moments)
			}
			remember()
			if again() {
				return nil
			}
		}
		if name == "link" && p.ever && p.wasOn != 0 {
			noLess(name, other(p.who), was, now, firm)
		} else {
			noLess(name, other(p.who), was, now, nil)
		}
		noLess(name, p.who, mine, now, nil)
		note()
		return nil
	}
	link := func(p *twoPayerPayment) {
		t.Helper()
		err := change(p, "link", 0, func() error { return f.svc.LinkPayment(f.ctx, p.who, p.tx, loan, nil) })
		if p.linked = err == nil; p.ever && err != nil {
			fail("payment %d is refused when it is linked again: %v", p.tx, err)
		}
		p.ever = p.ever || p.linked
	}
	unlink := func(p *twoPayerPayment) {
		t.Helper()
		p.linked = change(p, "unlink", 0, func() error { return f.svc.Unlink(f.ctx, p.who, p.tx) }) != nil
	}
	// closed returns the due dates marked Paid another way. A payment of one counts for
	// nobody.
	closed := func() []string {
		return text(`select id::text from bill_dues where bill_id = $1 and closed_at is not null`, bill)
	}
	// quiet makes a change that is about no payment: a month begins, is settled or is
	// opened again, or the loan's payment changes. It ends the earlier moments when it
	// changes the state, and nobody has less after it. Only the corrections that waited for
	// a settled month count when it is opened again, and a due date takes no more than its
	// new amount.
	// With back set, the change may also bring the payments back to that state.
	var back []string
	quiet := func(name string, act func()) {
		t.Helper()
		was, shut, before := links(), closed(), state()
		for _, row := range text(`select concat_ws(' ', l.transaction_id, -t.amount_cents) from payment_links l join transactions t on t.id = l.transaction_id
			where l.target_account_id = $1 and -t.amount_cents < l.counted_cents`, loan) {
			var tx int64
			var amount money.Cents
			_, err := fmt.Sscan(row, &tx, &amount)
			f.check(err)
			was.amount[tx] = amount
		}
		act()
		steps++
		if slices.Equal(state(), before) {
			for k, m := range moments {
				m.may = true
				moments[k] = m
			}
		} else {
			clear(moments)
		}
		now := links()
		for due, owed := range now.owed {
			if _, had := was.owed[due]; had {
				was.owed[due] = min(was.owed[due], owed)
			}
		}
		log = append(log, fmt.Sprintf("%s => %q", name, state()))
		shutNow := closed()
		for _, who := range []money.PersonID{f.jordan, f.casey} {
			if back == nil || !slices.Equal(state(), back) {
				noLess(name, who, was.without(shut).without(shutNow), now.without(shutNow), nil)
			}
		}
		for _, q := range ps {
			switch a, b := was.due[q.tx], now.due[q.tx]; {
			case b == 0:
				q.got = ""
			case a == b:
			case a == 0 || q.got == "free":
				q.got = "free"
			default:
				q.got = "moved"
			}
		}
	}
	// trip unlinks up to n payments and links them again, each in any order.
	trip := func(n int) {
		t.Helper()
		before := state()
		var off []*twoPayerPayment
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
	// deep is state with all that a later step can read of the due dates and payments. Only
	// what the loan owed at the last look is not in it: each step looks again.
	deep := func() []string {
		t.Helper()
		return slices.Concat(state(), text(`select (to_jsonb(d) - 'owed_cents')::text from bill_dues d where d.bill_id = $1 order by d.id`, bill),
			text(`select to_jsonb(p)::text from payment_dues p join bill_dues d on d.id = p.bill_due_id where d.bill_id = $1 order by p.transaction_id, p.bill_due_id`, bill),
			text(`select concat_ws(' ', e.id, e.month, e.expected_cents, e.actual_cents, e.payer_id, coalesce(e.payer_before_id, e.payer_id)) from split_entries e
				join bill_dues d on d.id = e.bill_due_id where d.bill_id = $1 and e.deleted_at is null order by e.id`, bill))
	}
	marked := map[string]bool{}
	// undone holds, by due date, its last undo: deep before it and after it, with the
	// settled months, and state before it and after it.
	type undoing struct{ deep, deepAfter, state, stateAfter []string }
	undone := map[string]undoing{}
	shutMonths := func() []string {
		return text(`select month::text from settled_months where group_id = $1 order by month`, f.group)
	}
	try := func(act func() error) bool {
		t.Helper()
		before := deep()
		err := act()
		var conflict *accounts.ConflictError
		if err != nil && !errors.As(err, &conflict) {
			t.Fatal(err)
		}
		if err != nil && !slices.Equal(deep(), before) {
			fail("a refused mark or undo changed something: %v", err)
		}
		return err == nil
	}
	mark := func(on string) {
		t.Helper()
		offered := false
		for _, d := range f.dueFor(f.jordan, loan) {
			offered = offered || d.DueOn.Equal(day(on)) && (d.Overdue || d.Movable)
		}
		if u, ok := undone[on]; ok && slices.Equal(slices.Concat(deep(), shutMonths()), u.deepAfter) {
			// Nothing changed since the undo: the mark brings all of it back.
			f.check(f.svc.MarkHandled(f.ctx, f.jordan, loan, day(on), accounts.DueItem{}))
			if after := deep(); !slices.Equal(after, u.deep) {
				fail("%s is marked again\nbefore %q\nafter %q", on, u.deep, after)
			}
			marked[on] = true
			steps++
			clear(moments)
			log = append(log, fmt.Sprintf("mark %s as before => %q", on, state()))
			for _, q := range ps {
				q.got = strings.Join(text(`select p.how from payment_dues p join payment_links l on l.transaction_id = p.transaction_id and l.bill_due_id = p.bill_due_id
					where p.transaction_id = $1 and p.how <> 'linked'`, q.tx), "")
			}
			return
		}
		// A month that is settled in between moves an unpaid entry, and no payment.
		if u, ok := undone[on]; ok && slices.Equal(state(), u.stateAfter) {
			back = u.state
			defer func() { back = nil }()
		}
		quiet("mark "+on, func() {
			ok := try(func() error { return f.svc.MarkHandled(f.ctx, f.jordan, loan, day(on), accounts.DueItem{}) })
			if marked[on] = ok; !ok {
				if log = append(log, "refused"); offered {
					fail("the mark on %s is offered and refused", on)
				}
			}
		})
	}
	// unmark takes a mark back, and with again set marks the due date again.
	unmark := func(on string, again bool) {
		t.Helper()
		before, stateWas, was, shut := deep(), state(), links(), closed()
		var preview []accounts.PaymentMove
		ok := try(func() (err error) {
			preview, err = f.svc.PreviewUnmark(f.ctx, f.jordan, loan, day(on), accounts.DueItem{})
			return err
		})
		if !slices.Equal(deep(), before) {
			fail("the preview of %s changed something", on)
		}
		undo := func() error { return f.svc.UnmarkHandled(f.ctx, f.jordan, loan, day(on), accounts.DueItem{}) }
		check := func() {
			t.Helper()
			moved, now := 0, links()
			for tx, due := range now.due {
				if was.due[tx] != due {
					moved++
				}
			}
			if moved != len(preview) {
				fail("the undo of %s moves %d payments, and its preview has %+v", on, moved, preview)
			}
			for _, who := range []money.PersonID{f.jordan, f.casey} {
				noLess("undo "+on, who, was.without(shut), now.without(closed()), nil)
			}
		}
		if !again {
			quiet("undo "+on, func() {
				if try(undo) != ok {
					fail("the undo of %s is refused, and its preview is not, or the other way round", on)
				}
				if marked[on] = !ok; ok {
					check()
					undone[on] = undoing{deep: before, deepAfter: slices.Concat(deep(), shutMonths()), state: stateWas, stateAfter: state()}
				}
			})
			return
		}
		if !ok {
			return
		}
		f.check(undo())
		check()
		if i := slices.IndexFunc(f.dueFor(f.jordan, loan), func(d accounts.Due) bool { return d.DueOn.Equal(day(on)) && (d.Overdue || d.Movable) }); i < 0 {
			fail("the mark on %s is not offered after its undo", on)
		}
		_, dues := f.readBill(f.jordan, bill)
		if i := slices.IndexFunc(dues, func(d accounts.BillDue) bool { return d.On.Equal(day(on)) }); !dues[i].Can.Handle {
			fail("the bill does not offer the mark on %s after its undo", on)
		}
		log = append(log, fmt.Sprintf("undo %s and mark it again => %q", on, state()))
		f.check(f.svc.MarkHandled(f.ctx, f.jordan, loan, day(on), accounts.DueItem{}))
		if after := deep(); !slices.Equal(after, before) {
			fail("%s is marked again\nbefore %q\nafter %q", on, before, after)
		}
	}
	var settled []months.Month
	for step := range 16 {
		if marking && marker.Intn(3) == 0 {
			past := []string{"2026-10-15", "2026-11-15"}
			if len(toBegin) < 2 {
				past = append(past, "2026-12-15")
			}
			switch on := past[marker.Intn(len(past))]; {
			case !marked[on]:
				mark(on)
			default:
				unmark(on, marker.Intn(3) > 0)
			}
		}
		if uneven = uneven || step == 8 && seed%8 == 5; uneven && step == 8 {
			// The loan's payment changes in the middle: up in one half of these orders, down
			// in the other. The due dates that are not paid yet get the new amount.
			terms := mortgageTerms
			terms.PaymentCents = ptr(mortgagePayment + 15000)
			if lower = seed%16 == 13; lower {
				terms.PaymentCents = ptr(mortgagePayment - 15000)
			}
			quiet(fmt.Sprint("the payment is ", *terms.PaymentCents), func() { f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms)) })
		}
		if redate && len(ps) > 0 && dater.Intn(3) == 0 {
			if p := ps[dater.Intn(len(ps))]; p.linked {
				on := dates[dater.Intn(len(dates))]
				log = append(log, fmt.Sprintf("%d is of %s now", p.tx, on))
				if err := change(p, "date", 0, func() error {
					f.exec(`update transactions set posted_on = $2 where id = $1`, p.tx, on)
					return follow(p.from)
				}); err != nil {
					t.Fatal(err)
				}
			}
		}
		n := r.Intn(15)
		if n < 5 || len(ps) == 0 {
			p := &twoPayerPayment{who: f.jordan, from: f.everyday}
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
			if err := change(p, "correct", amount, func() error { return follow(p.from) }); err != nil {
				t.Fatal(err)
			}
		case n == 10 && len(settled) < len(toSettle):
			m := toSettle[len(settled)]
			quiet(fmt.Sprint("settle ", m), func() {
				if _, err := f.sp.SettleMonth(f.ctx, f.jordan, f.group, m, f.month(m.Year, m.Month).Version); err == nil {
					settled = append(settled, m)
				}
				kept = inSettled()
			})
		case n == 11 && len(settled) > 0:
			m := settled[len(settled)-1]
			settled = settled[:len(settled)-1]
			quiet(fmt.Sprint("open ", m), func() {
				_, err := f.sp.ReopenMonth(f.ctx, f.jordan, f.group, m)
				f.check(err)
				kept = inSettled()
			})
		case n == 12 && len(toBegin) > 0:
			quiet("today is "+toBegin[0], func() { f.moveTo(toBegin[0]) })
			toBegin = toBegin[1:]
		case n > 12:
			trip(1 + r.Intn(4))
		}
	}
	for range 3 {
		trip(1 + r.Intn(len(ps)))
	}
}

// TestLinkFreesAPaymentForTheSplit: an older payment that is linked later pays the due date
// nobody shares. The newer one that paid it then pays the first shared one.
func TestLinkFreesAPaymentForTheSplit(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan := f.oldLoan(map[string]money.Cents{"2026-09-10": mortgagePayment})
	f.pay(loan, "2026-11-14", mortgagePayment)
	bill := f.billOf(loan)
	f.split(f.jordan, bill, f.halves("2026-11-15"))
	f.wantDue(f.jordan, loan, "2026-09-15 185000/185000 covered", "2026-10-15 185000/185000 covered", "2026-11-15 0/185000 overdue", "2026-12-15 0/185000")
	tx := f.pay(loan, "2026-10-14", mortgagePayment)
	f.wantDue(f.jordan, loan, "2026-09-15 185000/185000 covered", "2026-10-15 185000/185000 covered", "2026-11-15 185000/185000 covered", "2026-12-15 0/185000")
	f.wantEntries(bill, "2026-11-15 185000/185000 Jordan", "2026-12-15 185000/- Jordan")
	f.check(f.svc.Unlink(f.ctx, f.jordan, tx))
	f.wantEntries(bill, "2026-11-15 185000/- Jordan", "2026-12-15 185000/- Jordan")
	// It leaves a small part of October to the newer one, which pays more of November.
	f.pay(loan, "2026-10-14", mortgagePayment-5000)
	f.wantDue(f.jordan, loan, "2026-09-15 185000/185000 covered", "2026-10-15 180000/185000 overdue", "2026-11-15 185000/185000 covered", "2026-12-15 0/185000")
}

// TestCorrectedPaymentStaysWithItsDueDate: a payment that pays an unshared due date in full
// stays there when the bank makes it $1 more, though a shared one would take that too.
func TestCorrectedPaymentStaysWithItsDueDate(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan := f.oldLoan(map[string]money.Cents{"2026-09-10": mortgagePayment, "2026-10-10": mortgagePayment})
	terms := mortgageTerms
	terms.PaymentCents = cents(190000)
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
	tx := f.pay(loan, "2026-12-09", mortgagePayment)
	f.split(f.jordan, f.billOf(loan), f.halves("2026-12-15"))
	want := []string{"2026-09-15 185000/185000 covered", "2026-10-15 185000/185000 covered", "2026-11-15 185000/185000 covered", "2026-12-15 0/190000"}
	f.wantDue(f.jordan, loan, want...)
	for _, amount := range []money.Cents{mortgagePayment + 100, mortgagePayment} {
		f.followBank(tx, amount)
		f.wantDue(f.jordan, loan, want...)
	}
}

// TestSplitStartIsFinal: a split starts with the payments where any later change leaves them.
// The one of November 2 fits September, which nobody shares, a little better than October.
func TestSplitStartIsFinal(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan := f.oldLoan(map[string]money.Cents{"2026-09-16": 99900, "2026-10-27": 100000, "2026-11-02": mortgagePayment, "2026-11-27": mortgagePayment})
	bill := f.billOf(loan)
	f.split(f.jordan, bill, f.halves("2026-10-15"))
	want := []string{"2026-10-15 185000/185000 Jordan", "2026-11-15 185000/185000 Jordan", "2026-12-15 185000/- Jordan"}
	f.wantEntries(bill, want...)
	terms := mortgageTerms
	terms.PaymentCents = cents(200000)
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, mortgageTerms))
	f.wantEntries(bill, want...)
}

// TestSharedPaidMonthKeepsItsPayment: the finance days that decide change after a
// month was paid. Its payment is now dated before the month's first day, and still
// pays it when another payment is linked or unlinked.
func TestSharedPaidMonthKeepsItsPayment(t *testing.T) {
	t.Parallel()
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

// TestSplitNearlyPaidLoan: a split of a loan that is nearly paid off, from an earlier due
// date on, takes the payments of all its due dates. What the loan owes today is less than
// these came to.
func TestSplitNearlyPaidLoan(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2026-12-10")
	f.days(f.jordan, 1, 15)
	loan := f.syncedAccount(f.jordan, accounts.KindLoan, "Mortgage")
	f.exec(`update accounts set created_at = '2026-09-20T00:00:00Z' where id = $1`, loan)
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, mortgageTerms))
	f.balance(loan, "2026-09-25", -470000)
	f.pay(loan, "2026-10-14", mortgagePayment)
	f.balance(loan, "2026-10-16", -285000)
	f.pay(loan, "2026-11-13", mortgagePayment)
	f.balance(loan, "2026-11-15", -100000)
	bill := f.billOf(loan)
	f.split(f.jordan, bill, f.halves("2026-10-15"))
	f.wantPays(loan, "2026-10-14 for 2026-10-15", "2026-11-13 for 2026-11-15")
	f.wantEntries(bill, "2026-10-15 185000/185000 Jordan", "2026-11-15 185000/185000 Jordan", "2026-12-15 100000/- Jordan")
}

// TestSplitByPayersDays: the payer's finance days say whether a due date of a split has an
// amount. Nobody sees one that these days leave at $0.
func TestSplitByPayersDays(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2026-12-10")
	f.days(f.jordan, 1, 15)
	f.days(f.casey, 10, 25)
	loan := f.syncedAccount(f.jordan, accounts.KindLoan, "Credit line")
	f.share(loan, f.casey, accounts.RightsView)
	f.exec(`update accounts set created_at = '2026-09-20T00:00:00Z' where id = $1`, loan)
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, mortgageTerms))
	f.balance(loan, "2026-09-25", -500000)
	f.balance(loan, "2026-10-28", 0) // Jordan's finance day before November 15 has this
	f.balance(loan, "2026-11-05", -90000)
	f.balance(loan, "2026-11-20", 0)
	f.pay(loan, "2026-10-14", mortgagePayment)
	f.split(f.jordan, f.billOf(loan), f.halves("2026-10-15"))
	for _, who := range []money.PersonID{f.jordan, f.casey} {
		for _, d := range f.dueFor(who, loan) {
			if d.DueOn.Equal(day("2026-11-15")) {
				t.Errorf("person %d sees %d due on November 15, want nothing", who, d.Amount)
			}
		}
	}
}
