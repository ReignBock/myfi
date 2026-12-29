package accounts_test

import (
	"errors"
	"slices"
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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

// typedHalf is the split loan with $925 typed on it from Everyday, whose side the
// bank has yet to report.
func (f *linkFixture) typedHalf() (loan, bill int64, half accounts.Transaction) {
	f.t.Helper()
	loan, bill = f.splitHomeLoan()
	half, err := f.svc.AddEntryBetween(f.ctx, f.jordan, loan, f.everyday, accounts.EntryInput{PostedOn: day("2026-12-09"), Amount: 92500, Description: "To the lender"})
	f.check(err)
	return loan, bill, half
}

// wantOnePayment fails unless December's $1,850 has one payment of this amount, on the
// bill and among the amounts due, and nothing is expected any more.
func (f *linkFixture) wantOnePayment(loan, bill int64, paid money.Cents) {
	f.t.Helper()
	_, dues := f.readBill(f.jordan, bill)
	if d := dues[0]; d.Status != accounts.BillNotPaid || d.Left != mortgagePayment-paid || len(d.Links) != 1 {
		f.t.Fatalf("the bill says %s, %d left, payments %+v", d.Status, d.Left, d.Links)
	}
	if d := f.dueOn(f.dueFor(f.jordan, loan), "2026-12-15"); d.Paid != paid || d.Covered {
		f.t.Fatalf("due = %+v", d)
	}
	if n := f.count(`transactions where source = 'expected'`); n != 0 {
		f.t.Fatalf("%d expected transactions, want 0", n)
	}
	if n := f.count(`transfer_pairs`); n != 1 {
		f.t.Fatalf("%d transfer pairs, want 1", n)
	}
}

// TestOtherSideLinkedByHand: a payment typed on the loan counts once, however its bank
// record is linked.
func TestOtherSideLinkedByHand(t *testing.T) {
	t.Parallel()
	t.Run("as a payment", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, bill, _ := f.typedHalf()
		f.pay(loan, "2026-12-10", 92500)
		f.wantOnePayment(loan, bill, 92500)
	})
	t.Run("as a payment, 6 days later", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, bill, _ := f.typedHalf()
		f.pay(loan, "2026-12-15", 92500)
		f.wantOnePayment(loan, bill, 92500)
	})
	t.Run("as a transfer, then a payment", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, bill, half := f.typedHalf()
		tx := f.tx(f.everyday, "2026-12-10", -92500, "HOME LENDER")
		f.check(f.svc.LinkTransfer(f.ctx, f.jordan, tx, half.ID))
		f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, loan, nil))
		f.wantOnePayment(loan, bill, 92500)
	})
	t.Run("before it is typed", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, bill := f.splitHomeLoan()
		f.pay(loan, "2026-12-10", 92500)
		f.must(f.svc.AddEntryBetween(f.ctx, f.jordan, loan, f.everyday, accounts.EntryInput{PostedOn: day("2026-12-09"), Amount: 92500, Description: "To the lender"}))
		f.wantOnePayment(loan, bill, 92500)
	})
	t.Run("a pair whose expected side stayed", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, _, half := f.typedHalf()
		tx := f.pay(loan, "2026-12-20", 92500)
		f.exec(`insert into transfer_pairs (out_transaction_id, in_transaction_id, linked_by, automatic) values ($1, $2, $3, false)`, tx, half.ID, int64(f.jordan))
		if d := f.dueOn(f.dueFor(f.jordan, loan), "2026-12-15"); d.Paid != 92500 {
			t.Fatalf("due = %+v", d)
		}
	})
	t.Run("from another account than the one typed", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, _, _ := f.typedHalf()
		other := f.syncedAccount(f.jordan, accounts.KindChecking, "Joint")
		tx := f.tx(other, "2026-12-10", -92500, "HOME LENDER")
		f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, loan, nil))
		if n := f.count(`transfer_pairs`); n != 0 {
			t.Fatal("two payments became one")
		}
		if d := f.dueOn(f.dueFor(f.jordan, loan), "2026-12-15"); d.Paid != mortgagePayment {
			t.Fatalf("due = %+v", d)
		}
	})
}

// TestTypedPaymentFindsItsRecord: a payment typed on the loan from Everyday and the
// bank's record of it count once within 7 days, whichever was linked first, and again
// after an unlink. Of several, the nearest is the one.
func TestTypedPaymentFindsItsRecord(t *testing.T) {
	t.Parallel()
	const half, owed money.Cents = 92500, 25000000
	setup := func(t *testing.T) (f *linkFixture, loan, bill int64, typed func(on string) accounts.Transaction) {
		f = newLinkFixture(t)
		loan, bill = f.splitHomeLoan()
		f.today("2026-12-14")
		return f, loan, bill, func(on string) accounts.Transaction {
			f.t.Helper()
			out, err := f.svc.AddEntryBetween(f.ctx, f.jordan, loan, f.everyday, accounts.EntryInput{PostedOn: day(on), Amount: half, Description: "To the lender"})
			f.check(err)
			return out
		}
	}
	once := func(f *linkFixture, loan, bill int64) {
		f.t.Helper()
		f.wantOnePayment(loan, bill, half)
		if got := f.account(f.jordan, loan).Balance; got != half-owed {
			f.t.Fatalf("balance = %d, want %d", got, half-owed)
		}
		want := []payRow{{Kind: accounts.PayBill, On: "2026-12-15", Name: "Mortgage", Amount: half, Share: half, Expected: true}}
		if got := payRows(f.panelDay(f.financeDay(f.jordan, ""), f.jordan).ToPay); !slices.Equal(got, want) {
			f.t.Fatalf("Finance day = %+v, want %+v", got, want)
		}
	}
	// A bank posts on or after the day a person pays: up to 7 days later, or 3 days
	// before the date that the person types.
	t.Run("typed last", func(t *testing.T) {
		for _, on := range []string{"2026-12-03", "2026-12-06", "2026-12-13"} {
			f, loan, bill, typed := setup(t)
			f.pay(loan, "2026-12-10", half)
			typed(on)
			once(f, loan, bill)
		}
	})
	t.Run("typed last, too many days apart", func(t *testing.T) {
		for _, on := range []string{"2026-12-02", "2026-12-14"} {
			f, loan, _, typed := setup(t)
			f.pay(loan, "2026-12-10", half)
			typed(on)
			if n := f.count(`transfer_pairs`); n != 0 {
				t.Fatalf("typed on %s: %d transfer pairs, want 0", on, n)
			}
		}
	})
	t.Run("this week's payment typed after last week's record", func(t *testing.T) {
		for _, on := range []string{"2026-12-10", "2026-12-12", "2026-12-13"} {
			f, loan, bill, typed := setup(t)
			f.pay(loan, "2026-12-06", half)
			e := typed(on)
			if n := f.count(`transfer_pairs`); n != 0 {
				t.Fatalf("typed on %s: it is paired with last week's record", on)
			}
			if n := f.count(`transactions where source = 'expected' and other_side_id = $1`, e.ID); n != 1 {
				t.Fatalf("typed on %s: %d expected sides, want 1", on, n)
			}
			paid := func(when string) {
				t.Helper()
				_, dues := f.readBill(f.jordan, bill)
				if d := dues[0]; d.Status != accounts.BillPaid || d.Left != 0 {
					t.Fatalf("typed on %s, %s: the bill says %s, %d left", on, when, d.Status, d.Left)
				}
				if got := f.account(f.jordan, loan).Balance; got != 2*half-owed {
					t.Fatalf("typed on %s, %s: balance = %d, want %d", on, when, got, 2*half-owed)
				}
			}
			paid("typed")
			week2 := f.pay(loan, "2026-12-14", half)
			if n := f.count(`transfer_pairs where out_transaction_id = $1 and in_transaction_id = $2`, week2, e.ID); n != 1 {
				t.Fatalf("typed on %s: this week's record is not with the typed payment", on)
			}
			paid("reported")
			if n := f.count(`transactions where source = 'expected'`); n != 0 {
				t.Fatalf("typed on %s: %d expected transactions, want 0", on, n)
			}
		}
	})
	t.Run("typed last, within 1%", func(t *testing.T) {
		f, loan, bill, typed := setup(t)
		f.pay(loan, "2026-12-10", 92750)
		e := typed("2026-12-09")
		f.wantOnePayment(loan, bill, 92750)
		if got := f.scalar(`select amount_cents from transactions where id = $1`, e.ID); got != 92750 {
			t.Fatalf("the typed side is %d", got)
		}
		if got := f.account(f.jordan, loan).Balance; got != 92750-owed {
			t.Fatalf("balance = %d, want %d", got, 92750-owed)
		}
		if n := f.count(`account_history where account_id = $1 and action = 'transaction.changed' and actor_id = $2
			and before->>'amountCents' = '92500' and after->>'amountCents' = '92750'`, loan, int64(f.jordan)); n != 1 {
			t.Fatal("the history does not say that the typed amount changed")
		}
	})
	t.Run("typed last, an exact amount before a nearer one within 1%", func(t *testing.T) {
		f, loan, _, typed := setup(t)
		f.pay(loan, "2026-12-09", 92750)
		exact := f.pay(loan, "2026-12-12", half)
		e := typed("2026-12-09")
		if n := f.count(`transfer_pairs where out_transaction_id = $1 and in_transaction_id = $2`, exact, e.ID); n != 1 {
			t.Fatal("the typed payment is not with the record of its amount")
		}
	})
	t.Run("typed last, not within 1%", func(t *testing.T) {
		for name, linked := range map[string][]money.Cents{"further off": {93500}, "two that fit": {92750, 92600}} {
			f, loan, _, typed := setup(t)
			for _, amount := range linked {
				f.pay(loan, "2026-12-10", amount)
			}
			e := typed("2026-12-09")
			if n := f.count(`transfer_pairs`); n != 0 {
				t.Fatalf("%s: %d transfer pairs, want 0", name, n)
			}
			if got := f.scalar(`select amount_cents from transactions where id = $1`, e.ID); got != int64(half) {
				t.Fatalf("%s: the typed side is %d", name, got)
			}
		}
	})
	t.Run("typed last, on the loan alone", func(t *testing.T) {
		f, loan, _, _ := setup(t)
		f.pay(loan, "2026-12-10", half)
		f.entry(loan, "2026-12-06", half, "Typed")
		if n := f.count(`transfer_pairs`); n != 0 {
			t.Fatalf("%d transfer pairs, want 0", n)
		}
	})
	t.Run("the nearest of two", func(t *testing.T) {
		f, loan, bill, typed := setup(t)
		f.pay(loan, "2026-12-06", half)
		near := f.pay(loan, "2026-12-10", half)
		e := typed("2026-12-09")
		if n := f.count(`transfer_pairs where out_transaction_id = $1 and in_transaction_id = $2`, near, e.ID); n != 1 {
			t.Fatal("the typed payment is not with the nearest one")
		}
		_, dues := f.readBill(f.jordan, bill)
		if d := dues[0]; d.Status != accounts.BillPaid || len(d.Links) != 2 {
			t.Fatalf("the bill = %+v", d)
		}
		if d := f.dueOn(f.dueFor(f.jordan, loan), "2026-12-15"); d.Paid != 2*half {
			t.Fatalf("due = %+v", d)
		}
		if got := f.account(f.jordan, loan).Balance; got != 2*half-owed {
			t.Fatalf("balance = %d, want %d", got, 2*half-owed)
		}
		if n := f.count(`transactions where source = 'expected'`); n != 0 {
			t.Fatalf("%d expected transactions, want 0", n)
		}
	})
	t.Run("unlinked and linked again", func(t *testing.T) {
		f, loan, bill, typed := setup(t)
		typed("2026-12-09")
		tx := f.pay(loan, "2026-12-13", half)
		once(f, loan, bill)
		for range 2 {
			f.check(f.svc.Unlink(f.ctx, f.jordan, tx))
			f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, loan, nil))
			once(f, loan, bill)
		}
	})
	t.Run("linked again with a corrected amount", func(t *testing.T) {
		f, loan, bill, typed := setup(t)
		e := typed("2026-12-09")
		tx := f.pay(loan, "2026-12-13", half)
		f.check(f.svc.Unlink(f.ctx, f.jordan, tx))
		f.exec(`update transactions set amount_cents = -92750 where id = $1`, tx)
		f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, loan, nil))
		f.wantOnePayment(loan, bill, 92750)
		if got := f.scalar(`select amount_cents from transactions where id = $1`, e.ID); got != 92750 {
			t.Fatalf("the typed side is %d", got)
		}
	})
	t.Run("linked again with a corrected amount, another typed one waits", func(t *testing.T) {
		for _, second := range []money.Cents{half, 92750} {
			f, loan, _, typed := setup(t)
			first := typed("2026-12-02")
			a := f.pay(loan, "2026-12-06", half)
			e, err := f.svc.AddEntryBetween(f.ctx, f.jordan, loan, f.everyday, accounts.EntryInput{PostedOn: day("2026-12-09"), Amount: second, Description: "To the lender"})
			f.check(err)
			f.check(f.svc.Unlink(f.ctx, f.jordan, a))
			f.exec(`update transactions set amount_cents = -92750 where id = $1`, a)
			f.check(f.svc.LinkPayment(f.ctx, f.jordan, a, loan, nil))
			if n := f.count(`transfer_pairs where out_transaction_id = $1 and in_transaction_id = $2`, a, first.ID); n != 1 {
				t.Fatalf("with %d waiting: the payment is not with the one it was with before", second)
			}
			if got := f.scalar(`select amount_cents from transactions where id = $1`, first.ID); got != 92750 {
				t.Fatalf("with %d waiting: the typed side is %d", second, got)
			}
			if got := f.scalar(`select amount_cents from transactions where id = $1`, e.ID); got != int64(second) {
				t.Fatalf("the typed payment that waits is %d, want %d", got, second)
			}
			if got := f.account(f.jordan, loan).Balance; got != 92750+second-owed {
				t.Fatalf("with %d waiting: balance = %d, want %d", second, got, 92750+second-owed)
			}
		}
	})
	t.Run("linked again, the typed one moved to another day", func(t *testing.T) {
		for _, on := range []string{"2026-11-25", "2026-12-24"} {
			f, loan, _, typed := setup(t)
			e := typed("2026-12-09")
			tx := f.pay(loan, "2026-12-13", half)
			f.check(f.svc.Unlink(f.ctx, f.jordan, tx))
			f.must(f.svc.UpdateEntry(f.ctx, f.jordan, e.ID, accounts.EntryInput{PostedOn: day(on), Amount: half, Description: "To the lender"}))
			f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, loan, nil))
			if n := f.count(`transfer_pairs`); n != 0 {
				t.Fatalf("typed for %s: paired with a record of 2026-12-13", on)
			}
		}
	})
	t.Run("two weekly payments, linked again", func(t *testing.T) {
		f, loan, _, typed := setup(t)
		first := typed("2026-12-02")
		a := f.pay(loan, "2026-12-06", half)
		second := typed("2026-12-09")
		b := f.pay(loan, "2026-12-13", half)
		f.check(f.svc.Unlink(f.ctx, f.jordan, a))
		f.check(f.svc.Unlink(f.ctx, f.jordan, b))
		for _, p := range [][2]int64{{a, first.ID}, {b, second.ID}} {
			f.check(f.svc.LinkPayment(f.ctx, f.jordan, p[0], loan, nil))
			if n := f.count(`transfer_pairs where out_transaction_id = $1 and in_transaction_id = $2`, p[0], p[1]); n != 1 {
				t.Fatalf("payment %d is not with %d", p[0], p[1])
			}
		}
	})
	t.Run("not one typed for the same day", func(t *testing.T) {
		f, loan, _, typed := setup(t)
		waits := typed("2026-12-04")
		first := typed("2026-12-09")
		tx := f.pay(loan, "2026-12-08", half)
		f.check(f.svc.Unlink(f.ctx, f.jordan, tx))
		f.must(f.svc.UpdateEntry(f.ctx, f.jordan, waits.ID, accounts.EntryInput{PostedOn: day("2026-12-08"), Amount: half, Description: "To the lender"}))
		f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, loan, nil))
		if n := f.count(`transfer_pairs where in_transaction_id = $1`, first.ID); n != 1 {
			t.Fatal("the payment is not with the one it was with before")
		}
	})
	t.Run("another week's payment after an unlink", func(t *testing.T) {
		f, loan, _, typed := setup(t)
		typed("2026-12-02")
		f.check(f.svc.Unlink(f.ctx, f.jordan, f.pay(loan, "2026-12-01", half)))
		f.pay(loan, "2026-12-08", half)
		if n := f.count(`transfer_pairs`); n != 0 {
			t.Fatal("two payments became one")
		}
	})
	t.Run("from another account, linked again", func(t *testing.T) {
		f, loan, _, typed := setup(t)
		typed("2026-12-09")
		f.check(f.svc.Unlink(f.ctx, f.jordan, f.pay(loan, "2026-12-13", half)))
		other := f.tx(f.syncedAccount(f.jordan, accounts.KindChecking, "Joint"), "2026-12-13", -half, "HOME LENDER")
		f.check(f.svc.LinkPayment(f.ctx, f.jordan, other, loan, nil))
		if n := f.count(`transfer_pairs`); n != 0 {
			t.Fatal("two payments became one")
		}
	})
}

// TestOtherSideFirst: a charge of nearly the typed amount is offered as its other side
// before anything else, and the typed amount follows the bank's once a person says so.
func TestOtherSideFirst(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan, bill, half := f.typedHalf()
	f.pay(loan, "2026-10-14", 1000) // LENDER paid this loan before
	charge := f.tx(f.everyday, "2026-12-10", -92750, "HOME LENDER")
	f.check(f.svc.SuggestLinks(f.ctx, []int64{charge}))
	got, err := f.svc.Suggestions(f.ctx, f.jordan)
	f.check(err)
	if len(got) < 2 || got[0].TargetKind != accounts.TargetExpected || got[1].TargetKind != accounts.TargetPayment {
		t.Fatalf("suggestions = %+v", got)
	}
	f.check(f.svc.Accept(f.ctx, f.jordan, got[0].ID))
	f.wantOnePayment(loan, bill, 92750)
	if n := f.count(`transactions where id = $1 and amount_cents = 92750`, half.ID); n != 1 {
		t.Fatal("the typed amount did not follow the bank's")
	}
	if n := f.count(`account_history where account_id = $1 and action = 'transaction.changed' and actor_id = $2
		and before->>'amountCents' = '92500' and after->>'amountCents' = '92750'`, loan, int64(f.jordan)); n != 1 {
		t.Fatal("the history does not say that the typed amount changed")
	}
	// Unlinked and linked again, the two are one payment again, of the bank's amount.
	f.check(f.svc.Unlink(f.ctx, f.jordan, charge))
	if n := f.count(`transfer_pairs`); n != 0 {
		t.Fatalf("unlinked: %d transfer pairs, want 0", n)
	}
	if n := f.count(`transactions where id = $1 and amount_cents = 92750`, half.ID); n != 1 {
		t.Fatal("unlinked: the typed amount did not stay")
	}
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, charge, loan, nil))
	f.wantOnePayment(loan, bill, 92750)
	if n := f.count(`transfer_pairs where out_transaction_id = $1 and in_transaction_id = $2`, charge, half.ID); n != 1 {
		t.Fatal("linked again: the charge is not with the typed payment")
	}
}

// TestOtherSideNearlyTheAmount: a bank record that a person links by hand is the other
// side of the one typed payment within 1% of it, which then has the bank's amount. With
// two that fit, or one further off, nothing is matched alone.
func TestOtherSideNearlyTheAmount(t *testing.T) {
	t.Parallel()
	typed := func(f *linkFixture, half int64) int64 {
		f.t.Helper()
		return f.scalar(`select amount_cents from transactions where id = $1`, half)
	}
	apart := func(f *linkFixture, expected int64) {
		f.t.Helper()
		if n := f.count(`transfer_pairs`); n != 0 {
			f.t.Fatalf("%d transfer pairs, want 0", n)
		}
		if n := f.count(`transactions where source = 'expected'`); n != expected {
			f.t.Fatalf("%d expected transactions, want %d", n, expected)
		}
	}
	t.Run("within 1%", func(t *testing.T) {
		for _, amount := range []money.Cents{92750, 93425, 91575} {
			f := newLinkFixture(t)
			loan, bill, half := f.typedHalf()
			f.pay(loan, "2026-12-10", amount)
			f.wantOnePayment(loan, bill, amount)
			if got := typed(f, half.ID); got != int64(amount) {
				t.Fatalf("the typed side is %d, want %d", got, amount)
			}
			if h := f.change(f.history(loan), accounts.ActionEntryChanged); h.ActorID == nil || *h.ActorID != f.jordan {
				t.Fatalf("history = %+v", h)
			}
		}
	})
	t.Run("further off", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, _, half := f.typedHalf()
		f.pay(loan, "2026-12-10", 93500)
		apart(f, 1)
		if got := typed(f, half.ID); got != 92500 {
			t.Fatalf("the typed side is %d", got)
		}
	})
	t.Run("too many days apart", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, _, _ := f.typedHalf()
		f.pay(loan, "2026-12-17", 92750)
		apart(f, 1)
	})
	t.Run("two that fit", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, _, _ := f.typedHalf()
		f.must(f.svc.AddEntryBetween(f.ctx, f.jordan, loan, f.everyday, accounts.EntryInput{PostedOn: day("2026-12-09"), Amount: 92600, Description: "To the lender"}))
		tx := f.pay(loan, "2026-12-10", 92750)
		apart(f, 2)
		f.check(f.svc.Unlink(f.ctx, f.jordan, tx))
		// The picker offers both, before anything else.
		if got := f.suggestions(f.jordan); len(got) < 2 || !got[0].OtherSide || !got[1].OtherSide {
			t.Fatalf("suggestions = %+v", got)
		}
	})
	t.Run("to another account", func(t *testing.T) {
		f := newLinkFixture(t)
		f.typedHalf()
		card := f.manualOf(f.jordan, accounts.KindCard, "Card", -500000, "2026-10-01")
		f.pay(card, "2026-12-10", 92750)
		apart(f, 1)
	})
}

// TestOtherSideInAnotherCurrency: once the bank says that the account is in euros, its
// amount says nothing about what arrived, so the typed amount stays.
func TestOtherSideInAnotherCurrency(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T, amount money.Cents) (f *linkFixture, loan, bill, half, tx int64) {
		f = newLinkFixture(t)
		loan, bill, typed := f.typedHalf()
		f.exec(`update accounts set currency = 'EUR' where id = $1`, f.everyday)
		return f, loan, bill, typed.ID, f.tx(f.everyday, "2026-12-10", amount, "HOME LENDER")
	}
	t.Run("accepted", func(t *testing.T) {
		f, loan, bill, half, tx := setup(t, -92750)
		f.check(f.svc.SuggestLinks(f.ctx, []int64{tx}))
		first := f.suggestions(f.jordan)[0]
		if !first.OtherSide {
			t.Fatalf("suggestion = %+v", first)
		}
		f.check(f.svc.Accept(f.ctx, f.jordan, first.ID))
		f.wantOnePayment(loan, bill, 92500)
		f.wantPayments("accepted", loan, 92500)
		if got := f.scalar(`select amount_cents from transactions where id = $1`, half); got != 92500 {
			t.Fatalf("the typed side is %d", got)
		}
	})
	t.Run("linked by hand", func(t *testing.T) {
		f, loan, _, half, tx := setup(t, -92750)
		f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, loan, ptr[money.Cents](92750)))
		if got := f.scalar(`select amount_cents from transactions where id = $1`, half); got != 92500 || f.count(`transfer_pairs`) != 0 {
			t.Fatalf("the typed side is %d, %d transfer pairs", got, f.count(`transfer_pairs`))
		}
	})
	t.Run("the same number is no match", func(t *testing.T) {
		f, _, _, _, tx := setup(t, -92500)
		f.check(f.svc.SuggestLinks(f.ctx, []int64{tx}))
		if n := f.count(`transfer_pairs`); n != 0 {
			t.Fatal("myFi matched dollars with euros")
		}
	})
}

// TestOtherSideGoesWithoutRights: someone who links the typed side to another account's
// money out also ends the wait on an account that they cannot edit.
func TestOtherSideGoesWithoutRights(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan, _, half := f.typedHalf()
	f.share(loan, f.casey, accounts.RightsEdit)
	joint := f.syncedAccount(f.casey, accounts.KindChecking, "Joint")
	tx := f.tx(joint, "2026-12-10", -92500, "HOME LENDER")
	f.check(f.svc.LinkTransfer(f.ctx, f.casey, tx, half.ID))
	if n := f.count(`transactions where source = 'expected'`); n != 0 {
		t.Fatalf("%d expected transactions, want 0", n)
	}
}

// TestRepeatingOtherSideLetsGo: an expected deposit that repeats waits for the typed side
// once. After the transfer its next date is an expected transaction of its own.
func TestRepeatingOtherSideLetsGo(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	fund := f.manualOf(f.jordan, accounts.KindSavings, "Fund", 90000, "2026-10-01")
	half, err := f.between(fund, f.everyday, -20000)
	f.check(err)
	side := f.scalar(`select id from transactions where other_side_id = $1`, half.ID)
	f.must(f.svc.UpdateEntry(f.ctx, f.jordan, side, accounts.EntryInput{PostedOn: day("2026-11-10"), Amount: 20000, Description: "Move", Repeat: accounts.RepeatMonthly}))
	in := f.tx(f.everyday, "2026-11-11", 20000, "FROM FUND")
	f.check(f.svc.LinkTransfer(f.ctx, f.jordan, half.ID, in))
	if n := f.count(`transactions where id = $1 and source = 'expected' and posted_on = '2026-12-10' and other_side_id is null`, side); n != 1 {
		t.Fatal("the next date still waits for the typed side")
	}
}
