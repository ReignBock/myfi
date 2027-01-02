package accounts_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/budget"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/simplefin"
)

// dueFixture is a fixture whose service clock can move. Accounts it makes
// were created on 2026-12-01 unless a test says otherwise.
type dueFixture struct {
	*fixture
	clk   *clock
	conns map[money.PersonID]int64
}

// newDueFixture starts the clock at noon UTC on today, in the UTC zone.
func newDueFixture(t *testing.T, today string) *dueFixture {
	t.Helper()
	f := &dueFixture{fixture: newFixture(t), clk: &clock{t: day(today).Add(12 * time.Hour)}, conns: map[money.PersonID]int64{}}
	f.svc = accounts.NewService(f.db, f.box, &simplefin.Client{}, time.UTC, f.clk.now)
	return f
}

// day parses a date such as "2026-12-01" as 00:00 UTC.
func day(s string) time.Time {
	d, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return d
}

// syncedAccount makes a synced US dollar account of kind for who.
func (f *dueFixture) syncedAccount(who money.PersonID, kind, name string) int64 {
	f.t.Helper()
	conn, ok := f.conns[who]
	if !ok {
		conn = f.scalar(`insert into simplefin_connections (person_id, access_url_enc, sync_minute) values ($1, '\x00', 5) returning id`, int64(who))
		f.conns[who] = conn
	}
	return f.scalar(`insert into accounts (owner_id, connection_id, simplefin_id, bank_name, name, kind, kind_confirmed, created_at)
		values ($1, $2, $3, 'Test Bank', $3, $4, true, '2026-12-01T00:00:00Z') returning id`, int64(who), conn, name, kind)
}

// syncedTxDesc stores a posted synced transaction with a description and
// returns its ID.
func (f *dueFixture) syncedTxDesc(acct int64, on string, cents money.Cents, desc string) int64 {
	f.t.Helper()
	return f.scalar(`insert into transactions (account_id, simplefin_id, posted_on, amount_cents, description, source)
		values ($1, $5, $2, $3, $4, 'synced') returning id`, acct, day(on), int64(cents), desc,
		fmt.Sprintf("tx-%d-%s-%d-%s", acct, on, cents, desc))
}

// balance stores a synced balance, negative when owed.
func (f *dueFixture) balance(acct int64, on string, cents money.Cents) {
	f.t.Helper()
	f.exec(`insert into account_balances (account_id, day, balance_cents) values ($1, $2, $3)`, acct, day(on), int64(cents))
}

// payment stores a payment link to target. amount keeps the
// source sign: a payment out of checking is negative.
func (f *dueFixture) payment(target int64, by money.PersonID, on string, amount money.Cents) {
	f.t.Helper()
	f.exec(`insert into payment_links (target_account_id, linked_by, snap_posted_on, snap_amount_cents, snap_description, snap_account_name, counted_cents, counted_currency)
		values ($1, $2, $3, $4, 'Payment', 'Checking', abs($4::bigint), 'USD')`, target, int64(by), day(on), int64(amount))
}

// days sets the finance days of a person, today by the clock of the fixture.
func (f *dueFixture) days(who money.PersonID, d ...int) {
	f.t.Helper()
	f.daysSince(who, f.clk.now().Format(time.DateOnly), d...)
}

// daysSince sets the finance days of a person as if on a day.
func (f *dueFixture) daysSince(who money.PersonID, on string, d ...int) {
	f.t.Helper()
	f.check(f.svc.SetFinanceDays(f.ctx, who, d))
	f.exec(`update person_history set at = $2 where id = (select max(id) from person_history where person_id = $1 and action = $3)`,
		int64(who), day(on).Add(12*time.Hour), accounts.ActionFinanceDaysSet)
}

// card makes a synced card due on dueDay with a fixed minimum payment.
func (f *dueFixture) card(who money.PersonID, name string, dueDay int) int64 {
	f.t.Helper()
	acct := f.syncedAccount(who, accounts.KindCard, name)
	f.check(f.svc.SetDetails(f.ctx, who, acct, accounts.Details{DueDay: dueDay, RateBP: 2499, MinPaymentCents: ptr[money.Cents](3500)}))
	return acct
}

// loan makes a synced loan due on dueDay with a fixed payment.
func (f *dueFixture) loan(who money.PersonID, name string, dueDay int, payment money.Cents) int64 {
	f.t.Helper()
	acct := f.syncedAccount(who, accounts.KindLoan, name)
	f.check(f.svc.SetDetails(f.ctx, who, acct, accounts.Details{DueDay: dueDay, RateBP: 600, PaymentCents: &payment, TermMonths: ptr(360)}))
	return acct
}

func (f *dueFixture) dueFor(who money.PersonID, acct int64) []accounts.Due {
	f.t.Helper()
	d, err := f.svc.DueFor(f.ctx, who, acct)
	if err != nil {
		f.t.Fatal(err)
	}
	return d
}

// dueOn returns the item due on a date, failing when there is none.
func (f *dueFixture) dueOn(items []accounts.Due, on string) accounts.Due {
	f.t.Helper()
	for _, d := range items {
		if d.DueOn.Equal(day(on)) {
			return d
		}
	}
	f.t.Fatalf("no item due %s in %+v", on, items)
	return accounts.Due{}
}

func TestCardDueIsBalanceOnFinanceDay(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	f.days(jordan, 1, 15)
	card := f.card(jordan, "Card", 10)
	f.balance(card, "2026-12-01", -50000)
	f.balance(card, "2026-12-06", -60000) // a $100 charge after the finance day
	items := f.dueFor(jordan, card)
	if len(items) != 1 {
		t.Fatalf("items = %+v, want only Dec 10", items)
	}
	d := items[0]
	if !d.DueOn.Equal(day("2026-12-10")) || !d.FinanceDay.Equal(day("2026-12-01")) || !d.HasFinanceDay {
		t.Fatalf("dates = %+v", d)
	}
	if d.Amount != 50000 || d.Paid != 0 || d.Covered || d.Overdue || d.Predicted {
		t.Fatalf("item = %+v, want 50000 owed, not covered", d)
	}
	if d.AccountID != card || d.AccountName != "Card" || d.Kind != accounts.KindCard {
		t.Fatalf("account fields = %+v", d)
	}
}

func TestCoveredBySumOfPayments(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	f.days(jordan, 1, 15)
	card := f.card(jordan, "Card", 10)
	f.balance(card, "2026-12-01", -50000)
	f.payment(card, jordan, "2026-11-30", -50000) // before the finance day: not counted
	f.payment(card, jordan, "2026-12-01", -30000)
	f.payment(card, jordan, "2026-12-05", -19999)
	d := f.dueOn(f.dueFor(jordan, card), "2026-12-10")
	if d.Paid != 49999 || d.Covered {
		t.Fatalf("after 49999: %+v", d)
	}
	f.payment(card, jordan, "2026-12-06", -1)
	d = f.dueOn(f.dueFor(jordan, card), "2026-12-10")
	if d.Paid != 50000 || !d.Covered || d.Amount != 50000 {
		t.Fatalf("after 50000: %+v", d)
	}
}

func TestPlannedPaymentReplacesBalance(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan, casey := f.person("Jordan"), f.person("Casey")
	f.days(jordan, 1, 15)
	card := f.card(jordan, "Card", 10)
	f.balance(card, "2026-12-01", -50000)
	f.check(f.svc.SetPlannedPayment(f.ctx, jordan, card, day("2026-12-10"), ptr[money.Cents](20000)))
	if d := f.dueOn(f.dueFor(jordan, card), "2026-12-10"); d.Amount != 20000 {
		t.Fatalf("planned: %+v", d)
	}
	f.check(f.svc.SetPlannedPayment(f.ctx, jordan, card, day("2026-12-10"), nil))
	if d := f.dueOn(f.dueFor(jordan, card), "2026-12-10"); d.Amount != 50000 {
		t.Fatalf("removed: %+v", d)
	}
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action in ('planned.set', 'planned.removed')`, card); n != 2 {
		t.Fatalf("history rows = %d, want 2", n)
	}

	var v *accounts.ValidationError
	if err := f.svc.SetPlannedPayment(f.ctx, jordan, card, day("2026-12-11"), ptr[money.Cents](100)); !errors.As(err, &v) {
		t.Fatalf("not a due date: %v", err)
	}
	if err := f.svc.SetPlannedPayment(f.ctx, jordan, card, day("2026-12-10"), ptr[money.Cents](0)); !errors.As(err, &v) {
		t.Fatalf("zero amount: %v", err)
	}
	loan := f.loan(jordan, "Loan", 10, 1000)
	if err := f.svc.SetPlannedPayment(f.ctx, jordan, loan, day("2026-12-10"), ptr[money.Cents](100)); conflictReason(err) == "" {
		t.Fatalf("loan: %v", err)
	}
	f.check(f.svc.Share(f.ctx, jordan, card, casey, accounts.RightsView))
	if err := f.svc.SetPlannedPayment(f.ctx, casey, card, day("2026-12-10"), ptr[money.Cents](100)); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("view rights: %v", err)
	}
}

func TestCardWithPromotion(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	f.days(jordan, 1, 15)
	card := f.card(jordan, "Card", 10)
	f.balance(card, "2026-12-01", -150000)
	p, err := f.svc.AddPromotion(f.ctx, jordan, card, accounts.PromotionInput{
		Name: "Sofa", PurchaseOn: day("2026-06-15"), EndOn: day("2027-06-15"),
		PaymentCents: 10000, PostPromoRateBP: 2699, Balance: 100000, PurchaseCents: 100000})
	if err != nil {
		t.Fatal(err)
	}
	if p.ID == 0 || p.Name != "Sofa" || p.Balance != -100000 || !p.BalanceOn.Equal(day("2026-12-08")) {
		t.Fatalf("promotion = %+v", p)
	}
	if n := f.scalar(`select balance_cents from confirmed_balances where promotion_id = $1`, p.ID); n != -100000 {
		t.Fatalf("stored promotion balance = %d, want -100000", n)
	}
	// 50000 outside the promotion plus its payment of 10000.
	if d := f.dueOn(f.dueFor(jordan, card), "2026-12-10"); d.Amount != 60000 {
		t.Fatalf("one promotion: %+v", d)
	}
	f.must(f.svc.AddPromotion(f.ctx, jordan, card, accounts.PromotionInput{
		Name: "Laptop", PurchaseOn: day("2026-09-01"), EndOn: day("2027-09-01"),
		PaymentCents: 5000, PostPromoRateBP: 2699, Balance: 30000, PurchaseCents: 30000}))
	// 20000 outside plus 10000 plus 5000.
	if d := f.dueOn(f.dueFor(jordan, card), "2026-12-10"); d.Amount != 35000 {
		t.Fatalf("two promotions: %+v", d)
	}
	f.check(f.svc.SetPlannedPayment(f.ctx, jordan, card, day("2026-12-10"), ptr[money.Cents](25000)))
	if d := f.dueOn(f.dueFor(jordan, card), "2026-12-10"); d.Amount != 25000 {
		t.Fatalf("planned wins: %+v", d)
	}
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = 'promotion.added'`, card); n != 2 {
		t.Fatalf("history rows = %d, want 2", n)
	}
}

func TestPromotionPaymentCappedAtRemaining(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	f.days(jordan, 1)
	card := f.card(jordan, "Card", 10)
	f.balance(card, "2026-12-01", -10000)
	f.must(f.svc.AddPromotion(f.ctx, jordan, card, accounts.PromotionInput{
		Name: "Desk", PurchaseOn: day("2026-06-15"), EndOn: day("2027-06-15"),
		PaymentCents: 5000, PostPromoRateBP: 2699, Balance: 3000, PurchaseCents: 3000}))
	// 7000 outside plus the 3000 left on the promotion.
	if d := f.dueOn(f.dueFor(jordan, card), "2026-12-10"); d.Amount != 10000 {
		t.Fatalf("item = %+v", d)
	}
}

func TestAddPromotionRules(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan, casey := f.person("Jordan"), f.person("Casey")
	card := f.card(jordan, "Card", 10)
	good := accounts.PromotionInput{Name: "Sofa", PurchaseOn: day("2026-06-15"), EndOn: day("2027-06-15"),
		PaymentCents: 10000, PostPromoRateBP: 2699, Balance: 100000, PurchaseCents: 100000}
	cases := map[string]func(*accounts.PromotionInput){
		"empty name":       func(p *accounts.PromotionInput) { p.Name = "  " },
		"long name":        func(p *accounts.PromotionInput) { p.Name = strings.Repeat("a", 61) },
		"end before":       func(p *accounts.PromotionInput) { p.EndOn = p.PurchaseOn },
		"no purchase":      func(p *accounts.PromotionInput) { p.PurchaseOn = time.Time{} },
		"negative payment": func(p *accounts.PromotionInput) { p.PaymentCents = -1 },
		"rate too high":    func(p *accounts.PromotionInput) { p.PostPromoRateBP = 10001 },
		"negative rate":    func(p *accounts.PromotionInput) { p.PostPromoRateBP = -1 },
		"zero balance":     func(p *accounts.PromotionInput) { p.Balance = 0 },
		"balance too big":  func(p *accounts.PromotionInput) { p.Balance = money.MaxBillCents + 1 },
		"zero purchase":    func(p *accounts.PromotionInput) { p.PurchaseCents = 0 },
	}
	for name, change := range cases {
		in := good
		change(&in)
		var v *accounts.ValidationError
		if _, err := f.svc.AddPromotion(f.ctx, jordan, card, in); !errors.As(err, &v) {
			t.Errorf("%s: err = %v, want ValidationError", name, err)
		}
	}
	loan := f.loan(jordan, "Loan", 10, 1000)
	if _, err := f.svc.AddPromotion(f.ctx, jordan, loan, good); conflictReason(err) == "" {
		t.Fatalf("loan: %v", err)
	}
	if _, err := f.svc.AddPromotion(f.ctx, casey, card, good); !isNotFound(err) {
		t.Fatalf("not shared: %v", err)
	}
	f.check(f.svc.Share(f.ctx, jordan, card, casey, accounts.RightsView))
	if _, err := f.svc.AddPromotion(f.ctx, casey, card, good); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("view rights: %v", err)
	}
	f.check(f.svc.Share(f.ctx, jordan, card, casey, accounts.RightsEdit))
	f.must(f.svc.AddPromotion(f.ctx, casey, card, good))
	ps, err := f.svc.Promotions(f.ctx, jordan, card)
	if err != nil || len(ps) != 1 || ps[0].Balance != -100000 || ps[0].PaymentCents != 10000 {
		t.Fatalf("promotions = %+v, %v", ps, err)
	}
}

func TestLoanDueIsPaymentAmount(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	f.days(jordan, 1, 15)
	loan := f.loan(jordan, "Mortgage", 10, 33430)
	f.balance(loan, "2026-12-01", -841200)
	d := f.dueOn(f.dueFor(jordan, loan), "2026-12-10")
	if d.Amount != 33430 || !d.FinanceDay.Equal(day("2026-12-01")) {
		t.Fatalf("loan: %+v", d)
	}
	noBalance := f.loan(jordan, "No balance yet", 10, 33430)
	if d := f.dueOn(f.dueFor(jordan, noBalance), "2026-12-10"); d.Amount != 33430 {
		t.Fatalf("no known balance: %+v", d)
	}
	// R36: the payment is never more than what is owed on the finance day.
	nearlyPaid := f.loan(jordan, "Nearly paid", 10, 33430)
	f.balance(nearlyPaid, "2026-12-01", -10000)
	f.balance(nearlyPaid, "2026-12-05", -99999) // after the finance day: not used
	if d := f.dueOn(f.dueFor(jordan, nearlyPaid), "2026-12-10"); d.Amount != 10000 {
		t.Fatalf("nearly paid: %+v", d)
	}
	paidOff := f.loan(jordan, "Paid off", 10, 33430)
	f.balance(paidOff, "2026-12-01", 0)
	if items := f.dueFor(jordan, paidOff); len(items) != 0 {
		t.Fatalf("paid off loan lists %+v", items)
	}
	promo := f.syncedAccount(jordan, accounts.KindPromotion, "Store card")
	f.check(f.svc.SetDetails(f.ctx, jordan, promo, accounts.Details{DueDay: 20, PaymentCents: ptr[money.Cents](12500),
		PromoEndOn: ptr(day("2027-03-01")), PostPromoRateBP: ptr[money.RateBP](2999)}))
	f.balance(promo, "2026-12-15", -5000)
	d = f.dueOn(f.dueFor(jordan, promo), "2026-12-20")
	if d.Amount != 5000 || !d.FinanceDay.Equal(day("2026-12-15")) {
		t.Fatalf("promotion account: %+v", d)
	}
}

func TestPaymentsCoverOldestFirst(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-12")
	jordan := f.person("Jordan")
	f.days(jordan, 1)
	loan := f.loan(jordan, "Loan", 5, 20000)
	f.exec(`update accounts set created_at = '2026-11-01T00:00:00Z' where id = $1`, loan)
	f.payment(loan, jordan, "2026-12-03", -20000) // fits November's and December's windows
	items := f.dueFor(jordan, loan)
	nov, dec := f.dueOn(items, "2026-11-05"), f.dueOn(items, "2026-12-05")
	if nov.Paid != 20000 || !nov.Covered || nov.Overdue {
		t.Fatalf("november: %+v", nov)
	}
	if dec.Paid != 0 || dec.Covered || !dec.Overdue {
		t.Fatalf("december: %+v", dec)
	}
	// A larger payment spills its rest to the next item, each cent once.
	f.payment(loan, jordan, "2026-12-04", -25000)
	items = f.dueFor(jordan, loan)
	dec, jan := f.dueOn(items, "2026-12-05"), f.dueOn(items, "2027-01-05")
	if dec.Paid != 20000 || !dec.Covered || jan.Paid != 0 {
		t.Fatalf("december %+v, january %+v", dec, jan)
	}
}

func TestDueDatesBeforeCreationNeverListed(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-12")
	jordan := f.person("Jordan")
	f.days(jordan, 1)
	loan := f.loan(jordan, "Loan", 5, 20000)
	f.exec(`update accounts set created_at = '2026-11-06T00:00:00Z' where id = $1`, loan)
	if got := dueDates(f.dueFor(jordan, loan)); !slices.Equal(got, []string{"2026-12-05", "2027-01-05"}) {
		t.Fatalf("due dates = %v", got)
	}
}

func TestCurrentFinanceDayOnADueDay(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-10")
	jordan := f.person("Jordan")
	f.days(jordan, 10)
	f.loan(jordan, "Loan", 10, 20000)
	// Today is the finance day and the due day: January 10 belongs to today.
	if got := dueDates(f.overview(jordan, accounts.ViewOurs).Due); !slices.Equal(got, []string{"2027-01-10"}) {
		t.Fatalf("due = %v", got)
	}
}

func TestCurrentFinanceDayClampedOntoADueDate(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-02-28")
	jordan := f.person("Jordan")
	f.days(jordan, 30) // February 28 in 2027
	loan := f.loan(jordan, "Loan", 29, 20000)
	f.exec(`update accounts set created_at = '2027-02-01T00:00:00Z' where id = $1`, loan)
	// February 28 is both the finance day and the clamped due date; March 29
	// belongs to it.
	if got := dueDates(f.overview(jordan, accounts.ViewOurs).Due); !slices.Equal(got, []string{"2027-03-29"}) {
		t.Fatalf("due = %v", got)
	}
}

func TestOverdueCarriesForward(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-12")
	jordan := f.person("Jordan")
	f.days(jordan, 1, 15)
	loan := f.loan(jordan, "Loan", 5, 20000)
	f.exec(`update accounts set created_at = '2026-11-01T00:00:00Z' where id = $1`, loan)
	items := f.dueFor(jordan, loan)
	if len(items) != 3 {
		t.Fatalf("items = %+v, want Nov 5, Dec 5, Jan 5", items)
	}
	nov, dec, jan := f.dueOn(items, "2026-11-05"), f.dueOn(items, "2026-12-05"), f.dueOn(items, "2027-01-05")
	if !nov.Overdue || !dec.Overdue || jan.Overdue {
		t.Fatalf("overdue flags: nov %v dec %v jan %v", nov.Overdue, dec.Overdue, jan.Overdue)
	}

	f.clk.set(day("2026-12-20"))
	o, err := f.svc.Overview(f.ctx, jordan, accounts.ViewOurs)
	if err != nil {
		t.Fatal(err)
	}
	if got := dueDates(o.Due); !slices.Equal(got, []string{"2026-11-05", "2026-12-05"}) {
		t.Fatalf("overview due on the 15th's finance day = %v", got)
	}

	// Covering November leaves it out of later finance days.
	f.payment(loan, jordan, "2026-11-04", -20000)
	f.clk.set(day("2026-12-12"))
	if d := f.dueOn(f.dueFor(jordan, loan), "2026-11-05"); !d.Covered || d.Overdue {
		t.Fatalf("covered November: %+v", d)
	}
}

func TestOverdueGoesBackTwelveMonths(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-12")
	jordan := f.person("Jordan")
	f.days(jordan, 1)
	loan := f.loan(jordan, "Loan", 5, 20000)
	f.exec(`update accounts set created_at = '2025-01-01T00:00:00Z' where id = $1`, loan)
	var overdue []accounts.Due
	for _, d := range f.dueFor(jordan, loan) {
		if d.Overdue {
			overdue = append(overdue, d)
		}
	}
	if len(overdue) != 12 || !overdue[0].DueOn.Equal(day("2026-01-05")) || !overdue[11].DueOn.Equal(day("2026-12-05")) {
		t.Fatalf("overdue = %v", dueDates(overdue))
	}
}

func TestMarkHandledClearsOverdue(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-12")
	jordan, casey := f.person("Jordan"), f.person("Casey")
	f.days(jordan, 1, 15)
	f.days(casey, 1, 15)
	loan := f.loan(jordan, "Loan", 5, 20000)
	f.exec(`update accounts set created_at = '2026-11-01T00:00:00Z' where id = $1`, loan)
	f.check(f.svc.Share(f.ctx, jordan, loan, casey, accounts.RightsView))
	if err := f.svc.MarkHandled(f.ctx, casey, loan, day("2026-11-05"), accounts.DueItem{}); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("view rights: %v", err)
	}
	var v *accounts.ValidationError
	for _, bad := range []string{"2026-11-06", "2027-01-05"} {
		if err := f.svc.MarkHandled(f.ctx, jordan, loan, day(bad), accounts.DueItem{}); !errors.As(err, &v) {
			t.Fatalf("%s: %v", bad, err)
		}
	}
	f.check(f.svc.MarkHandled(f.ctx, jordan, loan, day("2026-11-05"), accounts.DueItem{}))
	f.check(f.svc.MarkHandled(f.ctx, jordan, loan, day("2026-11-05"), accounts.DueItem{})) // twice is fine
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = 'due.handled'`, loan); n != 1 {
		t.Fatalf("history rows = %d, want 1", n)
	}
	// Handled applies to everyone who sees the account.
	for _, who := range []money.PersonID{jordan, casey} {
		d := f.dueOn(f.dueFor(who, loan), "2026-11-05")
		if d.Overdue || !d.Handled {
			t.Fatalf("handled for %d: %+v", who, d)
		}
		o, err := f.svc.Overview(f.ctx, who, accounts.ViewOurs)
		if err != nil {
			t.Fatal(err)
		}
		if got := dueDates(o.Due); !slices.Equal(got, []string{"2026-12-05"}) {
			t.Fatalf("overview for %d = %v", who, got)
		}
	}
}

func TestDueOnFinanceDayBelongsToPrevious(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	f.days(jordan, 1, 15)
	on15 := f.card(jordan, "Due 15", 15)
	f.balance(on15, "2026-12-01", -10000)
	f.balance(on15, "2026-12-15", -99900)
	d := f.dueOn(f.dueFor(jordan, on15), "2026-12-15")
	if !d.FinanceDay.Equal(day("2026-12-01")) || d.Amount != 10000 {
		t.Fatalf("due on a finance day: %+v", d)
	}
	on16 := f.loan(jordan, "Due 16", 16, 500)
	if d := f.dueOn(f.dueFor(jordan, on16), "2026-12-16"); !d.FinanceDay.Equal(day("2026-12-15")) {
		t.Fatalf("due the day after: %+v", d)
	}
}

func TestDueForPrivacy(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan, riley := f.person("Jordan"), f.person("Riley")
	card := f.card(jordan, "Card", 10)
	if _, err := f.svc.DueFor(f.ctx, riley, card); !isNotFound(err) {
		t.Fatalf("not shared: %v", err)
	}
	if _, err := f.svc.DueFor(f.ctx, 0, card); !isNotFound(err) {
		t.Fatalf("administrator: %v", err)
	}
	checking := f.syncedAccount(jordan, accounts.KindChecking, "Checking")
	if items := f.dueFor(jordan, checking); len(items) != 0 {
		t.Fatalf("checking has no amounts due: %+v", items)
	}
	noDetails := f.syncedAccount(jordan, accounts.KindCard, "No details")
	f.balance(noDetails, "2026-12-01", -5000)
	if items := f.dueFor(jordan, noDetails); len(items) != 0 {
		t.Fatalf("card without details: %+v", items)
	}
}

func dueDates(items []accounts.Due) []string {
	out := []string{}
	for _, d := range items {
		out = append(out, d.DueOn.Format("2006-01-02"))
	}
	return out
}

func TestHandledItemTakesNoPayments(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-12")
	jordan := f.person("Jordan")
	f.days(jordan, 1)
	loan := f.loan(jordan, "Loan", 5, 20000)
	f.exec(`update accounts set created_at = '2026-11-01T00:00:00Z' where id = $1`, loan)
	f.check(f.svc.MarkHandled(f.ctx, jordan, loan, day("2026-11-05"), accounts.DueItem{}))
	f.payment(loan, jordan, "2026-12-03", -20000)
	items := f.dueFor(jordan, loan)
	if nov := f.dueOn(items, "2026-11-05"); nov.Paid != 0 || !nov.Handled {
		t.Fatalf("november: %+v", nov)
	}
	if dec := f.dueOn(items, "2026-12-05"); dec.Paid != 20000 || !dec.Covered {
		t.Fatalf("december: %+v", dec)
	}
}

func TestCardWithoutBalanceNotListed(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	f.days(jordan, 1)
	card := f.card(jordan, "Card", 10)
	f.balance(card, "2026-12-05", -150000) // after the finance day
	f.must(f.svc.AddPromotion(f.ctx, jordan, card, accounts.PromotionInput{
		Name: "Sofa", PurchaseOn: day("2026-06-15"), EndOn: day("2027-06-15"),
		PaymentCents: 10000, PostPromoRateBP: 2699, Balance: 100000, PurchaseCents: 100000}))
	// R39: no balance on December 1, so the promotion's payment alone does
	// not list it.
	if items := f.dueFor(jordan, card); len(items) != 0 {
		t.Fatalf("items = %+v", items)
	}
}

func TestDueSinceIsLastPaymentOnOrBeforeItsDueDate(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-12")
	jordan := f.person("Jordan")
	loan := f.loan(jordan, "Loan", 5, 20000)
	f.exec(`update accounts set created_at = '2026-10-01T00:00:00Z' where id = $1`, loan)
	f.payment(loan, jordan, "2026-10-20", -20000)
	f.payment(loan, jordan, "2026-11-28", -20000) // after November's due date
	items := f.dueFor(jordan, loan)
	// October has no payment on or before it: the due date before it.
	if oct := f.dueOn(items, "2026-10-05"); !oct.SinceOn.Equal(day("2026-09-05")) {
		t.Fatalf("october since = %s", oct.SinceOn)
	}
	// November ignores the later payment.
	if nov := f.dueOn(items, "2026-11-05"); !nov.SinceOn.Equal(day("2026-10-20")) {
		t.Fatalf("november since = %s", nov.SinceOn)
	}
	if dec := f.dueOn(items, "2026-12-05"); !dec.SinceOn.Equal(day("2026-11-28")) {
		t.Fatalf("december since = %s", dec.SinceOn)
	}
}

func TestDueCarriesItsPlannedPayment(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	f.days(jordan, 1, 15)
	card := f.card(jordan, "Card", 10)
	f.balance(card, "2026-12-01", -50000)
	if d := f.dueOn(f.dueFor(jordan, card), "2026-12-10"); d.Planned != nil {
		t.Fatalf("no plan: %+v", d)
	}
	f.check(f.svc.SetPlannedPayment(f.ctx, jordan, card, day("2026-12-10"), ptr[money.Cents](20000)))
	if d := f.dueOn(f.dueFor(jordan, card), "2026-12-10"); d.Planned == nil || *d.Planned != 20000 {
		t.Fatalf("planned: %+v", d)
	}
}

// payoffItems returns the payoff items in a due list.
func payoffItems(items []accounts.Due) []accounts.Due {
	var out []accounts.Due
	for _, d := range items {
		if d.Payoff {
			out = append(out, d)
		}
	}
	return out
}

// lookAheadOf returns the look-ahead items of who's own panel that pay acct.
func (f *linkFixture) lookAheadOf(acct int64) []budget.Item {
	f.t.Helper()
	var out []budget.Item
	for _, g := range f.panelDay(f.financeDay(f.jordan, ""), f.jordan).LookAheadItems {
		for _, it := range g {
			if it.Kind == budget.ItemDue && it.RefID == acct {
				out = append(out, it)
			}
		}
	}
	return out
}

// Review Focus 1: a $150.00 payment due on the 15th and a payoff on the
// 10th. One payoff item on the 10th for the predicted balance, nothing on
// the 15th, and the look-ahead takes the money off once.
func TestPayoffReplacesThatMonthsPayment(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-01")
	f.days(f.jordan, 1)
	f.balance(f.everyday, "2026-12-01", 500000)
	sofa := f.manualOf(f.jordan, accounts.KindPromotion, "Sofa", -100000, "2026-12-01")
	f.check(f.svc.SetDetails(f.ctx, f.jordan, sofa, accounts.Details{DueDay: 15, PaymentCents: ptr[money.Cents](15000),
		PromoEndOn: ptr(day("2027-01-20")), PostPromoRateBP: ptr[money.RateBP](2699),
		PurchaseOn: ptr(day("2026-06-01")), PurchaseCents: ptr[money.Cents](150000), PayoffDays: ptr(10)}))
	f.payment(sofa, f.jordan, "2026-12-14", -15000)
	f.today("2027-01-05")

	items := f.dueFor(f.jordan, sofa)
	if got := dueDates(items); !slices.Equal(got, []string{"2026-12-15", "2027-01-10"}) {
		t.Fatalf("due dates = %v, want Dec 15 and the Jan 10 payoff only", got)
	}
	if d := f.dueOn(items, "2026-12-15"); d.Payoff || d.Amount != 15000 || !d.Covered {
		t.Fatalf("Dec 15 = %+v", d)
	}
	d := f.dueOn(items, "2027-01-10")
	if !d.Payoff || d.PromotionID != nil || d.Amount != 85000 || !d.Predicted || d.Covered || d.Kind != accounts.KindPromotion {
		t.Fatalf("payoff = %+v, want 85000 predicted", d)
	}
	la := f.lookAheadOf(sofa)
	if len(la) != 1 || !la[0].On.Equal(day("2027-01-10")) || la[0].Amount != -85000 {
		t.Fatalf("look-ahead = %+v, want the payoff once", la)
	}
	// The payoff date can be marked handled once it has passed.
	f.today("2027-01-12")
	f.check(f.svc.MarkHandled(f.ctx, f.jordan, sofa, day("2027-01-10"), accounts.DueItem{Payoff: true}))
	if d := f.dueOn(f.dueFor(f.jordan, sofa), "2027-01-10"); !d.Handled || d.Overdue {
		t.Fatalf("handled payoff = %+v", d)
	}
}

// Review Focus 2: $900.00 left, $300.00 a month, three due dates before the
// payoff date. No payoff item.
func TestNoPayoffWhenPaymentsClearIt(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	tv := f.manualOf(jordan, accounts.KindPromotion, "TV", -90000, "2027-01-01")
	f.check(f.svc.SetDetails(f.ctx, jordan, tv, accounts.Details{DueDay: 15, PaymentCents: ptr[money.Cents](30000),
		PromoEndOn: ptr(day("2027-05-10")), PostPromoRateBP: ptr[money.RateBP](2699),
		PurchaseOn: ptr(day("2026-12-20")), PurchaseCents: ptr[money.Cents](90000), PayoffDays: ptr(30)}))
	p := f.plans(jordan, tv)
	if len(p) != 1 || p[0].PayoffOn == nil || !p[0].PayoffOn.Equal(day("2027-04-10")) || p[0].PayoffAmount != 0 || p[0].NeedsPayoff {
		t.Fatalf("plan = %+v, want no payoff needed", p)
	}
	for _, on := range []string{"2027-01-14", "2027-02-14", "2027-03-14"} {
		f.payment(tv, jordan, on, -30000)
	}
	f.today("2027-04-05")
	if got := payoffItems(f.dueFor(jordan, tv)); len(got) != 0 {
		t.Fatalf("payoff items = %+v, want none", got)
	}
	if p := f.plans(jordan, tv); p[0].Remaining != 0 || p[0].NeedsPayoff {
		t.Fatalf("plan = %+v", p[0])
	}
}

// A card with a promotion: the card's item after the payoff date leaves the
// promotion's payment out, and the payoff is its own item.
func TestPayoffInsideACard(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	f.days(jordan, 1)
	card := f.card(jordan, "Card", 10)
	p, err := f.svc.AddPromotion(f.ctx, jordan, card, accounts.PromotionInput{Name: "Laptop", PurchaseOn: day("2026-06-15"),
		EndOn: day("2027-04-20"), PaymentCents: 10000, PostPromoRateBP: 2699, Balance: 50000, PurchaseCents: 120000, PayoffDays: ptr(15)})
	f.check(err)
	f.balance(card, "2027-03-01", -80000)
	f.balance(card, "2027-04-01", -60000)
	f.payment(card, jordan, "2027-03-05", -60000)
	f.today("2027-04-03")

	items := f.dueFor(jordan, card)
	if got := dueDates(items); !slices.Equal(got, []string{"2027-03-10", "2027-04-05", "2027-04-10"}) {
		t.Fatalf("due dates = %v", got)
	}
	// Mar 10: 30000 left on the promotion on Mar 1, so 50000 outside plus
	// its payment.
	if d := f.dueOn(items, "2027-03-10"); d.Amount != 60000 || d.Payoff || !d.Covered {
		t.Fatalf("Mar 10 = %+v", d)
	}
	// The payoff: 20000 left after the Jan 10, Feb 10 and Mar 10 payments.
	d := f.dueOn(items, "2027-04-05")
	if !d.Payoff || d.PromotionID == nil || *d.PromotionID != p.ID || d.Amount != 20000 || !d.Predicted || d.Covered {
		t.Fatalf("payoff = %+v", d)
	}
	// Apr 10: what is owed outside the promotion, without its payment.
	if d := f.dueOn(items, "2027-04-10"); d.Payoff || d.Amount != 40000 {
		t.Fatalf("Apr 10 = %+v, want 40000", d)
	}
	f.payment(card, jordan, "2027-04-02", -20000)
	if d := f.dueOn(f.dueFor(jordan, card), "2027-04-05"); !d.Payoff || d.Paid != 20000 || !d.Covered {
		t.Fatalf("paid payoff = %+v", d)
	}
}

// The look-ahead pays the promotion until its payoff date, then the payoff
// once, then nothing.
func TestLookAheadSubtractsPayoffOnce(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-01")
	f.days(f.jordan, 1)
	f.balance(f.everyday, "2026-12-01", 500000)
	sofa := f.manualOf(f.jordan, accounts.KindPromotion, "Sofa", -100000, "2026-12-01")
	f.check(f.svc.SetDetails(f.ctx, f.jordan, sofa, accounts.Details{DueDay: 10, PaymentCents: ptr[money.Cents](10000),
		PromoEndOn: ptr(day("2027-04-20")), PostPromoRateBP: ptr[money.RateBP](2699),
		PurchaseOn: ptr(day("2026-06-01")), PurchaseCents: ptr[money.Cents](150000), PayoffDays: ptr(20)}))
	f.payment(sofa, f.jordan, "2026-12-09", -10000)
	f.today("2026-12-16")

	plan := f.plans(f.jordan, sofa)[0]
	if plan.PayoffOn == nil || !plan.PayoffOn.Equal(day("2027-03-31")) || plan.PayoffAmount != 60000 {
		t.Fatalf("plan = %+v, want 60000 on 2027-03-31", plan)
	}
	la := f.lookAheadOf(sofa)
	type row struct {
		on     string
		amount money.Cents
		label  string
	}
	var got []row
	for _, it := range la {
		got = append(got, row{it.On.Format("2006-01-02"), it.Amount, it.Label})
	}
	want := []row{{"2027-01-10", -10000, "Sofa"}, {"2027-02-10", -10000, "Sofa"}, {"2027-03-10", -10000, "Sofa"},
		{"2027-03-31", -60000, "Sofa payoff"}}
	if !slices.Equal(got, want) {
		t.Fatalf("look-ahead = %+v, want %+v", got, want)
	}
	if last := la[len(la)-1]; !last.Predicted {
		t.Fatalf("payoff item = %+v, want predicted", last)
	}
}

// An installment linked before its due date is already in the balance, so
// the payoff does not take it off again.
func TestPayoffCountsAnEarlyInstallmentOnce(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-01")
	f.days(f.jordan, 1)
	sofa := f.manualOf(f.jordan, accounts.KindPromotion, "Sofa", -100000, "2026-12-01")
	f.check(f.svc.SetDetails(f.ctx, f.jordan, sofa, accounts.Details{DueDay: 10, PaymentCents: ptr[money.Cents](10000),
		PromoEndOn: ptr(day("2027-04-20")), PostPromoRateBP: ptr[money.RateBP](2699),
		PurchaseOn: ptr(day("2026-06-01")), PurchaseCents: ptr[money.Cents](150000), PayoffDays: ptr(20)}))
	f.payment(sofa, f.jordan, "2026-12-08", -10000) // the Dec 10 installment
	f.today("2026-12-09")
	// 90000 left; Jan 10, Feb 10 and Mar 10 still to pay.
	if p := f.plans(f.jordan, sofa)[0]; p.Remaining != 90000 || p.PayoffAmount != 60000 {
		t.Fatalf("plan = %+v, want 60000 to pay off", p)
	}
}

// The payoff item, read on its finance day, does not take off an
// installment linked on that day before the installment's due date.
func TestPayoffItemCountsAnEarlyInstallmentOnce(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-01")
	jordan := f.person("Jordan")
	f.days(jordan, 1)
	sofa := f.manualOf(jordan, accounts.KindPromotion, "Sofa", -100000, "2026-12-01")
	f.check(f.svc.SetDetails(f.ctx, jordan, sofa, accounts.Details{DueDay: 5, PaymentCents: ptr[money.Cents](10000),
		PromoEndOn: ptr(day("2027-02-09")), PostPromoRateBP: ptr[money.RateBP](2699),
		PurchaseOn: ptr(day("2026-06-01")), PurchaseCents: ptr[money.Cents](150000), PayoffDays: ptr(30)}))
	f.payment(sofa, jordan, "2026-12-04", -10000) // Dec 5
	f.payment(sofa, jordan, "2027-01-01", -10000) // Jan 5
	f.today("2027-01-03")

	items := f.dueFor(jordan, sofa)
	if got := dueDates(items); !slices.Equal(got, []string{"2026-12-05", "2027-01-05", "2027-01-10"}) {
		t.Fatalf("due dates = %v", got)
	}
	if d := f.dueOn(items, "2027-01-05"); !d.Covered {
		t.Fatalf("Jan 5 = %+v, want covered", d)
	}
	if d := f.dueOn(items, "2027-01-10"); !d.Payoff || d.Amount != 80000 {
		t.Fatalf("payoff = %+v, want 80000", d)
	}
	if p := f.plans(jordan, sofa)[0]; p.PayoffAmount != 80000 {
		t.Fatalf("plan = %+v, want 80000", p)
	}
}

// A payoff date before a card's next due date does not push that due date
// out of the list.
func TestPayoffKeepsTheNextDueDate(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	f.days(jordan, 1, 10)
	card := f.card(jordan, "Card", 15)
	f.balance(card, "2027-01-01", -50000)
	f.must(f.svc.AddPromotion(f.ctx, jordan, card, accounts.PromotionInput{Name: "Desk", PurchaseOn: day("2026-06-15"),
		EndOn: day("2027-01-18"), PaymentCents: 5000, PostPromoRateBP: 2699, Balance: 20000, PurchaseCents: 30000, PayoffDays: ptr(10)}))
	items := f.dueFor(jordan, card)
	got := dueDates(items)
	if !slices.Contains(got, "2027-01-08") || !slices.Contains(got, "2027-01-15") {
		t.Fatalf("due dates = %v, want the Jan 8 payoff and the Jan 15 due date", got)
	}
}

// A payoff on a card's due date has its own handled mark: marking the card's
// payment handled leaves the payoff overdue, and the other way round.
func TestPayoffHandledApartFromTheCardPayment(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	f.days(jordan, 1)
	card := f.card(jordan, "Card", 10)
	p, err := f.svc.AddPromotion(f.ctx, jordan, card, accounts.PromotionInput{Name: "Laptop", PurchaseOn: day("2026-06-15"),
		EndOn: day("2027-04-20"), PaymentCents: 10000, PostPromoRateBP: 2699, Balance: 50000, PurchaseCents: 120000, PayoffDays: ptr(10)})
	f.check(err)
	f.balance(card, "2027-03-01", -80000)
	f.balance(card, "2027-04-01", -60000)
	f.today("2027-04-12")

	both := func() (regular, payoff accounts.Due) {
		t.Helper()
		for _, d := range f.dueFor(jordan, card) {
			if !d.DueOn.Equal(day("2027-04-10")) {
				continue
			}
			if d.Payoff {
				payoff = d
			} else {
				regular = d
			}
		}
		if !payoff.Payoff || regular.Amount == 0 {
			t.Fatalf("Apr 10 items: regular %+v, payoff %+v", regular, payoff)
		}
		return regular, payoff
	}
	if r, po := both(); r.Handled || po.Handled || !r.Overdue || !po.Overdue {
		t.Fatalf("before: regular %+v, payoff %+v", r, po)
	}
	var v *accounts.ValidationError
	for _, bad := range []accounts.DueItem{{Payoff: true}, {PromotionID: &p.ID}, {Payoff: true, PromotionID: ptr[int64](p.ID + 99)}} {
		if err := f.svc.MarkHandled(f.ctx, jordan, card, day("2027-04-10"), bad); !errors.As(err, &v) {
			t.Fatalf("mark %+v handled: %v, want a ValidationError", bad, err)
		}
	}
	f.check(f.svc.MarkHandled(f.ctx, jordan, card, day("2027-04-10"), accounts.DueItem{}))
	if r, po := both(); !r.Handled || po.Handled || !po.Overdue {
		t.Fatalf("card payment handled: regular %+v, payoff %+v", r, po)
	}
	f.check(f.svc.MarkHandled(f.ctx, jordan, card, day("2027-04-10"), accounts.DueItem{Payoff: true, PromotionID: &p.ID}))
	if r, po := both(); !r.Handled || !po.Handled || po.Overdue {
		t.Fatalf("both handled: regular %+v, payoff %+v", r, po)
	}
}

// A payoff item names its promotion; a regular item names none.
func TestPayoffItemNamesItsPromotion(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-04-03")
	jordan := f.person("Jordan")
	f.days(jordan, 1)
	card := f.card(jordan, "Card", 10)
	f.must(f.svc.AddPromotion(f.ctx, jordan, card, accounts.PromotionInput{Name: "Laptop", PurchaseOn: day("2026-06-15"),
		EndOn: day("2027-04-20"), PaymentCents: 10000, PostPromoRateBP: 2699, Balance: 50000, PurchaseCents: 120000, PayoffDays: ptr(15)}))
	f.balance(card, "2027-04-01", -60000)
	for _, d := range f.dueFor(jordan, card) {
		if want := map[bool]string{true: "Laptop", false: ""}[d.Payoff]; d.PromotionName != want {
			t.Fatalf("item %+v names %q, want %q", d, d.PromotionName, want)
		}
	}
	if len(payoffItems(f.dueFor(jordan, card))) != 1 {
		t.Fatal("want one payoff item")
	}
}
