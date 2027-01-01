package accounts_test

import (
	"errors"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// TestEscrowOn: the latest entry on or before the day, else the earliest entry,
// else 0.
func TestEscrowOn(t *testing.T) {
	t.Parallel()
	list := []accounts.Escrow{{FromOn: day("2026-01-01"), Amount: 60071}, {FromOn: day("2025-01-01"), Amount: 58000}}
	for on, want := range map[string]money.Cents{
		"2024-06-01": 58000,
		"2025-01-01": 58000,
		"2025-12-31": 58000,
		"2026-01-01": 60071,
		"2027-03-01": 60071,
	} {
		if got := accounts.EscrowOn(list, day(on)); got != want {
			t.Errorf("escrow on %s = %d, want %d", on, got, want)
		}
	}
	if got := accounts.EscrowOn(nil, day("2026-01-01")); got != 0 {
		t.Errorf("no entries = %d, want 0", got)
	}
}

func (f *dueFixture) escrow(who money.PersonID, acct int64) []accounts.Escrow {
	f.t.Helper()
	e, err := f.svc.EscrowFor(f.ctx, who, acct)
	if err != nil {
		f.t.Fatal(err)
	}
	return e
}

func TestSetAndRemoveEscrow(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan, casey, riley := f.person("Jordan"), f.person("Casey"), f.person("Riley")
	loan := f.loan(jordan, "Mortgage", 1, 214000)
	f.check(f.svc.Share(f.ctx, jordan, loan, casey, accounts.RightsEdit))
	f.check(f.svc.Share(f.ctx, jordan, loan, riley, accounts.RightsView))

	if got := f.escrow(jordan, loan); len(got) != 0 || got == nil {
		t.Fatalf("escrow before = %#v, want empty", got)
	}
	f.check(f.svc.SetEscrow(f.ctx, casey, loan, day("2026-01-01"), 60071))
	f.check(f.svc.SetEscrow(f.ctx, jordan, loan, day("2025-01-01"), 58000))
	// The same date replaces the amount.
	f.check(f.svc.SetEscrow(f.ctx, jordan, loan, day("2026-01-01"), 60500))
	want := []accounts.Escrow{{FromOn: day("2025-01-01"), Amount: 58000}, {FromOn: day("2026-01-01"), Amount: 60500}}
	if got := f.escrow(riley, loan); len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("escrow = %+v, want %+v", got, want)
	}
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = $2`, loan, accounts.ActionEscrowSet); n != 3 {
		t.Fatalf("escrow.set rows = %d, want 3", n)
	}
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = $2 and actor_id = $3
		and (before->>'amountCents')::int = 60071 and (after->>'amountCents')::int = 60500 and after->>'fromOn' = '2026-01-01'`,
		loan, accounts.ActionEscrowSet, int64(jordan)); n != 1 {
		t.Fatalf("replacing rows = %d, want 1 with before and after", n)
	}
	// The same amount again writes nothing.
	f.check(f.svc.SetEscrow(f.ctx, jordan, loan, day("2026-01-01"), 60500))
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = $2`, loan, accounts.ActionEscrowSet); n != 3 {
		t.Fatalf("escrow.set rows after no change = %d, want 3", n)
	}

	f.check(f.svc.RemoveEscrow(f.ctx, casey, loan, day("2025-01-01")))
	if got := f.escrow(jordan, loan); len(got) != 1 || got[0] != want[1] {
		t.Fatalf("escrow after remove = %+v", got)
	}
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = $2
		and (before->>'amountCents')::int = 58000 and after is null`, loan, accounts.ActionEscrowRemoved); n != 1 {
		t.Fatalf("escrow.removed rows = %d, want 1", n)
	}
	if err := f.svc.RemoveEscrow(f.ctx, jordan, loan, day("2025-01-01")); !isNotFound(err) {
		t.Fatalf("removing a missing entry: %v", err)
	}

	if err := f.svc.SetEscrow(f.ctx, riley, loan, day("2027-01-01"), 61000); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("view rights set: %v", err)
	}
	if err := f.svc.RemoveEscrow(f.ctx, riley, loan, day("2026-01-01")); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("view rights remove: %v", err)
	}
	card := f.card(jordan, "Card", 10)
	if err := f.svc.SetEscrow(f.ctx, jordan, card, day("2026-01-01"), 60071); validationField(err) != "fromOn" {
		t.Fatalf("escrow on a card: %v", err)
	}
	for _, c := range []money.Cents{0, -1, money.MaxBillCents + 1} {
		if err := f.svc.SetEscrow(f.ctx, jordan, loan, day("2026-01-01"), c); validationField(err) != "amountCents" {
			t.Fatalf("amount %d: %v", c, err)
		}
	}
	if err := f.svc.SetEscrow(f.ctx, jordan, loan, day("0001-01-01"), 60071); validationField(err) != "fromOn" {
		t.Fatalf("zero date: %v", err)
	}
}

// TestManualLoanPredictionTakesEscrowOff: only the payment minus escrow lowers
// a manual loan's balance.
func TestManualLoanPredictionTakesEscrowOff(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-15")
	jordan := f.person("Jordan")
	loan := f.manualOf(jordan, accounts.KindLoan, "Mortgage", -23791240, "2026-11-01")
	f.check(f.svc.SetDetails(f.ctx, jordan, loan, accounts.Details{DueDay: 1, RateBP: 600, PaymentCents: ptr[money.Cents](214000), TermMonths: ptr(360)}))
	f.check(f.svc.SetEscrow(f.ctx, jordan, loan, day("2026-01-01"), 60071))
	f.must(f.svc.AddEntry(f.ctx, jordan, loan, accounts.EntryInput{PostedOn: day("2026-11-28"), Amount: 214000, Description: "Payment"}))

	// 23791240 - (214000 - 60071) = 23637311 owed, plus
	// round_half_up(23637311 * 600 / 120000) = 118187.
	got := f.predictions(jordan, loan)
	if len(got) != 1 || !got[0].OnDay.Equal(day("2026-12-01")) || got[0].Balance != -(23637311+118187) {
		t.Fatalf("predictions = %+v, want -23755498 on Dec 1", got)
	}

	// A payment after the last due date also lowers it by the payment less
	// escrow.
	f.payment(loan, jordan, "2026-12-05", -214000)
	if a := f.account(jordan, loan); a.Balance != -(23637311 + 118187 - 153929) {
		t.Fatalf("balance = %d, want %d", a.Balance, -(23637311 + 118187 - 153929))
	}
}

// TestLoanDueCapIncludesEscrow: a loan's amount due is its payment, never more
// than what it owes plus escrow.
func TestLoanDueCapIncludesEscrow(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	loan := f.loan(jordan, "Mortgage", 10, 214000)
	// The Dec 10 item reads the balance on Nov 10, its previous due date.
	f.balance(loan, "2026-11-01", -100000)
	f.check(f.svc.SetEscrow(f.ctx, jordan, loan, day("2026-01-01"), 60071))
	if d := f.dueOn(f.dueFor(jordan, loan), "2026-12-10"); d.Amount != 160071 {
		t.Fatalf("Dec 10 item = %+v, want 160071", d)
	}
}

// TestLookAheadLoanPaymentsTakeEscrowOff: the look-ahead's loan payments lower
// what is owed by the payment less escrow, so they run until the principal is
// paid.
func TestLookAheadLoanPaymentsTakeEscrowOff(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	f.days(f.jordan, 1)
	f.balance(f.everyday, "2026-12-16", 1000000)
	loan := f.loan(f.jordan, "Car loan", 10, 33430)
	f.balance(loan, "2026-12-01", -100000)
	f.check(f.svc.SetEscrow(f.ctx, f.jordan, loan, day("2026-01-01"), 10000))

	// Each payment of 33430 takes 23430 off the 100000 owed: Dec 10 (overdue,
	// today), Jan 10, Feb 10 and Mar 10 leave 6280, so Apr 10 pays
	// 6280 + 10000 = 16280 and nothing more: 150000 in all.
	la := f.panelDay(f.financeDay(f.jordan, ""), f.jordan).LookAhead
	for on, want := range map[string]money.Cents{
		"2026-12-16": 1000000 - 33430,
		"2027-02-01": 1000000 - 2*33430,
		"2027-04-01": 1000000 - 4*33430,
		"2027-05-01": 1000000 - 150000,
		"2027-07-01": 1000000 - 150000,
	} {
		if got := pointAt(t, la.Points, on); got.Balance != want {
			t.Fatalf("on %s = %+v, want %d", on, got, want)
		}
	}
}

func TestRemoveAccountDeletesEscrow(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	loan := f.manualOf(jordan, accounts.KindLoan, "Mortgage", -23791240, "2026-11-01")
	f.check(f.svc.SetDetails(f.ctx, jordan, loan, accounts.Details{DueDay: 1, RateBP: 600, PaymentCents: ptr[money.Cents](214000), TermMonths: ptr(360)}))
	f.check(f.svc.SetEscrow(f.ctx, jordan, loan, day("2026-01-01"), 60071))
	f.check(f.svc.RemoveAccount(f.ctx, jordan, loan))
	if n := f.scalar(`select count(*) from loan_escrow where account_id = $1`, loan); n != 0 {
		t.Fatalf("escrow rows left = %d, want 0", n)
	}
}

func TestKindChangeDropsEscrow(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	loan := f.loan(jordan, "Mortgage", 1, 214000)
	f.check(f.svc.SetEscrow(f.ctx, jordan, loan, day("2026-01-01"), 60071))
	_, err := f.svc.UpdateAccount(f.ctx, jordan, loan, accounts.AccountUpdate{Kind: ptr(accounts.KindChecking)})
	f.check(err)
	if n := f.scalar(`select count(*) from loan_escrow where account_id = $1`, loan); n != 0 {
		t.Fatalf("escrow rows left = %d, want 0", n)
	}
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = 'account.kind'
		and (before->'escrow'->0->>'amountCents')::int = 60071`, loan); n != 1 {
		t.Fatalf("kind change rows naming the escrow = %d, want 1", n)
	}
}

// TestLoanStartDetails: a loan takes its original amount and first payment
// date; other kinds refuse them.
func TestLoanStartDetails(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-08")
	jordan := f.person("Jordan")
	loan := f.loan(jordan, "Mortgage", 1, 214000)
	in := accounts.Details{DueDay: 1, RateBP: 600, PaymentCents: ptr[money.Cents](214000), TermMonths: ptr(360),
		OriginalCents: ptr[money.Cents](25000000), FirstPaymentOn: ptr(day("2021-06-01"))}
	f.check(f.svc.SetDetails(f.ctx, jordan, loan, in))
	got, err := f.svc.Details(f.ctx, jordan, loan)
	f.check(err)
	if got.OriginalCents == nil || *got.OriginalCents != 25000000 || got.FirstPaymentOn == nil || !got.FirstPaymentOn.Equal(day("2021-06-01")) {
		t.Fatalf("details = %+v", got)
	}
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = $2
		and (after->>'originalCents')::bigint = 25000000 and after->>'firstPaymentOn' = '2021-06-01'`, loan, accounts.ActionDetails); n != 1 {
		t.Fatalf("history rows = %d, want 1", n)
	}
	bad := in
	bad.OriginalCents = ptr[money.Cents](0)
	if err := f.svc.SetDetails(f.ctx, jordan, loan, bad); validationField(err) != "originalCents" {
		t.Fatalf("zero original: %v", err)
	}
	card := f.card(jordan, "Card", 10)
	for field, d := range map[string]accounts.Details{
		"originalCents":  {DueDay: 10, RateBP: 2499, MinPaymentCents: ptr[money.Cents](3500), OriginalCents: ptr[money.Cents](100)},
		"firstPaymentOn": {DueDay: 10, RateBP: 2499, MinPaymentCents: ptr[money.Cents](3500), FirstPaymentOn: ptr(day("2021-06-01"))},
	} {
		if err := f.svc.SetDetails(f.ctx, jordan, card, d); validationField(err) != field {
			t.Fatalf("card with %s: %v", field, err)
		}
	}
}
