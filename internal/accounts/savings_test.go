package accounts_test

import (
	"errors"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// TestRateOn: the latest row on or before the day; no rate before the first
// row (plan decision S3).
func TestRateOn(t *testing.T) {
	list := []accounts.SavingsRate{
		{FromOn: day("2026-09-01"), RateBP: 410},
		{FromOn: day("2026-01-01"), RateBP: 450},
		{FromOn: day("2026-03-01"), RateBP: 435},
		{FromOn: day("2027-01-01"), RateBP: 400},
	}
	if _, ok := accounts.RateOn(list, day("2025-12-31")); ok {
		t.Error("rate before the first row: ok")
	}
	for on, want := range map[string]money.RateBP{
		"2026-01-01": 450,
		"2026-08-31": 435,
		"2026-12-16": 410,
		"2027-01-01": 400,
	} {
		if got, ok := accounts.RateOn(list, day(on)); !ok || got != want {
			t.Errorf("rate on %s = %d, %v, want %d", on, got, ok, want)
		}
	}
	if _, ok := accounts.RateOn(nil, day("2026-01-01")); ok {
		t.Error("no rows: ok")
	}
}

func (f *dueFixture) savingsRates(who money.PersonID, acct int64) []accounts.SavingsRate {
	f.t.Helper()
	r, err := f.svc.SavingsRates(f.ctx, who, acct)
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

func TestSetAndRemoveSavingsRate(t *testing.T) {
	f := newDueFixture(t, "2026-12-16")
	jordan, casey, riley := f.person("Jordan"), f.person("Casey"), f.person("Riley")
	sav := f.manualOf(jordan, accounts.KindSavings, "High-Yield Savings", 1845012, "2026-01-01")
	f.check(f.svc.Share(f.ctx, jordan, sav, casey, accounts.RightsEdit))
	f.check(f.svc.Share(f.ctx, jordan, sav, riley, accounts.RightsView))

	if got := f.savingsRates(jordan, sav); len(got) != 0 || got == nil {
		t.Fatalf("rates before = %#v, want empty", got)
	}
	f.check(f.svc.SetSavingsRate(f.ctx, casey, sav, day("2026-09-01"), 410))
	f.check(f.svc.SetSavingsRate(f.ctx, jordan, sav, day("2026-03-01"), 435))
	f.check(f.svc.SetSavingsRate(f.ctx, jordan, sav, day("2026-01-01"), 450))
	want := []accounts.SavingsRate{{FromOn: day("2026-09-01"), RateBP: 410}, {FromOn: day("2026-03-01"), RateBP: 435}, {FromOn: day("2026-01-01"), RateBP: 450}}
	got := f.savingsRates(riley, sav)
	if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("rates = %+v, want %+v", got, want)
	}
	if err := f.svc.SetSavingsRate(f.ctx, riley, sav, day("2027-01-01"), 400); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("view rights set: %v", err)
	}
	if err := f.svc.RemoveSavingsRate(f.ctx, riley, sav, day("2026-01-01")); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("view rights remove: %v", err)
	}

	// The same date replaces the rate, with before and after.
	f.check(f.svc.SetSavingsRate(f.ctx, jordan, sav, day("2026-09-01"), 420))
	if got := f.savingsRates(jordan, sav); got[0].RateBP != 420 {
		t.Fatalf("replaced rate = %+v", got[0])
	}
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = $2 and actor_id = $3
		and (before->>'rateBp')::int = 410 and (after->>'rateBp')::int = 420 and after->>'fromOn' = '2026-09-01'`,
		sav, accounts.ActionRateSet, int64(jordan)); n != 1 {
		t.Fatalf("replacing rows = %d, want 1", n)
	}
	// The same rate again writes nothing.
	f.check(f.svc.SetSavingsRate(f.ctx, jordan, sav, day("2026-09-01"), 420))
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = $2`, sav, accounts.ActionRateSet); n != 4 {
		t.Fatalf("rate.set rows = %d, want 4", n)
	}

	f.check(f.svc.RemoveSavingsRate(f.ctx, casey, sav, day("2026-01-01")))
	if got := f.savingsRates(jordan, sav); len(got) != 2 {
		t.Fatalf("rates after remove = %+v", got)
	}
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = $2
		and (before->>'rateBp')::int = 450 and after is null`, sav, accounts.ActionRateRemoved); n != 1 {
		t.Fatalf("rate.removed rows = %d, want 1", n)
	}
	if err := f.svc.RemoveSavingsRate(f.ctx, jordan, sav, day("2026-01-01")); !isNotFound(err) {
		t.Fatalf("removing a missing row: %v", err)
	}
}

func TestSavingsRateValidation(t *testing.T) {
	f := newDueFixture(t, "2026-12-16")
	jordan := f.person("Jordan")
	sav := f.manualOf(jordan, accounts.KindSavings, "High-Yield Savings", 1845012, "2026-01-01")
	card := f.card(jordan, "Card", 10)
	if err := f.svc.SetSavingsRate(f.ctx, jordan, card, day("2026-01-01"), 410); validationField(err) != "fromOn" {
		t.Fatalf("rate on a card: %v", err)
	}
	if err := f.svc.RemoveSavingsRate(f.ctx, jordan, card, day("2026-01-01")); validationField(err) != "fromOn" {
		t.Fatalf("remove on a card: %v", err)
	}
	for _, r := range []money.RateBP{-1, 10001} {
		if err := f.svc.SetSavingsRate(f.ctx, jordan, sav, day("2026-01-01"), r); validationField(err) != "rateBp" {
			t.Fatalf("rate %d: %v", r, err)
		}
	}
	for _, r := range []money.RateBP{0, 10000} {
		f.check(f.svc.SetSavingsRate(f.ctx, jordan, sav, day("2026-01-01"), r))
	}
	if err := f.svc.SetSavingsRate(f.ctx, jordan, sav, day("0001-01-01"), 410); validationField(err) != "fromOn" {
		t.Fatalf("zero date: %v", err)
	}
	// A future date is allowed.
	f.check(f.svc.SetSavingsRate(f.ctx, jordan, sav, day("2027-03-01"), 400))
}

// seedSavings adds a rate, a pick and a mark to a savings account.
func (f *dueFixture) seedSavings(jordan money.PersonID, sav int64) {
	f.t.Helper()
	f.check(f.svc.SetSavingsRate(f.ctx, jordan, sav, day("2026-01-01"), 450))
	tx, err := f.svc.AddEntry(f.ctx, jordan, sav, accounts.EntryInput{PostedOn: day("2026-11-30"), Amount: 6210, Description: "INTEREST PAID"})
	f.check(err)
	f.scalar(`with p as (insert into savings_interest (account_id, description, transaction_id, picked_by) values ($1, 'INTEREST PAID', $2, $3) returning 1),
		m as (insert into interest_marks (transaction_id, interest, marked_by) values ($2, true, $3) returning 1)
		select (select count(*) from p) + (select count(*) from m)`, sav, tx.ID, int64(jordan))
}

func TestKindChangeDropsSavings(t *testing.T) {
	f := newDueFixture(t, "2026-12-16")
	jordan := f.person("Jordan")
	sav := f.manualOf(jordan, accounts.KindSavings, "High-Yield Savings", 1845012, "2026-01-01")
	f.seedSavings(jordan, sav)
	_, err := f.svc.UpdateAccount(f.ctx, jordan, sav, accounts.AccountUpdate{Kind: ptr(accounts.KindChecking)})
	f.check(err)
	for _, q := range []string{
		`select count(*) from savings_rates where account_id = $1`,
		`select count(*) from savings_interest where account_id = $1`,
		`select count(*) from interest_marks where transaction_id in (select id from transactions where account_id = $1)`,
	} {
		if n := f.scalar(q, sav); n != 0 {
			t.Fatalf("%s = %d, want 0", q, n)
		}
	}
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = 'account.kind'
		and (before->'savingsRates'->0->>'rateBp')::int = 450 and before->'interestPick'->>'description' = 'INTEREST PAID'`, sav); n != 1 {
		t.Fatalf("kind change rows naming the rates and pick = %d, want 1", n)
	}
}

func TestKindChangeToSavingsRecordsNoRates(t *testing.T) {
	f := newDueFixture(t, "2026-12-16")
	jordan := f.person("Jordan")
	sav := f.manualOf(jordan, accounts.KindChecking, "Everyday", 1000, "2026-01-01")
	_, err := f.svc.UpdateAccount(f.ctx, jordan, sav, accounts.AccountUpdate{Kind: ptr(accounts.KindSavings)})
	f.check(err)
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = 'account.kind'
		and before ? 'savingsRates'`, sav); n != 0 {
		t.Fatalf("kind rows with savings rates = %d, want 0", n)
	}
}

func TestRemoveAccountDeletesSavings(t *testing.T) {
	f := newDueFixture(t, "2026-12-16")
	jordan := f.person("Jordan")
	sav := f.manualOf(jordan, accounts.KindSavings, "High-Yield Savings", 1845012, "2026-01-01")
	f.seedSavings(jordan, sav)
	f.check(f.svc.RemoveAccount(f.ctx, jordan, sav))
	for _, q := range []string{
		`select count(*) from savings_rates where account_id = $1`,
		`select count(*) from savings_interest where account_id = $1`,
		`select count(*) from interest_marks where transaction_id in (select id from transactions where account_id = $1)`,
	} {
		if n := f.scalar(q, sav); n != 0 {
			t.Fatalf("%s = %d, want 0", q, n)
		}
	}
}
