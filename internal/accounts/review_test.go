package accounts_test

import (
	"slices"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// kindsOf returns the kind and level of each item, in order.
func kindsOf(items []accounts.Attention) []string {
	out := []string{}
	for _, a := range items {
		out = append(out, a.Kind+" "+a.Level)
	}
	return out
}

// one returns the only item of a kind.
func (f *dueFixture) one(who money.PersonID, kind string) accounts.Attention {
	f.t.Helper()
	var out []accounts.Attention
	for _, a := range f.attention(who) {
		if a.Kind == kind {
			out = append(out, a)
		}
	}
	if len(out) != 1 {
		f.t.Fatalf("%d items of kind %s, want 1: %v", len(out), kind, kindsOf(f.attention(who)))
	}
	return out[0]
}

func TestOverduePaymentIsAnAlert(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-05")
	jordan, casey, riley := f.person("Jordan"), f.person("Casey"), f.person("Riley")
	card := f.card(jordan, "Card", 10)
	f.days(jordan, 1, 15)
	f.days(casey, 1, 15)
	f.balance(card, "2026-12-01", -30000)
	f.check(f.svc.Share(f.ctx, jordan, card, casey, accounts.RightsEdit))
	f.check(f.svc.Share(f.ctx, jordan, card, riley, accounts.RightsView))
	if got := f.attention(jordan); len(got) != 0 {
		t.Fatalf("before the due date: %v", kindsOf(got))
	}

	f.today("2026-12-12")
	for _, who := range []money.PersonID{jordan, casey} {
		a := f.one(who, accounts.KindAttentionDue)
		if a.Level != accounts.LevelAlert || a.AccountID == nil || *a.AccountID != card || a.AccountName != "Card" ||
			a.On == nil || !a.On.Equal(day("2026-12-10")) || a.Amount != 30000 || a.Payoff {
			t.Fatalf("overdue item = %+v", a)
		}
	}
	// View-only people cannot act on it, so they are not asked.
	if got := f.attention(riley); len(got) != 0 {
		t.Fatalf("view-only: %v", kindsOf(got))
	}

	f.payment(card, jordan, "2026-12-12", 30000)
	if got := f.attention(jordan); len(got) != 0 {
		t.Fatalf("after paying: %v", kindsOf(got))
	}
}

func TestMissingDetailsIsAWarning(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-05")
	jordan, riley := f.person("Jordan"), f.person("Riley")
	loan := f.syncedAccount(jordan, accounts.KindLoan, "Car loan")
	f.syncedAccount(jordan, accounts.KindChecking, "Checking")
	f.check(f.svc.Share(f.ctx, jordan, loan, riley, accounts.RightsView))
	if a := f.one(jordan, accounts.KindAttentionDetails); a.Level != accounts.LevelWarning || *a.AccountID != loan {
		t.Fatalf("details item = %+v", a)
	}
	if got := f.attention(riley); len(got) != 0 {
		t.Fatalf("view-only: %v", kindsOf(got))
	}
}

func TestPredictionsTakeOneItemPerAccount(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-01-05")
	jordan := f.person("Jordan")
	loan := f.manualLoan(jordan)
	f.today("2026-12-20")
	want := len(f.predictions(jordan, loan))
	if want < 2 {
		t.Fatalf("%d predictions, want several", want)
	}
	if a := f.one(jordan, accounts.KindAttentionPredictions); a.Level != accounts.LevelWarning || a.Count != want || *a.AccountID != loan {
		t.Fatalf("predictions item = %+v, want count %d", a, want)
	}
}

// A 0% promotion's warning turns into an alert once its payoff date passes,
// and its overdue payoff is not listed a second time.
func TestPromotionPastItsPayoffIsOneAlert(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2027-06-20")
	jordan := f.person("Jordan")
	f.sofa(jordan, func(*accounts.Details) {})
	f.today("2027-10-02")
	if a := f.one(jordan, accounts.KindAttentionPromotion); a.Level != accounts.LevelWarning {
		t.Fatalf("before the payoff date: %+v", a)
	}
	f.today("2027-11-02")
	if a := f.one(jordan, accounts.KindAttentionPromotion); a.Level != accounts.LevelAlert {
		t.Fatalf("after the payoff date: %+v", a)
	}
	for _, a := range f.attention(jordan) {
		if a.Kind == accounts.KindAttentionDue && a.Payoff {
			t.Fatalf("the payoff is listed twice: %+v", a)
		}
	}
}

func TestDifferentChargeWaitsUntilAnswered(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	_, tx := f.carInsurance()
	a := f.one(f.jordan, accounts.KindAttentionDifference)
	if a.Level != accounts.LevelWarning || a.TransactionID == nil || *a.TransactionID != tx || *a.AccountID != f.everyday ||
		a.Name != "Car insurance" || a.Amount != 128400 || a.Expected != 120000 || a.On == nil || !a.On.Equal(day("2027-08-03")) {
		t.Fatalf("difference item = %+v", a)
	}
	f.check(f.updateMatch(f.jordan, tx, accounts.MatchUpdate{Acknowledge: true, Amount: ptr(accounts.AmountKeep)}))
	if got := kindsOf(f.attention(f.jordan)); slices.Contains(got, "difference warning") {
		t.Fatalf("after the answer: %v", got)
	}
}

func TestFinanceDayQuestionsAreWarnings(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.days(f.jordan, 1, 15)
	f.today("2026-12-19")
	f.balance(f.everyday, "2026-12-19", 100000)
	f.salary(nil)
	f.today("2026-12-22")
	if a := f.one(f.jordan, accounts.KindAttentionLatePay); a.Level != accounts.LevelWarning || *a.AccountID != f.everyday ||
		a.Amount != 250000 || !a.On.Equal(day("2026-12-20")) || a.Panel != "mine" {
		t.Fatalf("late pay item = %+v", a)
	}

	// A possible bill payment without a suggestion is listed; one with a
	// suggestion, open or turned down, is not.
	internet := f.billType("Internet", money.Portion{Person: f.jordan, BP: 5000}, money.Portion{Person: f.casey, BP: 5000})
	f.oneTime(f.casey, accounts.BillInput{Name: "Internet Co", Expected: 9000, FirstOn: day("2026-12-06"), Actual: ptr[money.Cents](9000)},
		splits.SplitInput{GroupID: f.group, BillTypeID: internet, Payer: f.casey})
	tx := f.tx(f.everyday, "2026-12-08", -9000, "INTERNET CO")
	if a := f.one(f.jordan, accounts.KindAttentionLink); a.Level != accounts.LevelWarning || *a.TransactionID != tx ||
		a.Name != "INTERNET CO" || a.Amount != 9000 || a.Panel != "mine" {
		t.Fatalf("link item = %+v", a)
	}
	f.exec(`insert into suggestions (transaction_id, person_id, target_kind, target_id, score, state) values ($1, $2, 'bill', 1, 1, 'rejected')`, tx, int64(f.jordan))
	if got := kindsOf(f.attention(f.jordan)); slices.Contains(got, "link warning") {
		t.Fatalf("with a suggestion turned down: %v", got)
	}
}
