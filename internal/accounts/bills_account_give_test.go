package accounts_test

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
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
		f.wantPays(loan, "2026-11-14 for 2026-11-15", "2026-11-15 for 2026-11-15", "2026-12-14 for 2026-12-15", "2026-12-15 for 2026-10-15")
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
	t.Run("a left-over part gives way", func(t *testing.T) {
		f, loan, _, casey := setup(t)
		wrong := f.pay(loan, "2026-10-14", mortgagePayment)
		_, err := casey("2026-10-05", 10000)
		f.check(err)
		f.check(f.svc.Unlink(f.ctx, f.jordan, wrong))
		f.pay(loan, "2026-10-13", mortgagePayment)
		f.wantPays(loan, "2026-10-05 for none", "2026-10-13 for 2026-10-15")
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

// TestSharedTwoPayers: two people link and unlink payments of a split loan at random. A
// payment counts for nobody only when no due date is open to it, one person pays each
// due date, and a payment that is unlinked and linked again pays what it paid before.
func TestSharedTwoPayers(t *testing.T) {
	dates := []string{"2026-10-05", "2026-10-14", "2026-10-20", "2026-11-05", "2026-11-14", "2026-12-05"}
	amounts := []money.Cents{10000, 85000, 100000, mortgagePayment}
	for seed := range int64(30) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			r := rand.New(rand.NewSource(seed)) //nolint:gosec // the same orders on every run
			f := newLinkFixture(t)
			loan, bill := f.autumnLoan()
			f.share(loan, f.casey, accounts.RightsEdit)
			joint := f.syncedAccount(f.casey, accounts.KindChecking, "Joint")
			var log []string
			state := func() []string {
				t.Helper()
				rows, err := f.db.Query(f.ctx, `select concat_ws(' ', l.transaction_id, l.snap_posted_on, l.counted_cents, a.owner_id, coalesce(d.scheduled_on::text, 'none'))
					from payment_links l join transactions t on t.id = l.transaction_id join accounts a on a.id = t.account_id
					left join bill_dues d on d.id = l.bill_due_id where l.target_account_id = $1 order by l.transaction_id`, loan)
				f.check(err)
				out, err := pgx.CollectRows(rows, pgx.RowTo[string])
				f.check(err)
				out = append(out, f.entryAmounts(bill)...)
				// The finance days are the 1st and the 15th: a due date counts payments of its month.
				if n := f.count(`payment_links l join transactions t on t.id = l.transaction_id join accounts a on a.id = t.account_id
					join bill_dues d on d.bill_id = ` + fmt.Sprint(bill) + ` and d.actual_cents is null and l.snap_posted_on >= date_trunc('month', d.scheduled_on)
					where l.bill_due_id is null and not exists (select 1 from payment_links o join transactions ot on ot.id = o.transaction_id
						join accounts oa on oa.id = ot.account_id where o.bill_due_id = d.id and oa.owner_id <> a.owner_id)`); n != 0 {
					t.Fatalf("a payment counts for nobody with a due date open\nlog %q\nstate %q", log, out)
				}
				if n := f.count(`(select l.bill_due_id from payment_links l join transactions t on t.id = l.transaction_id join accounts a on a.id = t.account_id
					where l.bill_due_id is not null group by 1 having count(distinct a.owner_id) > 1) x`); n != 0 {
					t.Fatalf("two people pay one due date\nlog %q\nstate %q", log, out)
				}
				return out
			}
			type payment struct {
				tx  int64
				who money.PersonID
			}
			var linked []payment
			for range 6 {
				p, from := payment{who: f.jordan}, f.everyday
				if r.Intn(2) == 0 {
					p.who, from = f.casey, joint
				}
				on, amount := dates[r.Intn(len(dates))], amounts[r.Intn(len(amounts))]
				p.tx = f.tx(from, on, -amount, "HOME LENDER")
				err := f.svc.LinkPayment(f.ctx, p.who, p.tx, loan, nil)
				log = append(log, fmt.Sprint(p.tx, " ", on, " ", amount, " by ", p.who, " ", err))
				if err == nil {
					linked = append(linked, p)
				} else if conflictReason(err) != splits.ReasonOneOwner {
					t.Fatal(err)
				}
				state()
			}
			for _, p := range linked {
				before := state()
				f.check(f.svc.Unlink(f.ctx, p.who, p.tx))
				without := state()
				if err := f.svc.LinkPayment(f.ctx, p.who, p.tx, loan, nil); err != nil {
					t.Fatalf("link %d again: %v\nlog %q\nbefore %q\nwithout %q", p.tx, err, log, before, without)
				}
				if after := state(); !slices.Equal(after, before) {
					t.Fatalf("payment %d linked again\nlog %q\nbefore %q\nwithout %q\nafter %q", p.tx, log, before, without, after)
				}
			}
		})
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
