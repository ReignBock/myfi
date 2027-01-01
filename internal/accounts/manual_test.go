package accounts_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// expectedOut stores expected money out, as the other side of a manually added
// transaction is, and returns its ID.
func (f *dueFixture) expectedOut(acct int64, on string, amount money.Cents, desc string) int64 {
	f.t.Helper()
	return f.scalar(`insert into transactions (account_id, posted_on, amount_cents, description, source)
		values ($1, $2, $3, $4, 'expected') returning id`, acct, day(on), int64(amount), desc)
}

func (f *dueFixture) transactions(who money.PersonID, acct int64) []accounts.Transaction {
	f.t.Helper()
	got, err := f.svc.Transactions(f.ctx, who, acct, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	return got
}

func TestManualEntries(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-11-15")
	jordan := f.person("Jordan")
	checking := f.manualOf(jordan, accounts.KindChecking, "Cash box", 10000, "2026-11-01")

	e, err := f.svc.AddEntry(f.ctx, jordan, checking, accounts.EntryInput{PostedOn: day("2026-11-03"), Amount: -2500, Description: "  Groceries "})
	if err != nil {
		t.Fatal(err)
	}
	want := accounts.Transaction{ID: e.ID, AccountID: checking, PostedOn: day("2026-11-03"), Amount: -2500, Description: "Groceries", Source: "manual", Repeat: accounts.RepeatNone}
	if !reflect.DeepEqual(e, want) {
		t.Fatalf("entry = %+v, want %+v", e, want)
	}
	if a := f.account(jordan, checking); a.Balance != 7500 {
		t.Fatalf("balance = %d, want 7500", a.Balance)
	}

	changed, err := f.svc.UpdateEntry(f.ctx, jordan, e.ID, accounts.EntryInput{PostedOn: day("2026-11-04"), Amount: -3000, Description: "Market"})
	if err != nil {
		t.Fatal(err)
	}
	if changed.Amount != -3000 || changed.Description != "Market" || !changed.PostedOn.Equal(day("2026-11-04")) || changed.Source != "manual" {
		t.Fatalf("changed = %+v", changed)
	}
	if a := f.account(jordan, checking); a.Balance != 7000 {
		t.Fatalf("balance = %d, want 7000", a.Balance)
	}
	f.check(f.svc.DeleteEntry(f.ctx, jordan, e.ID))
	if a := f.account(jordan, checking); a.Balance != 10000 {
		t.Fatalf("balance = %d, want 10000", a.Balance)
	}
	if got := f.transactions(jordan, checking); len(got) != 0 {
		t.Fatalf("transactions = %+v", got)
	}
	for _, action := range []string{"transaction.added", "transaction.changed", "transaction.removed"} {
		if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = $2`, checking, action); n != 1 {
			t.Errorf("%s rows = %d, want 1", action, n)
		}
	}
	if err := f.svc.DeleteEntry(f.ctx, jordan, e.ID); !isNotFound(err) {
		t.Fatalf("delete again = %v", err)
	}

	// A linked entry is unlinked before it changes.
	paid, err := f.svc.AddEntry(f.ctx, jordan, checking, accounts.EntryInput{PostedOn: day("2026-11-05"), Amount: -1000, Description: "Card"})
	if err != nil {
		t.Fatal(err)
	}
	f.exec(`insert into payment_links (transaction_id, target_account_id, linked_by, snap_posted_on, snap_amount_cents, snap_description, snap_account_name, counted_cents, counted_currency)
		values ($1, $2, $3, '2026-11-05', -1000, 'Card', 'Cash box', 1000, 'USD')`, paid.ID, checking, int64(jordan))
	if err := f.svc.DeleteEntry(f.ctx, jordan, paid.ID); conflictReason(err) != "Unlink this transaction first." {
		t.Fatalf("delete linked = %v", err)
	}
	if _, err := f.svc.UpdateEntry(f.ctx, jordan, paid.ID, accounts.EntryInput{PostedOn: day("2026-11-05"), Amount: -900, Description: "Card"}); conflictReason(err) != "Unlink this transaction first." {
		t.Fatalf("update linked = %v", err)
	}

	// Rules.
	bad := []struct {
		field string
		in    accounts.EntryInput
	}{
		{"postedOn", accounts.EntryInput{Amount: -1, Description: "x"}},
		{"amountCents", accounts.EntryInput{PostedOn: day("2026-11-03"), Description: "x"}},
		{"amountCents", accounts.EntryInput{PostedOn: day("2026-11-03"), Amount: -money.MaxBillCents - 1, Description: "x"}},
		{"amountCents", accounts.EntryInput{PostedOn: day("2026-11-03"), Amount: money.MaxBillCents + 1, Description: "x"}},
		{"description", accounts.EntryInput{PostedOn: day("2026-11-03"), Amount: -1, Description: "  "}},
		{"description", accounts.EntryInput{PostedOn: day("2026-11-03"), Amount: -1, Description: strings.Repeat("a", 201)}},
	}
	for _, b := range bad {
		var v *accounts.ValidationError
		if _, err := f.svc.AddEntry(f.ctx, jordan, checking, b.in); !errors.As(err, &v) || v.Field != b.field {
			t.Errorf("AddEntry(%+v) = %v, want %s", b.in, err, b.field)
		}
		in := b.in
		in.Amount = max(in.Amount, -in.Amount)
		if _, err := f.svc.AddExpected(f.ctx, jordan, checking, in); !errors.As(err, &v) || v.Field != b.field {
			t.Errorf("AddExpected(%+v) = %v, want %s", in, err, b.field)
		}
	}
}

func TestEntriesRejectedOnSyncedAccount(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-11-15")
	jordan := f.person("Jordan")
	acct, synced := f.synced(jordan, "Checking")
	in := accounts.EntryInput{PostedOn: day("2026-11-20"), Amount: 1000, Description: "Refund"}

	var v *accounts.ValidationError
	if _, err := f.svc.AddEntry(f.ctx, jordan, acct, in); !errors.As(err, &v) {
		t.Fatalf("add to synced = %v", err)
	}
	if _, err := f.svc.UpdateEntry(f.ctx, jordan, synced, in); !errors.As(err, &v) || v.Message != "Synced transactions cannot be changed." {
		t.Fatalf("update synced = %v", err)
	}
	if err := f.svc.DeleteEntry(f.ctx, jordan, synced); !errors.As(err, &v) || v.Message != "Synced transactions cannot be changed." {
		t.Fatalf("delete synced = %v", err)
	}
	if n := f.scalar(`select count(*) from transactions where account_id = $1`, acct); n != 1 {
		t.Fatalf("transactions = %d, want the synced one", n)
	}

	// Expected transactions go on any account, and can be changed.
	exp, err := f.svc.AddExpected(f.ctx, jordan, acct, in)
	if err != nil {
		t.Fatal(err)
	}
	if exp.Source != "expected" || exp.Pending {
		t.Fatalf("expected = %+v", exp)
	}
	if _, err := f.svc.UpdateEntry(f.ctx, jordan, exp.ID, accounts.EntryInput{PostedOn: day("2026-11-21"), Amount: 1100, Description: "Refund"}); err != nil {
		t.Fatal(err)
	}
	got := f.transactions(jordan, acct)
	if len(got) != 2 || got[0].ID != exp.ID || got[0].Amount != 1100 || got[1].ID != synced || got[1].Source != "synced" {
		t.Fatalf("transactions = %+v, want expected first then synced", got)
	}
	since, err := f.svc.Transactions(f.ctx, jordan, acct, ptr(day("2026-11-14")))
	if err != nil || len(since) != 1 || since[0].ID != exp.ID {
		t.Fatalf("since Nov 14 = %+v, %v", since, err)
	}
	f.check(f.svc.DeleteEntry(f.ctx, jordan, exp.ID))
}

func TestExpectedChangesNoTotals(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-11-15")
	f.svc = f.svc.WithSplits(splits.NewService(f.db, time.UTC, f.clk.now))
	jordan := f.person("Jordan")
	f.days(jordan, 1, 15)
	checking := f.manualOf(jordan, accounts.KindChecking, "Cash box", 100000, "2026-11-01")
	loan := f.manualLoan(jordan)
	f.payment(loan, jordan, "2026-11-05", -33430)
	card := f.card(jordan, "Card", 20)
	f.exec(`update accounts set created_at = $2 where id = $1`, card, day("2026-11-01"))
	f.balance(card, "2026-11-01", -40000)

	before := f.overview(jordan, accounts.ViewMine)
	beforeLoan := f.predictions(jordan, loan)
	beforeDue := f.dueFor(jordan, card)
	if d := f.dueOn(beforeDue, "2026-11-20"); d.Amount != 40000 || d.Paid != 0 {
		t.Fatalf("card item = %+v, want 40000 unpaid", d)
	}

	for _, e := range []struct {
		acct   int64
		on     string
		amount money.Cents
	}{
		{checking, "2026-11-20", 70000},
		{loan, "2026-11-06", 33430},
		{card, "2026-11-16", 40000},
	} {
		f.must(f.svc.AddExpected(f.ctx, jordan, e.acct, accounts.EntryInput{PostedOn: day(e.on), Amount: e.amount, Description: "Planned"}))
	}
	// A payment link from an expected transaction counts for nothing either.
	exp := f.expectedOut(checking, "2026-11-16", -40000, "Card")
	f.exec(`insert into payment_links (transaction_id, target_account_id, linked_by, snap_posted_on, snap_amount_cents, snap_description, snap_account_name, counted_cents, counted_currency)
		values ($1, $2, $3, '2026-11-16', -40000, 'Card', 'Cash box', 40000, 'USD')`, exp, card, int64(jordan))

	after := f.overview(jordan, accounts.ViewMine)
	if after.Cash != before.Cash || after.LeftAfter != before.LeftAfter || len(after.Due) != len(before.Due) {
		t.Fatalf("overview changed: before %+v, after %+v", before, after)
	}
	for i := range after.Due {
		if !reflect.DeepEqual(after.Due[i], before.Due[i]) {
			t.Fatalf("due item changed: %+v, was %+v", after.Due[i], before.Due[i])
		}
	}
	for i, a := range after.Accounts {
		if a.Balance != before.Accounts[i].Balance || a.Predicted != before.Accounts[i].Predicted {
			t.Fatalf("account %d changed: %+v, was %+v", a.ID, a, before.Accounts[i])
		}
	}
	if got := f.predictions(jordan, loan); len(got) != len(beforeLoan) || got[0] != beforeLoan[0] {
		t.Fatalf("predictions changed: %+v, was %+v", got, beforeLoan)
	}
	gotDue := f.dueFor(jordan, card)
	for i := range gotDue {
		if !reflect.DeepEqual(gotDue[i], beforeDue[i]) {
			t.Fatalf("card due changed: %+v, was %+v", gotDue[i], beforeDue[i])
		}
	}
	if n := len(f.transactions(jordan, checking)); n != 2 {
		t.Fatalf("checking transactions = %d, want 2 expected", n)
	}
}

// TestExpectedMoneyOutDoesNotRepeat: expected money out that is left without its
// other side cannot start to repeat, since money out that repeats is a bill.
func TestExpectedMoneyOutDoesNotRepeat(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-11-15")
	jordan := f.person("Jordan")
	checking := f.manualOf(jordan, accounts.KindChecking, "Cash box", 100000, "2026-11-01")
	id := f.expectedOut(checking, "2026-11-20", -40000, "Card")
	in := accounts.EntryInput{PostedOn: day("2026-11-20"), Amount: -40000, Description: "Card", Repeat: accounts.RepeatMonthly}
	var v *accounts.ValidationError
	if _, err := f.svc.UpdateEntry(f.ctx, jordan, id, in); !errors.As(err, &v) || v.Field != "repeat" ||
		v.Message != "To repeat money out, add it as a new expected transaction." {
		t.Fatalf("a repeat = %v", err)
	}
	in.Repeat, in.Amount = accounts.RepeatNone, -41000
	if got, err := f.svc.UpdateEntry(f.ctx, jordan, id, in); err != nil || got.Amount != -41000 {
		t.Fatalf("a new amount = %+v, %v", got, err)
	}
}
