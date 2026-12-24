package accounts_test

import (
	"errors"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// between adds a transaction with another account on its other side.
func (f *linkFixture) between(acct, other int64, amount money.Cents) (accounts.Transaction, error) {
	return f.svc.AddEntryBetween(f.ctx, f.jordan, acct, other,
		accounts.EntryInput{PostedOn: day("2026-11-10"), Amount: amount, Description: " Move "})
}

// balanceIs fails unless Jordan sees the account at this balance.
func (f *linkFixture) balanceIs(acct int64, want money.Cents) {
	f.t.Helper()
	if a := f.account(f.jordan, acct); a.Balance != want {
		f.t.Fatalf("%s balance = %d, want %d", a.Name, a.Balance, want)
	}
}

// TestAddEntryBetweenTransfer: each side counts once, the two are one
// transfer, and neither is a payment, whichever account it is typed on.
func TestAddEntryBetweenTransfer(t *testing.T) {
	f := newLinkFixture(t)
	cash := f.manualOf(f.jordan, accounts.KindChecking, "Cash", 50000, "2026-11-01")
	fund := f.manualOf(f.jordan, accounts.KindSavings, "Fund", 10000, "2026-11-01")
	out, err := f.between(cash, fund, -20000)
	f.check(err)
	if out.AccountID != cash || out.Amount != -20000 || out.Description != "Move" || len(out.Links) != 1 {
		t.Fatalf("transaction = %+v", out)
	}
	f.balanceIs(cash, 30000)
	f.balanceIs(fund, 30000)
	if n := f.count(`transfer_pairs p join transactions i on i.id = p.in_transaction_id
		where p.out_transaction_id = $1 and i.account_id = $2 and i.posted_on = '2026-11-10'`, out.ID, fund); n != 1 {
		t.Fatal("the two sides are not one transfer")
	}
	in, err := f.between(cash, fund, 5000)
	f.check(err)
	f.balanceIs(cash, 35000)
	f.balanceIs(fund, 25000)
	if n := f.count(`transfer_pairs where in_transaction_id = $1`, in.ID); n != 1 {
		t.Fatal("money in is not the receiving side")
	}
	if n := f.count(`payment_links`); n != 0 {
		t.Fatalf("payment links = %d, want 0", n)
	}
}

// TestAddEntryBetweenPaysCard: a payment typed on either account is linked as
// one, and pairs with its own side even when a like entry is already there.
func TestAddEntryBetweenPaysCard(t *testing.T) {
	f := newLinkFixture(t)
	cash := f.manualOf(f.jordan, accounts.KindChecking, "Cash", 100000, "2026-11-01")
	card := f.manualOf(f.jordan, accounts.KindCard, "Card", -90000, "2026-11-01")
	f.entry(card, "2026-11-10", 20000, "Earlier payment")
	out, err := f.between(cash, card, -20000)
	f.check(err)
	in, err := f.between(card, cash, 20000)
	f.check(err)
	f.balanceIs(cash, 60000)
	f.balanceIs(card, -30000)
	if n := f.count(`payment_links where transaction_id = $1 and target_account_id = $2`, out.ID, card); n != 1 {
		t.Fatal("the payment typed on checking is not linked")
	}
	if n := f.count(`payment_links l join transfer_pairs p on p.out_transaction_id = l.transaction_id
		where p.in_transaction_id = $1 and l.target_account_id = $2`, in.ID, card); n != 1 {
		t.Fatal("the payment typed on the card is not linked")
	}

	// Unlinking and deleting one side leaves the other alone.
	f.check(f.svc.Unlink(f.ctx, f.jordan, in.ID))
	f.check(f.svc.DeleteEntry(f.ctx, f.jordan, in.ID))
	f.balanceIs(card, -50000)
	f.balanceIs(cash, 60000)
}

// TestAddEntryBetweenSyncedCard: the bank adds a synced card's side, so only
// the payment link is made.
func TestAddEntryBetweenSyncedCard(t *testing.T) {
	f := newLinkFixture(t)
	cash := f.manualOf(f.jordan, accounts.KindChecking, "Cash", 100000, "2026-11-01")
	card := f.syncedAccount(f.jordan, accounts.KindCard, "Bank card")
	out, err := f.between(cash, card, -20000)
	f.check(err)
	if n := f.count(`payment_links where transaction_id = $1 and target_account_id = $2`, out.ID, card); n != 1 {
		t.Fatal("the payment is not linked")
	}
	if n := f.count(`transactions where account_id = $1`, card); n != 0 {
		t.Fatal("a synced account got a typed transaction")
	}
}

// TestAddEntryBetweenRefusals: a refused one stores nothing on either side.
func TestAddEntryBetweenRefusals(t *testing.T) {
	f := newLinkFixture(t)
	cash := f.manualOf(f.jordan, accounts.KindChecking, "Cash", 100000, "2026-11-01")
	euros := f.manualOf(f.jordan, accounts.KindSavings, "Euros", 0, "2026-11-01")
	f.exec(`update accounts set currency = 'EUR' where id = $1`, euros)
	bankCard := f.syncedAccount(f.jordan, accounts.KindCard, "Bank card")
	theirs := f.manualOf(f.casey, accounts.KindSavings, "Theirs", 0, "2026-11-01")
	viewed := f.manualOf(f.casey, accounts.KindSavings, "Viewed", 0, "2026-11-01")
	f.check(f.svc.Share(f.ctx, f.casey, viewed, f.jordan, accounts.RightsView))
	for name, c := range map[string]struct {
		acct, other int64
		amount      money.Cents
		field       string
		is          error
	}{
		"itself":                  {cash, cash, -100, "otherAccountId", nil},
		"another currency":        {cash, euros, -100, "otherAccountId", nil},
		"from a synced card":      {cash, bankCard, 100, "otherAccountId", nil},
		"typed on a synced one":   {f.everyday, cash, -100, "accountId", nil},
		"no amount":               {cash, bankCard, 0, "amountCents", nil},
		"an account not shared":   {cash, theirs, -100, "", accounts.ErrNotFound},
		"an account only to view": {cash, viewed, -100, "", accounts.ErrForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := f.between(c.acct, c.other, c.amount)
			var v *accounts.ValidationError
			if c.is != nil && !errors.Is(err, c.is) || c.is == nil && (!errors.As(err, &v) || v.Field != c.field) {
				t.Fatalf("error = %v", err)
			}
		})
	}
	if n := f.count(`transactions where source = 'manual'`); n != 0 {
		t.Fatalf("a refused one stored %d transactions", n)
	}
}

// awaited is a manual card owing 900.00 with a 200.00 payment typed on it
// from Everyday, whose side the bank has yet to report.
func (f *linkFixture) awaited() (card int64, entry accounts.Transaction) {
	f.t.Helper()
	card = f.manualOf(f.jordan, accounts.KindCard, "Card", -90000, "2026-10-01")
	f.check(f.svc.SetDetails(f.ctx, f.jordan, card, accounts.Details{DueDay: 20, MinPaymentCents: ptr[money.Cents](2500)}))
	entry, err := f.between(card, f.everyday, 20000)
	f.check(err)
	if n := f.count(`transactions where account_id = $1 and source = 'expected' and amount_cents = -20000 and other_side_id = $2`, f.everyday, entry.ID); n != 1 {
		f.t.Fatal("the synced account has no expected side")
	}
	return card, entry
}

// TestOtherSideArrives: the bank's charge takes the expected side's place
// and is linked as the payment, with the card counting the money once.
func TestOtherSideArrives(t *testing.T) {
	f := newLinkFixture(t)
	card, entry := f.awaited()
	charge := f.tx(f.everyday, "2026-11-13", -20000, "CARD PMT")
	f.check(f.svc.SuggestLinks(f.ctx, []int64{charge}))
	if n := f.count(`transactions where source = 'expected'`); n != 0 {
		t.Fatal("the expected side stayed")
	}
	if n := f.count(`transfer_pairs where out_transaction_id = $1 and in_transaction_id = $2 and automatic`, charge, entry.ID); n != 1 {
		t.Fatal("the two sides are not one transfer")
	}
	if n := f.count(`payment_links where transaction_id = $1 and target_account_id = $2 and automatic`, charge, card); n != 1 {
		t.Fatal("the charge is not linked as a payment")
	}
	if n := f.count(`expected_matches`); n != 0 {
		t.Fatal("the charge was also matched as a bill")
	}
	f.balanceIs(card, -70000)

	// Undone, it stays apart.
	f.check(f.svc.Unlink(f.ctx, f.jordan, charge))
	f.check(f.svc.SuggestLinks(f.ctx, []int64{charge}))
	if n := f.count(`transfer_pairs`) + f.count(`payment_links`); n != 0 {
		t.Fatal("an undone link came back")
	}
}

// TestOtherSideAlreadyThere: a charge the bank reported before the payment
// was typed is linked at once.
func TestOtherSideAlreadyThere(t *testing.T) {
	f := newLinkFixture(t)
	charge := f.tx(f.everyday, "2026-11-09", -20000, "CARD PMT")
	card := f.manualOf(f.jordan, accounts.KindCard, "Card", -90000, "2026-10-01")
	entry, err := f.between(card, f.everyday, 20000)
	f.check(err)
	if n := f.count(`transfer_pairs where out_transaction_id = $1 and in_transaction_id = $2`, charge, entry.ID); n != 1 {
		t.Fatal("the charge already there is not linked")
	}
	if n := f.count(`transactions where source = 'expected'`); n != 0 {
		t.Fatal("the expected side stayed")
	}
}

// TestOtherSideAnotherAmount: a charge of another amount is not linked by
// itself.
func TestOtherSideAnotherAmount(t *testing.T) {
	f := newLinkFixture(t)
	f.awaited()
	charge := f.tx(f.everyday, "2026-11-12", -20500, "CARD PMT")
	f.check(f.svc.SuggestLinks(f.ctx, []int64{charge}))
	if n := f.count(`transfer_pairs`) + f.count(`payment_links`) + f.count(`expected_matches`); n != 0 {
		t.Fatal("another amount was linked")
	}
	if n := f.count(`transactions where source = 'expected'`); n != 1 {
		t.Fatal("the expected side went")
	}
}

// TestOtherSideCoversDue: the payment covers the amount due while the bank
// has yet to report its side, so Finance day does not count both.
func TestOtherSideCoversDue(t *testing.T) {
	f := newLinkFixture(t)
	card, _ := f.awaited()
	paid := func() (sum money.Cents) {
		list, err := f.svc.DueFor(f.ctx, f.jordan, card)
		f.check(err)
		for _, d := range list {
			sum += d.Paid
		}
		return sum
	}
	if got := paid(); got != 20000 {
		t.Fatalf("paid = %d while expected, want 20000", got)
	}
	charge := f.tx(f.everyday, "2026-11-13", -20000, "CARD PMT")
	f.check(f.svc.SuggestLinks(f.ctx, []int64{charge}))
	if got := paid(); got != 20000 {
		t.Fatalf("paid = %d once linked, want 20000", got)
	}
}

// TestOtherSideFollowsEntry: changing or deleting the typed side does the
// same to the expected one.
func TestOtherSideFollowsEntry(t *testing.T) {
	f := newLinkFixture(t)
	_, entry := f.awaited()
	_, err := f.svc.UpdateEntry(f.ctx, f.jordan, entry.ID, accounts.EntryInput{PostedOn: day("2026-11-12"), Amount: 25000, Description: "More"})
	f.check(err)
	if n := f.count(`transactions where account_id = $1 and source = 'expected' and amount_cents = -25000
		and posted_on = '2026-11-12' and description = 'More'`, f.everyday); n != 1 {
		t.Fatal("the expected side did not change")
	}
	f.check(f.svc.DeleteEntry(f.ctx, f.jordan, entry.ID))
	if n := f.count(`transactions`); n != 0 {
		t.Fatalf("%d transactions left, want 0", n)
	}
}
