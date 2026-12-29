package accounts_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// Payments and transfers between accounts in two currencies. What a payment counts for
// is in the currency of the account it pays.

// lisbon makes a synced account of Jordan's in euros.
func (f *linkFixture) lisbon() int64 {
	f.t.Helper()
	id := f.syncedAccount(f.jordan, accounts.KindChecking, "Lisbon")
	f.exec(`update accounts set currency = 'EUR' where id = $1`, id)
	return id
}

// wantPayments checks the amounts of an account's payments, newest first.
func (f *linkFixture) wantPayments(when string, account int64, want ...money.Cents) {
	f.t.Helper()
	got, err := f.svc.PaymentLinks(f.ctx, f.jordan, account)
	f.check(err)
	amounts := []money.Cents{}
	for _, l := range got {
		amounts = append(amounts, l.Amount)
	}
	if !slices.Equal(amounts, want) {
		f.t.Fatalf("%s: payments = %v, want %v", when, amounts, want)
	}
}

// TestPaymentInAnotherCurrency: 50.00 euros that arrive as $54.00 lower a card, cover
// its amount due and show in its payments as $54.00.
func TestPaymentInAnotherCurrency(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	card := f.manualOf(f.jordan, accounts.KindCard, "Store card", -100000, "2026-10-25")
	f.days(f.jordan, 1, 15)
	f.check(f.svc.SetDetails(f.ctx, f.jordan, card, accounts.Details{DueDay: 20, MinPaymentCents: ptr[money.Cents](2500), PaymentCents: ptr[money.Cents](6000), CardPayment: accounts.CardPaymentAmount}))
	tx := f.tx(f.lisbon(), "2026-11-15", -5000, "STORE CARD")
	for name, arrived := range map[string]*money.Cents{"nothing": nil, "zero": ptr[money.Cents](0), "less than zero": ptr[money.Cents](-1), "too much": ptr[money.Cents](100_000_000_000)} {
		if err := f.svc.LinkPayment(f.ctx, f.jordan, tx, card, arrived); validationField(err) != "arrivedCents" {
			t.Errorf("%s: %v", name, err)
		}
	}
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, card, ptr[money.Cents](5400)))
	f.wantPayments("linked", card, 5400)
	if d := f.dueOn(f.dueFor(f.jordan, card), "2026-11-20"); d.Covered || d.Paid != 5400 {
		t.Errorf("due = %+v", d)
	}
	if a := f.account(f.jordan, card); a.Balance != -94600 {
		t.Errorf("balance = %d, want -94600", a.Balance)
	}
	// The payment typed on the card is what arrived: the two pair, and count once.
	entry, err := f.svc.AddEntry(f.ctx, f.jordan, card, accounts.EntryInput{PostedOn: day("2026-11-15"), Amount: 5400, Description: "Payment"})
	f.check(err)
	if n := f.count(`transfer_pairs where out_transaction_id = $1 and in_transaction_id = $2`, tx, entry.ID); n != 1 {
		t.Error("the manually added payment was not paired")
	}
	if a := f.account(f.jordan, card); a.Balance != -94600 {
		t.Errorf("balance = %d, want -94600", a.Balance)
	}
}

// TestPaymentFindsWhatArrived: a payment pairs with the money in of the amount that
// arrived, not with one of its own number.
func TestPaymentFindsWhatArrived(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	card := f.visa()
	f.tx(card, "2026-11-05", 5000, "ANOTHER PAYMENT")
	in := f.tx(card, "2026-11-05", 5400, "PAYMENT THANK YOU")
	tx := f.tx(f.lisbon(), "2026-11-04", -5000, "VISA")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, card, ptr[money.Cents](5400)))
	if n := f.count(`transfer_pairs where out_transaction_id = $1 and in_transaction_id = $2`, tx, in); n != 1 {
		t.Error("the money in was not paired")
	}
}

// TestPaymentInOneCurrencyIsItsAmount: nothing else arrives, so another amount is
// refused.
func TestPaymentInOneCurrencyIsItsAmount(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	card := f.visa()
	tx := f.tx(f.everyday, "2026-11-04", -5000, "VISA")
	if err := f.svc.LinkPayment(f.ctx, f.jordan, tx, card, ptr[money.Cents](5400)); validationField(err) != "arrivedCents" {
		t.Fatalf("another amount: %v", err)
	}
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, card, ptr[money.Cents](5000)))
	f.wantPayments("linked", card, 5000)
}

// TestTransferBetweenCurrencies: each bank says its own amount, so the two differ. A
// payment of the pair counts for what arrived.
func TestTransferBetweenCurrencies(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	card, lisbon := f.visa(), f.lisbon()
	out := f.tx(lisbon, "2026-11-04", -5000, "VISA")
	in := f.tx(card, "2026-11-05", 5400, "PAYMENT THANK YOU")
	f.check(f.svc.LinkTransfer(f.ctx, f.jordan, out, in))
	if err := f.svc.LinkPayment(f.ctx, f.jordan, out, card, ptr[money.Cents](5300)); validationField(err) != "arrivedCents" {
		t.Fatalf("another amount than the money in: %v", err)
	}
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, out, card, nil))
	f.wantPayments("linked", card, 5400)

	// The other way round, the money in is what the payment says arrived.
	out = f.tx(lisbon, "2026-11-06", -2000, "VISA")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, out, card, ptr[money.Cents](2100)))
	in = f.tx(card, "2026-11-07", 2150, "PAYMENT THANK YOU")
	if err := f.svc.LinkTransfer(f.ctx, f.jordan, out, in); validationField(err) != "inTransactionId" {
		t.Fatalf("a payment of another amount: %v", err)
	}

	usd := f.tx(f.everyday, "2026-11-04", -5000, "VISA")
	in = f.tx(card, "2026-11-05", 4900, "PAYMENT THANK YOU")
	if err := f.svc.LinkTransfer(f.ctx, f.jordan, usd, in); validationField(err) != "inTransactionId" {
		t.Fatalf("two amounts in one currency: %v", err)
	}
	if err := f.svc.LinkTransfer(f.ctx, f.jordan, f.tx(lisbon, "2026-11-04", -5000, "VISA"), f.tx(card, "2026-11-05", -5400, "SHOP")); validationField(err) != "inTransactionId" {
		t.Fatalf("money out on both sides: %v", err)
	}
}

// TestSplitLoanPaidInEuros: the group shares what the lender received.
func TestSplitLoanPaidInEuros(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan, bill := f.splitHomeLoan()
	tx := f.tx(f.lisbon(), "2026-12-10", -170000, "HOME LENDER")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, loan, ptr(mortgagePayment)))
	f.wantEntries(bill, "2026-12-15 185000/185000 Jordan")
	_, dues := f.readBill(f.jordan, bill)
	if l := dues[0].Links; len(l) != 1 || l[0].Amount != -mortgagePayment {
		t.Fatalf("links = %+v", l)
	}
}

// amountsOf reads the amounts of a payment's record: "-5000 EUR, 5400 USD arrived".
func amountsOf(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var r struct {
		AmountCents, ArrivedCents *int64
		Currency, ArrivedCurrency string
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	out := "hidden"
	if r.AmountCents != nil {
		out = fmt.Sprintf("%d %s", *r.AmountCents, r.Currency)
	}
	if r.ArrivedCents != nil {
		out += fmt.Sprintf(", %d %s arrived", *r.ArrivedCents, r.ArrivedCurrency)
	}
	return out
}

// TestHistorySaysWhatArrived: a payment's record has its own amount and what arrived, in
// their currencies. Someone who sees one of the two accounts reads that side's.
func TestHistorySaysWhatArrived(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	card, lisbon := f.visa(), f.lisbon()
	tx := f.tx(lisbon, "2026-11-04", -5000, "VISA")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, card, ptr[money.Cents](5400)))
	f.check(f.svc.Unlink(f.ctx, f.jordan, tx))
	for account, casey := range map[int64]string{card: "hidden, 5400 USD arrived", lisbon: "-5000 EUR"} {
		f.exec(`delete from account_shares`)
		f.check(f.svc.Share(f.ctx, f.jordan, account, f.casey, accounts.RightsView))
		for who, want := range map[money.PersonID]string{f.jordan: "-5000 EUR, 5400 USD arrived", f.casey: casey} {
			h, err := f.svc.History(f.ctx, who, account)
			f.check(err)
			if got := amountsOf(t, f.change(h, accounts.ActionLink).After); got != want {
				t.Errorf("account %d, person %d: linked %q, want %q", account, who, got, want)
			}
			if got := amountsOf(t, f.change(h, accounts.ActionUnlink).Before); got != want {
				t.Errorf("account %d, person %d: unlinked %q, want %q", account, who, got, want)
			}
		}
	}
}
