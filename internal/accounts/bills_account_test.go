package accounts_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
)

// The payments of loans, cards and promotions as bills, and the split of one.

const mortgagePayment money.Cents = 185000

var mortgageTerms = accounts.Details{DueDay: 15, RateBP: 600, PaymentCents: ptr(mortgagePayment), TermMonths: ptr(360)}

// homeLoan makes a manual loan of Jordan's that takes $1,850 on the 15th, from
// December 2026 on. It is December 10, and Jordan's finance days are the 1st and
// the 15th.
func (f *linkFixture) homeLoan() int64 {
	f.t.Helper()
	f.moveTo("2026-12-10")
	f.days(f.jordan, 1, 15)
	loan := f.manualOf(f.jordan, accounts.KindLoan, "Mortgage", -25000000, "2026-11-20")
	f.enter(loan, mortgageTerms)
	return loan
}

// enter gives an account its first details on the day before, so a change now is no
// correction of them.
func (f *linkFixture) enter(account int64, d accounts.Details) {
	f.t.Helper()
	now := f.clk.now()
	f.clk.set(now.AddDate(0, 0, -1))
	f.check(f.svc.SetDetails(f.ctx, f.jordan, account, d))
	f.clk.set(now)
}

// billOf returns the bill of an account's payment, 0 for none.
func (f *linkFixture) billOf(account int64) int64 {
	f.t.Helper()
	return f.scalar(`select coalesce((select id from bills where account_id = $1 and stopped_on is null), 0)`, account)
}

// splitHomeLoan is homeLoan, split in halves with Casey from December on.
func (f *linkFixture) splitHomeLoan() (loan, bill int64) {
	f.t.Helper()
	loan = f.homeLoan()
	bill = f.billOf(loan)
	f.split(f.jordan, bill, f.halves("2026-12-15"))
	return loan, bill
}

// pay links a new charge on Everyday to an account as a payment.
func (f *linkFixture) pay(account int64, on string, amount money.Cents) int64 {
	f.t.Helper()
	tx := f.tx(f.everyday, on, -amount, "HOME LENDER")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, account, nil))
	return tx
}

// entryAmounts returns the entries of a bill in House as "date expected/actual
// payer", in order.
func (f *linkFixture) entryAmounts(bill int64) []string {
	f.t.Helper()
	rows, err := f.db.Query(f.ctx, `select e.bill_date, e.expected_cents, e.actual_cents, p.display_name from split_entries e
		join bill_dues d on d.id = e.bill_due_id join people p on p.id = e.payer_id
		where d.bill_id = $1 and e.deleted_at is null order by e.bill_date`, bill)
	f.check(err)
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var on time.Time
		var expected, actual *money.Cents
		var payer string
		f.check(rows.Scan(&on, &expected, &actual, &payer))
		paid := "-"
		if actual != nil {
			paid = fmt.Sprint(*actual)
		}
		out = append(out, fmt.Sprintf("%s %d/%s %s", on.Format(time.DateOnly), *expected, paid, payer))
	}
	f.check(rows.Err())
	return out
}

func (f *linkFixture) wantEntries(bill int64, want ...string) {
	f.t.Helper()
	if got := f.entryAmounts(bill); !slices.Equal(got, want) {
		f.t.Fatalf("entries = %q, want %q", got, want)
	}
}

func (f *linkFixture) generate() {
	f.t.Helper()
	_, err := f.sp.GenerateDue(f.ctx)
	f.check(err)
}

func (f *linkFixture) settleMonth(y int, m time.Month) {
	f.t.Helper()
	_, err := f.sp.SettleMonth(f.ctx, f.jordan, f.group, months.Month{Year: y, Month: m}, f.month(y, m).Version)
	f.check(err)
}

// TestAccountBillSplitMortgage: one linked payment covers the due date, lowers
// the loan and fills the entry, which then never changes.
func TestAccountBillSplitMortgage(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan, bill := f.splitHomeLoan()
	twin := f.manualOf(f.jordan, accounts.KindLoan, "Twin", -25000000, "2026-11-20")
	f.check(f.svc.SetDetails(f.ctx, f.jordan, twin, mortgageTerms))
	f.wantEntries(bill, "2026-12-15 185000/- Jordan")
	f.moveTo("2026-12-14")
	tx := f.pay(loan, "2026-12-14", mortgagePayment)
	f.pay(twin, "2026-12-14", mortgagePayment)

	if d := f.dueOn(f.dueFor(f.jordan, loan), "2026-12-15"); !d.Covered || d.Paid != mortgagePayment {
		t.Fatalf("due = %+v", d)
	}
	f.wantEntries(bill, "2026-12-15 185000/185000 Jordan")
	f.moveTo("2027-01-02")
	if a, b := f.account(f.jordan, loan), f.account(f.jordan, twin); a.Balance != b.Balance || a.Balance <= -25000000 {
		t.Fatalf("balance = %d, unsplit %d", a.Balance, b.Balance)
	}
	if got := f.month(2026, time.December).Transfers; len(got) != 1 || got[0].From != f.casey || got[0].To != f.jordan || got[0].Amount != 92500 {
		t.Fatalf("transfers = %+v", got)
	}
	f.settleMonth(2026, time.December)
	entry := f.entryAt(bill, "2026-12-15")
	if r := conflictReason(f.svc.Unlink(f.ctx, f.jordan, tx)); !strings.Contains(r, "settled") {
		t.Fatalf("unlink: %q", r)
	}

	// Nothing that happens to the loan later changes the entry.
	f.generate()
	terms := mortgageTerms
	terms.DueDay, terms.PaymentCents = 20, cents(200000)
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
	f.must(f.svc.UpdateAccount(f.ctx, f.jordan, loan, accounts.AccountUpdate{DisplayName: ptr("House loan")}))
	f.generate()
	f.check(f.svc.RemoveAccount(f.ctx, f.jordan, loan))
	got := f.getBill(entry.ID)
	if got.Payee != "Mortgage" || actual(got) != mortgagePayment || !got.Date.Equal(day("2026-12-15")) || got.Revision != entry.Revision {
		t.Fatalf("entry = %+v, was %+v", got, entry)
	}
	if l := f.links(f.casey, entry.ID); len(l) != 1 || l[0].Amount != -mortgagePayment || l[0].AccountName != "Everyday" {
		t.Fatalf("links = %+v", l)
	}
	if r := conflictReason(f.svc.Unlink(f.ctx, f.jordan, tx)); !strings.Contains(r, "settled") {
		t.Fatalf("unlink after the removal: %q", r)
	}
}

// TestAccountBillPayments: what the payments of a due date make its entry.
func TestAccountBillPayments(t *testing.T) {
	t.Parallel()
	type payment struct {
		on     string
		amount money.Cents
	}
	for _, c := range []struct {
		name string
		pays []payment
		want []string // the entries after each
	}{
		{"extra principal", []payment{{"2026-12-14", 200000}}, []string{"185000/185000"}},
		{"two months at once", []payment{{"2026-12-14", 370000}}, []string{"185000/185000"}},
		{"in two parts", []payment{{"2026-12-12", 90000}, {"2026-12-14", 95000}}, []string{"185000/-", "185000/185000"}},
		{"parts over the amount", []payment{{"2026-12-12", 90000}, {"2026-12-14", 110000}}, []string{"185000/-", "185000/185000"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newLinkFixture(t)
			loan := f.oldLoan(map[string]money.Cents{"2026-09-10": 185000, "2026-11-10": 95000})
			bill := f.billOf(loan)
			f.split(f.jordan, bill, f.halves("2026-12-15"))
			f.moveTo("2026-12-14")
			var txs []int64
			for i, p := range c.pays {
				txs = append(txs, f.pay(loan, p.on, p.amount))
				f.wantEntries(bill, "2026-12-15 "+c.want[i]+" Jordan")
			}
			f.moveTo("2027-01-02")
			f.generate()
			f.wantEntries(bill, "2026-12-15 185000/185000 Jordan", "2027-01-15 185000/- Jordan")
			// Every payment stays with its own due date.
			if n := f.count(`payment_links l join bill_dues d on d.id = l.bill_due_id where d.bill_id = $1 and d.due_on = '2026-12-15'`, bill); n != int64(len(txs)) {
				t.Fatalf("%d payments of December, want %d", n, len(txs))
			}
			// Without its last payment, December waits again.
			f.check(f.svc.Unlink(f.ctx, f.jordan, txs[len(txs)-1]))
			f.wantEntries(bill, "2026-12-15 185000/- Jordan", "2027-01-15 185000/- Jordan")
		})
	}
}

// TestAccountBillPaidAnotherWay: the entry gets the amount due.
func TestAccountBillPaidAnotherWay(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan, bill := f.splitHomeLoan()
	f.pay(loan, "2026-12-10", 90000)
	f.moveTo("2026-12-16")
	f.check(f.svc.MarkHandled(f.ctx, f.jordan, loan, day("2026-12-15"), accounts.DueItem{}))
	f.wantEntries(bill, "2026-12-15 185000/185000 Jordan")
	if _, dues := f.readBill(f.casey, bill); dues[0].Status != accounts.BillClosed {
		t.Fatalf("status = %s", dues[0].Status)
	}
}

// TestAccountBillFinanceDays: each viewer's finance day decides the balance a private
// amount comes from. A shared one comes from what the account owes now, for everyone.
func TestAccountBillFinanceDays(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan := f.syncedAccount(f.jordan, accounts.KindLoan, "Car loan")
	f.exec(`update accounts set created_at = '2026-11-20T00:00:00Z' where id = $1`, loan)
	f.moveTo("2026-12-10")
	f.days(f.jordan, 1)
	f.days(f.casey, 8)
	f.balance(loan, "2026-12-01", -100000)
	f.balance(loan, "2026-12-08", -40000)
	f.balance(loan, "2026-12-09", -30000)
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, mortgageTerms))
	f.share(loan, f.casey, accounts.RightsView)
	bill := f.billOf(loan)
	amount := func(who money.PersonID) money.Cents {
		t.Helper()
		_, dues := f.readBill(who, bill)
		return *dues[0].Expected
	}
	if a, b := amount(f.jordan), amount(f.casey); a != 100000 || b != 40000 {
		t.Fatalf("private: Jordan %d, Casey %d", a, b)
	}
	f.split(f.jordan, bill, f.halves("2026-12-15"))
	if a, b := amount(f.jordan), amount(f.casey); a != 30000 || b != 30000 {
		t.Fatalf("split: Jordan %d, Casey %d", a, b)
	}
	f.wantEntries(bill, "2026-12-15 30000/- Jordan")
}

// TestAccountBillPromotion: a promotion account's payoff is a due date of its
// bill.
func TestAccountBillPromotion(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2026-12-10")
	f.days(f.jordan, 1, 15)
	promo := f.manualOf(f.jordan, accounts.KindPromotion, "Sofa", -100000, "2026-11-20")
	f.check(f.svc.SetDetails(f.ctx, f.jordan, promo, accounts.Details{DueDay: 15, PaymentCents: cents(10000), PromoEndOn: ptr(day("2026-12-31")),
		PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(3)}))
	bill := f.billOf(promo)
	f.split(f.jordan, bill, f.halves("2026-12-15"))
	f.wantEntries(bill, "2026-12-15 10000/- Jordan", "2026-12-28 90000/- Jordan")
	f.pay(promo, "2026-12-10", 10000)
	f.moveTo("2026-12-20")
	f.pay(promo, "2026-12-20", 90000)
	f.wantEntries(bill, "2026-12-15 10000/10000 Jordan", "2026-12-28 90000/90000 Jordan")
}

func TestAccountBillCardCannotBeSplit(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	card := f.visa()
	_, err := f.svc.SplitBill(f.ctx, f.jordan, f.billOf(card), f.halves("2026-12-20"))
	if r := conflictReason(err); r != "A card payment cannot be split. Split the purchase instead." {
		t.Fatalf("err = %v", err)
	}
}

// TestAccountBillOtherCurrency: a group counts US dollars only.
func TestAccountBillOtherCurrency(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan := f.homeLoan()
	f.exec(`update accounts set currency = 'CAD' where id = $1`, loan)
	_, err := f.svc.SplitBill(f.ctx, f.jordan, f.billOf(loan), f.halves("2026-12-15"))
	if r := conflictReason(err); r != "Only a payment in US dollars can be split." {
		t.Fatalf("err = %v", err)
	}
}

// TestAccountBillGroupView: a member who does not see the loan gets the name,
// due dates, amounts and split.
func TestAccountBillGroupView(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan := f.homeLoan()
	f.exec(`update accounts set created_at = '2026-10-01T00:00:00Z' where id = $1`, loan)
	terms := mortgageTerms
	terms.PaidFromAccountID = &f.everyday
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
	f.pay(loan, "2026-10-10", mortgagePayment)
	f.pay(loan, "2026-11-10", mortgagePayment)
	bill := f.billOf(loan)
	if _, _, err := f.svc.GetBill(f.ctx, f.casey, bill); !errors.Is(err, accounts.ErrNotFound) {
		t.Fatalf("before the split: %v", err)
	}
	f.split(f.jordan, bill, f.halves("2026-12-15"))
	f.pay(loan, "2026-12-10", 90000)

	v, dues := f.readBill(f.casey, bill)
	if v.Name != "Mortgage" || v.Kind != accounts.KindLoan || v.AccountID != nil || v.PaidFrom != nil || v.PaidFromName != "" ||
		v.Split == nil || v.Split.PaidFrom != nil || v.GroupName != "House" || v.Schedule.Repeat != bills.Monthly ||
		v.Rights != (accounts.BillRights{See: true, EditSplit: true}) {
		t.Fatalf("bill = %+v", v)
	}
	if len(dues) != 1 || !dues[0].On.Equal(day("2026-12-15")) || *dues[0].Expected != mortgagePayment || dues[0].Entry == nil || dues[0].Status != accounts.BillNotPaid {
		t.Fatalf("dues = %+v", dues)
	}
	if l := dues[0].Links; len(l) != 1 || l[0].TransactionID != nil || l[0].AccountName != "Everyday" || l[0].Amount != -90000 {
		t.Fatalf("links = %+v", l)
	}
	if got := f.listed(f.casey); got.ID != bill {
		t.Fatalf("listed = %+v", got)
	}
	said := f.said(f.casey, bill, f.group)
	for _, secret := range []string{"25000000", "rateBp", "termMonths", "2026-10", "2026-11", "paidFrom", "targetAccountId", "Everyday"} {
		if strings.Contains(said, secret) {
			t.Errorf("Casey's history holds %q: %s", secret, said)
		}
	}
	// The owner sees all of it.
	own, all := f.readBill(f.jordan, bill)
	if own.AccountID == nil || *own.AccountID != loan || own.PaidFrom == nil || *own.PaidFrom != f.everyday || len(all) != 3 {
		t.Fatalf("Jordan's = %+v, %d due dates", own, len(all))
	}
	// Someone who sees the loan alone sees no split.
	f.share(loan, f.riley, accounts.RightsEdit)
	r, seen := f.readBill(f.riley, bill)
	if r.Split != nil || r.GroupName != "" || r.Rights != (accounts.BillRights{See: true}) || r.PaidFrom != nil || seen[len(seen)-1].Entry != nil {
		t.Fatalf("Riley's = %+v", r)
	}
	// Someone who sees the paying account alone sees no name.
	f.exec(`delete from account_shares where account_id = $1`, loan)
	f.share(f.everyday, f.riley, accounts.RightsView)
	if r, _ = f.readBill(f.riley, bill); !r.Rights.Anonymous || r.Name != "Split bill" || r.AccountID != nil || r.Kind != accounts.KindBill {
		t.Fatalf("Riley's = %+v", r)
	}
}

// TestAccountBillRowFollowsDetails: the bill is there exactly while the account
// has details.
func TestAccountBillRowFollowsDetails(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2026-12-10")
	loan := f.syncedAccount(f.jordan, accounts.KindLoan, "Car loan")
	count := func() int64 { return f.count(`bills where account_id = $1`, loan) }
	if count() != 0 {
		t.Fatal("a bill without details")
	}
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, mortgageTerms))
	first := f.billOf(loan)
	f.must(f.svc.UpdateAccount(f.ctx, f.jordan, loan, accounts.AccountUpdate{DisplayName: ptr("Truck")}))
	if v, _ := f.readBill(f.jordan, first); v.Name != "Truck" {
		t.Fatalf("name = %q", v.Name)
	}
	f.must(f.svc.UpdateAccount(f.ctx, f.jordan, loan, accounts.AccountUpdate{Kind: ptr(accounts.KindChecking)}))
	if count() != 0 {
		t.Fatal("a bill on a checking account")
	}
	f.must(f.svc.UpdateAccount(f.ctx, f.jordan, loan, accounts.AccountUpdate{Kind: ptr(accounts.KindLoan)}))
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, mortgageTerms))
	if count() != 1 {
		t.Fatal("no bill with details again")
	}
	f.check(f.svc.RemoveAccount(f.ctx, f.jordan, loan))
	if count() != 0 {
		t.Fatal("a bill of a removed account")
	}
}

// TestAccountBillEndsWithItsAccount: the paid entry stays as a record, and the
// unpaid one goes.
func TestAccountBillEndsWithItsAccount(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(f *linkFixture, loan int64){
		"removed": func(f *linkFixture, loan int64) { f.check(f.svc.RemoveAccount(f.ctx, f.jordan, loan)) },
		"another kind": func(f *linkFixture, loan int64) {
			f.must(f.svc.UpdateAccount(f.ctx, f.jordan, loan, accounts.AccountUpdate{Kind: ptr(accounts.KindChecking)}))
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			loan, bill := f.splitHomeLoan()
			tx := f.pay(loan, "2026-12-10", mortgagePayment)
			f.moveTo("2027-01-10")
			f.generate()
			f.pay(loan, "2027-01-10", 50000)
			f.wantEntries(bill, "2026-12-15 185000/185000 Jordan", "2027-01-15 185000/- Jordan")
			id := f.entryAt(bill, "2026-12-15").ID
			end(f, loan)
			f.wantEntries(bill, "2026-12-15 185000/185000 Jordan")
			if n := f.count(`bill_splits where bill_id = $1 and ended_on is null`, bill); n != 0 {
				t.Fatal("the split still runs")
			}
			if f.billOf(loan) != 0 {
				t.Fatal("the bill still runs")
			}
			for _, who := range []money.PersonID{f.jordan, f.casey} {
				if _, _, err := f.svc.GetBill(f.ctx, who, bill); !errors.Is(err, accounts.ErrNotFound) {
					t.Fatalf("person %d: %v", who, err)
				}
			}
			if got := f.getBill(id); got.Payee != "Mortgage" || actual(got) != mortgagePayment {
				t.Fatalf("entry = %+v", got)
			}
			if l := f.links(f.casey, id); len(l) != 1 {
				t.Fatalf("links = %+v", l)
			}
			// The payment still counts as one, not as spending beside the shares.
			if n := f.count(`payment_links where transaction_id = $1`, tx); n != 1 {
				t.Fatal("the payment lost its link")
			}
			// Its month is not settled, so it can still be unlinked, and the
			// entry of an ended split goes with it.
			f.check(f.svc.Unlink(f.ctx, f.jordan, tx))
			f.wantEntries(bill)
		})
	}
}

// TestAccountBillAgainAfterItsKind: details filled in again bring the same bill
// back, so a month shared before is not shared twice.
func TestAccountBillAgainAfterItsKind(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan, bill := f.splitHomeLoan()
	f.pay(loan, "2026-12-10", mortgagePayment)
	for _, k := range []string{accounts.KindChecking, accounts.KindLoan} {
		f.must(f.svc.UpdateAccount(f.ctx, f.jordan, loan, accounts.AccountUpdate{Kind: &k}))
	}
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, mortgageTerms))
	if got := f.billOf(loan); got != bill {
		t.Fatalf("bill = %d, want %d", got, bill)
	}
	f.split(f.jordan, bill, f.halves("2026-12-15"))
	f.wantEntries(bill, "2026-12-15 185000/185000 Jordan")
}

// TestAccountBillUnpaidFollows: until it is paid, an entry follows the
// account's name, amount and due day.
func TestAccountBillUnpaidFollows(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan, bill := f.splitHomeLoan()
	terms := mortgageTerms
	terms.DueDay, terms.PaymentCents = 20, cents(190000)
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
	f.wantEntries(bill, "2026-12-20 190000/- Jordan")
	f.must(f.svc.UpdateAccount(f.ctx, f.jordan, loan, accounts.AccountUpdate{DisplayName: ptr("House loan")}))
	if e := f.entryAt(bill, "2026-12-20"); e.Payee != "House loan" {
		t.Fatalf("entry = %+v", e)
	}
	// An earlier day keeps the due date in the split.
	terms.DueDay = 12
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
	f.wantEntries(bill, "2026-12-12 190000/- Jordan")
	f.pay(loan, "2026-12-10", 190000)
	f.wantEntries(bill, "2026-12-12 190000/190000 Jordan")
	// December is still to come, so it moves, and the rest of the new amount is due.
	terms.DueDay, terms.PaymentCents = 28, cents(200000)
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
	f.wantEntries(bill, "2026-12-28 200000/- Jordan")
	f.moveTo("2027-01-02")
	f.generate()
	f.wantEntries(bill, "2026-12-28 200000/- Jordan", "2027-01-28 200000/- Jordan")
}

// TestAccountBillSplitFromAPaidDate: a due date paid before counts as one split
// all along, and a payment from before the split stays private.
func TestAccountBillSplitFromAPaidDate(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan := f.homeLoan()
	f.exec(`update accounts set created_at = '2026-10-20T00:00:00Z' where id = $1`, loan)
	f.pay(loan, "2026-11-10", mortgagePayment)
	f.pay(loan, "2026-12-10", 200000)
	bill := f.billOf(loan)
	f.split(f.jordan, bill, f.halves("2026-12-01"))
	f.wantEntries(bill, "2026-12-15 185000/185000 Jordan")
	if n := f.count(`payment_links where target_account_id = $1 and bill_due_id is null`, loan); n != 1 {
		t.Fatalf("%d private payments, want 1", n)
	}
	// A split never takes a payment of someone outside the group.
	g := newLinkFixture(t)
	other := g.homeLoan()
	g.share(other, g.riley, accounts.RightsEdit)
	hers := g.syncedAccount(g.riley, accounts.KindChecking, "Hers")
	g.check(g.svc.LinkPayment(g.ctx, g.riley, g.tx(hers, "2026-12-10", -mortgagePayment, "HOME LENDER"), other, nil))
	if _, err := g.svc.SplitBill(g.ctx, g.jordan, g.billOf(other), g.halves("2026-12-15")); conflictReason(err) == "" {
		t.Fatalf("err = %v", err)
	}
}

// TestAccountBillSplitTakesEachPayer: every due date paid before the split has
// the person who paid it as its payer.
func TestAccountBillSplitTakesEachPayer(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan := f.homeLoan()
	f.exec(`update accounts set created_at = '2026-10-20T00:00:00Z' where id = $1`, loan)
	f.share(loan, f.casey, accounts.RightsEdit)
	joint := f.syncedAccount(f.casey, accounts.KindChecking, "Joint")
	for _, on := range []string{"2026-11-10", "2026-12-10"} {
		f.check(f.svc.LinkPayment(f.ctx, f.casey, f.tx(joint, on, -mortgagePayment, "HOME LENDER"), loan, nil))
	}
	bill := f.billOf(loan)
	f.split(f.jordan, bill, f.halves("2026-11-15"))
	f.wantEntries(bill, "2026-11-15 185000/185000 Casey", "2026-12-15 185000/185000 Casey")
}

// TestAccountBillPayer: the first payment makes its account's owner the payer,
// who must be in the group, and the rest come from the same person.
func TestAccountBillPayer(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan, bill := f.splitHomeLoan()
	f.share(loan, f.casey, accounts.RightsEdit)
	f.share(loan, f.riley, accounts.RightsEdit)
	hers := f.syncedAccount(f.riley, accounts.KindChecking, "Hers")
	joint := f.syncedAccount(f.casey, accounts.KindChecking, "Joint")
	err := f.svc.LinkPayment(f.ctx, f.riley, f.tx(hers, "2026-12-10", -mortgagePayment, "HOME LENDER"), loan, nil)
	if r := conflictReason(err); !strings.Contains(r, "member of the group") {
		t.Fatalf("Riley pays: %v", err)
	}
	f.check(f.svc.LinkPayment(f.ctx, f.casey, f.tx(joint, "2026-12-10", -90000, "HOME LENDER"), loan, nil))
	f.wantEntries(bill, "2026-12-15 185000/- Casey")
	err = f.svc.LinkPayment(f.ctx, f.jordan, f.tx(f.everyday, "2026-12-10", -95000, "HOME LENDER"), loan, nil)
	if r := conflictReason(err); r != splits.ReasonOneOwner {
		t.Fatalf("Jordan pays the rest: %v", err)
	}
}

// TestAccountBillRefusals: nobody changes, stops, deletes or links to the bill
// itself.
func TestAccountBillRefusals(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	_, bill := f.splitHomeLoan()
	tx := f.tx(f.everyday, "2026-12-10", -mortgagePayment, "HOME LENDER")
	entry := f.entryAt(bill, "2026-12-15")
	for name, c := range map[string]struct {
		err  error
		want string
	}{
		"update":     {second(f.update(f.jordan, bill, phone("2026-12-15"))), splits.ReasonAccountBill},
		"due date":   {second(f.changeDue(f.casey, bill, "2026-12-15", accounts.DueInput{Closed: ptr(true)})), splits.ReasonAccountBill},
		"no due":     {f.svc.RemoveDue(f.ctx, f.jordan, bill, day("2026-12-15")), splits.ReasonAccountBill},
		"stop":       {f.svc.StopBill(f.ctx, f.casey, bill), splits.ReasonAccountBill},
		"delete":     {f.svc.DeleteBill(f.ctx, f.jordan, bill), splits.ReasonAccountBill},
		"link":       {f.svc.LinkToDue(f.ctx, f.jordan, tx, bill, day("2026-12-15")), "Link this as a payment to the account instead."},
		"link entry": {f.linkEntry(f.jordan, tx, entry.ID), "Link this as a payment to the account instead."},
		"entry":      {second(f.svc.ChangeEntry(f.ctx, f.casey, f.group, entry.ID, accounts.EntryUpdate{Actual: cents(100)})), onItsBill},
		"no entry":   {f.svc.RemoveEntry(f.ctx, f.casey, f.group, entry.ID), onItsBill},
	} {
		if r := conflictReason(c.err); r != c.want {
			t.Errorf("%s: %v, want %q", name, c.err, c.want)
		}
	}
	// The split can change: this entry alone, and the next ones.
	half := []money.Portion{{Person: f.jordan, BP: 7000}, {Person: f.casey, BP: 3000}}
	if d, err := f.changeDue(f.casey, bill, "2026-12-15", accounts.DueInput{Split: splits.EntryChange{Portions: half}}); err != nil || !slices.Equal(d.Entry.Portions, half) {
		t.Fatalf("due = %+v, %v", d, err)
	}
	v := f.split(f.casey, bill, splits.SplitInput{GroupID: f.group, BillTypeID: f.electric, Payer: f.casey, Portions: half})
	if v.Split.Payer != f.casey {
		t.Fatalf("split = %+v", v.Split)
	}
	f.must(f.svc.EndBillSplit(f.ctx, f.casey, bill))
	f.wantEntries(bill)
	if n := f.count(`bill_dues where bill_id = $1`, bill); n != 0 {
		t.Fatalf("%d due dates stored without a split", n)
	}
	// Only its owner splits it again.
	if _, err := f.svc.SplitBill(f.ctx, f.casey, bill, f.halves("2026-12-15")); !errors.Is(err, accounts.ErrNotFound) {
		t.Fatalf("Casey splits: %v", err)
	}
}

// TestAccountBillFinanceDay: the paying panel pays the whole payment, each
// member's share counts under Bills, and the amount due is not listed beside it.
func TestAccountBillFinanceDay(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan := f.homeLoan()
	f.days(f.casey, 1, 15)
	f.balance(f.everyday, "2026-12-10", 1000000)
	f.today("2026-12-15")
	plain := f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	// December's finance day is the 1st: it is due today.
	f.today("2026-12-10")
	before := f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	if len(before.ToPay) != 1 || before.ToPay[0].Kind != accounts.PayDue {
		t.Fatalf("private = %+v", payRows(before.ToPay))
	}
	bill := f.billOf(loan)
	f.split(f.jordan, bill, f.halves("2026-12-15"))
	fd := f.financeDay(f.jordan, "")
	p := f.panelDay(fd, f.jordan)
	want := []payRow{{Kind: accounts.PayBill, On: "2026-12-15", Name: "Mortgage", Amount: mortgagePayment, Share: 92500, Expected: true}}
	if got := payRows(p.ToPay); !slices.Equal(got, want) {
		t.Fatalf("to pay = %+v, want %+v", got, want)
	}
	agree(t, fd)
	same := func(name string, a, b accounts.PanelDay) {
		t.Helper()
		for i, pt := range a.LookAhead.Points {
			if got := b.LookAhead.Points[i]; !got.On.Equal(pt.On) || got.Balance != pt.Balance {
				t.Fatalf("%s: %s = %d, unsplit %d", name, pt.On.Format(time.DateOnly), got.Balance, pt.Balance)
			}
		}
		if a.After.Balance != b.After.Balance {
			t.Fatalf("%s: after = %d, unsplit %d", name, b.After.Balance, a.After.Balance)
		}
	}
	same("today", before, p)
	// December through November: a year from December 10.
	if n := len(aheadOf(p, bill)); n != 12 {
		t.Fatalf("the look-ahead has %d payments", n)
	}
	c := f.panelDay(f.financeDay(f.casey, ""), f.casey)
	if got := payRows(c.ToPay); len(got) != 1 || got[0].Amount != 92500 || got[0].Name != "Mortgage" {
		t.Fatalf("Casey's = %+v", got)
	}
	f.today("2026-12-15")
	same("on the day", plain, f.panelDay(f.financeDay(f.jordan, ""), f.jordan))

	// A part leaves the rest, and the whole leaves a paid item.
	f.today("2026-12-10")
	f.pay(loan, "2026-12-10", 90000)
	if got := payRows(f.panelDay(f.financeDay(f.jordan, ""), f.jordan).ToPay); len(got) != 1 || got[0].Amount != 95000 || got[0].Covered {
		t.Fatalf("after a part = %+v", got)
	}
	f.pay(loan, "2026-12-10", 95000)
	if got := payRows(f.panelDay(f.financeDay(f.jordan, ""), f.jordan).ToPay); len(got) != 1 || !got[0].Covered || got[0].Amount != mortgagePayment {
		t.Fatalf("paid = %+v", got)
	}
	f.today("2026-12-16")
	sum := f.panelDay(f.financeDay(f.jordan, "2026-12-15"), f.jordan).Summary
	if sum.Spending != 0 || sum.Out != mortgagePayment {
		t.Fatalf("summary = %+v", sum)
	}
	f.today("2027-01-02")
	if sum := f.panelDay(f.financeDay(f.jordan, ""), f.jordan).Summary; sum.Bills != 92500 {
		t.Fatalf("summary = %+v", sum)
	}
}

// TestAccountBillPaymentOnItsWay: a payment typed on the loan, whose other side
// the bank has yet to report, is not owed a second time.
func TestAccountBillPaymentOnItsWay(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan, bill := f.splitHomeLoan()
	f.balance(f.everyday, "2026-12-10", 1000000)
	_, err := f.svc.AddEntryBetween(f.ctx, f.jordan, loan, f.everyday, accounts.EntryInput{PostedOn: day("2026-12-10"), Amount: mortgagePayment, Description: "Payment"})
	f.check(err)
	p := f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	if got := pointAt(t, p.LookAhead.Points, "2026-12-15").Balance; got != 1000000-mortgagePayment {
		t.Fatalf("Dec 15 = %d", got)
	}
	f.wantEntries(bill, "2026-12-15 185000/- Jordan")
	// The bank's own then pays the due date.
	on := f.scalar(`select extract(day from posted_on)::int from transactions where source = 'expected'`)
	tx := f.tx(f.everyday, fmt.Sprintf("2026-12-%02d", on), -mortgagePayment, "HOME LENDER")
	f.check(f.svc.SuggestLinks(f.ctx, []int64{tx}))
	f.wantEntries(bill, "2026-12-15 185000/185000 Jordan")
}

// TestAccountBillAlert: the payer alone gets one alert.
func TestAccountBillAlert(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan := f.homeLoan()
	f.share(loan, f.riley, accounts.RightsEdit)
	in := f.halves("2026-12-15")
	in.Payer = f.casey
	f.split(f.jordan, f.billOf(loan), in)
	f.today("2026-12-16")
	for who, want := range map[money.PersonID]int{f.jordan: 0, f.casey: 1, f.riley: 0} {
		n := 0
		for _, a := range f.attention(who) {
			if a.Kind == accounts.KindAttentionBill || a.Kind == accounts.KindAttentionDue {
				n++
				if a.Name != "Mortgage" || a.Amount != mortgagePayment {
					t.Errorf("alert = %+v", a)
				}
			}
		}
		if n != want {
			t.Errorf("person %d has %d alerts, want %d", who, n, want)
		}
	}
}

// TestAccountBillOutsider: someone who sees the paying account but is not in
// the group sees "Split bill".
func TestAccountBillOutsider(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.share(f.everyday, f.riley, accounts.RightsView)
	f.days(f.riley, 1, 15)
	loan := f.homeLoan()
	terms := mortgageTerms
	terms.PaidFromAccountID = &f.everyday
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
	f.split(f.jordan, f.billOf(loan), f.halves("2026-12-15"))
	p := f.panelDay(f.financeDay(f.riley, ""), f.jordan, f.riley)
	if len(p.ToPay) != 1 || p.ToPay[0].Name != "Split bill" || p.ToPay[0].BillID != nil || p.ToPay[0].Bill != nil || p.ToPay[0].Amount != mortgagePayment {
		t.Fatalf("Riley's = %+v", p.ToPay)
	}
	if got := f.panelDay(f.financeDay(f.jordan, ""), f.jordan, f.riley).ToPay; len(got) != 1 || got[0].Name != "Mortgage" {
		t.Fatalf("Jordan's = %+v", payRows(got))
	}
}

// movable makes a typed mortgage bill split with House, paid in November, and
// the loan it stands for.
func (f *linkFixture) movable() (bill, loan int64) {
	f.t.Helper()
	b := f.addBill(f.jordan, f.paidFrom(accounts.BillInput{Name: "Home payment", Expected: 180000, FirstOn: day("2026-11-18"), Repeat: bills.Monthly}, f.everyday))
	f.split(f.jordan, b.ID, f.halves("2026-11-18"))
	f.linkDue(f.jordan, f.tx(f.everyday, "2026-11-15", -180000, "HOME LENDER"), b.ID, "2026-11-18")
	loan = f.oldLoan(map[string]money.Cents{"2026-09-10": 185000, "2026-10-10": 185000})
	f.generate()
	return b.ID, loan
}

func TestMoveBillToAccount(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill, loan := f.movable()
	f.balance(f.everyday, "2026-12-10", 1000000)
	november := *f.entryAt(bill, "2026-11-18")
	v, err := f.svc.MoveBillToAccount(f.ctx, f.jordan, bill, loan)
	f.check(err)
	if v.ID != f.billOf(loan) || v.Split == nil || !v.Split.FromOn.Equal(day("2026-12-15")) || v.Split.Payer != f.jordan || v.Split.Portions[0].BP != 5000 {
		t.Fatalf("bill = %+v, split %+v", v, v.Split)
	}
	f.wantEntries(v.ID, "2026-12-15 185000/- Jordan")
	f.wantEntries(bill, "2026-11-18 180000/180000 Jordan")
	if got := *f.entryAt(bill, "2026-11-18"); got.Revision != november.Revision || got.Payee != "Home payment" {
		t.Fatalf("November = %+v", got)
	}
	if l := f.links(f.casey, november.ID); len(l) != 1 {
		t.Fatalf("links = %+v", l)
	}
	old, dues := f.readBill(f.jordan, bill)
	if old.Schedule.StoppedOn == nil || old.Split != nil || len(dues) != 1 {
		t.Fatalf("old bill = %+v, %d due dates", old, len(dues))
	}
	p := f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	if got := payRows(p.ToPay); len(got) != 1 || got[0].Name != "Mortgage" || got[0].Amount != mortgagePayment {
		t.Fatalf("to pay = %+v", got)
	}
	if got := pointAt(t, p.LookAhead.Points, "2026-12-15").Balance; got != 1000000-mortgagePayment {
		t.Fatalf("Dec 15 = %d", got)
	}
}

// TestMoveBillOverdue: an unpaid due date moves with the split, so it is owed
// once.
func TestMoveBillOverdue(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill, loan := f.movable()
	f.today("2026-12-20")
	v, err := f.svc.MoveBillToAccount(f.ctx, f.jordan, bill, loan)
	f.check(err)
	f.wantEntries(v.ID, "2026-12-15 185000/- Jordan")
	f.wantEntries(bill, "2026-11-18 180000/180000 Jordan")
	if got := f.billAlerts(f.jordan); len(got) != 1 || *got[0].BillID != v.ID {
		t.Fatalf("alerts = %+v", got)
	}
}

// TestMoveTo: a bill offers the loans and promotions that MoveBillToAccount
// takes, and no other.
func TestMoveTo(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill, loan := f.movable()
	private := f.addBill(f.jordan, phone("2026-11-20")).ID
	inEuros := f.mortgageLoan()
	f.exec(`update accounts set currency = 'EUR', display_name = 'In euros' where id = $1`, inEuros)
	splitWithFamily := f.loan(f.jordan, "Split with family", 1, 6500)
	f.split(f.jordan, f.billOf(splitWithFamily), f.cabin("2026-12-01", f.jordan))
	theirs := f.loan(f.casey, "Casey's, split", 1, 6500)
	f.split(f.casey, f.billOf(theirs), f.cabin("2026-12-01", f.casey))
	f.share(theirs, f.jordan, accounts.RightsEdit)
	viewed := f.loan(f.casey, "Casey's, to view", 1, 6500)
	f.share(viewed, f.jordan, accounts.RightsView)
	all := []int64{loan, inEuros, splitWithFamily, theirs, viewed, f.loan(f.casey, "Casey's own", 1, 6500),
		f.syncedAccount(f.jordan, accounts.KindLoan, "No details"), f.visa(), f.everyday}
	for name, c := range map[string]struct {
		id   int64
		want []int64
	}{"split": {bill, []int64{loan}}, "private": {private, []int64{loan, inEuros, splitWithFamily, theirs}}} {
		v, _ := f.readBill(f.jordan, c.id)
		var got []int64
		for _, a := range v.MoveTo {
			got = append(got, a.ID)
		}
		slices.Sort(got)
		slices.Sort(c.want)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: offers %v, want %v", name, v.MoveTo, c.want)
		}
		for _, account := range all {
			if slices.Contains(got, account) {
				continue
			}
			if _, err := f.svc.MoveBillToAccount(f.ctx, f.jordan, c.id, account); err == nil {
				t.Fatalf("%s: goes on as %d, which it does not offer", name, account)
			}
		}
	}
	f.must(f.svc.MoveBillToAccount(f.ctx, f.jordan, bill, loan))
	// Jordan is not in the group that splits Casey's loan, and may edit the loan.
	other := f.addBill(f.jordan, phone("2026-11-20")).ID
	f.must(f.svc.MoveBillToAccount(f.ctx, f.jordan, private, inEuros))
	f.must(f.svc.MoveBillToAccount(f.ctx, f.jordan, other, theirs))
}

func TestMoveBillRefusals(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill, loan := f.movable()
	for name, target := range map[string]int64{"card": f.visa(), "checking": f.everyday, "no details": f.syncedAccount(f.jordan, accounts.KindLoan, "New loan")} {
		if _, err := f.svc.MoveBillToAccount(f.ctx, f.jordan, bill, target); validationField(err) != "accountId" {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Casey may change the bill, but does not see the loan.
	if _, err := f.svc.MoveBillToAccount(f.ctx, f.casey, bill, loan); !errors.Is(err, accounts.ErrNotFound) {
		t.Errorf("no rights on the loan: %v", err)
	}
	f.share(loan, f.casey, accounts.RightsView)
	if _, err := f.svc.MoveBillToAccount(f.ctx, f.casey, bill, loan); !errors.Is(err, accounts.ErrForbidden) {
		t.Errorf("view rights on the loan: %v", err)
	}
	f.share(loan, f.riley, accounts.RightsEdit)
	if _, err := f.svc.MoveBillToAccount(f.ctx, f.riley, bill, loan); !errors.Is(err, accounts.ErrNotFound) {
		t.Errorf("no rights on the bill: %v", err)
	}
	f.split(f.jordan, f.billOf(loan), f.halves("2026-12-15"))
	if _, err := f.svc.MoveBillToAccount(f.ctx, f.jordan, bill, loan); conflictReason(err) == "" {
		t.Errorf("split already: %v", err)
	}
	f.share(loan, f.casey, accounts.RightsEdit)
	f.must(f.svc.EndBillSplit(f.ctx, f.jordan, f.billOf(loan)))
	if _, err := f.svc.MoveBillToAccount(f.ctx, f.casey, bill, loan); conflictReason(err) == "" {
		t.Errorf("a split bill to a loan of Jordan's: %v", err)
	}
	f.must(f.svc.MoveBillToAccount(f.ctx, f.jordan, bill, loan))
}
