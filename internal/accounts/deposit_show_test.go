package accounts_test

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/simplefin"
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
	hidden.FromAccountID, hidden.FromName, hidden.Reason = nil, "", ""
	f.wantShownDeposit("without finance days", jordan, savings, full)
	f.wantShownDeposit("without finance days", casey, savings, hidden)

	// Casey's finance days are not those of the deposit. Jordan's are.
	f.days(casey, 1, 15)
	f.wantShownDeposit("with only Casey's finance days", casey, savings, hidden)
	f.days(jordan, 1, 15)
	f.must(f.svc.AddEntry(f.ctx, jordan, savings, accounts.EntryInput{PostedOn: day("2026-12-15"), Amount: 5000, Description: "Transfer"}))
	full.Counts, full.Reason, full.Arrived, full.Left = true, "", 5000, 15000
	hidden.Counts, hidden.Arrived, hidden.Left = true, 5000, 15000
	f.wantShownDeposit("a part arrived", jordan, savings, full)
	f.wantShownDeposit("a part arrived", casey, savings, hidden)

	f.check(f.svc.TickSavingsDeposit(f.ctx, jordan, savings, true))
	hidden.Left, hidden.Done, hidden.Ticked = 0, true, true
	f.wantShownDeposit("ticked", casey, savings, hidden)
	f.check(f.svc.TickSavingsDeposit(f.ctx, jordan, savings, false))

	f.check(f.svc.Share(f.ctx, jordan, from, casey, accounts.RightsView))
	f.wantShownDeposit("Casey sees the From account", casey, savings, full)
	f.check(f.svc.Share(f.ctx, jordan, from, casey, ""))

	// Whatever stops it, Casey reads the same, so nothing tells of the From account.
	full.Counts, full.Arrived, full.Left = false, 0, 0
	stopped := func(when, reason string) {
		t.Helper()
		full.Reason = reason
		f.wantShownDeposit(when, jordan, savings, full)
		f.wantShownDeposit(when, casey, savings, accounts.DepositDetails{Amount: 20000, Person: jordan, PersonName: "Jordan"})
	}
	f.exec(`update accounts set currency = 'EUR' where id = $1`, from)
	stopped("From account in euros", accounts.DepositOtherCurrency)
	f.exec(`update accounts set currency = 'USD' where id = $1`, from)
	f.hide(jordan, from, true)
	stopped("From account hidden", accounts.DepositHidden)
	f.hide(jordan, from, false)
	f.days(jordan)
	stopped("no finance days", accounts.DepositNoFinanceDays)
	f.days(jordan, 1, 15)
	f.exec(`update people set access_removed_at = now() where id = $1`, int64(jordan))
	stopped("its person lost access", accounts.DepositNoAccess)
}

// TestHiddenSavingsAccountStopsItsDeposit: its owner still reads the deposit, with the reason.
func TestHiddenSavingsAccountStopsItsDeposit(t *testing.T) {
	t.Parallel()
	f := newDepositFixture(t)
	f.hide(f.jordan, f.savings, true)
	f.wantShownDeposit("hidden", f.jordan, f.savings, accounts.DepositDetails{Amount: 20000, FromAccountID: &f.wallet, FromName: "Wallet",
		Person: f.jordan, PersonName: "Jordan", Reason: accounts.DepositHidden})
	if o := f.overview(f.jordan, accounts.ViewOurs); len(o.Deposits) != 0 {
		t.Fatalf("overview = %+v, want no deposit", o.Deposits)
	}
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

// waitsFor reports whether a person is asked to choose the payoff account of a promotion, and
// fails when its plan and the cover check differ. promotion is nil for a promotion account.
func (f *dueFixture) waitsFor(when string, who money.PersonID, acct int64, promotion *int64) bool {
	f.t.Helper()
	plans, err := f.svc.PromotionPlans(f.ctx, who, acct)
	f.check(err)
	inPlan := slices.ContainsFunc(plans, func(p accounts.PromoPlan) bool { return money.Same(p.PromotionID, promotion) && p.PickPayoffAccount })
	inCheck := slices.ContainsFunc(f.coverage(who).Pick, func(p accounts.CoveragePayoff) bool {
		return p.AccountID == acct && money.Same(p.PromotionID, promotion)
	})
	if inPlan != inCheck {
		f.t.Errorf("%s: the plan asks %v, the cover check %v", when, inPlan, inCheck)
	}
	return inPlan
}

// TestPlansAndCoverAskForTheSameChoice: a promotion asks a person for a payoff account in its
// plan when the cover check does too.
func TestPlansAndCoverAskForTheSameChoice(t *testing.T) {
	t.Parallel()
	payoff := func(f *linkFixture, acct int64, promotion *int64, on string) {
		f.check(f.svc.MarkHandled(f.ctx, f.jordan, acct, day(on), accounts.DueItem{Payoff: true, PromotionID: promotion}))
	}
	for _, c := range []struct {
		name  string
		make  func(f *linkFixture) (acct int64, promotion *int64)
		waits bool // for those who can edit it
	}{
		{"something left", func(f *linkFixture) (int64, *int64) { return f.promotion(f.jordan, "Desk", "2027-02-01", 50000), nil }, true},
		{"a balance of 0", func(f *linkFixture) (int64, *int64) { return f.promotion(f.jordan, "Desk", "2027-02-01", 0), nil }, false},
		{"payoff paid another way", func(f *linkFixture) (int64, *int64) {
			desk := f.promotion(f.jordan, "Desk", "2027-01-20", 50000)
			f.today("2027-01-21")
			payoff(f, desk, nil, "2027-01-20")
			return desk, nil
		}, false},
		{"payments to come clear it", func(f *linkFixture) (int64, *int64) {
			return f.promotion(f.jordan, "Desk", "2027-04-20", 2500), nil
		}, false},
		// By Jordan's finance days the payment of January 3 pays the amount due on January 10. By
		// Casey's it comes too early, and the payment still to come clears the promotion.
		{"left by the finance days of its owner", func(f *linkFixture) (int64, *int64) {
			f.today("2027-01-07")
			f.days(f.jordan, 1)
			f.days(f.casey, 5)
			desk := f.manualOf(f.jordan, accounts.KindPromotion, "Desk", -100000, "2027-01-01")
			f.check(f.svc.SetDetails(f.ctx, f.jordan, desk, accounts.Details{DueDay: 10, PaymentCents: cents(50000), PromoEndOn: ptr(day("2027-01-30")),
				PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(10)}))
			f.payment(desk, f.jordan, "2027-01-03", -50000)
			f.share(desk, f.casey, accounts.RightsEdit)
			if jordan, casey := f.plans(f.jordan, desk)[0], f.plans(f.casey, desk)[0]; jordan.PayoffAmount != 50000 || casey.PayoffAmount != 0 {
				f.t.Fatalf("plans = %+v and %+v, want 50000 and 0 left", jordan, casey)
			}
			return desk, nil
		}, true},
		{"inside a card", func(f *linkFixture) (int64, *int64) {
			card, laptop := f.laptopCard(f.jordan)
			return card, &laptop.ID
		}, true},
		{"inside a card, payoff paid another way", func(f *linkFixture) (int64, *int64) {
			card, laptop := f.laptopCard(f.jordan)
			f.today("2027-04-06")
			payoff(f, card, &laptop.ID, "2027-04-05")
			return card, &laptop.ID
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newLinkFixture(t)
			f.today("2027-01-05")
			f.days(f.jordan, 1, 15)
			f.days(f.casey, 10)
			acct, promotion := c.make(f)
			for _, savings := range []int64{f.savings(f.jordan, "Rainy day"), f.savings(f.jordan, "Vacation")} {
				f.share(savings, f.casey, accounts.RightsView)
				f.share(savings, f.riley, accounts.RightsView)
			}
			f.share(acct, f.casey, accounts.RightsEdit)
			f.share(acct, f.riley, accounts.RightsView)
			for who, want := range map[money.PersonID]bool{f.jordan: c.waits, f.casey: c.waits, f.riley: false} {
				if got := f.waitsFor(fmt.Sprint("person ", who), who, acct, promotion); got != want {
					t.Errorf("person %d is asked: %v, want %v", who, got, want)
				}
			}
		})
	}
}

// TestSplitPromotionAsksForAnAccountThatItsPayerSees: the payer of a split pays the payoff. An
// account that the payer does not see pays nothing off, so nobody is asked for one and the
// plan names none.
func TestSplitPromotionAsksForAnAccountThatItsPayerSees(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2026-12-10")
	f.days(f.jordan, 1, 15)
	f.days(f.casey, 10)
	sofa := f.manualOf(f.jordan, accounts.KindPromotion, "Sofa", -50000, "2026-12-01")
	f.check(f.svc.SetDetails(f.ctx, f.jordan, sofa, accounts.Details{DueDay: 25, PaymentCents: cents(10000), PromoEndOn: ptr(day("2026-12-23")),
		PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(3)}))
	f.share(sofa, f.riley, accounts.RightsEdit)
	one := f.savings(f.jordan, "One")
	f.share(one, f.riley, accounts.RightsView)
	in := f.halves("2026-12-20")
	in.Payer = f.casey
	f.split(f.jordan, f.billOf(sofa), in)

	// Casey, the payer, does not see the only account.
	f.wantPlanPayoff("an account that the payer does not see", f.jordan, sofa, 0, false, false)
	f.wantPlanPayoff("an account that the payer does not see", f.riley, sofa, 0, false, false)
	f.share(one, f.casey, accounts.RightsView)
	f.wantPlanPayoff("an account that the payer sees", f.jordan, sofa, one, false, false)
	f.share(one, f.casey, "")

	two := f.savings(f.jordan, "Two")
	f.share(two, f.riley, accounts.RightsView)
	asked := func(when string, want bool) {
		t.Helper()
		for _, who := range []money.PersonID{f.jordan, f.riley} {
			if got := f.waitsFor(when, who, sofa, nil); got != want {
				t.Errorf("%s: person %d is asked: %v, want %v", when, who, got, want)
			}
		}
	}
	asked("the payer sees neither account", false)
	f.share(two, f.casey, accounts.RightsView)
	asked("the payer sees one of them", true)
	f.check(f.svc.SetPayoffAccount(f.ctx, f.jordan, sofa, nil, &one))
	f.wantPlanPayoff("a chosen one that the payer does not see", f.jordan, sofa, 0, false, false)
	asked("a chosen one that the payer does not see", false)
}

// TestPlansReadTheSavingsAccountsOnce: the promotions of a card share one reading of the
// accounts that can pay them off.
func TestPlansReadTheSavingsAccountsOnce(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-01-05")
	jordan := f.person("Jordan")
	f.savings(jordan, "One")
	card, _ := f.laptopCard(jordan)
	f.addPromotion(jordan, card, "Lamp", "2027-05-20", 50000)
	c := readsOf{text: "a.kind = $2 and a.currency = $3 and not a.hidden"}
	cfg := f.db.Config()
	cfg.ConnConfig.Tracer = &c
	db, err := pgxpool.NewWithConfig(f.ctx, cfg)
	f.check(err)
	t.Cleanup(db.Close)
	plans, err := accounts.NewService(db, f.box, &simplefin.Client{}, time.UTC, f.clk.now).PromotionPlans(f.ctx, jordan, card)
	f.check(err)
	if got := c.n.Load(); len(plans) != 2 || got != 1 {
		t.Fatalf("the savings accounts were read %d times for %d plans, want once for 2", got, len(plans))
	}
}

// TestPaidAheadReadsTheSavingsAccountsOnce: a payment typed ahead needs the payoff account of
// the promotion too, from the same reading.
func TestPaidAheadReadsTheSavingsAccountsOnce(t *testing.T) {
	t.Parallel()
	f := newPaidFixture(t, syncedDesk)
	f.pays(f.desk, "2027-01-18", 30000)
	c := readsOf{text: "a.kind = $2 and a.currency = $3 and not a.hidden"}
	cfg := f.db.Config()
	cfg.ConnConfig.Tracer = &c
	db, err := pgxpool.NewWithConfig(f.ctx, cfg)
	f.check(err)
	t.Cleanup(db.Close)
	svc := accounts.NewService(db, f.box, &simplefin.Client{}, time.UTC, f.clk.now)
	_, err = svc.PromotionPlans(f.ctx, f.jordan, f.desk)
	f.check(err)
	if got := c.n.Swap(0); got != 1 {
		t.Errorf("the plan read the savings accounts %d times, want once", got)
	}
	_, err = svc.SavingsCoverage(f.ctx, f.jordan)
	f.check(err)
	if got := c.n.Load(); got != 1 {
		t.Errorf("the cover check read the savings accounts %d times, want once", got)
	}
}
