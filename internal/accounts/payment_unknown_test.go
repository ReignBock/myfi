package accounts_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// TestUnknownPaymentTakesNoDueDate: a payment that nobody knows the arrival of counts for
// 0. It waits for its bank's next sync, which may never come, and leaves the due dates
// to the others, whoever they are from.
func TestUnknownPaymentTakesNoDueDate(t *testing.T) {
	t.Parallel()
	for name, named := range map[string]string{"without a due date": "null", "with one": "bill_due_id"} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			loan, bill := f.autumnLoan()
			f.share(loan, f.casey, accounts.RightsEdit)
			f.pay(loan, "2026-10-14", 5000)
			f.exec(`update payment_links set counted_cents = 0, bill_due_id = ` + named)
			tx := f.tx(f.syncedAccount(f.casey, accounts.KindChecking, "Joint"), "2026-10-14", -mortgagePayment, "HOME LENDER")
			f.check(f.svc.LinkPayment(f.ctx, f.casey, tx, loan, nil))
			f.wantEntries(bill, "2026-10-15 185000/185000 Casey", "2026-11-15 185000/- Jordan", "2026-12-15 185000/- Jordan")
			f.check(f.svc.Unlink(f.ctx, f.casey, tx))
			f.wantEntries(bill, "2026-10-15 185000/- Jordan", "2026-11-15 185000/- Jordan", "2026-12-15 185000/- Jordan")
			if n := f.count(`payment_links where bill_due_id is not null`); named == "null" && n != 0 {
				t.Errorf("%d payments of 0 have a due date", n)
			}
		})
	}
}

// TestKeptDueDateFollowsTheBankBack: a due date kept from a split that ended goes down and
// up with its payment, also after the account's details changed under a newer split.
func TestKeptDueDateFollowsTheBankBack(t *testing.T) {
	t.Parallel()
	f := newCorrectionFixture(t)
	loan, bill := f.splitHomeLoan()
	_, correct := f.bankPayment("2026-12-10", -mortgagePayment, loan)
	f.endSplit(bill)
	f.split(f.jordan, bill, f.halves("2027-01-15"))
	d := mortgageTerms
	d.RateBP += 10
	f.check(f.svc.SetDetails(f.ctx, f.jordan, loan, d))
	for _, c := range []struct {
		amount money.Cents
		want   string
	}{{180000, "2026-12-15 180000/180000 Jordan"}, {mortgagePayment, "2026-12-15 185000/185000 Jordan"}} {
		correct(-c.amount)
		if got := f.entryAmounts(bill); len(got) == 0 || got[0] != c.want {
			t.Fatalf("entries = %q, want %q first", got, c.want)
		}
	}
}

// TestOneHistoryLineForAnUnlink: the group reads one change, in which the entry loses its
// amount and gets back the payer it had before.
func TestOneHistoryLineForAnUnlink(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan, bill := f.autumnLoan()
	f.share(loan, f.casey, accounts.RightsEdit)
	tx := f.tx(f.syncedAccount(f.casey, accounts.KindChecking, "Joint"), "2026-10-14", -mortgagePayment, "HOME LENDER")
	f.check(f.svc.LinkPayment(f.ctx, f.casey, tx, loan, nil))
	n := f.count(`history`)
	f.check(f.svc.Unlink(f.ctx, f.casey, tx))
	f.wantEntries(bill, "2026-10-15 185000/- Jordan", "2026-11-15 185000/- Jordan", "2026-12-15 185000/- Jordan")
	if got := f.count(`history`); got != n+1 {
		t.Fatalf("the unlink wrote %d lines, want 1", got-n)
	}
	var before, after struct {
		PayerID     int64
		ActualCents *money.Cents
	}
	var was, is []byte
	f.check(f.db.QueryRow(f.ctx, `select before, after from history order by id desc limit 1`).Scan(&was, &is))
	f.check(errors.Join(json.Unmarshal(was, &before), json.Unmarshal(is, &after)))
	if before.PayerID != int64(f.casey) || before.ActualCents == nil || after.PayerID != int64(f.jordan) || after.ActualCents != nil {
		t.Errorf("history = %s to %s", was, is)
	}
}
