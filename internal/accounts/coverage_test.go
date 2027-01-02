package accounts_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/simplefin"
)

// result is the part of a payoff the check decides, for comparing.
func result(p accounts.CoveragePayoff) string {
	return fmt.Sprintf("%s covered=%v left=%d short=%d predicted=%v", p.Name, p.Covered, p.Left, p.Short, p.ResultPredicted)
}

// wantSample checks the cover of an account against the sample. Every result is
// predicted: a card promotion's payoff amount takes off the payments due before it.
func wantSample(t *testing.T, c accounts.CoverageAccount) {
	t.Helper()
	wantResults(t, c, "Couch promo covered=true left=1461012 short=0 predicted=true",
		"Appliance promo covered=true left=541012 short=0 predicted=true",
		"Furnace promo covered=false left=0 short=119988 predicted=true")
	if c.Balance != 1845012 || c.Predicted || c.Short != 119988 || c.ShortCount != 1 || !c.ShortPredicted {
		t.Fatalf("cover = %+v, want 119988 short in 1", c)
	}
}

func wantResults(t *testing.T, c accounts.CoverageAccount, want ...string) {
	t.Helper()
	got := []string{}
	for _, p := range c.Payoffs {
		got = append(got, result(p))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s: payoffs =\n%s\nwant\n%s", c.Name, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// cover returns the cover check of one savings account.
func (f *dueFixture) cover(who money.PersonID, savings int64) accounts.CoverageAccount {
	f.t.Helper()
	c := f.coverage(who)
	i := slices.IndexFunc(c.Accounts, func(a accounts.CoverageAccount) bool { return a.ID == savings })
	if i < 0 {
		f.t.Fatalf("accounts = %+v, want %d among them", c.Accounts, savings)
	}
	return c.Accounts[i]
}

// promotion makes a promotion account that owes owed, with no payments before its payoff on on.
func (f *dueFixture) promotion(who money.PersonID, name, on string, owed money.Cents) int64 {
	f.t.Helper()
	acct := f.manualOf(who, accounts.KindPromotion, name, -owed, "2027-01-01")
	f.check(f.svc.SetDetails(f.ctx, who, acct, accounts.Details{DueDay: day(on).Day(), PaymentCents: ptr[money.Cents](1000),
		PromoEndOn: ptr(day(on).AddDate(0, 0, 10)), PostPromoRateBP: ptr[money.RateBP](2699), PayoffDays: ptr(10)}))
	return acct
}

func TestCoverageOrder(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	sav := f.manualOf(jordan, accounts.KindSavings, "Savings", 100000, "2027-01-01")
	// Both cards pay off on Mar 12: account name first, case ignored, then
	// promotion name.
	beta := f.card(jordan, "beta store card", 10)
	alpha := f.card(jordan, "Alpha Card", 10)
	for _, c := range []struct {
		card int64
		name string
	}{{beta, "Lamp"}, {alpha, "Rug"}, {alpha, "Chair"}} {
		_, err := f.svc.AddPromotion(f.ctx, jordan, c.card, accounts.PromotionInput{Name: c.name, PurchaseOn: day("2026-06-15"),
			EndOn: day("2027-03-22"), PaymentCents: 1000, PostPromoRateBP: 2699, Balance: 50000, PurchaseCents: 60000, PayoffDays: ptr(10)})
		f.check(err)
	}
	c := f.cover(jordan, sav)
	var got []string
	for _, p := range c.Payoffs {
		got = append(got, p.AccountName+"/"+p.Name)
	}
	if want := "Alpha Card/Chair, Alpha Card/Rug, beta store card/Lamp"; strings.Join(got, ", ") != want {
		t.Fatalf("order = %v, want %s", got, want)
	}
}

func (f *dueFixture) coverage(who money.PersonID) accounts.Coverage {
	f.t.Helper()
	c, err := f.svc.SavingsCoverage(f.ctx, who)
	if err != nil {
		f.t.Fatal(err)
	}
	return c
}

// sampleCard makes Jordan's card, due on the 10th, with the sample's three
// promotions, each paid off 10 days before its end at $100.00 a month. On
// 2027-01-05 each balance is its payoff amount plus the payments due before
// its payoff date: 3, 7 and 13 of them.
func (f *dueFixture) sampleCard(who money.PersonID) int64 {
	f.t.Helper()
	card := f.card(who, "Store card", 10)
	for _, p := range []struct {
		name    string
		end     string
		balance money.Cents
	}{
		{"Couch promo", "2027-03-22", 384000 + 3*10000},
		{"Appliance promo", "2027-08-13", 920000 + 7*10000},
		{"Furnace promo", "2028-01-30", 661000 + 13*10000},
	} {
		_, err := f.svc.AddPromotion(f.ctx, who, card, accounts.PromotionInput{Name: p.name, PurchaseOn: day("2026-06-15"),
			EndOn: day(p.end), PaymentCents: 10000, PostPromoRateBP: 2699, Balance: p.balance, PurchaseCents: 1500000, PayoffDays: ptr(10)})
		f.check(err)
	}
	return card
}

func TestSavingsCoverage(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	card := f.sampleCard(jordan)
	if c := f.coverage(jordan); len(c.Accounts) != 0 || len(c.Pick) != 0 {
		t.Fatalf("without savings = %+v, want nothing", c)
	}

	sav := f.manualOf(jordan, accounts.KindSavings, "Savings", 1845012, "2027-01-01")
	hidden := f.manualOf(jordan, accounts.KindSavings, "Hidden savings", 500000, "2027-01-01")
	f.exec(`update accounts set hidden = true where id = $1`, hidden)
	euro := f.manualOf(jordan, accounts.KindSavings, "Euro savings", 500000, "2027-01-01")
	f.exec(`update accounts set currency = 'EUR' where id = $1`, euro)

	// The only savings account there is pays them off: not the hidden one or the euro one.
	all := f.coverage(jordan)
	if len(all.Accounts) != 1 || all.Accounts[0].ID != sav || all.Accounts[0].Name != "Savings" || all.Accounts[0].Deposit != nil || len(all.Pick) != 0 {
		t.Fatalf("coverage = %+v, want Savings alone", all)
	}
	c := all.Accounts[0]
	wantSample(t, c)
	for i, p := range c.Payoffs {
		if p.AccountID != card || p.AccountName != "Store card" || p.PromotionID == nil ||
			p.Key != fmt.Sprintf("p%d", *p.PromotionID) || p.AmountUnknown || !p.Predicted || p.Anonymous ||
			p.PayoffAccountID == nil || *p.PayoffAccountID != sav {
			t.Errorf("payoff %d = %+v", i, p)
		}
	}
	if !c.Payoffs[2].On.Equal(day("2028-01-20")) || c.Payoffs[2].Amount != 661000 {
		t.Fatalf("furnace = %+v, want 661000 on 2028-01-20", c.Payoffs[2])
	}
}

// A promotion in another currency is left out: US dollars are the only
// currency in totals.
func TestCoverageLeavesOutOtherCurrencies(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	sav := f.manualOf(jordan, accounts.KindSavings, "Savings", 1845012, "2027-01-01")
	f.sampleCard(jordan)
	euroCard := f.card(jordan, "Euro card", 10)
	f.exec(`update accounts set currency = 'EUR' where id = $1`, euroCard)
	_, err := f.svc.AddPromotion(f.ctx, jordan, euroCard, accounts.PromotionInput{Name: "Bike promo", PurchaseOn: day("2026-06-15"),
		EndOn: day("2027-05-22"), PaymentCents: 10000, PostPromoRateBP: 2699, Balance: 300000, PurchaseCents: 400000, PayoffDays: ptr(10)})
	f.check(err)
	euroSofa := f.manualOf(jordan, accounts.KindPromotion, "Euro sofa", -150000, "2027-01-01")
	f.check(f.svc.SetDetails(f.ctx, jordan, euroSofa, sofaDetails()))
	f.exec(`update accounts set currency = 'EUR' where id = $1`, euroSofa)
	wantSample(t, f.cover(jordan, sav))
}

func TestCoverageLeavesOut(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	sav := f.manualOf(jordan, accounts.KindSavings, "Savings", 1000000, "2027-01-01")
	// Paid off: nothing left.
	paid := f.manualOf(jordan, accounts.KindPromotion, "Paid", 0, "2027-01-01")
	f.check(f.svc.SetDetails(f.ctx, jordan, paid, sofaDetails()))
	// $200.00 left at $100.00 on Jan 15 and Feb 15, paid off Mar 2.
	cleared := f.manualOf(jordan, accounts.KindPromotion, "Cleared", -20000, "2027-01-01")
	f.check(f.svc.SetDetails(f.ctx, jordan, cleared, with(sofaDetails(), func(d *accounts.Details) {
		d.PaymentCents, d.PromoEndOn, d.PayoffDays = ptr[money.Cents](10000), ptr(day("2027-03-12")), ptr(10)
	})))
	// A card promotion whose payoff item (Apr 5) is marked handled.
	card, promo := f.laptopCard(jordan)
	// Without payoff days: the end date and the predicted balance then.
	// $1,500.00 less $50.00 on each 15th before Jan 15, 2028.
	sofa := f.manualOf(jordan, accounts.KindPromotion, "Sofa", -150000, "2027-01-01")
	f.check(f.svc.SetDetails(f.ctx, jordan, sofa, with(sofaDetails(), func(d *accounts.Details) { d.PayoffDays = nil })))

	names := func(c accounts.CoverageAccount) []string {
		var out []string
		for _, p := range c.Payoffs {
			out = append(out, p.Name)
		}
		return out
	}
	if got := names(f.cover(jordan, sav)); strings.Join(got, ",") != "Laptop,Sofa" {
		t.Fatalf("payoffs = %v, want Laptop and Sofa", got)
	}
	f.today("2027-04-07")
	// The cleared promotion was paid as planned.
	f.payment(cleared, jordan, "2027-01-14", -10000)
	f.payment(cleared, jordan, "2027-02-14", -10000)
	f.check(f.svc.MarkHandled(f.ctx, jordan, card, day("2027-04-05"), accounts.DueItem{Payoff: true, PromotionID: &promo.ID}))
	c := f.cover(jordan, sav)
	if len(c.Payoffs) != 1 {
		t.Fatalf("payoffs = %v, want only Sofa", names(c))
	}
	s := c.Payoffs[0]
	if s.AccountID != sofa || s.PromotionID != nil || s.Key != fmt.Sprintf("a%d", sofa) || s.Name != "Sofa" ||
		!s.On.Equal(day("2028-01-15")) || !s.Predicted || !s.Covered {
		t.Fatalf("sofa = %+v, want the end date, predicted", s)
	}
	// The plan's amount at the end date, less the predicted payments.
	plan := f.plans(jordan, sofa)[0]
	if s.Amount != plan.PayoffAmount+plan.Overdue || s.Amount <= 0 || s.Amount >= 150000 {
		t.Fatalf("sofa amount = %d, want the plan's %d", s.Amount, plan.PayoffAmount+plan.Overdue)
	}
}

// Money in transit: Jordan moves savings out to pay the
// Furnace off before the payment posts. The check shows a shortfall until
// the payoff item is marked handled.
func TestHandledPayoffLeavesCoverage(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	savings := f.manualOf(jordan, accounts.KindSavings, "Savings", 1000000, "2027-01-01")
	furnace := f.manualOf(jordan, accounts.KindPromotion, "Furnace promo", -661000, "2027-01-01")
	f.check(f.svc.SetDetails(f.ctx, jordan, furnace, with(sofaDetails(), func(d *accounts.Details) {
		d.PaymentCents, d.PromoEndOn, d.PayoffDays = ptr[money.Cents](10000), ptr(day("2027-01-30")), ptr(10)
	})))
	if c := f.cover(jordan, savings); len(c.Payoffs) != 1 || !c.Payoffs[0].Covered {
		t.Fatalf("before = %+v, want the furnace covered", c)
	}
	f.today("2027-01-21")
	f.check(f.svc.Confirm(f.ctx, jordan, savings, nil, day("2027-01-21"), 400000))
	c := f.cover(jordan, savings)
	if len(c.Payoffs) != 1 || c.Payoffs[0].Covered || c.ShortCount != 1 || c.Short <= 0 {
		t.Fatalf("after moving the money = %+v, want the furnace short", c)
	}
	f.check(f.svc.MarkHandled(f.ctx, jordan, furnace, day("2027-01-20"), accounts.DueItem{Payoff: true}))
	if c := f.cover(jordan, savings); len(c.Payoffs) != 0 || c.ShortCount != 0 || c.Balance != 400000 {
		t.Fatalf("once handled = %+v, want no payoffs", c)
	}
}

// TestCoverPredicted: a result is predicted when anything up to it is predicted or not known.
func TestCoverPredicted(t *testing.T) {
	t.Parallel()
	payoffs := func(change func([]accounts.CoveragePayoff)) accounts.CoverageAccount {
		p := []accounts.CoveragePayoff{{Name: "Couch", On: day("2027-02-01"), Amount: 1000}, {Name: "Bike", On: day("2027-03-01"), Amount: 1000},
			{Name: "Rug", On: day("2027-04-01"), Amount: 1000}}
		change(p)
		return accounts.CoverageAccount{Balance: 2500, Payoffs: p}
	}
	none := func([]accounts.CoveragePayoff) {}
	for _, tc := range []struct {
		name    string
		account accounts.CoverageAccount
		out     *time.Time
		want    string // of each payoff: p for predicted, e for exact, - for no result
		short   bool
	}{
		{"all exact", payoffs(none), nil, "eee", false},
		{"predicted amount", payoffs(func(p []accounts.CoveragePayoff) { p[1].Predicted = true }), nil, "epp", true},
		{"unknown amount", payoffs(func(p []accounts.CoveragePayoff) { p[1].Amount, p[1].AmountUnknown = 0, true }), nil, "e-p", false},
		{"predicted money out", payoffs(none), ptr(day("2027-03-01")), "epp", true},
		{"predicted money out after the last", payoffs(none), ptr(day("2027-04-02")), "eee", false},
		{"predicted balance", func() accounts.CoverageAccount { c := payoffs(none); c.Predicted = true; return c }(), nil, "ppp", true},
	} {
		c := accounts.WalkCover(tc.account, tc.out, day("2027-01-05"))
		got := ""
		for _, p := range c.Payoffs {
			switch {
			case p.AmountUnknown && (p.Covered || p.Short != 0 || p.Left != 0 || p.ResultPredicted):
				t.Errorf("%s: unknown payoff = %+v, want no result", tc.name, p)
			case p.AmountUnknown:
				got += "-"
			case p.ResultPredicted:
				got += "p"
			default:
				got += "e"
			}
		}
		if got != tc.want || c.ShortPredicted != tc.short {
			t.Errorf("%s: predicted %s, short predicted %v, want %s and %v", tc.name, got, c.ShortPredicted, tc.want, tc.short)
		}
	}
}

// TestCoverIsTheSameForEveryone: the deposit repeats on Jordan's finance days and Casey's
// bill is paid from the account, so both read one answer. Casey, who cannot see the
// promotions, reads them without names.
func TestCoverIsTheSameForEveryone(t *testing.T) {
	t.Parallel()
	f := newDepositFixture(t)
	f.balance(f.savings, "2027-01-16", 50000)
	f.days(f.casey, 5)
	f.addBill(f.casey, f.paidFrom(phone("2027-02-10"), f.savings))
	desk := f.promotion(f.jordan, "Desk", "2027-02-20", 90000)
	lamp := f.promotion(f.jordan, "Lamp", "2027-03-10", 80000)

	// Until Feb 20: $500.00, the $200.00 of this period and of Feb 1 and 15, less the phone.
	// The desk's payment on Jan 20 comes before its payoff. The lamp's on Jan 10 is overdue.
	want := []string{"Desk covered=true left=14500 short=0 predicted=true", "Lamp covered=false left=0 short=51000 predicted=true"}
	jordans := f.cover(f.jordan, f.savings)
	wantResults(t, jordans, want...)
	if jordans.Deposit == nil || *jordans.Deposit != 20000 || jordans.DepositStopped || jordans.Short != 51000 || jordans.ShortCount != 1 {
		t.Fatalf("cover = %+v, want a deposit of 20000 and 51000 short in 1", jordans)
	}

	caseys := f.cover(f.casey, f.savings)
	for i, p := range caseys.Payoffs {
		of := jordans.Payoffs[i]
		wantPayoff := accounts.CoveragePayoff{Anonymous: true, On: of.On, Amount: of.Amount, Predicted: of.Predicted, ResultPredicted: of.ResultPredicted,
			Covered: of.Covered, Left: of.Left, Short: of.Short, PayoffAccountID: p.PayoffAccountID}
		if p != wantPayoff || *p.PayoffAccountID != f.savings {
			t.Errorf("Casey's payoff = %+v, want %+v", p, wantPayoff)
		}
	}
	if len(caseys.Payoffs) != 2 || caseys.Short != 51000 || caseys.ShortCount != 1 || *caseys.Deposit != 20000 {
		t.Fatalf("Casey's cover = %+v, want the same sums", caseys)
	}
	// The warning is about promotions that Casey sees.
	if got := f.shortfalls(f.casey); len(got) != 0 {
		t.Fatalf("Casey's shortfalls = %+v, want none", got)
	}
	var conflict *accounts.ConflictError
	if err := f.svc.DismissShortfallWarning(f.ctx, f.casey); !errors.As(err, &conflict) || conflict.Reason != "No shortfall warning shows." {
		t.Fatalf("Casey dismisses a shortfall that does not show: %v", err)
	}
	f.share(lamp, f.casey, accounts.RightsView)
	f.share(desk, f.casey, accounts.RightsView)
	wantResults(t, f.cover(f.casey, f.savings), want...)
	if got := f.shortfalls(f.casey); len(got) != 1 || got[0].Message != "Lamp" || got[0].TotalShort != 51000 {
		t.Fatalf("Casey's shortfalls = %+v, want the lamp", got)
	}

	// Without finance days the deposit counts nothing.
	f.exec(`delete from finance_days where person_id = $1`, int64(f.jordan))
	for _, who := range []money.PersonID{f.jordan, f.casey} {
		if c := f.cover(who, f.savings); c.Deposit != nil || !c.DepositStopped || c.Payoffs[0].Short != 45500 {
			t.Fatalf("without finance days = %+v, want the desk 45500 short and the deposit stopped", c)
		}
	}
	f.check(f.svc.RemoveSavingsDeposit(f.ctx, f.jordan, f.savings))
	if c := f.cover(f.jordan, f.savings); c.DepositStopped {
		t.Fatalf("without a deposit = %+v, want none stopped", c)
	}
}

// TestCoverCountsOverdueOnce: the payments and the payoff of a promotion paid from its
// payoff account come to what it owes.
func TestCoverCountsOverdueOnce(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2027-01-16")
	rainy := f.savings(f.jordan, "Rainy day")
	sofa := f.manualOf(f.jordan, accounts.KindPromotion, "Sofa", -60000, "2026-12-20")
	f.enter(sofa, detailsFrom(rainy, accounts.Details{DueDay: 10, PaymentCents: cents(5000), PromoEndOn: ptr(day("2027-03-25")),
		PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(10)}))
	if p := f.plans(f.jordan, sofa)[0]; p.Overdue != 5000 {
		t.Fatalf("plan = %+v, want 5000 overdue", p)
	}
	wantResults(t, f.cover(f.jordan, rainy), "Sofa covered=true left=40000 short=0 predicted=true")
}

// TestOverdueCountsOnOneAccount: an overdue payment of a promotion that one account pays off
// does not come out of the Paid from account too.
func TestOverdueCountsOnOneAccount(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2027-01-16")
	a, b := f.savings(f.jordan, "A"), f.savings(f.jordan, "B")
	sofa := f.manualOf(f.jordan, accounts.KindPromotion, "Sofa", -50000, "2027-01-01")
	f.check(f.svc.SetDetails(f.ctx, f.jordan, sofa, detailsFrom(a, accounts.Details{DueDay: 10, PaymentCents: cents(5000), PromoEndOn: ptr(day("2027-02-18")),
		PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(10)})))
	desk := f.promotion(f.jordan, "Desk", "2027-02-20", 20000)
	f.check(f.svc.SetPayoffAccount(f.ctx, f.jordan, sofa, nil, &b))
	f.check(f.svc.SetPayoffAccount(f.ctx, f.jordan, desk, nil, &a))
	wantResults(t, f.cover(f.jordan, b), "Sofa covered=true left=50000 short=0 predicted=true")
	// The desk's own payment of $10.00 on Jan 20 comes off its payoff.
	wantResults(t, f.cover(f.jordan, a), "Desk covered=true left=81000 short=0 predicted=true")

	// A payoff with no known amount cannot have the overdue payment in it.
	f.exec(`delete from confirmed_balances where account_id = $1`, sofa)
	wantUnknown(t, f.cover(f.jordan, b).Payoffs[0], "Sofa", "2027-02-08")
	wantResults(t, f.cover(f.jordan, a), "Desk covered=true left=76000 short=0 predicted=true")
}

// readsOf counts the statements of a pool that have text in them.
type readsOf struct {
	text string
	n    atomic.Int64
}

func (c *readsOf) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	if strings.Contains(q.SQL, c.text) {
		c.n.Add(1)
	}
	return ctx
}

func (c *readsOf) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// TestCoverReadsEachAccountOnce: the plan of a promotion and its payments to come share one
// reading of its amounts due, which has a query or more for each due date.
func TestCoverReadsEachAccountOnce(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	rainy := f.savings(jordan, "Rainy day")
	for _, name := range []string{"Desk", "Lamp"} {
		promotion := f.promotion(jordan, name, "2027-03-01", 30000)
		f.exec(`update account_details set paid_from_account_id = $2 where account_id = $1`, promotion, rainy)
	}
	c := readsOf{text: "from planned_payments"} // once each time the amounts due are worked out
	cfg := f.db.Config()
	cfg.ConnConfig.Tracer = &c
	db, err := pgxpool.NewWithConfig(f.ctx, cfg)
	f.check(err)
	t.Cleanup(db.Close)
	_, err = accounts.NewService(db, f.box, &simplefin.Client{}, time.UTC, f.clk.now).SavingsCoverage(f.ctx, jordan)
	f.check(err)
	if got := c.n.Load(); got != 2 {
		t.Fatalf("the amounts due were read %d times for two promotions, want 2", got)
	}
}

// breakPlan makes the plan of a promotion account fail: back-interest refuses a purchase
// after the end date. fixPlan repairs it.
func (f *dueFixture) breakPlan(promotion int64) {
	f.t.Helper()
	f.exec(`update account_details set purchase_on = '2035-01-01', purchase_cents = 100000 where account_id = $1`, promotion)
}

func (f *dueFixture) fixPlan(promotion int64) {
	f.t.Helper()
	f.exec(`update account_details set purchase_on = null, purchase_cents = null where account_id = $1`, promotion)
}

// wantUnknown checks a payoff with no amount and no result.
func wantUnknown(t *testing.T, p accounts.CoveragePayoff, name, on string) {
	t.Helper()
	if p.Name != name || !p.On.Equal(day(on)) || !p.AmountUnknown || p.Amount != 0 || p.Predicted || p.Covered || p.Left != 0 || p.Short != 0 || p.ResultPredicted {
		t.Fatalf("payoff = %+v, want %s on %s, unknown", p, name, on)
	}
}

// TestCoverWithAPlanThatFails: the promotion is an unknown payoff, what comes after it is
// predicted, and the shortfall it may hide keeps its dismissal.
func TestCoverWithAPlanThatFails(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	rainy := f.savings(jordan, "Rainy day")
	desk := f.promotion(jordan, "Desk", "2027-02-05", 151000)
	f.check(f.svc.DismissShortfallWarning(f.ctx, jordan))
	lamp := f.promotion(jordan, "Lamp", "2027-03-01", 30000)
	f.breakPlan(desk)
	c := f.cover(jordan, rainy)
	if len(c.Payoffs) != 2 || c.ShortCount != 0 {
		t.Fatalf("cover = %+v, want the desk and the lamp", c)
	}
	wantUnknown(t, c.Payoffs[0], "Desk", "2027-02-05")
	if p := c.Payoffs[1]; p.AccountID != lamp || !p.Covered || !p.ResultPredicted {
		t.Fatalf("lamp = %+v, want covered, predicted", p)
	}
	if got := f.shortfalls(jordan); len(got) != 0 {
		t.Fatalf("shortfalls = %+v, want none", got)
	}
	if n := f.scalar(`select count(*) from shortfall_dismissals`); n != 1 {
		t.Fatalf("%d dismissals, want it kept", n)
	}
	f.fixPlan(desk)
	if c := f.cover(jordan, rainy); c.Payoffs[0].Short != 50000 {
		t.Fatalf("cover = %+v, want the desk 50000 short again", c)
	}
}

// TestCoverWhoseWalkFails: an account whose money out cannot be worked out stays in the
// answer, with its payoffs unknown.
func TestCoverWhoseWalkFails(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	rainy, vacation := f.savings(jordan, "Rainy day"), f.savings(jordan, "Vacation")
	desk, bed := f.promotion(jordan, "Desk", "2027-02-05", 150000), f.promotion(jordan, "Bed", "2027-02-01", 50000)
	f.check(f.svc.SetPayoffAccount(f.ctx, jordan, desk, nil, &rainy))
	f.check(f.svc.SetPayoffAccount(f.ctx, jordan, bed, nil, &vacation))
	f.check(f.svc.DismissShortfallWarning(f.ctx, jordan))
	broken := f.promotion(jordan, "Chair", "2027-04-01", 10000)
	f.exec(`update account_details set paid_from_account_id = $2 where account_id = $1`, broken, rainy)
	f.breakPlan(broken)
	c := f.cover(jordan, rainy)
	if len(c.Payoffs) != 1 || c.Balance != 100000 || c.Short != 0 || c.ShortCount != 0 || c.ShortPredicted {
		t.Fatalf("cover = %+v, want the desk alone, with no sums", c)
	}
	wantUnknown(t, c.Payoffs[0], "Desk", "2027-02-05")
	wantResults(t, f.cover(jordan, vacation), "Bed covered=true left=50000 short=0 predicted=false")
	if pick := f.coverage(jordan).Pick; len(pick) != 1 {
		t.Fatalf("pick = %+v, want the chair", pick)
	} else {
		wantUnknown(t, pick[0], "Chair", "2027-04-01")
	}
	f.attention(jordan)
	if n := f.scalar(`select count(*) from shortfall_dismissals`); n != 1 {
		t.Fatalf("%d dismissals, want it kept", n)
	}
}

// TestFailedWalkKeepsTheDismissal: no plan fails here, only a split bill without shares.
func TestFailedWalkKeepsTheDismissal(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2027-01-05")
	rainy := f.savings(f.jordan, "Rainy day")
	f.promotion(f.jordan, "Desk", "2027-02-20", 150000)
	f.addBill(f.jordan, f.shared(f.paidFrom(utilities("2027-01-10"), rainy)))
	f.moveTo("2027-01-10")
	f.check(f.svc.DismissShortfallWarning(f.ctx, f.jordan))
	f.exec(`delete from split_entry_portions`)
	wantUnknown(t, f.cover(f.jordan, rainy).Payoffs[0], "Desk", "2027-02-20")
	if n := f.scalar(`select count(*) from shortfall_dismissals`); n != 1 {
		t.Fatalf("%d dismissals, want it kept", n)
	}
}

// TestOverduePaymentCountsOnce: the payoff on Rainy day stands for the overdue $10.00 of the
// Desk. When the check of Rainy day fails, Vacation pays it.
func TestOverduePaymentCountsOnce(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	rainy, vacation := f.savings(jordan, "Rainy day"), f.savings(jordan, "Vacation")
	desk, bed := f.promotion(jordan, "Desk", "2027-02-10", 50000), f.promotion(jordan, "Bed", "2027-03-15", 50000)
	f.check(f.svc.SetPayoffAccount(f.ctx, jordan, desk, nil, &rainy))
	f.check(f.svc.SetPayoffAccount(f.ctx, jordan, bed, nil, &vacation))
	f.exec(`update account_details set paid_from_account_id = $2 where account_id = $1`, desk, vacation)
	f.today("2027-01-12") // $10.00 of the Desk was due on January 10
	wantResults(t, f.cover(jordan, rainy), "Desk covered=true left=50000 short=0 predicted=true")
	wantResults(t, f.cover(jordan, vacation), "Bed covered=true left=52000 short=0 predicted=true")
	chair := f.promotion(jordan, "Chair", "2027-04-20", 10000)
	f.exec(`update account_details set paid_from_account_id = $2 where account_id = $1`, chair, rainy)
	f.breakPlan(chair)
	wantUnknown(t, f.cover(jordan, rainy).Payoffs[0], "Desk", "2027-02-10")
	wantResults(t, f.cover(jordan, vacation), "Bed covered=true left=51000 short=0 predicted=true")
}

// TestSharedDatesThatFail: when the due dates that a group shares cannot be read, the payoff
// is unknown, and the rest of the check and of Needs attention answers.
func TestSharedDatesThatFail(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2026-12-10")
	rainy := f.savings(f.jordan, "Rainy day")
	sofa := f.manualOf(f.jordan, accounts.KindPromotion, "Sofa", -50000, "2026-12-01")
	f.check(f.svc.SetDetails(f.ctx, f.jordan, sofa, accounts.Details{DueDay: 25, PaymentCents: cents(10000), PromoEndOn: ptr(day("2026-12-23")),
		PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(3)}))
	f.split(f.jordan, f.billOf(sofa), f.halves("2026-12-20"))
	f.exec(`alter table bill_splits alter column payer_id drop not null`)
	f.exec(`update bill_splits set payer_id = null`)
	wantUnknown(t, f.cover(f.jordan, rainy).Payoffs[0], "Sofa", "2026-12-20")
}

// TestAttentionWithoutAFinanceDay: a plan that fails hides the questions of the finance day,
// and nothing else of Needs attention.
func TestAttentionWithoutAFinanceDay(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2027-01-05")
	f.days(f.jordan, 1, 15)
	f.savings(f.jordan, "Rainy day")
	desk := f.promotion(f.jordan, "Desk", "2027-01-20", 150000)
	lamp := f.promotion(f.jordan, "Lamp", "2027-03-01", 30000)
	f.exec(`update accounts set created_at = '2027-01-02' where id = $1`, lamp) // nothing of it is overdue
	f.breakPlan(lamp)
	if w := f.warnings(f.jordan); len(w) != 1 || w[0].Message != "Desk" {
		t.Fatalf("warnings = %+v, want the desk", w)
	}
	// With nothing else waiting, the answer says that it is not all there is.
	f.exec(`update accounts set removed_at = now() where id = $1`, desk)
	for _, broken := range []bool{true, false} {
		if !broken {
			f.fixPlan(lamp)
		}
		a, err := f.svc.NeedsAttention(f.ctx, f.jordan)
		f.check(err)
		if o := f.overview(f.jordan, accounts.ViewOurs).Attention; len(a.Items) != 0 || a.Incomplete != broken || o.Incomplete != broken {
			t.Fatalf("broken %v: attention = %+v, on the overview %+v, want none", broken, a, o)
		}
	}
}

// TestCoverWithoutItsDeposit: a deposit that cannot be read is not the same as none.
func TestCoverWithoutItsDeposit(t *testing.T) {
	t.Parallel()
	f := newDepositFixture(t)
	f.promotion(f.jordan, "Desk", "2027-02-20", 50000)
	f.exec(`alter table savings_deposit_ticks rename to lost`)
	c := f.cover(f.jordan, f.savings)
	wantUnknown(t, c.Payoffs[0], "Desk", "2027-02-20")
	if c.Deposit != nil || c.DepositStopped || !c.DepositUnknown {
		t.Fatalf("cover = %+v, want a deposit not known", c)
	}
}

// TestCoverOfASplitPromotion: the payer of the split pays the payoff, so it counts only on
// an account that the payer sees. Else it leaves the payer's own Paid from account.
func TestCoverOfASplitPromotion(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2026-12-10")
	jordans, caseys := f.savings(f.jordan, "Jordan's savings"), f.savings(f.casey, "Casey's savings")
	sofa := f.manualOf(f.jordan, accounts.KindPromotion, "Sofa", -50000, "2026-12-01")
	f.check(f.svc.SetDetails(f.ctx, f.jordan, sofa, accounts.Details{DueDay: 25, PaymentCents: cents(10000), PromoEndOn: ptr(day("2026-12-23")),
		PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(3)}))
	in := f.halves("2026-12-20")
	in.Payer = f.casey
	f.split(f.jordan, f.billOf(sofa), in)
	f.exec(`update bill_splits set paid_from_account_id = $1`, caseys)
	bed := f.manualOf(f.casey, accounts.KindPromotion, "Bed", -20000, "2026-12-01")
	f.check(f.svc.SetDetails(f.ctx, f.casey, bed, accounts.Details{DueDay: 5, PromoEndOn: ptr(day("2027-01-08")), PaymentCents: cents(1000),
		PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(3)}))
	f.check(f.svc.MarkHandled(f.ctx, f.casey, bed, day("2026-12-05"), accounts.DueItem{}))

	wantResults(t, f.cover(f.jordan, jordans))
	if c := f.coverage(f.jordan); len(c.Pick) != 0 {
		t.Fatalf("pick = %+v, want none", c.Pick)
	}
	wantResults(t, f.cover(f.casey, caseys), "Bed covered=true left=30000 short=0 predicted=true")

	f.share(jordans, f.casey, accounts.RightsView)
	// Casey has two accounts to choose from now.
	f.check(f.svc.SetPayoffAccount(f.ctx, f.casey, bed, nil, &caseys))
	wantResults(t, f.cover(f.jordan, jordans), "Sofa covered=true left=50000 short=0 predicted=false")
	wantResults(t, f.cover(f.casey, caseys), "Bed covered=true left=80000 short=0 predicted=true")
}

// TestCoverNeedsThePayoffAccount: a viewer who sees a promotion and not its payoff account
// reads nothing about its cover.
func TestCoverNeedsThePayoffAccount(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan, riley := f.person("Jordan"), f.person("Riley")
	f.savings(jordan, "Rainy day")
	own := f.savings(riley, "Riley's savings")
	desk := f.promotion(jordan, "Desk", "2027-02-01", 150000)
	f.check(f.svc.Share(f.ctx, jordan, desk, riley, accounts.RightsView))
	c := f.coverage(riley)
	if len(c.Accounts) != 1 || c.Accounts[0].ID != own || len(c.Accounts[0].Payoffs) != 0 || len(c.Pick) != 0 {
		t.Fatalf("Riley's coverage = %+v, want Riley's savings with no payoffs", c)
	}
	if w := f.warnings(riley); len(w) != 1 || w[0].SavingsChecked || w[0].SavingsAccountID != nil || w[0].SavingsAccountName != "" {
		t.Fatalf("Riley's warnings = %+v, want the desk with no savings account", w)
	}
	if got := f.shortfalls(riley); len(got) != 0 {
		t.Fatalf("Riley's shortfalls = %+v, want none", got)
	}
}

// TestCoverPick: a promotion whose owner has two accounts to choose from waits for the
// choice, for the people who can edit it and see two of the accounts.
func TestCoverPick(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan, casey := f.person("Jordan"), f.person("Casey")
	rainy, vacation := f.savings(jordan, "Rainy day"), f.savings(jordan, "Vacation")
	desk := f.promotion(jordan, "Desk", "2027-02-01", 50000)
	picks := func(who money.PersonID, want int) {
		t.Helper()
		c := f.coverage(who)
		if len(c.Pick) != want {
			t.Fatalf("pick = %+v, want %d", c.Pick, want)
		}
		for _, p := range c.Pick {
			if p.AccountID != desk || p.Name != "Desk" || p.PayoffAccountID != nil || p.Covered || p.Short != 0 || p.Amount != 50000 {
				t.Fatalf("pick = %+v, want the desk with no result", p)
			}
		}
	}
	picks(jordan, 1)
	if w := f.warnings(jordan); len(w) != 1 || w[0].SavingsChecked {
		t.Fatalf("warnings = %+v, want the desk, not checked", w)
	}
	f.check(f.svc.Share(f.ctx, jordan, rainy, casey, accounts.RightsView))
	f.check(f.svc.Share(f.ctx, jordan, vacation, casey, accounts.RightsView))
	picks(casey, 0) // the promotion is not shared
	f.check(f.svc.Share(f.ctx, jordan, desk, casey, accounts.RightsView))
	picks(casey, 0) // Casey cannot choose
	f.check(f.svc.Share(f.ctx, jordan, desk, casey, accounts.RightsEdit))
	picks(casey, 1)
	f.check(f.svc.Share(f.ctx, jordan, vacation, casey, ""))
	picks(casey, 0)

	f.check(f.svc.SetPayoffAccount(f.ctx, jordan, desk, nil, &vacation))
	picks(jordan, 0)
	wantResults(t, f.cover(jordan, vacation), "Desk covered=true left=50000 short=0 predicted=false")
	wantResults(t, f.cover(jordan, rainy))
}

// TestShortfallOverTwoAccounts: the warning names the first short payoff by date over all
// accounts, with the account it is short on.
func TestShortfallOverTwoAccounts(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	rainy, vacation := f.savings(jordan, "Rainy day"), f.savings(jordan, "Vacation")
	desk, lamp := f.promotion(jordan, "Desk", "2027-03-01", 151000), f.promotion(jordan, "Lamp", "2027-02-10", 121000)
	f.check(f.svc.SetPayoffAccount(f.ctx, jordan, desk, nil, &rainy))
	f.check(f.svc.SetPayoffAccount(f.ctx, jordan, lamp, nil, &vacation))
	got := f.shortfalls(jordan)
	if len(got) != 1 || got[0].Message != "Lamp" || got[0].Amount != 20000 || got[0].TotalShort != 70000 || got[0].ShortCount != 2 ||
		*got[0].SavingsAccountID != vacation || got[0].SavingsAccountName != "Vacation" {
		t.Fatalf("shortfalls = %+v, want the lamp, 20000 of 70000 short", got)
	}
}

// TestCoverAgreesWithTheLookAhead: while every payoff of an account is covered, its
// look-ahead holds on the day of each what the check says is left, so it is not below 0
// then. Without a deposit it only falls, so it is not below 0 on any day before either.
func TestCoverAgreesWithTheLookAhead(t *testing.T) {
	t.Parallel()
	random := rand.New(rand.NewPCG(4, 2027)) //nolint:gosec // the same households on every run
	f := newLinkFixture(t)
	f.moveTo("2026-12-16")
	today := day("2026-12-16")
	checked, withDeposit, apart := 0, 0, 0
	for round := range 60 {
		f.days(f.jordan, 1+random.IntN(14), 15+random.IntN(14))
		amount := func(most int) *money.Cents { return cents(money.Cents(1000 + random.IntN(most))) }
		on := func(days int) time.Time { return today.AddDate(0, 0, 1+random.IntN(days)) }
		savings := []int64{
			f.manualOf(f.jordan, accounts.KindSavings, "Savings", money.Cents(random.IntN(600000)), "2026-12-16"),
			f.manualOf(f.jordan, accounts.KindSavings, "Vacation", money.Cents(random.IntN(600000)), "2026-12-16"),
		}
		checking := f.checking(f.jordan, "Checking")
		made := []int64{savings[0], savings[1], checking}
		from := func() int64 { return made[random.IntN(3)] }
		for _, acct := range savings {
			if random.IntN(2) == 0 {
				f.check(f.svc.SetSavingsDeposit(f.ctx, f.jordan, acct, *amount(20000), checking))
				if random.IntN(2) == 0 {
					f.entry(acct, "2026-12-16", *amount(9000), "A part of the deposit")
				}
			}
		}
		// Each promotion has a payoff account and a Paid from account of its own.
		paidFromOf := map[string]int64{}
		payAhead := func(debt int64, on time.Time) { // typed on the debt or on the savings account
			if random.IntN(2) == 0 {
				return
			}
			f.must(f.svc.AddEntryBetween(f.ctx, f.jordan, savings[random.IntN(2)], debt,
				accounts.EntryInput{PostedOn: on, Amount: -*amount(30000), Description: "Typed ahead"}))
		}
		for range 2 + random.IntN(3) {
			paidFrom := from()
			promo := f.manualOf(f.jordan, accounts.KindPromotion, "Promotion", -*amount(150000), "2026-12-16")
			made = append(made, promo)
			end := on(200).AddDate(0, 0, 5) // so that the payoff comes after today
			f.enter(promo, detailsFrom(paidFrom, accounts.Details{DueDay: 1 + random.IntN(28), PaymentCents: amount(8000), PromoEndOn: &end,
				PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(1 + random.IntN(5))}))
			f.check(f.svc.SetPayoffAccount(f.ctx, f.jordan, promo, nil, &savings[random.IntN(2)]))
			paidFromOf[fmt.Sprintf("a%d", promo)] = paidFrom
			payAhead(promo, *f.plans(f.jordan, promo)[0].PayoffOn)
		}
		loan := f.manualOf(f.jordan, accounts.KindLoan, "Loan", -*amount(900000), "2026-12-16")
		f.enter(loan, detailsFrom(from(), accounts.Details{DueDay: 1 + random.IntN(28), RateBP: 600, PaymentCents: amount(15000), TermMonths: ptr(60)}))
		card := f.manualOf(f.jordan, accounts.KindCard, "Card", -*amount(90000), "2026-12-16")
		f.enter(card, detailsFrom(from(), accounts.Details{DueDay: 1 + random.IntN(28), RateBP: 2499, MinPaymentCents: cents(3500),
			PaymentCents: amount(5000), CardPayment: accounts.CardPaymentAmount}))
		made = append(made, loan, card)
		payAhead(loan, on(90))
		payAhead(card, on(90))
		var billIDs []int64
		for range random.IntN(3) {
			in := f.paidFrom(accounts.BillInput{Name: "Bill", Expected: *amount(9000), FirstOn: on(60), Repeat: bills.Monthly}, from())
			if random.IntN(2) == 0 {
				in = f.shared(in)
			}
			billIDs = append(billIDs, f.addBill(f.jordan, in).ID)
		}

		moves := map[int64]map[string]money.Cents{savings[0]: {}, savings[1]: {}}
		for _, group := range f.panelDay(f.financeDay(f.jordan, ""), f.jordan).LookAheadItems {
			for _, item := range group {
				if of := moves[item.AccountID]; of != nil {
					of[later(item.On, today).Format(time.DateOnly)] += item.Amount
				}
			}
		}
		for _, cover := range f.coverage(f.jordan).Accounts {
			if cover.ShortCount > 0 || len(cover.Payoffs) == 0 {
				continue
			}
			checked++
			if cover.Deposit != nil {
				withDeposit++
			}
			left := map[string]money.Cents{} // after the last payoff of each day
			for _, p := range cover.Payoffs {
				left[p.On.Format(time.DateOnly)] = p.Left
				if paidFromOf[p.Key] != cover.ID {
					apart++
				}
			}
			balance := cover.Balance
			for d := today; !d.After(cover.Payoffs[len(cover.Payoffs)-1].On); d = d.AddDate(0, 0, 1) {
				date := d.Format(time.DateOnly)
				balance += moves[cover.ID][date]
				if want, ok := left[date]; ok && balance != want {
					t.Fatalf("round %d: the look-ahead holds %d on %s, want %d: %+v", round, balance, date, want, cover)
				}
				if balance < 0 && cover.Deposit == nil {
					t.Fatalf("round %d: every payoff is covered, and the look-ahead holds %d on %s: %+v", round, balance, date, cover)
				}
			}
		}
		for _, id := range billIDs {
			f.exec(`update bills set stopped_on = '2026-12-15' where id = $1`, id)
			f.exec(`update bill_splits set paid_from_account_id = null where bill_id = $1`, id)
		}
		for _, id := range made {
			f.check(f.svc.RemoveAccount(f.ctx, f.jordan, id))
		}
	}
	t.Logf("%d accounts, %d with a deposit, %d payoffs not from the Paid from account", checked, withDeposit, apart)
	if checked < 50 || withDeposit < 20 || apart < 50 {
		t.Fatalf("only %d accounts had every payoff covered, %d with a deposit and %d payoffs not from the Paid from account", checked, withDeposit, apart)
	}
}

// shortfalls returns the shortfall warnings under the person's Needs
// attention.
func (f *dueFixture) shortfalls(who money.PersonID) []accounts.Attention {
	f.t.Helper()
	var out []accounts.Attention
	for _, a := range f.attention(who) {
		if a.Kind == accounts.KindAttentionShortfall {
			out = append(out, a)
		}
	}
	return out
}

// addPromotion adds a promotion paid off 10 days before its end at $100.00
// a month to a card.
func (f *dueFixture) addPromotion(who money.PersonID, card int64, name, end string, balance money.Cents) {
	f.t.Helper()
	_, err := f.svc.AddPromotion(f.ctx, who, card, accounts.PromotionInput{Name: name, PurchaseOn: day("2026-06-15"),
		EndOn: day(end), PaymentCents: 10000, PostPromoRateBP: 2699, Balance: balance, PurchaseCents: 1500000, PayoffDays: ptr(10)})
	f.check(err)
}

// payoffAmount returns the cover check's amount of the named payoff.
func (f *dueFixture) payoffAmount(who money.PersonID, name string) money.Cents {
	f.t.Helper()
	for _, a := range f.coverage(who).Accounts {
		for _, p := range a.Payoffs {
			if p.Name == name {
				return p.Amount
			}
		}
	}
	f.t.Fatalf("no payoff %s", name)
	return 0
}

func TestShortfallWarning(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	card := f.sampleCard(jordan)
	// The savings are synced, with a rate warning, and hold the sample's
	// balance.
	sav, _ := f.rateAccount(jordan, "High-Yield Savings")
	f.balance(sav, "2027-01-04", 1845012)
	// The Couch promo warns from Feb 10.
	f.today("2027-02-10")

	var kinds []string
	for _, a := range f.attention(jordan) {
		kinds = append(kinds, a.Kind)
	}
	if got := strings.Join(kinds, ","); got != "promotion,shortfall,rate,predictions" {
		t.Fatalf("kinds = %s, want promotion,shortfall,rate,predictions", got)
	}
	s := f.shortfalls(jordan)[0]
	if s.AccountID == nil || *s.AccountID != card || s.AccountName != "Store card" || s.PromotionID == nil ||
		s.Message != "Furnace promo" || s.Amount != 119988 || s.PayoffOn == nil || !s.PayoffOn.Equal(day("2028-01-20")) ||
		!s.At.Equal(day("2028-01-20")) || s.TotalShort != 119988 || s.ShortCount != 1 || !s.Predicted || !s.TotalShortPredicted {
		t.Fatalf("shortfall = %+v", s)
	}

	// The Desk promo, paid off Mar 1, 2028, is short by all of its $500.00.
	f.addPromotion(jordan, card, "Desk promo", "2028-03-11", 50000+12*10000)
	if a := f.payoffAmount(jordan, "Desk promo"); a != 50000 {
		t.Fatalf("desk payoff = %d, want 50000", a)
	}
	got := f.shortfalls(jordan)
	if len(got) != 1 || got[0].Message != "Furnace promo" || got[0].Amount != 119988 || got[0].TotalShort != 169988 || got[0].ShortCount != 2 {
		t.Fatalf("with the desk = %+v, want one item, 169988 short in 2", got)
	}

	// Savings that cover every payoff leave no warning.
	f.balance(sav, "2027-02-10", 1845012+169988)
	if got := f.shortfalls(jordan); len(got) != 0 {
		t.Fatalf("covered = %+v, want none", got)
	}
}

func TestShortfallDismiss(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	card := f.sampleCard(jordan)
	sav := f.manualOf(jordan, accounts.KindSavings, "Savings", 1845012, "2027-01-01")
	savings := func(c money.Cents) { f.check(f.svc.Confirm(f.ctx, jordan, sav, nil, day("2027-01-05"), c)) }
	shown := func(want bool) {
		t.Helper()
		if got := len(f.shortfalls(jordan)) == 1; got != want {
			t.Fatalf("shortfall shown = %v, want %v", got, want)
		}
	}

	shown(true)
	f.check(f.svc.DismissShortfallWarning(f.ctx, jordan))
	shown(false)
	// A smaller shortfall stays hidden.
	savings(1865000)
	shown(false)
	// A cent more than the dismissed total shows it again.
	savings(1845011)
	shown(true)
	f.check(f.svc.DismissShortfallWarning(f.ctx, jordan))
	shown(false)

	// The same total, now short on the Desk promo instead: shown again.
	f.addPromotion(jordan, card, "Desk promo", "2028-03-11", 119988+14*10000)
	if a := f.payoffAmount(jordan, "Desk promo"); a != 119988 {
		t.Fatalf("desk payoff = %d, want 119988", a)
	}
	savings(1965000)
	got := f.shortfalls(jordan)
	if len(got) != 1 || got[0].Message != "Desk promo" || got[0].TotalShort != 119988 {
		t.Fatalf("desk short = %+v, want the desk, 119988 short", got)
	}

	// Without a shortfall there is nothing to dismiss.
	savings(3000000)
	var conflict *accounts.ConflictError
	if err := f.svc.DismissShortfallWarning(f.ctx, jordan); !errors.As(err, &conflict) || conflict.Reason != "No shortfall warning shows." {
		t.Fatalf("dismiss without a shortfall: %v", err)
	}
}

// Once savings cover every payoff, a read clears the dismissal, so a later
// shortfall shows again, even a smaller one on the same payoff. The coverage
// list's read clears it too; a read while short does not.
func TestShortfallDismissClearsOnceCovered(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	f.sampleCard(jordan)
	sav := f.manualOf(jordan, accounts.KindSavings, "Savings", 1845012, "2027-01-01")
	savings := func(c money.Cents) { f.check(f.svc.Confirm(f.ctx, jordan, sav, nil, day("2027-01-05"), c)) }

	f.check(f.svc.DismissShortfallWarning(f.ctx, jordan))
	if got := f.shortfalls(jordan); len(got) != 0 {
		t.Fatalf("dismissed = %+v, want none", got)
	}
	savings(1965000)
	if got := f.shortfalls(jordan); len(got) != 0 {
		t.Fatalf("covered = %+v, want none", got)
	}
	// $500.00 short on the Furnace promo, less than the dismissed $1,199.88.
	savings(1965000 - 50000)
	if got := f.shortfalls(jordan); len(got) != 1 || got[0].Message != "Furnace promo" || got[0].TotalShort != 50000 {
		t.Fatalf("short again after a covered read = %+v, want the furnace 50000 short", got)
	}

	// The same through the cover check.
	f.check(f.svc.DismissShortfallWarning(f.ctx, jordan))
	savings(1965000)
	if c, err := f.svc.SavingsCoverage(f.ctx, jordan); err != nil || c.Accounts[0].ShortCount != 0 {
		t.Fatalf("coverage = %+v, %v, want nothing short", c, err)
	}
	savings(1965000 - 40000)
	if got := f.shortfalls(jordan); len(got) != 1 || got[0].TotalShort != 40000 {
		t.Fatalf("short again after a covered coverage read = %+v, want 40000 short", got)
	}

	// A read while short keeps the dismissal.
	f.check(f.svc.DismissShortfallWarning(f.ctx, jordan))
	savings(1965000 - 30000)
	if got := f.shortfalls(jordan); len(got) != 0 {
		t.Fatalf("smaller while still short = %+v, want none", got)
	}
	if got := f.shortfalls(jordan); len(got) != 0 {
		t.Fatalf("read again while short = %+v, want none", got)
	}
}

// Riley, view only, dismisses the
// shortfall for Riley alone.
func TestShortfallDismissIsPersonal(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan, riley := f.person("Jordan"), f.person("Riley")
	card := f.sampleCard(jordan)
	sav := f.manualOf(jordan, accounts.KindSavings, "Savings", 1845012, "2027-01-01")
	f.check(f.svc.Share(f.ctx, jordan, card, riley, accounts.RightsView))
	f.check(f.svc.Share(f.ctx, jordan, sav, riley, accounts.RightsView))
	// Riley's warning names the payoff account, which is shared with Riley.
	if got := f.shortfalls(riley); len(got) != 1 || got[0].SavingsAccountID == nil || *got[0].SavingsAccountID != sav || got[0].SavingsAccountName != "Savings" {
		t.Fatalf("Riley's shortfalls = %+v, want one opening savings %d", got, sav)
	}
	f.check(f.svc.DismissShortfallWarning(f.ctx, riley))
	if got := f.shortfalls(riley); len(got) != 0 {
		t.Fatalf("Riley after dismissing = %+v, want none", got)
	}
	if got := f.shortfalls(jordan); len(got) != 1 || got[0].TotalShort != 119988 {
		t.Fatalf("Jordan after Riley dismissed = %+v, want the shortfall", got)
	}
}

func TestNoShortfallWithoutSavings(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	f.sampleCard(jordan)
	f.today("2027-02-10")
	if got := f.shortfalls(jordan); len(got) != 0 {
		t.Fatalf("shortfalls = %+v, want none", got)
	}
	w := f.warnings(jordan)
	if len(w) != 1 || w[0].Message != "Couch promo" || w[0].Amount != 384000 || w[0].SavingsChecked || w[0].SavingsShort != 0 {
		t.Fatalf("warnings = %+v, want the couch, not checked", w)
	}
	var conflict *accounts.ConflictError
	if err := f.svc.DismissShortfallWarning(f.ctx, jordan); !errors.As(err, &conflict) {
		t.Fatalf("dismiss without savings: %v", err)
	}
}

func TestPayoffWarningSaysWhetherSavingsCover(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	f.sampleCard(jordan)
	f.manualOf(jordan, accounts.KindSavings, "Savings", 1845012, "2027-01-01")
	f.today("2027-02-10")
	if w := f.warnings(jordan); len(w) != 1 || w[0].Message != "Couch promo" || !w[0].SavingsChecked || w[0].SavingsShort != 0 {
		t.Fatalf("couch warning = %+v, want savings cover it", w)
	}

	// The Furnace promo alone, 30 days before its payoff, with savings
	// $1,199.88 short of it.
	f = newDueFixture(t, "2027-12-21")
	jordan = f.person("Jordan")
	card := f.card(jordan, "Store card", 10)
	f.addPromotion(jordan, card, "Furnace promo", "2028-01-30", 661000+10000)
	sav := f.manualOf(jordan, accounts.KindSavings, "Savings", 661000-119988, "2027-12-01")
	if w := f.warnings(jordan); len(w) != 1 || w[0].Message != "Furnace promo" || w[0].Amount != 661000 ||
		!w[0].SavingsChecked || w[0].SavingsShort != 119988 ||
		w[0].SavingsAccountName != "Savings" || w[0].SavingsAccountID == nil || *w[0].SavingsAccountID != sav {
		t.Fatalf("furnace warning = %+v, want savings 119988 short", w)
	}
}

// The 30-day warning of a payoff the check does not count has no savings note:
// an amount not known, and a promotion not in US dollars.
func TestPayoffWarningWithoutSavingsNote(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-06-20")
	jordan := f.person("Jordan")
	f.manualOf(jordan, accounts.KindSavings, "Savings", 1000000, "2027-06-01")
	sofa := f.sofa(jordan, func(d *accounts.Details) { d.PurchaseCents = nil })
	f.exec(`delete from confirmed_balances where account_id = $1`, sofa)
	f.today("2027-10-02")
	w := f.warnings(jordan)
	if len(w) != 1 || !w[0].AmountUnknown || w[0].SavingsChecked || w[0].SavingsShort != 0 {
		t.Fatalf("unknown amount = %+v, want one warning, not checked", w)
	}

	f = newDueFixture(t, "2027-01-05")
	jordan = f.person("Jordan")
	f.manualOf(jordan, accounts.KindSavings, "Savings", 1000000, "2027-01-01")
	euroCard := f.card(jordan, "Euro card", 10)
	f.exec(`update accounts set currency = 'EUR' where id = $1`, euroCard)
	f.addPromotion(jordan, euroCard, "Bike promo", "2027-03-01", 300000)
	f.today("2027-02-10")
	w = f.warnings(jordan)
	if len(w) != 1 || w[0].Message != "Bike promo" || w[0].AmountUnknown || w[0].SavingsChecked || w[0].SavingsShort != 0 {
		t.Fatalf("euro promotion = %+v, want one warning, not checked", w)
	}
}

// A failed dismissal cleanup is logged; the read still answers.
func TestFailedDismissalCleanupKeepsTheWarnings(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	f.sampleCard(jordan)
	sav := f.manualOf(jordan, accounts.KindSavings, "Savings", 1845012, "2027-01-01")
	f.check(f.svc.DismissShortfallWarning(f.ctx, jordan))
	f.check(f.svc.Confirm(f.ctx, jordan, sav, nil, day("2027-01-05"), 1965000))
	f.exec(`create function refuse_delete() returns trigger language plpgsql as $$ begin raise exception 'refused'; end $$`)
	f.exec(`create trigger refuse before delete on shortfall_dismissals for each row execute function refuse_delete()`)
	f.today("2027-02-10")

	w := f.warnings(jordan)
	if len(w) != 1 || w[0].Message != "Couch promo" {
		t.Fatalf("warnings = %+v, want the couch", w)
	}
	if c, err := f.svc.SavingsCoverage(f.ctx, jordan); err != nil || c.Accounts[0].ShortCount != 0 {
		t.Fatalf("coverage = %+v, %v, want covered", c, err)
	}
}

// shortPayoffs is a savings account that holds $100.00 on January 5. It pays off the Desk,
// $500.00 on January 20, and the Lamp, $300.00 on March 20. The warning of the Desk shows,
// and says that savings are $400.00 short. That of the Lamp starts on February 18.
type shortPayoffs struct {
	*dueFixture
	jordan              money.PersonID
	savings, desk, lamp int64
}

func newShortPayoffs(t *testing.T) *shortPayoffs {
	t.Helper()
	f := &shortPayoffs{dueFixture: newDueFixture(t, "2027-01-05")}
	f.jordan = f.person("Jordan")
	f.savings = f.manualOf(f.jordan, accounts.KindSavings, "Savings", 10000, "2027-01-01")
	f.desk = f.promotion(f.jordan, "Desk", "2027-01-20", 50000)
	f.lamp = f.promotion(f.jordan, "Lamp", "2027-03-20", 32000) // $10.00 of it on January 20 and February 20
	return f
}

// owes sets what a promotion owes from January 5.
func (f *shortPayoffs) owes(promotion int64, owed money.Cents) {
	f.t.Helper()
	f.check(f.svc.Confirm(f.ctx, f.jordan, promotion, nil, day("2027-01-05"), -owed))
}

// dismissals counts the stored dismissals of the shortfall.
func (f *shortPayoffs) dismissals() int {
	f.t.Helper()
	return int(f.scalar(`select count(*) from shortfall_dismissals`))
}

func (f *shortPayoffs) wantNothingToDismiss(when string) {
	f.t.Helper()
	var conflict *accounts.ConflictError
	if err := f.svc.DismissShortfallWarning(f.ctx, f.jordan); !errors.As(err, &conflict) {
		f.t.Fatalf("%s: dismiss the shortfall: %v, want a conflict", when, err)
	}
}

// A payoff whose own warning says what savings lack is not in the shortfall too.
func TestShortfallLeavesOutWarnedPayoffs(t *testing.T) {
	t.Parallel()
	f := newShortPayoffs(t)
	if w := f.warnings(f.jordan); len(w) != 1 || w[0].Message != "Desk" || !w[0].SavingsChecked || w[0].SavingsShort != 40000 {
		t.Fatalf("warnings = %+v, want the desk, 40000 short", w)
	}
	got := f.shortfalls(f.jordan)
	if len(got) != 1 || got[0].Message != "Lamp" || got[0].Amount != 30000 || got[0].TotalShort != 30000 || got[0].ShortCount != 1 {
		t.Fatalf("shortfalls = %+v, want the lamp alone, 30000 short", got)
	}

	f.check(f.svc.DismissShortfallWarning(f.ctx, f.jordan))
	f.wantShortfall("dismissed", f.jordan, 0)
	if n := f.scalar(`select count(*) from shortfall_dismissals where payoff_keys = array['a' || $1::bigint] and payoff_short_cents = '{30000}'`, f.lamp); n != 1 {
		t.Fatal("the dismissal is not for the lamp's 30000 alone")
	}
	f.owes(f.desk, 60000)
	f.wantShortfall("the desk grew", f.jordan, 0)
	f.owes(f.lamp, 33000)
	f.wantShortfall("the lamp grew", f.jordan, 31000)
}

// What a dismissed shortfall held of a payoff leaves it when the payoff's own warning starts,
// and when it is covered or paid off. So the rest cannot grow unseen.
func TestShortfallDismissLeavesOutNewWarnings(t *testing.T) {
	t.Parallel()
	setUp := func(t *testing.T) *shortPayoffs {
		t.Helper()
		f := newShortPayoffs(t)
		f.check(f.svc.RemoveAccount(f.ctx, f.jordan, f.desk))
		f.desk = f.promotion(f.jordan, "Desk", "2027-02-15", 51000) // $10.00 of it on January 15
		f.wantShortfall("neither is warned of", f.jordan, 70000)
		f.check(f.svc.DismissShortfallWarning(f.ctx, f.jordan))
		f.wantShortfall("dismissed", f.jordan, 0)
		return f
	}
	t.Run("warned", func(t *testing.T) {
		t.Parallel()
		f := setUp(t)
		f.today("2027-01-18")
		if w := f.warnings(f.jordan); len(w) != 1 || w[0].Message != "Desk" || w[0].SavingsShort == 0 {
			t.Fatalf("warnings = %+v, want the desk, short", w)
		}
		f.wantShortfall("the desk is warned of", f.jordan, 0)
		f.owes(f.lamp, 62000)
		f.wantShortfall("the lamp grew", f.jordan, 60000)
		f.owes(f.lamp, 32000)
		f.wantShortfall("the lamp is as it was", f.jordan, 0)
	})
	t.Run("covered", func(t *testing.T) {
		t.Parallel()
		f := setUp(t)
		f.owes(f.desk, 11000) // what savings hold, and $10.00 on January 15
		f.wantShortfall("the lamp is as short as it was", f.jordan, 0)
		f.owes(f.lamp, 32001)
		f.wantShortfall("a cent more", f.jordan, 30001)
	})
	t.Run("paid off", func(t *testing.T) {
		t.Parallel()
		f := setUp(t)
		f.owes(f.desk, 0)
		f.owes(f.lamp, 42000) // savings have $100.00 for it now
		f.wantShortfall("the lamp is as short as it was", f.jordan, 0)
		f.owes(f.lamp, 42001)
		f.wantShortfall("a cent more", f.jordan, 30001)
	})
}

// The dismissal stays while the only short payoff is in its own warning. Once nothing is
// short, a read clears it.
func TestShortfallDismissStaysWhileWarned(t *testing.T) {
	t.Parallel()
	f := newShortPayoffs(t)
	f.check(f.svc.RemoveAccount(f.ctx, f.jordan, f.desk))
	f.wantShortfall("the lamp alone", f.jordan, 20000)
	f.check(f.svc.DismissShortfallWarning(f.ctx, f.jordan))

	f.today("2027-02-18")
	if w := f.warnings(f.jordan); len(w) != 1 || w[0].Message != "Lamp" || !w[0].SavingsChecked || w[0].SavingsShort == 0 {
		t.Fatalf("warnings = %+v, want the lamp, short", w)
	}
	f.wantShortfall("warned", f.jordan, 0)
	f.wantNothingToDismiss("warned")
	if c := f.cover(f.jordan, f.savings); c.ShortCount != 1 {
		t.Fatalf("cover = %+v, want the lamp short", c)
	}
	if n := f.dismissals(); n != 1 {
		t.Fatalf("%d dismissals while the lamp is short, want 1", n)
	}
	f.check(f.svc.Confirm(f.ctx, f.jordan, f.savings, nil, day("2027-02-18"), 100000))
	f.cover(f.jordan, f.savings)
	if n := f.dismissals(); n != 0 {
		t.Fatalf("%d dismissals once nothing is short, want none", n)
	}
}

// Dismissing the warning of an ended promotion does not bring its payoff back as a shortfall.
func TestShortfallLeavesOutDismissedWarnings(t *testing.T) {
	t.Parallel()
	f := newShortPayoffs(t)
	f.check(f.svc.RemoveAccount(f.ctx, f.jordan, f.lamp))
	f.today("2027-02-05")
	if w := f.warnings(f.jordan); len(w) != 1 || !w[0].Ended || w[0].SavingsShort == 0 {
		t.Fatalf("warnings = %+v, want the desk, ended and short", w)
	}
	f.wantShortfall("ended", f.jordan, 0)
	f.check(f.svc.DismissPromotionWarning(f.ctx, f.jordan, f.desk, nil))
	if w := f.warnings(f.jordan); len(w) != 0 {
		t.Fatalf("warnings = %+v, want none", w)
	}
	f.wantShortfall("dismissed", f.jordan, 0)
	f.wantNothingToDismiss("dismissed")
}
