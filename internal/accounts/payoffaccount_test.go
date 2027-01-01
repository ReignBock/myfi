package accounts_test

import (
	"errors"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

func (f *dueFixture) savings(who money.PersonID, name string) int64 {
	f.t.Helper()
	return f.manualOf(who, accounts.KindSavings, name, 100000, "2026-01-01")
}

func (f *dueFixture) hide(who money.PersonID, acct int64, hidden bool) {
	f.t.Helper()
	f.must(f.svc.UpdateAccount(f.ctx, who, acct, accounts.AccountUpdate{Hidden: &hidden}))
}

// wantPayoff checks the payoff account of a promotion. id is 0 for none.
func (f *dueFixture) wantPayoff(name string, acct int64, promo *int64, id int64, chosen, pick bool) {
	f.t.Helper()
	got, gotPick, err := f.svc.PayoffAccountOf(f.ctx, acct, promo)
	f.check(err)
	if gotPick != pick || (got == nil) != (id == 0) || got != nil && (got.ID != id || got.Chosen != chosen) {
		f.t.Fatalf("%s: payoff account = %+v, pick %v; want %d, chosen %v, pick %v", name, got, gotPick, id, chosen, pick)
	}
}

// actions counts the history rows of an account with an action.
func (f *dueFixture) actions(acct int64, action string) int64 {
	f.t.Helper()
	return f.scalar(`select count(*) from account_history where account_id = $1 and action = $2`, acct, action)
}

func TestPayoffAccount(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-16")
	jordan, casey := f.person("Jordan"), f.person("Casey")
	sofa := f.sofa(jordan, func(*accounts.Details) {})
	f.check(f.svc.Share(f.ctx, jordan, sofa, casey, accounts.RightsEdit))
	f.savings(casey, "Casey's savings") // Jordan, the owner, does not see it
	f.wantPayoff("no savings account", sofa, nil, 0, false, false)

	rainy := f.savings(jordan, "Rainy day")
	f.must(f.svc.UpdateAccount(f.ctx, jordan, rainy, accounts.AccountUpdate{DisplayName: ptr("Umbrella")}))
	f.wantPayoff("one savings account", sofa, nil, rainy, false, false)
	if got, _, err := f.svc.PayoffAccountOf(f.ctx, sofa, nil); err != nil || got.Name != "Umbrella" {
		t.Fatalf("name = %+v, %v, want the shown name", got, err)
	}
	if n := f.scalar(`select count(*) from account_details where payoff_account_id is not null`); n != 0 {
		t.Fatal("the only savings account was stored as a choice")
	}

	euros := f.savings(jordan, "Euros")
	f.exec(`update accounts set currency = 'EUR' where id = $1`, euros)
	f.wantPayoff("one in euros is not offered", sofa, nil, rainy, false, false)

	shared := f.savings(casey, "Shared savings")
	f.check(f.svc.Share(f.ctx, casey, shared, jordan, accounts.RightsView))
	f.wantPayoff("two savings accounts", sofa, nil, 0, false, true)

	f.check(f.svc.SetPayoffAccount(f.ctx, jordan, sofa, nil, &shared))
	f.wantPayoff("a chosen one", sofa, nil, shared, true, false)
	f.hide(casey, shared, true)
	f.wantPayoff("a hidden one counts as none", sofa, nil, rainy, false, false)
	f.hide(casey, shared, false)
	f.wantPayoff("shown again", sofa, nil, shared, true, false)
	f.check(f.svc.Share(f.ctx, casey, shared, jordan, ""))
	f.wantPayoff("the owner no longer sees it", sofa, nil, rainy, false, false)
	f.check(f.svc.Share(f.ctx, casey, shared, jordan, accounts.RightsView))
	f.wantPayoff("the owner sees it again", sofa, nil, shared, true, false)

	f.hide(jordan, rainy, true)
	f.check(f.svc.SetPayoffAccount(f.ctx, jordan, sofa, nil, nil))
	f.wantPayoff("the owner's own hidden one is not offered", sofa, nil, shared, false, false)
	if err := f.svc.SetPayoffAccount(f.ctx, jordan, sofa, nil, &rainy); validationField(err) != "payoffAccountId" {
		t.Fatalf("choosing one's own hidden account = %v", err)
	}
	f.hide(jordan, rainy, false)
	f.wantPayoff("the choice is taken back", sofa, nil, 0, false, true)
}

func TestPayoffAccountTakesNoPart(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-16")
	jordan := f.person("Jordan")
	sofa, savings := f.sofa(jordan, func(*accounts.Details) {}), f.savings(jordan, "Rainy day")
	f.wantPayoff("the card itself", f.card(jordan, "Card", 10), nil, 0, false, false)
	f.wantPayoff("a promotion that does not exist", sofa, ptr[int64](99), 0, false, false)
	f.exec(`update accounts set currency = 'EUR' where id = $1`, sofa)
	f.wantPayoff("a promotion in euros", sofa, nil, 0, false, false)
	var conflict *accounts.ConflictError
	if err := f.svc.SetPayoffAccount(f.ctx, jordan, sofa, nil, &savings); !errors.As(err, &conflict) {
		t.Fatalf("choosing for a promotion in euros = %v, want a conflict", err)
	}
	if err := f.svc.SetPayoffAccount(f.ctx, jordan, savings, nil, &savings); !errors.As(err, &conflict) {
		t.Fatalf("choosing for a savings account = %v, want a conflict", err)
	}
	bare := f.manualOf(jordan, accounts.KindPromotion, "Bare", -1000, "2026-12-01")
	if err := f.svc.SetPayoffAccount(f.ctx, jordan, bare, nil, &savings); !errors.As(err, &conflict) {
		t.Fatalf("choosing without details = %v, want a conflict", err)
	}
}

func TestPayoffAccountOfEachPromotion(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-16")
	jordan := f.person("Jordan")
	one, two := f.savings(jordan, "One"), f.savings(jordan, "Two")
	sofa := f.sofa(jordan, func(*accounts.Details) {})
	card, laptop := f.laptopCard(jordan)

	f.check(f.svc.SetPayoffAccount(f.ctx, jordan, card, &laptop.ID, &one))
	f.wantPayoff("the promotion on the card", card, &laptop.ID, one, true, false)
	f.wantPayoff("the promotion account", sofa, nil, 0, false, true)
	f.check(f.svc.SetPayoffAccount(f.ctx, jordan, sofa, nil, &two))
	f.wantPayoff("the promotion on the card", card, &laptop.ID, one, true, false)
	f.wantPayoff("the promotion account", sofa, nil, two, true, false)

	if err := f.svc.SetPayoffAccount(f.ctx, jordan, sofa, &laptop.ID, &one); !isNotFound(err) {
		t.Fatalf("a promotion of another account = %v, want not found", err)
	}
	f.check(f.svc.UpdatePromotion(f.ctx, jordan, card, laptop.ID, accounts.PromotionUpdate{Name: ptr("Computer")}))
	f.wantPayoff("after a new name", card, &laptop.ID, one, true, false)

	// Removing one and changing the kind of the other leaves neither chosen.
	f.check(f.svc.RemoveAccount(f.ctx, jordan, one))
	f.must(f.svc.UpdateAccount(f.ctx, jordan, two, accounts.AccountUpdate{Kind: ptr(accounts.KindChecking)}))
	if n := f.scalar(`select (select count(*) from account_details where payoff_account_id is not null)
		+ (select count(*) from promotions where payoff_account_id is not null)`); n != 0 {
		t.Fatalf("payoff accounts left = %d, want 0", n)
	}
}

func TestSetPayoffAccount(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-16")
	jordan, casey, riley := f.person("Jordan"), f.person("Casey"), f.person("Riley")
	sofa := f.sofa(jordan, func(*accounts.Details) {})
	f.check(f.svc.Share(f.ctx, jordan, sofa, casey, accounts.RightsEdit))
	f.check(f.svc.Share(f.ctx, jordan, sofa, riley, accounts.RightsView))
	rainy, private := f.savings(jordan, "Rainy day"), f.savings(jordan, "Private")
	f.check(f.svc.Share(f.ctx, jordan, rainy, casey, accounts.RightsView))
	f.check(f.svc.Share(f.ctx, jordan, rainy, riley, accounts.RightsView))

	if err := f.svc.SetPayoffAccount(f.ctx, riley, sofa, nil, &rainy); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("view rights only = %v, want forbidden", err)
	}
	if err := f.svc.SetPayoffAccount(f.ctx, f.person("Sam"), sofa, nil, &rainy); !isNotFound(err) {
		t.Fatalf("a stranger = %v, want not found", err)
	}

	hidden, euros := f.savings(casey, "Hidden"), f.savings(casey, "Euros")
	for _, acct := range []int64{hidden, euros} {
		f.check(f.svc.Share(f.ctx, casey, acct, jordan, accounts.RightsView))
	}
	f.hide(casey, hidden, true)
	f.exec(`update accounts set currency = 'EUR' where id = $1`, euros)
	checking := f.manualOf(jordan, accounts.KindChecking, "Everyday", 1000, "2026-01-01")
	f.check(f.svc.Share(f.ctx, jordan, checking, casey, accounts.RightsEdit))
	missing := f.svc.SetPayoffAccount(f.ctx, casey, sofa, nil, ptr[int64](9999))
	if validationField(missing) != "payoffAccountId" {
		t.Fatalf("a missing account = %v", missing)
	}
	for name, acct := range map[string]int64{
		"one that only the owner sees": private, "one that the owner does not see": f.savings(casey, "Casey's own"),
		"a checking account": checking, "a hidden account": hidden, "one in euros": euros,
	} {
		if err := f.svc.SetPayoffAccount(f.ctx, casey, sofa, nil, &acct); validationField(err) != "payoffAccountId" || err.Error() != missing.Error() {
			t.Errorf("%s = %v, want the same as a missing one", name, err)
		}
	}
	if n := f.actions(sofa, accounts.ActionPayoffAccount); n != 0 {
		t.Fatalf("refused choices wrote %d history lines", n)
	}

	for range 2 {
		f.check(f.svc.SetPayoffAccount(f.ctx, casey, sofa, nil, &rainy))
	}
	if n := f.actions(sofa, accounts.ActionPayoffAccount); n != 1 {
		t.Fatalf("history lines for one choice = %d, want 1", n)
	}
	f.check(f.svc.SetDetails(f.ctx, jordan, sofa, with(sofaDetails(), func(d *accounts.Details) { d.PaymentCents = ptr[money.Cents](6000) })))
	f.wantPayoff("after a change of the details", sofa, nil, rainy, true, false)

	// Casey sees that Jordan chose another account, and not which.
	f.check(f.svc.SetPayoffAccount(f.ctx, jordan, sofa, nil, &private))
	last := func(who money.PersonID) accounts.HistoryEntry {
		h, err := f.svc.History(f.ctx, who, sofa)
		f.check(err)
		return h[len(h)-1]
	}
	if e := last(jordan); rec(t, e.Before, "payoffAccountId") != float64(rainy) || rec(t, e.After, "payoffAccountId") != float64(private) {
		t.Fatalf("Jordan reads %s to %s", e.Before, e.After)
	}
	if e := last(casey); rec(t, e.Before, "payoffAccountId") != float64(rainy) || rec(t, e.After, "payoffAccountId") != nil || rec(t, e.After, "payoffAccountHidden") != true {
		t.Fatalf("Casey reads %s to %s", e.Before, e.After)
	}
}
