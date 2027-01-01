package accounts_test

import (
	"reflect"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// shownDeposit returns the deposit of a savings account as a person reads it.
func (f *dueFixture) shownDeposit(who money.PersonID, savings int64) *accounts.DepositDetails {
	f.t.Helper()
	s, err := f.svc.SavingsFor(f.ctx, who, savings, 0)
	f.check(err)
	return s.Deposit
}

func (f *dueFixture) wantShownDeposit(when string, who money.PersonID, savings int64, want accounts.DepositDetails) {
	f.t.Helper()
	if got := f.shownDeposit(who, savings); got == nil || !reflect.DeepEqual(*got, want) {
		f.t.Fatalf("%s: deposit = %+v, want %+v", when, got, want)
	}
}

func TestShownDeposit(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-16")
	jordan, casey := f.person("Jordan"), f.person("Casey")
	savings, from := f.savings(jordan, "Rainy day"), f.checking(jordan, "Everyday")
	f.check(f.svc.Share(f.ctx, jordan, savings, casey, accounts.RightsView))
	if d := f.shownDeposit(jordan, savings); d != nil {
		t.Fatalf("deposit before one is set = %+v", d)
	}
	f.must(f.svc.UpdateAccount(f.ctx, jordan, from, accounts.AccountUpdate{DisplayName: ptr("Household")}))
	f.check(f.svc.SetSavingsDeposit(f.ctx, jordan, savings, 20000, from))

	full := accounts.DepositDetails{Amount: 20000, FromAccountID: &from, FromName: "Household", Person: jordan, PersonName: "Jordan",
		Reason: accounts.DepositNoFinanceDays}
	hidden := full
	hidden.FromAccountID, hidden.FromName = nil, ""
	f.wantShownDeposit("without finance days", jordan, savings, full)
	f.wantShownDeposit("without finance days", casey, savings, hidden)

	// Casey's finance days are not those of the deposit. Jordan's are.
	f.days(casey, 1, 15)
	f.wantShownDeposit("with only Casey's finance days", casey, savings, hidden)
	f.days(jordan, 1, 15)
	f.must(f.svc.AddEntry(f.ctx, jordan, savings, accounts.EntryInput{PostedOn: day("2026-12-15"), Amount: 5000, Description: "Transfer"}))
	full.Reason, full.Arrived, full.Left = "", 5000, 15000
	hidden.Reason, hidden.Arrived, hidden.Left = "", 5000, 15000
	f.wantShownDeposit("a part arrived", jordan, savings, full)
	f.wantShownDeposit("a part arrived", casey, savings, hidden)

	f.check(f.svc.TickSavingsDeposit(f.ctx, jordan, savings, true))
	hidden.Left, hidden.Done, hidden.Ticked = 0, true, true
	f.wantShownDeposit("ticked", casey, savings, hidden)
	f.check(f.svc.TickSavingsDeposit(f.ctx, jordan, savings, false))

	f.check(f.svc.Share(f.ctx, jordan, from, casey, accounts.RightsView))
	f.wantShownDeposit("Casey sees the From account", casey, savings, full)
	f.check(f.svc.Share(f.ctx, jordan, from, casey, ""))

	hidden = accounts.DepositDetails{Amount: 20000, Person: jordan, PersonName: "Jordan", Reason: accounts.DepositOtherCurrency}
	f.exec(`update accounts set currency = 'EUR' where id = $1`, from)
	f.wantShownDeposit("From account in euros", casey, savings, hidden)
	f.exec(`update accounts set currency = 'USD' where id = $1`, from)
	f.exec(`update people set access_removed_at = now() where id = $1`, int64(jordan))
	hidden.Reason = accounts.DepositNoAccess
	f.wantShownDeposit("its person lost access", casey, savings, hidden)
}

func TestDepositSuggestionKind(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-16")
	jordan, casey := f.person("Jordan"), f.person("Casey")
	savings := f.savings(jordan, "Rainy day")
	for name, want := range map[string]string{"raise": accounts.KindAttentionDepositRaise, "correct": accounts.KindAttentionDepositCorrect, "lower": "",
		accounts.KindAttentionDepositRaise: ""} {
		if got := accounts.DepositSuggestionKind(name); got != want {
			t.Errorf("kind of %s = %q, want %q", name, got, want)
		}
	}
	if err := f.svc.DismissDepositSuggestion(f.ctx, jordan, savings, ""); validationField(err) != "kind" {
		t.Errorf("dismissing an unknown kind = %v", err)
	}
	if err := f.svc.DismissDepositSuggestion(f.ctx, casey, savings, ""); !isNotFound(err) {
		t.Errorf("a stranger = %v, want not found", err)
	}
}

// wantPlanPayoff checks the payoff account on the only plan of an account, id 0 for none.
func (f *dueFixture) wantPlanPayoff(when string, who money.PersonID, acct, id int64, chosen, pick bool) {
	f.t.Helper()
	plans, err := f.svc.PromotionPlans(f.ctx, who, acct)
	f.check(err)
	if len(plans) != 1 {
		f.t.Fatalf("%s: plans = %+v", when, plans)
	}
	got := plans[0].PayoffAccount
	if plans[0].PickPayoffAccount != pick || (got == nil) != (id == 0) || got != nil && (got.ID != id || got.Name == "" || got.Chosen != chosen) {
		f.t.Fatalf("%s: payoff account = %+v, pick %v; want %d, chosen %v, pick %v", when, got, plans[0].PickPayoffAccount, id, chosen, pick)
	}
}

func TestPlansNameThePayoffAccount(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-16")
	jordan, casey, riley := f.person("Jordan"), f.person("Casey"), f.person("Riley")
	sofa := f.sofa(jordan, func(*accounts.Details) {})
	card, laptop := f.laptopCard(jordan)
	for _, acct := range []int64{sofa, card} {
		f.check(f.svc.Share(f.ctx, jordan, acct, casey, accounts.RightsEdit))
		f.check(f.svc.Share(f.ctx, jordan, acct, riley, accounts.RightsView))
	}
	everyone := func(when string, acct, id int64, chosen bool) {
		t.Helper()
		for name, who := range map[string]money.PersonID{"Jordan": jordan, "Casey": casey, "Riley": riley} {
			f.wantPlanPayoff(when+", "+name, who, acct, id, chosen, false)
		}
	}
	everyone("no savings account", sofa, 0, false)

	one := f.savings(jordan, "One")
	f.wantPlanPayoff("the only one", jordan, sofa, one, false, false)
	f.wantPlanPayoff("the only one, unseen", casey, sofa, 0, false, false)
	f.check(f.svc.Share(f.ctx, jordan, one, casey, accounts.RightsView))
	f.check(f.svc.Share(f.ctx, jordan, one, riley, accounts.RightsView))
	everyone("the only one, shared", sofa, one, false)

	// With two, only who can edit the promotion and sees both is asked to choose.
	two := f.savings(jordan, "Two")
	f.wantPlanPayoff("two", jordan, sofa, 0, false, true)
	f.wantPlanPayoff("two, one of them unseen", casey, sofa, 0, false, false)
	f.check(f.svc.Share(f.ctx, jordan, two, casey, accounts.RightsView))
	f.check(f.svc.Share(f.ctx, jordan, two, riley, accounts.RightsView))
	f.wantPlanPayoff("two, both seen", casey, sofa, 0, false, true)
	f.wantPlanPayoff("two, with view rights on the promotion", riley, sofa, 0, false, false)

	f.check(f.svc.SetPayoffAccount(f.ctx, jordan, card, &laptop.ID, &two))
	everyone("chosen for the one inside the card", card, two, true)
	f.wantPlanPayoff("the other promotion still waits", jordan, sofa, 0, false, true)
	f.check(f.svc.Share(f.ctx, jordan, two, casey, ""))
	f.wantPlanPayoff("a chosen one that Casey no longer sees", casey, card, 0, false, false)
	f.wantPlanPayoff("a chosen one that Casey no longer sees", jordan, card, two, true, false)
}
