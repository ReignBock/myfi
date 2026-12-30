package accounts_test

import (
	"fmt"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// keptMonth is a loan whose December House paid with a payment of the 9th before its
// split ended, and whose November Cabin shares since. Riley is only in Cabin.
func (f *linkFixture) keptMonth() (loan, bill, december int64, cabin splits.SplitInput) {
	f.t.Helper()
	f.moveTo("2026-12-10")
	f.days(f.jordan, 1, 15)
	loan = f.syncedAccount(f.jordan, accounts.KindLoan, "Mortgage")
	f.exec(`update accounts set created_at = '2026-10-20T00:00:00Z' where id = $1`, loan)
	f.balance(loan, "2026-12-01", -25000000)
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, mortgageTerms))
	bill = f.billOf(loan)
	november := f.pay(loan, "2026-11-14", mortgagePayment)
	f.split(f.jordan, bill, f.halves("2026-12-15"))
	december = f.pay(loan, "2026-12-09", mortgagePayment)
	_, err := f.svc.EndBillSplit(f.ctx, f.jordan, bill)
	f.check(err)
	f.check(f.svc.Unlink(f.ctx, f.jordan, november))
	cabin = f.cabin("2026-11-15", f.jordan, f.riley)
	cabin.Portions = []money.Portion{{Person: f.jordan, BP: 5000}, {Person: f.riley, BP: 5000}}
	f.split(f.jordan, bill, cabin)
	f.wantKept(bill, "2026-11-15 185000/- Jordan", "2026-12-15 185000/185000 Jordan")
	return loan, bill, december, cabin
}

// wantKept checks the entries of the bill of keptMonth, and that December is House's.
func (f *linkFixture) wantKept(bill int64, want ...string) {
	f.t.Helper()
	f.wantEntries(bill, want...)
	if n := f.count(`split_entries e join bill_dues d on d.id = e.bill_due_id
		where d.bill_id = $1 and e.deleted_at is null and (e.group_id = $2) <> (d.scheduled_on = '2026-12-15')`, bill, f.group); n != 0 {
		f.t.Fatalf("%d entries are in the wrong group", n)
	}
}

// followBank gives a transaction a new amount, as the bank does, and lets what is linked
// to it follow.
func (f *linkFixture) followBank(tx int64, amount money.Cents) {
	f.t.Helper()
	f.exec(`update transactions set amount_cents = $2 where id = $1`, tx, -int64(amount))
	f.svc.FollowCorrections(f.ctx)
}

// TestKeptEntryOfAnotherGroup: the entry that an ended split kept stays with its group,
// and so do its payments, when a split with another group starts before it.
func TestKeptEntryOfAnotherGroup(t *testing.T) {
	t.Parallel()
	open, kept := "2026-11-15 185000/- Jordan", "2026-12-15 185000/185000 Jordan"
	t.Run("a link and its undo", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, bill, _, _ := f.keptMonth()
		part := f.pay(loan, "2026-12-10", 10000)
		f.wantPays(loan, "2026-12-09 for 2026-12-15", "2026-12-10 for 2026-11-15")
		f.wantKept(bill, open, kept)
		f.check(f.svc.Unlink(f.ctx, f.jordan, part))
		f.wantPays(loan, "2026-12-09 for 2026-12-15")
		f.wantKept(bill, open, kept)
	})
	t.Run("its own unlink", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, bill, december, _ := f.keptMonth()
		f.check(f.svc.Unlink(f.ctx, f.jordan, december))
		// Nobody else holds December now, so Cabin shares it.
		if got := f.entryAmounts(bill); len(got) != 2 || got[0] != open || got[1] != "2026-12-15 185000/- Jordan" {
			t.Fatalf("entries = %q", got)
		}
		if n := f.count(`split_entries where group_id = $1 and deleted_at is null and bill_due_id is not null`, f.group); n != 0 {
			t.Fatalf("House keeps %d entries", n)
		}
		f.pay(loan, "2026-12-10", mortgagePayment)
		f.wantPays(loan, "2026-12-10 for 2026-11-15")
	})
	t.Run("a correction", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, bill, december, _ := f.keptMonth()
		f.followBank(december, 184900)
		f.wantPays(loan, "2026-12-09 for 2026-12-15")
		f.wantKept(bill, open, "2026-12-15 184900/184900 Jordan")
		f.settleMonth(2026, 12)
		f.followBank(december, 184800)
		f.wantKept(bill, open, "2026-12-15 184900/184900 Jordan")
	})
	t.Run("new details", func(t *testing.T) {
		f := newLinkFixture(t)
		loan, bill, _, _ := f.keptMonth()
		terms := mortgageTerms
		terms.PaymentCents = ptr(money.Cents(190000))
		f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, terms))
		f.wantKept(bill, "2026-11-15 190000/- Jordan", kept)
	})
	t.Run("a balance of 0", func(t *testing.T) {
		type loanBill struct {
			loan, bill, december int64
			cabin                splits.SplitInput
		}
		for name, do := range map[string]func(f *linkFixture, b loanBill) error{
			"the hourly run": func(f *linkFixture, _ loanBill) error {
				_, err := f.sp.GenerateDue(f.ctx)
				return err
			},
			"a link": func(f *linkFixture, b loanBill) error {
				return f.svc.LinkPayment(f.ctx, f.jordan, f.tx(f.everyday, "2026-12-20", -5000, "HOME LENDER"), b.loan, nil)
			},
			"its own unlink": func(f *linkFixture, b loanBill) error { return f.svc.Unlink(f.ctx, f.jordan, b.december) },
			"a new split": func(f *linkFixture, b loanBill) error {
				b.cabin.Portions = []money.Portion{{Person: f.jordan, BP: 4000}, {Person: f.riley, BP: 6000}}
				// Nothing is left to split. That is the reason given, and not December.
				if _, err := f.svc.SplitBill(f.ctx, f.jordan, b.bill, b.cabin); !isValidation(err) {
					return fmt.Errorf("split again: %w", err)
				}
				f.exec(`update account_balances set balance_cents = -25000000 where account_id = $1`, b.loan)
				_, err := f.svc.SplitBill(f.ctx, f.jordan, b.bill, b.cabin)
				return err
			},
			"End split": func(f *linkFixture, b loanBill) error {
				_, err := f.svc.EndBillSplit(f.ctx, f.jordan, b.bill)
				return err
			},
			"Remove account": func(f *linkFixture, b loanBill) error { return f.svc.RemoveAccount(f.ctx, f.jordan, b.loan) },
		} {
			t.Run(name, func(t *testing.T) {
				f := newLinkFixture(t)
				var b loanBill
				b.loan, b.bill, b.december, b.cabin = f.keptMonth()
				f.followBank(b.december, 184900)
				f.exec(`update account_balances set balance_cents = 0 where account_id = $1`, b.loan)
				for _, on := range []string{"2026-12-11", "2026-12-19", "2026-12-20"} {
					f.moveTo(on)
					f.generate()
				}
				f.check(do(f, b))
				kept := "2026-12-15 184900/184900 Jordan"
				switch name {
				case "its own unlink":
					f.wantKept(b.bill)
				case "a link":
					f.wantKept(b.bill, "2026-11-15 5000/5000 Jordan", kept)
				case "a new split":
					f.wantKept(b.bill, "2026-11-15 185000/- Jordan", kept)
				default:
					f.wantKept(b.bill, kept)
				}
			})
		}
	})
}

// TestKeptAmountStaysWithItsDueDate: a due date that Cabin kept for the $1,000 it was paid
// keeps that amount when Cabin splits the loan again, from an earlier due date that House
// had in between.
func TestKeptAmountStaysWithItsDueDate(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan := f.oldLoan(nil)
	bill := f.billOf(loan)
	cabin := f.cabin("2026-12-15", f.jordan, f.casey)
	f.split(f.jordan, bill, cabin)
	tx := f.pay(loan, "2026-12-09", mortgagePayment)
	f.must(f.svc.EndBillSplit(f.ctx, f.jordan, bill))
	f.followBank(tx, 100000)
	f.moveTo("2027-01-20")
	f.split(f.jordan, bill, f.halves("2026-09-15"))
	f.pay(loan, "2026-09-09", mortgagePayment)
	f.check(f.svc.MarkHandled(f.ctx, f.jordan, loan, day("2027-01-15"), accounts.DueItem{}))
	cabin.FromOn = day("2026-11-15")
	f.split(f.jordan, bill, cabin)
	f.wantEntries(bill, "2026-09-15 185000/185000 Jordan", "2026-11-15 185000/- Jordan", "2026-12-15 100000/100000 Jordan", "2027-01-15 185000/185000 Jordan")
}
