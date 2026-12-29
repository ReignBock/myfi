package accounts_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// TestRateOn: the latest row on or before the day; no rate before the first
// row.
func TestRateOn(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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

// interestAccount is a synced savings account of Jordan's with two interest
// payments, a transfer in and an outgoing adjustment.
type interestAccount struct {
	acct                    int64
	oct, nov, transfer, adj int64
}

func (f *dueFixture) interestAccount(jordan money.PersonID) interestAccount {
	f.t.Helper()
	a := interestAccount{acct: f.syncedAccount(jordan, accounts.KindSavings, "High-Yield Savings")}
	a.oct = f.syncedTxDesc(a.acct, "2026-10-31", 6100, "INTEREST PAID 10/31")
	a.nov = f.syncedTxDesc(a.acct, "2026-11-30", 6210, "INTEREST PAID 11/30")
	a.transfer = f.syncedTxDesc(a.acct, "2026-11-05", 50000, "Transfer from checking")
	a.adj = f.syncedTxDesc(a.acct, "2026-11-06", -100, "INTEREST PAID ADJ")
	return a
}

// paymentIDs lists the account's interest payments' transaction IDs, oldest
// first.
func (f *dueFixture) paymentIDs(acct int64, manual bool) []int64 {
	f.t.Helper()
	got, err := f.svc.InterestPayments(f.ctx, acct, manual)
	f.check(err)
	ids := []int64{}
	for _, p := range got {
		ids = append(ids, p.TransactionID)
	}
	return ids
}

func validationMessage(err error) string {
	var v *accounts.ValidationError
	if errors.As(err, &v) {
		return v.Message
	}
	return ""
}

// TestInterestPickMatches: the pick matches posted money in with the same
// words; a mark overrides it either way; clearing the mark returns to the
// pattern.
func TestInterestPickMatches(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-16")
	jordan := f.person("Jordan")
	a := f.interestAccount(jordan)
	f.check(f.svc.SetInterestPick(f.ctx, jordan, a.acct, a.nov))
	if got := f.paymentIDs(a.acct, false); !slices.Equal(got, []int64{a.oct, a.nov}) {
		t.Fatalf("payments = %v, want %v", got, []int64{a.oct, a.nov})
	}
	got, err := f.svc.InterestPayments(f.ctx, a.acct, false)
	f.check(err)
	if got[0] != (accounts.InterestPayment{TransactionID: a.oct, On: day("2026-10-31"), Amount: 6100, Description: "INTEREST PAID 10/31"}) {
		t.Fatalf("first payment = %+v", got[0])
	}
	f.check(f.svc.MarkInterest(f.ctx, jordan, a.transfer, true))
	if got := f.paymentIDs(a.acct, false); !slices.Equal(got, []int64{a.oct, a.transfer, a.nov}) {
		t.Fatalf("payments with the transfer marked = %v", got)
	}
	f.check(f.svc.MarkInterest(f.ctx, jordan, a.oct, false))
	if got := f.paymentIDs(a.acct, false); !slices.Equal(got, []int64{a.transfer, a.nov}) {
		t.Fatalf("payments with October marked not interest = %v", got)
	}
	f.check(f.svc.ClearInterestMark(f.ctx, jordan, a.oct))
	if got := f.paymentIDs(a.acct, false); !slices.Equal(got, []int64{a.oct, a.transfer, a.nov}) {
		t.Fatalf("payments with October's mark cleared = %v", got)
	}
	if err := f.svc.ClearInterestMark(f.ctx, jordan, a.oct); !isNotFound(err) {
		t.Fatalf("clearing a missing mark: %v", err)
	}
	for action, want := range map[string]int64{
		accounts.ActionInterestPicked:   1,
		accounts.ActionInterestMarked:   2,
		accounts.ActionInterestUnmarked: 1,
	} {
		if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = $2`, a.acct, action); n != want {
			t.Errorf("%s rows = %d, want %d", action, n, want)
		}
	}
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = $2 and before is null
		and after->>'description' = 'INTEREST PAID 11/30' and (after->>'transactionId')::bigint = $3
		and after->>'postedOn' = '2026-11-30' and (after->>'amountCents')::bigint = 6210`,
		a.acct, accounts.ActionInterestPicked, a.nov); n != 1 {
		t.Errorf("interest.picked rows with the pick = %d, want 1", n)
	}
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = $2
		and (after->>'transactionId')::bigint = $3 and after->>'postedOn' = '2026-10-31'
		and (after->>'amountCents')::bigint = 6100 and after->>'description' = 'INTEREST PAID 10/31'
		and (after->>'interest')::boolean = false`, a.acct, accounts.ActionInterestMarked, a.oct); n != 1 {
		t.Errorf("interest.marked rows for October = %d, want 1", n)
	}

	// A new pick replaces the old, with before and after; clearing it records
	// the pick it removed.
	f.check(f.svc.SetInterestPick(f.ctx, jordan, a.acct, a.oct))
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = $2
		and before->>'description' = 'INTEREST PAID 11/30' and after->>'description' = 'INTEREST PAID 10/31'`,
		a.acct, accounts.ActionInterestPicked); n != 1 {
		t.Errorf("replacing pick rows = %d, want 1", n)
	}
	f.check(f.svc.ClearInterestPick(f.ctx, jordan, a.acct))
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = $2
		and before->>'description' = 'INTEREST PAID 10/31' and after is null`, a.acct, accounts.ActionInterestCleared); n != 1 {
		t.Errorf("interest.cleared rows = %d, want 1", n)
	}
	if got := f.paymentIDs(a.acct, false); !slices.Equal(got, []int64{a.transfer}) {
		t.Fatalf("payments without a pick = %v, want only the marked transfer", got)
	}
}

// TestInterestPickNeedsWords: a description with no words cannot be a pick
// (Review Focus 3).
func TestInterestPickNeedsWords(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-16")
	jordan := f.person("Jordan")
	acct := f.syncedAccount(jordan, accounts.KindSavings, "High-Yield Savings")
	tx := f.syncedTxDesc(acct, "2026-11-30", 6210, "0001234")
	err := f.svc.SetInterestPick(f.ctx, jordan, acct, tx)
	if validationField(err) != "transactionId" || validationMessage(err) != "This description has nothing to match. Mark each interest payment instead." {
		t.Fatalf("pick with no words: %v", err)
	}
	if n := f.scalar(`select count(*) from savings_interest where account_id = $1`, acct); n != 0 {
		t.Fatalf("stored picks = %d, want 0", n)
	}
}

func TestInterestPickRules(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-16")
	jordan, riley := f.person("Jordan"), f.person("Riley")
	a := f.interestAccount(jordan)
	f.check(f.svc.Share(f.ctx, jordan, a.acct, riley, accounts.RightsView))
	pending := f.scalar(`insert into transactions (account_id, simplefin_id, posted_on, amount_cents, description, source, pending)
		values ($1, 'pending-1', '2026-12-15', 6300, 'INTEREST PAID 12/15', 'synced', true) returning id`, a.acct)
	other := f.syncedAccount(jordan, accounts.KindSavings, "Other Savings")
	elsewhere := f.syncedTxDesc(other, "2026-11-30", 900, "INTEREST PAID 11/30")
	for name, tx := range map[string]int64{"outgoing": a.adj, "pending": pending, "another account": elsewhere, "missing": 999999} {
		if err := f.svc.SetInterestPick(f.ctx, jordan, a.acct, tx); validationField(err) != "transactionId" {
			t.Errorf("%s pick: %v", name, err)
		}
	}
	sav := f.manualOf(jordan, accounts.KindSavings, "Cash Savings", 100000, "2026-01-01")
	entry, err := f.svc.AddEntry(f.ctx, jordan, sav, accounts.EntryInput{PostedOn: day("2026-11-30"), Amount: 400, Description: "Interest"})
	f.check(err)
	if err := f.svc.SetInterestPick(f.ctx, jordan, sav, entry.ID); validationField(err) != "transactionId" ||
		validationMessage(err) != "On a manual account, mark each interest payment." {
		t.Errorf("manual pick: %v", err)
	}
	checking := f.syncedAccount(jordan, accounts.KindChecking, "Checking")
	pay := f.syncedTxDesc(checking, "2026-11-30", 900, "INTEREST PAID 11/30")
	if err := f.svc.SetInterestPick(f.ctx, jordan, checking, pay); validationMessage(err) != "Only a savings account has interest." {
		t.Errorf("checking pick: %v", err)
	}
	if err := f.svc.MarkInterest(f.ctx, jordan, pay, true); validationMessage(err) != "Only a savings account has interest." {
		t.Errorf("checking mark: %v", err)
	}
	if err := f.svc.SetInterestPick(f.ctx, riley, a.acct, a.nov); !errors.Is(err, accounts.ErrForbidden) {
		t.Errorf("view rights pick: %v", err)
	}
	if err := f.svc.MarkInterest(f.ctx, riley, a.nov, true); !errors.Is(err, accounts.ErrForbidden) {
		t.Errorf("view rights mark: %v", err)
	}
	if err := f.svc.ClearInterestPick(f.ctx, jordan, a.acct); !isNotFound(err) {
		t.Errorf("clearing a missing pick: %v", err)
	}
}

// TestManualInterestMarks: a manual savings account's interest is the
// entries marked true.
func TestManualInterestMarks(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-16")
	jordan := f.person("Jordan")
	sav := f.manualOf(jordan, accounts.KindSavings, "Cash Savings", 100000, "2026-01-01")
	add := func(on string, cents money.Cents, desc string) int64 {
		tx, err := f.svc.AddEntry(f.ctx, jordan, sav, accounts.EntryInput{PostedOn: day(on), Amount: cents, Description: desc})
		f.check(err)
		return tx.ID
	}
	oct := add("2026-10-31", 410, "Interest")
	nov := add("2026-11-30", 415, "Interest")
	add("2026-11-15", 2000, "Deposit")
	out := add("2026-11-20", -500, "Withdrawal")
	if got := f.paymentIDs(sav, true); len(got) != 0 {
		t.Fatalf("payments before marks = %v", got)
	}
	f.check(f.svc.MarkInterest(f.ctx, jordan, oct, true))
	f.check(f.svc.MarkInterest(f.ctx, jordan, nov, true))
	if got := f.paymentIDs(sav, true); !slices.Equal(got, []int64{oct, nov}) {
		t.Fatalf("payments = %v, want %v", got, []int64{oct, nov})
	}
	if err := f.svc.MarkInterest(f.ctx, jordan, out, true); validationField(err) != "transactionId" ||
		validationMessage(err) != "Only money in can be interest." {
		t.Fatalf("marking money out: %v", err)
	}
	exp, err := f.svc.AddExpected(f.ctx, jordan, sav, accounts.EntryInput{PostedOn: day("2026-12-31"), Amount: 420, Description: "Interest"})
	f.check(err)
	if err := f.svc.MarkInterest(f.ctx, jordan, exp.ID, true); validationMessage(err) != "Only money in can be interest." {
		t.Fatalf("marking an expected transaction: %v", err)
	}
}

func TestSavingsInterestEarned(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-16")
	jordan := f.person("Jordan")
	a := f.interestAccount(jordan)
	f.check(f.svc.SetSavingsRate(f.ctx, jordan, a.acct, day("2026-01-01"), 410))
	f.check(f.svc.SetSavingsRate(f.ctx, jordan, a.acct, day("2027-01-01"), 400))
	f.check(f.svc.SetInterestPick(f.ctx, jordan, a.acct, a.nov))
	got, err := f.svc.SavingsFor(f.ctx, jordan, a.acct, 0)
	f.check(err)
	if got.AccountID != a.acct || got.Manual || got.Year != 2026 || len(got.Rates) != 2 {
		t.Fatalf("savings = %+v", got)
	}
	if got.Current == nil || *got.Current != (accounts.SavingsRate{FromOn: day("2026-01-01"), RateBP: 410}) {
		t.Fatalf("current rate = %+v", got.Current)
	}
	if got.Pick == nil || got.Pick.Description != "INTEREST PAID 11/30" || got.Pick.TransactionID == nil || *got.Pick.TransactionID != a.nov ||
		got.Pick.Latest == nil || got.Pick.Latest.TransactionID != a.nov {
		t.Fatalf("pick = %+v", got.Pick)
	}
	if len(got.Months) != 12 {
		t.Fatalf("months = %d, want 12", len(got.Months))
	}
	for i, m := range got.Months {
		want := accounts.InterestMonth{Month: time.Month(i + 1)}
		switch m.Month {
		case time.October:
			want.Amount = 6100
		case time.November:
			want.Amount = 6210
		case time.December:
			want.Pending = true
		}
		if m != want {
			t.Errorf("month %d = %+v, want %+v", i+1, m, want)
		}
	}
	if got.YearTotal != 12310 || !slices.Equal(got.Years, []int{2026}) {
		t.Fatalf("total %d, years %v", got.YearTotal, got.Years)
	}
	// No balances are stored, so the check stops at the missing balances.
	if got.Check.Ran || got.Check.Reason != accounts.CheckMissingBalances || got.Check.TransactionID != a.nov || got.Check.MissingDays != 30 {
		t.Fatalf("check = %+v, want %q", got.Check, accounts.CheckMissingBalances)
	}

	// With no pick and no marks, nothing is pending.
	bare := f.syncedAccount(jordan, accounts.KindSavings, "Bare Savings")
	b, err := f.svc.SavingsFor(f.ctx, jordan, bare, 0)
	f.check(err)
	if b.Months[11].Pending || b.Pick != nil || b.Current != nil || len(b.Rates) != 0 || b.YearTotal != 0 || !slices.Equal(b.Years, []int{2026}) {
		t.Fatalf("bare savings = %+v", b)
	}

	// A past year has no pending or future months; a payment in it lists it.
	f.syncedTxDesc(a.acct, "2025-12-31", 5900, "INTEREST PAID 12/31")
	last, err := f.svc.SavingsFor(f.ctx, jordan, a.acct, 2025)
	f.check(err)
	for _, m := range last.Months {
		if m.Pending || m.Future {
			t.Fatalf("2025 month %+v", m)
		}
	}
	if last.Year != 2025 || last.YearTotal != 5900 || !slices.Equal(last.Years, []int{2026, 2025}) {
		t.Fatalf("2025: year %d total %d years %v", last.Year, last.YearTotal, last.Years)
	}
	for _, y := range []int{1999, 2027} {
		if _, err := f.svc.SavingsFor(f.ctx, jordan, a.acct, y); validationField(err) != "year" {
			t.Errorf("year %d: %v", y, err)
		}
	}
	card := f.card(jordan, "Card", 10)
	if _, err := f.svc.SavingsFor(f.ctx, jordan, card, 0); conflictReason(err) != "Only a savings account has savings details." {
		t.Errorf("card savings: %v", err)
	}
	if _, err := f.svc.SavingsFor(f.ctx, f.person("Riley"), a.acct, 0); !isNotFound(err) {
		t.Errorf("stranger savings: %v", err)
	}
}

// TestSavingsFutureMonths: in the current year, months after this one are
// Future, and a mark set to true makes this month Pending.
func TestSavingsFutureMonths(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-08-10")
	jordan := f.person("Jordan")
	sav := f.manualOf(jordan, accounts.KindSavings, "Cash Savings", 100000, "2026-01-01")
	tx, err := f.svc.AddEntry(f.ctx, jordan, sav, accounts.EntryInput{PostedOn: day("2026-07-31"), Amount: 410, Description: "Interest"})
	f.check(err)
	f.check(f.svc.MarkInterest(f.ctx, jordan, tx.ID, true))
	got, err := f.svc.SavingsFor(f.ctx, jordan, sav, 0)
	f.check(err)
	if !got.Manual || got.Pick != nil {
		t.Fatalf("manual savings = %+v", got)
	}
	for _, m := range got.Months {
		wantFuture := m.Month > time.August
		wantPending := m.Month == time.August
		if m.Future != wantFuture || m.Pending != wantPending {
			t.Errorf("month %+v", m)
		}
	}
	if got.Months[6].Amount != 410 {
		t.Errorf("July = %+v", got.Months[6])
	}
}

func TestTransactionsShowInterest(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-16")
	jordan := f.person("Jordan")
	a := f.interestAccount(jordan)
	f.check(f.svc.SetInterestPick(f.ctx, jordan, a.acct, a.nov))
	list, err := f.svc.Transactions(f.ctx, jordan, a.acct, nil)
	f.check(err)
	page, _, err := f.svc.TransactionPage(f.ctx, jordan, a.acct, nil, nil, nil, 0)
	f.check(err)
	for name, ts := range map[string][]accounts.Transaction{"list": list, "page": page} {
		if len(ts) != 4 {
			t.Fatalf("%s has %d transactions", name, len(ts))
		}
		for _, tr := range ts {
			if want := tr.ID == a.oct || tr.ID == a.nov; tr.Interest != want {
				t.Errorf("%s: %s interest = %v, want %v", name, tr.Description, tr.Interest, want)
			}
		}
	}
}

// TestPendingIsNeverInterest: a pending synced transaction is replaced at
// the next sync, so it cannot be marked and is never interest.
func TestPendingIsNeverInterest(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-16")
	jordan := f.person("Jordan")
	a := f.interestAccount(jordan)
	pending := f.scalar(`insert into transactions (account_id, simplefin_id, posted_on, amount_cents, description, source, pending)
		values ($1, 'pending-1', '2026-12-15', 6300, 'Bonus', 'synced', true) returning id`, a.acct)
	for _, mark := range []bool{true, false} {
		if err := f.svc.MarkInterest(f.ctx, jordan, pending, mark); validationField(err) != "transactionId" ||
			validationMessage(err) != "Wait until this transaction has posted." {
			t.Errorf("marking a pending transaction %v: %v", mark, err)
		}
	}
	// A mark stored before is ignored while the transaction is pending.
	f.exec(`insert into interest_marks (transaction_id, interest, marked_by) values ($1, true, $2)`, pending, int64(jordan))
	if got := f.paymentIDs(a.acct, false); len(got) != 0 {
		t.Fatalf("payments = %v, want none", got)
	}
}
