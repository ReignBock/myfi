package accounts_test

import (
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// TestPayerOfARemovedAccount: what a person paid of an entered bill stays theirs once the
// account they paid from is removed.
func TestPayerOfARemovedAccount(t *testing.T) {
	t.Parallel()
	const on = "2026-11-10"
	const linked = "The account that pays this bill decides who paid."
	// setup is a bill of $65 with $30 from Casey's account, which is then removed.
	setup := func(t *testing.T, shared bool) (f *linkFixture, bill int64) {
		f = newLinkFixture(t)
		in := phone(on)
		if shared {
			in = f.shared(in)
		}
		bill = f.addBill(f.jordan, in).ID
		hers := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking")
		f.share(hers, f.jordan, accounts.RightsEdit)
		f.linkDue(f.jordan, f.tx(hers, on, -3000, "PHONE CO"), bill, on)
		f.check(f.svc.RemoveAccount(f.ctx, f.casey, hers))
		return f, bill
	}
	pay := func(f *linkFixture, who money.PersonID, account, bill int64) error {
		return f.svc.LinkToDue(f.ctx, who, f.tx(account, on, -3500, "PHONE CO"), bill, day(on))
	}
	t.Run("a second person", func(t *testing.T) {
		f, bill := setup(t, true)
		if r := conflictReason(pay(f, f.jordan, f.everyday, bill)); r != splits.ReasonOneOwner {
			t.Fatalf("Jordan's payment = %q", r)
		}
		f.wantEntries(bill, on+" 6500/3000 Casey")
	})
	t.Run("the same person, from another account", func(t *testing.T) {
		f, bill := setup(t, true)
		f.check(pay(f, f.casey, f.syncedAccount(f.casey, accounts.KindChecking, "Casey savings"), bill))
		f.wantEntries(bill, on+" 6500/6500 Casey")
	})
	t.Run("another payer by hand", func(t *testing.T) {
		f, bill := setup(t, true)
		_, dues := f.readBill(f.jordan, bill)
		if dues[0].Can.Payer {
			t.Fatal("a new payer is offered")
		}
		if _, err := f.changeDue(f.jordan, bill, on, accounts.DueInput{Split: splits.EntryChange{Payer: &f.jordan}}); conflictReason(err) != linked {
			t.Fatalf("a new payer = %v", err)
		}
	})
	t.Run("split later", func(t *testing.T) {
		f, bill := setup(t, false)
		f.splitBill(bill, on)
		f.wantEntries(bill, on+" 6500/3000 Casey")
	})
	t.Run("nobody knows", func(t *testing.T) {
		f, bill := setup(t, true)
		f.exec(`update bill_links set payer_id = null`)
		if r := conflictReason(pay(f, f.jordan, f.everyday, bill)); r != splits.ReasonOneOwner {
			t.Fatalf("Jordan's payment = %q", r)
		}
		_, dues := f.readBill(f.jordan, bill)
		if !dues[0].Can.Payer {
			t.Fatal("nobody can say who paid")
		}
		_, err := f.changeDue(f.jordan, bill, on, accounts.DueInput{Split: splits.EntryChange{Payer: &f.jordan}})
		f.check(err)
		f.wantEntries(bill, on+" 6500/3000 Jordan")
	})
	t.Run("a payment of a loan", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, bill := f.splitHomeLoan()
		hers := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking")
		f.share(hers, f.jordan, accounts.RightsEdit)
		f.check(f.svc.LinkPayment(f.ctx, f.jordan, f.tx(hers, "2026-12-10", -mortgagePayment, "HOME LENDER"), loan, nil))
		f.check(f.svc.RemoveAccount(f.ctx, f.casey, hers))
		if _, dues := f.readBill(f.jordan, bill); dues[0].Can.Payer {
			t.Fatal("a new payer is offered")
		}
	})
}
