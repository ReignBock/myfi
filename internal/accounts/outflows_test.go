package accounts_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// wantOutflows checks the money out of an account through a day, each as "date amount",
// in date order. inWalk has the days of the payoffs in a walk, by key.
func (f *linkFixture) wantOutflows(name string, acct int64, inWalk map[string]time.Time, through string, want ...string) {
	f.t.Helper()
	got, err := f.svc.OutflowsOf(f.ctx, acct, inWalk, day(through))
	f.check(err)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		f.t.Errorf("%s: money out =\n%s\nwant\n%s", name, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// detailsFrom are details with the account they are paid from.
func detailsFrom(acct int64, d accounts.Details) accounts.Details {
	d.PaidFromAccountID = &acct
	return d
}

func TestOutflowsOf(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2026-12-16")
	f.days(f.jordan, 1, 15)
	rainy, other := f.savings(f.jordan, "Rainy day"), f.savings(f.jordan, "Vacation")
	const end = "2027-02-20"

	cardTerms := func(from int64) accounts.Details {
		return detailsFrom(from, accounts.Details{DueDay: 5, RateBP: 2499, MinPaymentCents: cents(3500), PaymentCents: cents(5100), CardPayment: accounts.CardPaymentAmount})
	}
	card := f.manualOf(f.jordan, accounts.KindCard, "Card", -100000, "2026-12-01")
	f.enter(card, cardTerms(rainy))
	f.check(f.svc.MarkHandled(f.ctx, f.jordan, card, day("2026-12-05"), accounts.DueItem{}))
	f.wantOutflows("card", rainy, nil, end, "2027-01-05 5100", "2027-02-05 5100")

	loan := f.manualOf(f.jordan, accounts.KindLoan, "Car loan", -1000000, "2026-12-16")
	f.enter(loan, detailsFrom(rainy, accounts.Details{DueDay: 20, RateBP: 600, PaymentCents: cents(30000), TermMonths: ptr(36)}))
	withLoan := []string{"2027-01-05 5100", "2027-02-05 5100", "2026-12-20 30000", "2027-01-20 30000", "2027-02-20 30000"}
	f.wantOutflows("loan", rainy, nil, end, withLoan...)

	// Nothing of a card, loan or bill that another account pays.
	f.enter(f.manualOf(f.jordan, accounts.KindCard, "Other card", -100000, "2026-12-16"), cardTerms(other))
	f.addBill(f.jordan, f.paidFrom(phone("2026-12-10"), other))
	// Nor of a bill with no Paid from, though the account is the default for it.
	f.check(f.svc.SetBudget(f.ctx, f.jordan, []money.PersonID{f.jordan}, cents(40000), &rainy))
	f.addBill(f.jordan, accounts.BillInput{Name: "Gym", Expected: 3300, FirstOn: day("2026-12-19"), Repeat: "monthly"})
	f.addBill(f.jordan, f.shared(accounts.BillInput{Name: "Internet", Expected: 7700, FirstOn: day("2026-12-19"), Repeat: "monthly"}))
	f.wantOutflows("others", rainy, nil, end, withLoan...)

	// A bill: overdue, soon and repeating. One that is paid does not count.
	f.addBill(f.jordan, f.paidFrom(phone("2026-12-10"), rainy))
	paid := f.addBill(f.jordan, f.paidFrom(plumber("2026-12-18"), rainy))
	withBills := append(slices.Clone(withLoan), "2026-12-16 6500", "2027-01-10 6500", "2027-02-10 6500")
	f.wantOutflows("bills", rainy, nil, end, append(slices.Clone(withBills), "2026-12-18 20000")...)
	_, err := f.changeDue(f.jordan, paid.ID, "2026-12-18", accounts.DueInput{Actual: cents(20000)})
	f.check(err)
	f.wantOutflows("paid bill", rainy, nil, end, withBills...)

	// A split bill counts whole.
	f.addBill(f.jordan, f.shared(f.paidFrom(utilities("2026-12-21"), rainy)))
	withBills = append(withBills, "2026-12-21 13840", "2027-01-21 13840")
	f.wantOutflows("split bill", rainy, nil, end, withBills...)

	// An expected withdrawal counts, and expected money in does not.
	f.exec(`insert into transactions (account_id, posted_on, amount_cents, description, source) values
		($1, '2026-12-28', -2500, 'To checking', 'expected'), ($1, '2026-12-29', 9900, 'Gift', 'expected')`, rainy)
	withBills = append(withBills, "2026-12-28 2500")
	f.wantOutflows("expected", rainy, nil, end, withBills...)

	// A bill paid from a card that the account pays leaves the account.
	f.addBill(f.jordan, f.paidFrom(accounts.BillInput{Name: "Streaming", Expected: 1500, FirstOn: day("2027-02-01"), Repeat: "monthly"}, card))
	withBills = append(withBills, "2027-02-01 1500")
	f.wantOutflows("bill on a card", rainy, nil, end, withBills...)

	// A split that ended picked the account, and the one that runs has no pick. So its bill
	// falls to the default, which does not count.
	again := f.addBill(f.jordan, f.shared(f.paidFrom(accounts.BillInput{Name: "Water", Expected: 4400, FirstOn: day("2027-01-19"), Repeat: "monthly"}, rainy)))
	f.endSplit(again.ID)
	f.split(f.jordan, again.ID, f.halves("2027-01-01"))
	f.exec(`update bill_splits set paid_from_account_id = case when ended_on is null then null else $2::bigint end where bill_id = $1`, again.ID, rainy)
	f.wantOutflows("split with no pick", rainy, nil, end, withBills...)

	// An amount due that its payments cover does not.
	f.payment(loan, f.jordan, "2026-12-16", -30000)
	f.wantOutflows("covered amount due", rainy, nil, end, slices.DeleteFunc(withBills, func(o string) bool { return o == "2026-12-20 30000" })...)
}

// TestOutflowsWithoutPayoffs: a payoff in the walk of an account leaves that account, and
// the overdue payments of its promotion count there.
func TestOutflowsWithoutPayoffs(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2027-01-16")
	f.days(f.jordan, 1, 15)
	rainy := f.savings(f.jordan, "Rainy day")
	sofa := f.manualOf(f.jordan, accounts.KindPromotion, "Sofa", -60000, "2026-12-20")
	f.enter(sofa, detailsFrom(rainy, accounts.Details{DueDay: 10, PaymentCents: cents(5000), PromoEndOn: ptr(day("2027-03-25")),
		PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(10)}))
	const end = "2027-04-30"
	key := fmt.Sprintf("a%d", sofa)

	f.wantOutflows("no payoff account", rainy, nil, end, "2027-01-16 5000", "2027-02-10 5000", "2027-03-10 5000", "2027-03-15 45000")
	f.wantOutflows("payoff in a walk", rainy, map[string]time.Time{key: day("2027-03-15")}, end, "2027-02-10 5000", "2027-03-10 5000")

	// Without payoff days the end date stands for the payoff, and no payment follows it.
	f.check(f.svc.SetDetails(f.ctx, f.jordan, sofa, detailsFrom(rainy, accounts.Details{DueDay: 10, PaymentCents: cents(5000), PromoEndOn: ptr(day("2027-02-25")),
		PostPromoRateBP: ptr(money.RateBP(2499))})))
	f.wantOutflows("no payoff days", rainy, map[string]time.Time{key: day("2027-02-25")}, end, "2027-02-10 5000")
}

// TestOutflowsOfASharedPayoff: the payoff that a group shares is a split bill of its payer.
func TestOutflowsOfASharedPayoff(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	rainy := f.savings(f.jordan, "Rainy day")
	promo, _ := f.payoffOf(50000)
	f.exec(`update bill_splits set paid_from_account_id = $2 where bill_id = (select id from bills where account_id = $1)`, promo, rainy)
	f.wantOutflows("no payoff account", rainy, nil, "2027-01-31", "2026-12-20 50000")
	f.wantOutflows("payoff in a walk", rainy,
		map[string]time.Time{fmt.Sprintf("a%d", promo): day("2026-12-20")}, "2027-01-31")
}

// TestOutflowsNeedEditRights: a Paid from counts while someone can edit both the card and
// the account that pays it.
func TestOutflowsNeedEditRights(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2027-01-16")
	rainy := f.savings(f.jordan, "Rainy day")
	f.share(rainy, f.casey, accounts.RightsEdit)
	card := f.manualOf(f.casey, accounts.KindCard, "Casey's card", -500000, "2027-01-16")
	f.check(f.svc.SetDetails(f.ctx, f.casey, card, detailsFrom(rainy, accounts.Details{DueDay: 20, RateBP: 2499, MinPaymentCents: cents(3500),
		PaymentCents: cents(20000), CardPayment: accounts.CardPaymentAmount})))
	f.promotion(f.jordan, "Desk", "2027-03-20", 47000+2*1000)
	wantDesk := func(when string, left, short money.Cents) {
		t.Helper()
		if p := f.cover(f.jordan, rainy).Payoffs[0]; p.Left != left || p.Short != short {
			t.Errorf("%s: desk = %+v, want %d left and %d short", when, p, left, short)
		}
	}
	paid := []string{"2027-01-20 20000", "2027-02-20 20000", "2027-03-20 20000"}
	f.wantOutflows("Casey can edit both", rainy, nil, "2027-03-20", paid...)
	wantDesk("Casey can edit both", 0, 7000)
	f.share(rainy, f.casey, accounts.RightsView)
	f.wantOutflows("Casey can only view it", rainy, nil, "2027-03-20")
	wantDesk("Casey can only view it", 53000, 0)
	f.share(rainy, f.casey, accounts.RightsEdit)
	f.wantOutflows("Casey can edit it again", rainy, nil, "2027-03-20", paid...)
	f.share(rainy, f.casey, "")
	f.wantOutflows("Casey cannot see it", rainy, nil, "2027-03-20")
	wantDesk("Casey cannot see it", 53000, 0)
	// Riley can edit both, though neither owns both.
	f.share(rainy, f.riley, accounts.RightsEdit)
	f.share(card, f.riley, accounts.RightsView)
	f.wantOutflows("Riley can only view the card", rainy, nil, "2027-03-20")
	f.share(card, f.riley, accounts.RightsEdit)
	f.wantOutflows("Riley can edit both", rainy, nil, "2027-03-20", paid...)
	wantDesk("Riley can edit both", 0, 7000)
}
