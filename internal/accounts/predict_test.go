package accounts_test

import (
	"errors"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// manualOf makes a manual account of kind for who, with a starting balance
// (negative when owed) on a date. Its creation date is the starting date, so
// amount due tests do not depend on the real clock.
func (f *dueFixture) manualOf(who money.PersonID, kind, name string, start money.Cents, on string) int64 {
	f.t.Helper()
	a, err := f.svc.CreateManual(f.ctx, who, accounts.ManualInput{Name: name, Kind: kind, StartingBalance: start, StartingOn: day(on)})
	if err != nil {
		f.t.Fatal(err)
	}
	f.exec(`update accounts set created_at = $2 where id = $1`, a.ID, day(on))
	return a.ID
}

// manualLoan makes a manual 6.00% loan due on the 10th, owing $8,412.00 on
// Nov 1, with a payment of $334.30.
func (f *dueFixture) manualLoan(who money.PersonID) int64 {
	f.t.Helper()
	loan := f.manualOf(who, accounts.KindLoan, "Car loan", -841200, "2026-11-01")
	f.check(f.svc.SetDetails(f.ctx, who, loan, accounts.Details{DueDay: 10, RateBP: 600, PaymentCents: ptr[money.Cents](33430), TermMonths: ptr(60)}))
	return loan
}

func (f *dueFixture) predictions(who money.PersonID, acct int64) []accounts.Prediction {
	f.t.Helper()
	p, err := f.svc.Predictions(f.ctx, who, acct)
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

func (f *dueFixture) account(who money.PersonID, acct int64) accounts.Account {
	f.t.Helper()
	a, err := f.svc.GetAccount(f.ctx, who, acct)
	if err != nil {
		f.t.Fatal(err)
	}
	return a
}

func (f *dueFixture) today(s string) { f.clk.set(day(s).Add(12 * time.Hour)) }

func TestPredictionAfterDueDate(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-11-15")
	jordan := f.person("Jordan")
	loan := f.manualLoan(jordan)
	f.payment(loan, jordan, "2026-11-05", -33430)

	got := f.predictions(jordan, loan)
	// 841200 - 33430 = 807770 owed, plus round_half_up(807770 * 600 / 120000) = 4039.
	want := accounts.Prediction{AccountID: loan, OnDay: day("2026-11-10"), Balance: -811809,
		LastConfirmed: -841200, LastConfirmedOn: day("2026-11-01")}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("predictions = %+v, want [%+v]", got, want)
	}
	a := f.account(jordan, loan)
	if a.Balance != -811809 || !a.Predicted || !a.BalanceOn.Equal(day("2026-11-10")) {
		t.Fatalf("account = %+v, want predicted -811809 on Nov 10", a)
	}

	// The Dec 10 item reads the balance on Nov 10, which is predicted. The
	// predicted balance is more than the payment, so it does not change the
	// amount, and the item is not predicted.
	items := f.dueFor(jordan, loan)
	if d := f.dueOn(items, "2026-11-10"); d.Predicted {
		t.Fatalf("Nov 10 item read no prediction: %+v", d)
	}
	if d := f.dueOn(items, "2026-12-10"); d.Predicted || d.Amount != 33430 {
		t.Fatalf("Dec 10 item = %+v, want 33430, not predicted", d)
	}

	// The overview carries the account's flag.
	f.days(jordan, 15)
	o := f.overview(jordan, accounts.ViewMine)
	if len(o.Due) != 1 || o.Due[0].Predicted || !o.Due[0].DueOn.Equal(day("2026-12-10")) {
		t.Fatalf("overview due = %+v", o.Due)
	}
	if len(o.Accounts) != 1 || !o.Accounts[0].Predicted || o.Accounts[0].Balance != -811809 {
		t.Fatalf("overview accounts = %+v", o.Accounts)
	}
}

// TestLoanDuePredictedWhenPredictionCapsIt: a loan's item is predicted only
// when the predicted balance owed is less than the payment, so the prediction
// sets the amount.
func TestLoanDuePredictedWhenPredictionCapsIt(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-11-15")
	jordan := f.person("Jordan")
	loan := f.manualOf(jordan, accounts.KindLoan, "Small loan", -40000, "2026-11-01")
	f.check(f.svc.SetDetails(f.ctx, jordan, loan, accounts.Details{DueDay: 10, RateBP: 600, PaymentCents: ptr[money.Cents](33430), TermMonths: ptr(60)}))
	f.payment(loan, jordan, "2026-11-05", -33430)
	// 40000 - 33430 = 6570 owed, plus round_half_up(6570 * 600 / 120000) = 33.
	if d := f.dueOn(f.dueFor(jordan, loan), "2026-12-10"); !d.Predicted || d.Amount != 6603 {
		t.Fatalf("Dec 10 item = %+v, want predicted 6603", d)
	}
	f.days(jordan, 15)
	o := f.overview(jordan, accounts.ViewMine)
	if len(o.Due) != 1 || !o.Due[0].Predicted || o.Due[0].Amount != 6603 {
		t.Fatalf("overview due = %+v", o.Due)
	}
	// A predicted amount still unpaid makes what is left predicted too.
	if !o.LeftAfterPredicted || o.LeftAfter != -6603 {
		t.Fatalf("left after = %d predicted %v, want -6603 predicted", o.LeftAfter, o.LeftAfterPredicted)
	}
}

func TestPredictionCountsHandEnteredCharges(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-11-15")
	jordan := f.person("Jordan")
	card := f.manualOf(jordan, accounts.KindCard, "Store card", -10000, "2026-11-01")
	f.check(f.svc.SetDetails(f.ctx, jordan, card, accounts.Details{DueDay: 10, RateBP: 1200, MinPaymentCents: ptr[money.Cents](2500)}))
	f.must(f.svc.AddEntry(f.ctx, jordan, card, accounts.EntryInput{PostedOn: day("2026-11-03"), Amount: -5000, Description: "Groceries"}))
	f.must(f.svc.AddEntry(f.ctx, jordan, card, accounts.EntryInput{PostedOn: day("2026-11-04"), Amount: 2000, Description: "Refund"}))
	f.must(f.svc.AddEntry(f.ctx, jordan, card, accounts.EntryInput{PostedOn: day("2026-11-12"), Amount: -1000, Description: "Lunch"}))
	// The entry on the confirmed day is already in the confirmed balance.
	f.must(f.svc.AddEntry(f.ctx, jordan, card, accounts.EntryInput{PostedOn: day("2026-11-01"), Amount: -7777, Description: "Old"}))

	// 10000 + 5000 - 2000 = 13000 owed, plus round_half_up(13000 * 1200 / 120000) = 130.
	got := f.predictions(jordan, card)
	if len(got) != 1 || got[0].Balance != -13130 {
		t.Fatalf("predictions = %+v, want -13130", got)
	}
	// The Nov 12 charge comes after the prediction and adds to the balance.
	if a := f.account(jordan, card); a.Balance != -14130 || !a.Predicted {
		t.Fatalf("account = %+v, want predicted -14130", a)
	}
}

func TestPromotionNoInterestBeforeEnd(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-11-01")
	jordan := f.person("Jordan")

	// A promotion account at 24.99% predicts no interest.
	promo := f.manualOf(jordan, accounts.KindPromotion, "Sofa", -100000, "2026-11-01")
	f.check(f.svc.SetDetails(f.ctx, jordan, promo, accounts.Details{DueDay: 10, RateBP: 2499, PaymentCents: ptr[money.Cents](10000),
		PromoEndOn: ptr(day("2027-06-01")), PostPromoRateBP: ptr[money.RateBP](2499)}))

	// A manual card at 12.00% holding a promotion: its interest leaves the
	// promotion out.
	card := f.manualOf(jordan, accounts.KindCard, "Card", -150000, "2026-11-01")
	f.check(f.svc.SetDetails(f.ctx, jordan, card, accounts.Details{DueDay: 10, RateBP: 1200, MinPaymentCents: ptr[money.Cents](2500)}))
	inside, err := f.svc.AddPromotion(f.ctx, jordan, card, accounts.PromotionInput{Name: "Laptop", PurchaseOn: day("2026-10-01"),
		EndOn: day("2027-10-01"), PaymentCents: 10000, PostPromoRateBP: 2699, Balance: 100000, PurchaseCents: 100000})
	if err != nil {
		t.Fatal(err)
	}

	f.payment(promo, jordan, "2026-11-05", -10000)
	f.payment(promo, jordan, "2026-12-05", -10000)
	f.today("2026-12-15")

	got := f.predictions(jordan, promo)
	if len(got) != 2 || got[0].Balance != -90000 || got[1].Balance != -80000 ||
		!got[0].OnDay.Equal(day("2026-11-10")) || !got[1].OnDay.Equal(day("2026-12-10")) {
		t.Fatalf("promotion account predictions = %+v, want -90000 then -80000", got)
	}

	// Nov 10: the promotion has 90000 left, so interest is on 60000: 600.
	// Dec 10: 150600 owed, 80000 in the promotion, interest on 70600: 706.
	got = f.predictions(jordan, card)
	var acct, promos []accounts.Prediction
	for _, p := range got {
		if p.PromotionID == nil {
			acct = append(acct, p)
		} else {
			promos = append(promos, p)
		}
	}
	if len(acct) != 2 || acct[0].Balance != -150600 || acct[1].Balance != -151306 {
		t.Fatalf("card predictions = %+v, want -150600 then -151306", acct)
	}
	if len(promos) != 2 || *promos[0].PromotionID != inside.ID || promos[0].Balance != -90000 || promos[1].Balance != -80000 {
		t.Fatalf("promotion predictions = %+v", promos)
	}
}

func TestPromotionInsideCardPredicted(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-01")
	jordan := f.person("Jordan")
	card := f.card(jordan, "Card", 10)
	f.balance(card, "2026-11-01", -50000)
	p, err := f.svc.AddPromotion(f.ctx, jordan, card, accounts.PromotionInput{Name: "Desk", PurchaseOn: day("2026-11-01"),
		EndOn: day("2027-12-01"), PaymentCents: 10000, PostPromoRateBP: 2699, Balance: 25000, PurchaseCents: 25000})
	if err != nil {
		t.Fatal(err)
	}
	f.today("2027-02-15")

	got := f.predictions(jordan, card)
	want := []money.Cents{-15000, -5000, 0}
	dates := []string{"2026-12-10", "2027-01-10", "2027-02-10"}
	if len(got) != len(want) {
		t.Fatalf("predictions = %+v, want %d", got, len(want))
	}
	for i, g := range got {
		if g.PromotionID == nil || *g.PromotionID != p.ID || g.Balance != want[i] || !g.OnDay.Equal(day(dates[i])) ||
			g.LastConfirmed != -25000 || !g.LastConfirmedOn.Equal(day("2026-12-01")) {
			t.Fatalf("prediction %d = %+v, want %d on %s", i, g, want[i], dates[i])
		}
	}
	// A synced card's own balance is never predicted.
	if a := f.account(jordan, card); a.Predicted || a.Balance != -50000 {
		t.Fatalf("account = %+v", a)
	}
	// The Jan 10 item reads the promotion on Dec 10: 15000 left, so 35000
	// outside. December left all of that unpaid, so January has its 10000 payment.
	f.today("2027-01-05")
	items := f.dueFor(jordan, card)
	if d := f.dueOn(items, "2027-01-10"); !d.Predicted || d.Amount != 10000 {
		t.Fatalf("Jan 10 item = %+v, want predicted 10000", d)
	}
	// The Dec 10 item's balance day is Nov 10, before the promotion's first
	// confirmed balance, so it uses that balance, which is not a prediction.
	if d := f.dueOn(items, "2026-12-10"); d.Predicted || d.Amount != 35000 {
		t.Fatalf("Dec 10 item = %+v, want not predicted", d)
	}
}

func TestConfirmMakesConfirmed(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-11-15")
	jordan := f.person("Jordan")
	loan := f.manualLoan(jordan)
	f.payment(loan, jordan, "2026-11-05", -33430)
	p := f.predictions(jordan, loan)[0]

	f.check(f.svc.Confirm(f.ctx, jordan, loan, nil, p.OnDay, p.Balance))
	if got := f.predictions(jordan, loan); len(got) != 0 {
		t.Fatalf("predictions after confirm = %+v", got)
	}
	a := f.account(jordan, loan)
	if a.Predicted || a.Balance != -811809 || !a.BalanceOn.Equal(day("2026-11-10")) {
		t.Fatalf("account = %+v, want confirmed -811809 on Nov 10", a)
	}
	if d := f.dueOn(f.dueFor(jordan, loan), "2026-12-10"); d.Predicted {
		t.Fatalf("Dec 10 item still predicted: %+v", d)
	}
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = 'balance.confirmed'`, loan); n != 1 {
		t.Fatalf("history rows = %d", n)
	}

	// Rules.
	var v *accounts.ValidationError
	if err := f.svc.Confirm(f.ctx, jordan, loan, nil, day("2026-11-16"), -800000); !errors.As(err, &v) || v.Field != "onDay" {
		t.Fatalf("future day = %v", err)
	}
	if err := f.svc.Confirm(f.ctx, jordan, loan, nil, time.Time{}, -800000); !errors.As(err, &v) || v.Field != "onDay" {
		t.Fatalf("no day = %v", err)
	}
	if err := f.svc.Confirm(f.ctx, jordan, loan, nil, day("2026-11-10"), -money.MaxBillCents-1); !errors.As(err, &v) || v.Field != "balanceCents" {
		t.Fatalf("too large = %v", err)
	}
	synced := f.card(jordan, "Card", 10)
	if err := f.svc.Confirm(f.ctx, jordan, synced, nil, day("2026-11-10"), -1000); !errors.As(err, &v) || v.Message != "Synced balances come from the bank." {
		t.Fatalf("synced = %v", err)
	}
	// A promotion inside a synced card is confirmed; another account's
	// promotion is not found.
	f.balance(synced, "2026-11-01", -5000)
	promo, err := f.svc.AddPromotion(f.ctx, jordan, synced, accounts.PromotionInput{Name: "TV", PurchaseOn: day("2026-10-01"),
		EndOn: day("2027-10-01"), PaymentCents: 1000, PostPromoRateBP: 2699, Balance: 4000, PurchaseCents: 4000})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Confirm(f.ctx, jordan, loan, &promo.ID, day("2026-11-15"), -3000); !isNotFound(err) {
		t.Fatalf("other account's promotion = %v", err)
	}
	if err := f.svc.Confirm(f.ctx, jordan, synced, &promo.ID, day("2026-11-15"), 100); !errors.As(err, &v) || v.Field != "balanceCents" {
		t.Fatalf("promotion in credit = %v", err)
	}
	f.check(f.svc.Confirm(f.ctx, jordan, synced, &promo.ID, day("2026-11-15"), -3000))
	ps, err := f.svc.Promotions(f.ctx, jordan, synced)
	if err != nil || len(ps) != 1 || ps[0].Balance != -3000 || !ps[0].BalanceOn.Equal(day("2026-11-15")) {
		t.Fatalf("promotions = %+v, %v", ps, err)
	}
}

func TestAdjustUsesPersonsValue(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-11-15")
	jordan := f.person("Jordan")
	loan := f.manualLoan(jordan)
	f.payment(loan, jordan, "2026-11-05", -33430)

	// The lender says $8,120.00, not the predicted $8,118.09.
	f.check(f.svc.Confirm(f.ctx, jordan, loan, nil, day("2026-11-10"), -812000))
	if a := f.account(jordan, loan); a.Predicted || a.Balance != -812000 {
		t.Fatalf("account = %+v", a)
	}
	// The next prediction builds on the person's value: 812000 + 4060.
	f.today("2026-12-15")
	got := f.predictions(jordan, loan)
	want := accounts.Prediction{AccountID: loan, OnDay: day("2026-12-10"), Balance: -816060,
		LastConfirmed: -812000, LastConfirmedOn: day("2026-11-10")}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("predictions = %+v, want [%+v]", got, want)
	}
}

func TestUnconfirmedNeverUsedAsConfirmed(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-15")
	jordan := f.person("Jordan")
	loan := f.manualLoan(jordan)
	f.payment(loan, jordan, "2026-11-05", -33430)

	got := f.predictions(jordan, loan)
	// Nov 10: 811809. Dec 10: 811809 + round_half_up(811809 * 600 / 120000) = 4059.
	if len(got) != 2 || got[0].Balance != -811809 || got[1].Balance != -815868 {
		t.Fatalf("predictions = %+v", got)
	}
	for _, p := range got {
		if p.LastConfirmed != -841200 || !p.LastConfirmedOn.Equal(day("2026-11-01")) {
			t.Fatalf("prediction %+v does not build on the confirmed Nov 1 balance", p)
		}
	}
	if n := f.scalar(`select count(*) from confirmed_balances where account_id = $1`, loan); n != 1 {
		t.Fatalf("confirmed balances = %d, want only the starting one", n)
	}
	if a := f.account(jordan, loan); !a.Predicted || a.Balance != -815868 {
		t.Fatalf("account = %+v", a)
	}
}

func TestManualCheckingHasNoPrediction(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-11-15")
	jordan := f.person("Jordan")
	checking := f.manualOf(jordan, accounts.KindChecking, "Cash box", 12345, "2026-11-01")
	f.must(f.svc.AddEntry(f.ctx, jordan, checking, accounts.EntryInput{PostedOn: day("2026-11-03"), Amount: -2000, Description: "Groceries"}))
	f.must(f.svc.AddEntry(f.ctx, jordan, checking, accounts.EntryInput{PostedOn: day("2026-12-03"), Amount: 500, Description: "Later"}))
	f.today("2027-01-15")
	if got := f.predictions(jordan, checking); len(got) != 0 {
		t.Fatalf("predictions = %+v", got)
	}
	a := f.account(jordan, checking)
	if a.Predicted || a.Balance != 10845 || !a.BalanceOn.Equal(day("2026-11-01")) {
		t.Fatalf("account = %+v, want 10845 not predicted", a)
	}
	// A correction is a confirmed balance.
	f.check(f.svc.Confirm(f.ctx, jordan, checking, nil, day("2027-01-01"), 9000))
	if a := f.account(jordan, checking); a.Balance != 9000 || !a.BalanceOn.Equal(day("2027-01-01")) {
		t.Fatalf("after correction = %+v", a)
	}
}

func TestViewRightsCannotConfirm(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-11-15")
	jordan, casey, riley := f.person("Jordan"), f.person("Casey"), f.person("Riley")
	loan := f.manualLoan(jordan)
	f.check(f.svc.Share(f.ctx, jordan, loan, casey, accounts.RightsView))
	entry, err := f.svc.AddEntry(f.ctx, jordan, loan, accounts.EntryInput{PostedOn: day("2026-11-03"), Amount: -100, Description: "Fee"})
	if err != nil {
		t.Fatal(err)
	}
	in := accounts.EntryInput{PostedOn: day("2026-11-04"), Amount: -100, Description: "Fee"}

	if got := f.predictions(casey, loan); len(got) != 1 {
		t.Fatalf("view reads predictions: %+v", got)
	}
	checks := map[string]error{
		"confirm":  f.svc.Confirm(f.ctx, casey, loan, nil, day("2026-11-10"), -811809),
		"add":      second(f.svc.AddEntry(f.ctx, casey, loan, in)),
		"expected": second(f.svc.AddExpected(f.ctx, casey, loan, in)),
		"update":   second(f.svc.UpdateEntry(f.ctx, casey, entry.ID, in)),
		"delete":   f.svc.DeleteEntry(f.ctx, casey, entry.ID),
	}
	for name, err := range checks {
		if !errors.Is(err, accounts.ErrForbidden) {
			t.Errorf("view %s = %v, want ErrForbidden", name, err)
		}
	}
	strangers := map[string]error{
		"confirm":     f.svc.Confirm(f.ctx, riley, loan, nil, day("2026-11-10"), -811809),
		"predictions": second(f.svc.Predictions(f.ctx, riley, loan)),
		"add":         second(f.svc.AddEntry(f.ctx, riley, loan, in)),
		"update":      second(f.svc.UpdateEntry(f.ctx, riley, entry.ID, in)),
		"delete":      f.svc.DeleteEntry(f.ctx, riley, entry.ID),
		"list":        second(f.svc.Transactions(f.ctx, riley, loan, nil)),
		"admin":       f.svc.Confirm(f.ctx, 0, loan, nil, day("2026-11-10"), -811809),
	}
	for name, err := range strangers {
		if !isNotFound(err) {
			t.Errorf("stranger %s = %v, want ErrNotFound", name, err)
		}
	}
	// Edit rights confirm.
	f.check(f.svc.Share(f.ctx, jordan, loan, casey, accounts.RightsEdit))
	f.check(f.svc.Confirm(f.ctx, casey, loan, nil, day("2026-11-10"), -811909))
}

// second returns the error of a two-value call.
func second[T any](_ T, err error) error { return err }
