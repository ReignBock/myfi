package accounts_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/simplefin"
	"github.com/ReignBock/myfi/internal/splits"
)

// mortgage makes a Mortgage bill split with House: $1,500 due on the 1st of
// each month, paid by Jordan, from November 2026. It returns the bill's ID.
func (f *linkFixture) mortgage() int64 {
	f.t.Helper()
	return f.monthly(f.jordan, "Mortgage", 150000, "2026-11-01", splits.SplitInput{GroupID: f.group, BillTypeID: f.electric, Payer: f.jordan})
}

// billFor returns the entry of the bill's due date in the month of on.
func (f *linkFixture) billFor(r int64, on string) int64 {
	f.t.Helper()
	m := day(on)
	return f.scalar(`select e.id from split_entries e join bill_dues d on d.id = e.bill_due_id
		where d.bill_id = $1 and date_trunc('month', d.scheduled_on)::date = $2`, r, time.Date(m.Year(), m.Month(), 1, 0, 0, 0, 0, time.UTC))
}

// suggests reports whether s suggests the due date of the bill's split entry.
func (f *linkFixture) suggests(s accounts.Suggestion, entryID int64) bool {
	f.t.Helper()
	due := f.scalar(`select bill_due_id from split_entries where id = $1`, entryID)
	return s.TargetKind == accounts.TargetBill && s.TargetID == due && s.EntryID != nil && *s.EntryID == entryID
}

// moveTo sets today and makes the bills now due.
func (f *linkFixture) moveTo(today string) {
	f.t.Helper()
	f.today(today)
	_, err := f.sp.GenerateDue(f.ctx)
	f.check(err)
}

// suggestRun runs the after-sync suggestions for who's connection.
func (f *linkFixture) suggestRun(who money.PersonID) {
	f.t.Helper()
	f.check(f.svc.SuggestAfterSync(f.ctx, f.conns[who]))
}

func (f *linkFixture) suggestions(who money.PersonID) []accounts.Suggestion {
	f.t.Helper()
	s, err := f.svc.Suggestions(f.ctx, who)
	f.check(err)
	return s
}

// only returns who's one suggestion for a transaction, failing otherwise.
func (f *linkFixture) only(who money.PersonID, txID int64) accounts.Suggestion {
	f.t.Helper()
	var out []accounts.Suggestion
	for _, s := range f.suggestions(who) {
		if s.TransactionID == txID {
			out = append(out, s)
		}
	}
	if len(out) != 1 {
		f.t.Fatalf("suggestions for transaction %d = %+v, want one", txID, out)
	}
	return out[0]
}

func (f *linkFixture) autoState(who money.PersonID, kind string, id int64) accounts.AutoConfirm {
	f.t.Helper()
	a, err := f.svc.AutoConfirmOf(f.ctx, who, kind, id)
	f.check(err)
	return a
}

// trust gives who a streak of three for a target and turns auto-confirm on.
func (f *linkFixture) trust(who money.PersonID, kind string, id int64) {
	f.t.Helper()
	f.exec(`insert into auto_confirm (person_id, target_kind, target_id, streak) values ($1, $2, $3, 3)`, int64(who), kind, id)
	f.check(f.svc.SetAutoConfirm(f.ctx, who, kind, id, true))
}

// mortgageLoan makes Jordan a synced Mortgage loan of $1,800 a month due on
// the 1st, open since October, with a balance.
func (f *linkFixture) mortgageLoan() int64 {
	f.t.Helper()
	acct := f.loan(f.jordan, "Mortgage", 1, 180000)
	f.exec(`update accounts set created_at = '2026-10-01T00:00:00Z' where id = $1`, acct)
	f.balance(acct, "2026-10-01", -30000000)
	return acct
}

func (f *linkFixture) count(sql string, args ...any) int64 {
	f.t.Helper()
	return f.scalar(`select count(*) from `+sql, args...)
}

func TestSuggestionOnlyForEditors(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	r := f.mortgage()
	tx := f.tx(f.everyday, "2026-11-01", -150000, "MORTGAGE PMT")
	f.share(f.everyday, f.casey, accounts.RightsView)
	f.share(f.everyday, f.riley, accounts.RightsEdit)
	f.suggestRun(f.jordan)

	s := f.only(f.jordan, tx)
	bill := f.billFor(r, "2026-11-01")
	if !f.suggests(s, bill) || s.TargetName != "Mortgage" || s.Score != 100 ||
		s.GroupID == nil || *s.GroupID != f.group || s.AccountName != "Everyday" || s.Amount != -150000 {
		t.Fatalf("suggestion = %+v", s)
	}
	// Casey can only view the account; Riley can edit it but is not in the
	// bill's group. Neither gets anything, not even a stored row.
	if got := f.suggestions(f.casey); len(got) != 0 {
		t.Fatalf("Casey (view rights) sees %+v", got)
	}
	if got := f.suggestions(f.riley); len(got) != 0 {
		t.Fatalf("Riley (not in the group) sees %+v", got)
	}
	if n := f.count(`suggestions where person_id <> $1`, int64(f.jordan)); n != 0 {
		t.Fatalf("%d suggestion rows for others", n)
	}

	f.share(f.everyday, f.casey, accounts.RightsEdit)
	f.suggestRun(f.jordan)
	if got := f.only(f.casey, tx); !f.suggests(got, bill) {
		t.Fatalf("Casey with edit rights: %+v", got)
	}
	// Back to view rights: the stored suggestion is no longer shown.
	f.share(f.everyday, f.casey, accounts.RightsView)
	if got := f.suggestions(f.casey); len(got) != 0 {
		t.Fatalf("Casey after losing edit rights sees %+v", got)
	}
	if err := f.svc.Accept(f.ctx, f.casey, f.scalar(`select id from suggestions where person_id = $1`, int64(f.casey))); !isNotFound(err) {
		t.Fatalf("Casey accepting with view rights: %v", err)
	}
}

func TestAcceptAndRejectOnlyOwnSuggestion(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.mortgage()
	tx := f.tx(f.everyday, "2026-11-01", -150000, "MORTGAGE PMT")
	f.suggestRun(f.jordan)
	s := f.only(f.jordan, tx)
	if err := f.svc.Accept(f.ctx, f.casey, s.ID); !isNotFound(err) {
		t.Fatalf("Casey accepts Jordan's: %v", err)
	}
	if err := f.svc.Reject(f.ctx, f.casey, s.ID); !isNotFound(err) {
		t.Fatalf("Casey rejects Jordan's: %v", err)
	}
	if err := f.svc.Accept(f.ctx, 0, s.ID); !isNotFound(err) {
		t.Fatalf("administrator accepts: %v", err)
	}
	if n := f.count(`bill_links`); n != 0 {
		t.Fatalf("%d links", n)
	}
}

func TestAcceptLinksAndClearsSuggestions(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	r := f.mortgage()
	f.share(f.everyday, f.casey, accounts.RightsEdit)
	tx := f.tx(f.everyday, "2026-11-01", -150000, "MORTGAGE PMT")
	f.suggestRun(f.jordan)
	s := f.only(f.jordan, tx)
	f.only(f.casey, tx)
	f.check(f.svc.Accept(f.ctx, f.jordan, s.ID))

	bill := f.billFor(r, "2026-11-01")
	l := f.links(f.jordan, bill)
	if len(l) != 1 || l[0].Automatic || l[0].TransactionID == nil || *l[0].TransactionID != tx {
		t.Fatalf("links = %+v", l)
	}
	if got := f.getBill(bill); actual(got) != 150000 {
		t.Fatalf("bill = %+v", got)
	}
	if n := f.count(`suggestions where transaction_id = $1`, tx); n != 0 {
		t.Fatalf("%d suggestions left for the linked transaction", n)
	}
	if a := f.autoState(f.jordan, accounts.AutoBill, r); a.Streak != 1 || a.On || a.Offered {
		t.Fatalf("Jordan's auto-confirm = %+v", a)
	}
	// Casey's streak is Casey's own.
	if a := f.autoState(f.casey, accounts.AutoBill, r); a.Streak != 0 {
		t.Fatalf("Casey's auto-confirm = %+v", a)
	}
}

func TestAcceptAlreadyLinked(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.mortgage()
	tx := f.tx(f.everyday, "2026-11-01", -150000, "MORTGAGE PMT")
	f.suggestRun(f.jordan)
	s := f.only(f.jordan, tx)
	// Linked meanwhile by a path that left the suggestion.
	loan := f.mortgageLoan()
	f.exec(`insert into payment_links (transaction_id, target_account_id, linked_by, snap_posted_on, snap_amount_cents, snap_description, snap_account_name, counted_cents, counted_currency)
		values ($1, $2, $3, '2026-11-01', -150000, 'MORTGAGE PMT', 'Everyday', 150000, 'USD')`, tx, loan, int64(f.jordan))
	if err := f.svc.Accept(f.ctx, f.jordan, s.ID); conflictReason(err) != "This transaction is already linked." {
		t.Fatalf("Accept = %v", err)
	}
	if n := f.count(`suggestions where id = $1`, s.ID); n != 0 {
		t.Fatal("the suggestion was kept")
	}
}

func TestAutoConfirmOfferedAfterThree(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	r := f.mortgage()
	for i, m := range []string{"2026-11", "2026-12", "2027-01"} {
		f.moveTo(m + "-15")
		tx := f.tx(f.everyday, m+"-01", -150000, "MORTGAGE PMT")
		f.suggestRun(f.jordan)
		s := f.only(f.jordan, tx)
		if !f.suggests(s, f.billFor(r, m+"-01")) {
			t.Fatalf("%s: suggestion = %+v", m, s)
		}
		if a := f.autoState(f.jordan, accounts.AutoBill, r); a.Streak != i || a.Offered {
			t.Fatalf("%s: before accepting, auto-confirm = %+v", m, a)
		}
		if err := f.svc.SetAutoConfirm(f.ctx, f.jordan, accounts.AutoBill, r, true); conflictReason(err) != "Confirm three suggestions in a row first." {
			t.Fatalf("%s: turning on with streak %d: %v", m, i, err)
		}
		f.check(f.svc.Accept(f.ctx, f.jordan, s.ID))
	}
	if a := f.autoState(f.jordan, accounts.AutoBill, r); a.Streak != 3 || !a.Offered || a.On {
		t.Fatalf("after three, auto-confirm = %+v", a)
	}
	// Casey is in the group but has no streak of her own.
	if err := f.svc.SetAutoConfirm(f.ctx, f.casey, accounts.AutoBill, r, true); conflictReason(err) == "" {
		t.Fatalf("Casey turning on: %v", err)
	}
	// Riley is not in the group.
	if err := f.svc.SetAutoConfirm(f.ctx, f.riley, accounts.AutoBill, r, true); !isNotFound(err) {
		t.Fatalf("Riley turning on: %v", err)
	}
	f.check(f.svc.SetAutoConfirm(f.ctx, f.jordan, accounts.AutoBill, r, true))
	if a := f.autoState(f.jordan, accounts.AutoBill, r); !a.On || !a.Offered {
		t.Fatalf("after turning on, auto-confirm = %+v", a)
	}

	f.moveTo("2027-02-15")
	tx := f.tx(f.everyday, "2027-02-01", -150000, "MORTGAGE PMT")
	f.suggestRun(f.jordan)
	l := f.links(f.jordan, f.billFor(r, "2027-02-01"))
	if len(l) != 1 || !l[0].Automatic || *l[0].TransactionID != tx {
		t.Fatalf("February links = %+v, want one automatic link", l)
	}
	if got := f.suggestions(f.jordan); len(got) != 0 {
		t.Fatalf("suggestions after the automatic link = %+v", got)
	}
}

func TestRejectResetsStreak(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan := f.mortgageLoan()
	first := f.tx(f.everyday, "2026-11-01", -180000, "MORTGAGE PMT")
	f.suggestRun(f.jordan)
	s := f.only(f.jordan, first)
	if s.TargetKind != accounts.TargetPayment || s.TargetID != loan || s.TargetName != "Mortgage" {
		t.Fatalf("suggestion = %+v", s)
	}
	f.check(f.svc.Accept(f.ctx, f.jordan, s.ID))
	if n := f.count(`payment_links where transaction_id = $1 and target_account_id = $2 and not automatic`, first, loan); n != 1 {
		t.Fatal("the payment was not linked")
	}
	if a := f.autoState(f.jordan, accounts.AutoAccount, loan); a.Streak != 1 {
		t.Fatalf("after accepting, auto-confirm = %+v", a)
	}

	f.moveTo("2026-12-03")
	second := f.tx(f.everyday, "2026-12-01", -180000, "MORTGAGE PMT")
	f.suggestRun(f.jordan)
	s = f.only(f.jordan, second)
	f.check(f.svc.Reject(f.ctx, f.jordan, s.ID))
	if a := f.autoState(f.jordan, accounts.AutoAccount, loan); a.Streak != 0 || a.On {
		t.Fatalf("after rejecting, auto-confirm = %+v", a)
	}
	// A rejected suggestion never comes back.
	f.suggestRun(f.jordan)
	if got := f.suggestions(f.jordan); len(got) != 0 {
		t.Fatalf("after rejecting and running again: %+v", got)
	}
	if err := f.svc.Reject(f.ctx, f.jordan, s.ID); !isNotFound(err) {
		t.Fatalf("rejecting twice: %v", err)
	}

	// Rejecting with the switch on keeps it on; turning it off keeps the
	// streak.
	f.exec(`update auto_confirm set streak = 3, "on" = true where person_id = $1`, int64(f.jordan))
	f.check(f.svc.SetAutoConfirm(f.ctx, f.jordan, accounts.AutoAccount, loan, false))
	if a := f.autoState(f.jordan, accounts.AutoAccount, loan); a.Streak != 3 || a.On || !a.Offered {
		t.Fatalf("after turning off, auto-confirm = %+v", a)
	}
	f.check(f.svc.SetAutoConfirm(f.ctx, f.jordan, accounts.AutoAccount, loan, true))
	third := f.tx(f.everyday, "2026-12-02", -100, "COFFEE")
	f.exec(`insert into suggestions (transaction_id, person_id, target_kind, target_id, score) values ($1, $2, 'payment', $3, 60)`,
		third, int64(f.jordan), loan)
	f.check(f.svc.Reject(f.ctx, f.jordan, f.only(f.jordan, third).ID))
	if a := f.autoState(f.jordan, accounts.AutoAccount, loan); a.Streak != 0 || !a.On {
		t.Fatalf("after rejecting with the switch on, auto-confirm = %+v", a)
	}
}

func TestAutoConfirmOnlyLinksActorsAccounts(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan := f.mortgageLoan()
	f.share(loan, f.casey, accounts.RightsEdit)
	f.share(f.everyday, f.casey, accounts.RightsView)
	f.trust(f.casey, accounts.AutoAccount, loan)

	jordans := f.tx(f.everyday, "2026-11-01", -180000, "MORTGAGE PMT")
	f.suggestRun(f.jordan)
	if n := f.count(`payment_links`); n != 0 {
		t.Fatalf("Casey's switch linked %d of Jordan's transactions", n)
	}
	if s := f.only(f.jordan, jordans); s.TargetID != loan {
		t.Fatalf("Jordan's suggestion = %+v", s)
	}
	if got := f.suggestions(f.casey); len(got) != 0 {
		t.Fatalf("Casey sees %+v", got)
	}

	// Casey's own checking: her switch links her own payment.
	caseys := f.syncedAccount(f.casey, accounts.KindChecking, "Casey Checking")
	caseyTx := f.tx(caseys, "2026-11-01", -180000, "MORTGAGE PMT")
	f.suggestRun(f.casey)
	if n := f.count(`payment_links where transaction_id = $1 and target_account_id = $2 and automatic and linked_by = $3`,
		caseyTx, loan, int64(f.casey)); n != 1 {
		t.Fatal("Casey's own payment was not linked automatically")
	}
	if n := f.count(`payment_links where transaction_id = $1`, jordans); n != 0 {
		t.Fatal("Jordan's payment was linked")
	}
	// Auto-confirm on an account needs edit rights on it.
	if err := f.svc.SetAutoConfirm(f.ctx, f.riley, accounts.AutoAccount, loan, true); !isNotFound(err) {
		t.Fatalf("Riley with no rights: %v", err)
	}
	f.share(loan, f.riley, accounts.RightsView)
	if err := f.svc.SetAutoConfirm(f.ctx, f.riley, accounts.AutoAccount, loan, true); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("Riley with view rights: %v", err)
	}
	if err := f.svc.SetAutoConfirm(f.ctx, f.jordan, accounts.AutoAccount, f.everyday, true); !isValidation(err) {
		t.Fatalf("auto-confirm on a checking account: %v", err)
	}
	if err := f.svc.SetAutoConfirm(f.ctx, f.jordan, "transfer", loan, true); !isValidation(err) {
		t.Fatalf("auto-confirm on a transfer: %v", err)
	}
}

func TestAutoLinksMarkedAutomaticAndUndoable(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	r := f.mortgage()
	f.trust(f.jordan, accounts.AutoBill, r)
	tx := f.tx(f.everyday, "2026-11-01", -150000, "MORTGAGE PMT")
	f.suggestRun(f.jordan)
	bill := f.billFor(r, "2026-11-01")
	l := f.links(f.jordan, bill)
	if len(l) != 1 || !l[0].Automatic {
		t.Fatalf("links = %+v, want one automatic link", l)
	}
	h, err := f.svc.History(f.ctx, f.jordan, f.everyday)
	f.check(err)
	last := h[len(h)-1]
	var rec struct {
		Kind      string `json:"kind"`
		Automatic bool   `json:"automatic"`
	}
	f.check(json.Unmarshal(last.After, &rec))
	if last.Action != accounts.ActionLink || rec.Kind != "bill" || !rec.Automatic || last.ActorID == nil || *last.ActorID != f.jordan {
		t.Fatalf("history = %+v (%s)", last, last.After)
	}

	// Anyone with edit rights may undo it; the transaction goes back to the
	// suggestions, and is never linked automatically again.
	f.share(f.everyday, f.casey, accounts.RightsEdit)
	f.check(f.svc.Unlink(f.ctx, f.casey, tx))
	if n := f.count(`bill_links`); n != 0 {
		t.Fatalf("%d links after undo", n)
	}
	if s := f.only(f.jordan, tx); !f.suggests(s, bill) {
		t.Fatalf("after undo, Jordan's suggestion = %+v", s)
	}
	if s := f.only(f.casey, tx); !f.suggests(s, bill) {
		t.Fatalf("after undo, Casey's suggestion = %+v", s)
	}
	f.suggestRun(f.jordan)
	if n := f.count(`bill_links`); n != 0 {
		t.Fatal("linked automatically again after an undo")
	}
	f.only(f.jordan, tx)
}

// TestUnlinkedStaysUnlinked: a link a person made and removed goes back
// to the suggestions like an automatic one, and auto-confirm leaves it alone.
func TestUnlinkedStaysUnlinked(t *testing.T) {
	t.Parallel()
	t.Run("payment", func(t *testing.T) {
		f := newLinkFixture(t)
		card := f.visa()
		f.balance(card, "2026-10-15", -50000)
		f.trust(f.jordan, accounts.AutoAccount, card)
		tx := f.tx(f.everyday, "2026-11-14", -50000, "ONLINE PAYMENT")
		f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, card, nil))
		f.check(f.svc.Unlink(f.ctx, f.jordan, tx))
		if n := f.count(`suggestions where transaction_id = $1`, tx); n != 1 {
			t.Errorf("%d suggestions right after Unlink, want 1", n)
		}
		f.suggestRun(f.jordan)
		if n := f.count(`payment_links`); n != 0 {
			t.Fatal("auto-confirm linked an unlinked payment again")
		}
		if s := f.only(f.jordan, tx); s.TargetKind != accounts.TargetPayment || s.TargetID != card {
			t.Fatalf("suggestion after Unlink = %+v", s)
		}
		// Another payment that fits still links by itself.
		f.check(f.svc.Reject(f.ctx, f.jordan, f.only(f.jordan, tx).ID))
		next := f.tx(f.everyday, "2026-11-15", -50000, "ONLINE PAYMENT")
		f.suggestRun(f.jordan)
		if n := f.count(`payment_links where transaction_id = $1 and automatic`, next); n != 1 {
			t.Fatal("auto-confirm stopped for other payments")
		}
	})
	t.Run("bill", func(t *testing.T) {
		f := newLinkFixture(t)
		r := f.mortgage()
		f.trust(f.jordan, accounts.AutoBill, r)
		bill := f.billFor(r, "2026-11-01")
		tx := f.tx(f.everyday, "2026-11-01", -150000, "MORTGAGE PMT")
		f.check(f.linkEntry(f.jordan, tx, bill))
		f.check(f.svc.Unlink(f.ctx, f.jordan, tx))
		if n := f.count(`suggestions where transaction_id = $1`, tx); n != 1 {
			t.Errorf("%d suggestions right after Unlink, want 1", n)
		}
		f.suggestRun(f.jordan)
		if n := f.count(`bill_links`); n != 0 {
			t.Fatal("auto-confirm linked an unlinked bill again")
		}
		if s := f.only(f.jordan, tx); !f.suggests(s, bill) {
			t.Fatalf("suggestion after Unlink = %+v", s)
		}
	})
}

func TestTwoCandidatesNeverAuto(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	r := f.mortgage()
	f.trust(f.jordan, accounts.AutoBill, r)
	own := *f.expected(f.everyday, "2026-11-01", -150000, "Mortgage", accounts.RepeatNone).BillID
	tx := f.tx(f.everyday, "2026-11-01", -150000, "MORTGAGE PMT")
	f.suggestRun(f.jordan)
	if n := f.count(`bill_links`); n != 0 {
		t.Fatal("linked automatically with two candidates")
	}
	got := f.suggestions(f.jordan)
	if len(got) != 2 || got[0].TransactionID != tx || got[1].TransactionID != tx {
		t.Fatalf("suggestions = %+v, want two for the transaction", got)
	}
	private := f.dueID(own, "2026-11-01")
	if (got[0].TargetID == private) == (got[1].TargetID == private) || got[0].TargetKind != accounts.TargetBill || got[1].TargetKind != accounts.TargetBill {
		t.Fatalf("suggestions = %+v, want the split and the private due date", got)
	}
}

func TestAutoNeedsAmountInRange(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	r := f.mortgage()
	first := f.tx(f.everyday, "2026-11-01", -150000, "HOME SERVICER")
	f.check(f.linkEntry(f.jordan, first, f.billFor(r, "2026-11-01")))
	f.trust(f.jordan, accounts.AutoBill, r)
	f.moveTo("2026-12-15")
	// Same day and a past description, but the amount is far off: 60 points,
	// worth suggesting, never linked by itself.
	tx := f.tx(f.everyday, "2026-12-01", -99900, "HOME SERVICER")
	f.suggestRun(f.jordan)
	if n := f.count(`bill_links where transaction_id = $1`, tx); n != 0 {
		t.Fatal("an amount out of range was linked automatically")
	}
	if s := f.only(f.jordan, tx); s.Score != 60 || !f.suggests(s, f.billFor(r, "2026-12-01")) {
		t.Fatalf("suggestion = %+v", s)
	}
}

// A manually added transaction keeps the suggestion; a synced one links on its
// own (match_test.go).
func TestAcceptPaysAPrivateDue(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	box := f.manual(f.jordan, "Cash Box").ID
	bill := *f.expected(box, "2026-11-03", -5000, "Gym membership", accounts.RepeatNone).BillID
	entry, err := f.svc.AddEntry(f.ctx, f.jordan, box, accounts.EntryInput{PostedOn: day("2026-11-05"), Amount: -5200, Description: "GYM CLUB"})
	f.check(err)
	tx := entry.ID
	s := f.only(f.jordan, tx)
	if s.TargetKind != accounts.TargetBill || s.TargetID != f.dueID(bill, "2026-11-03") || s.TargetName != "Gym membership" || s.Score != 80 {
		t.Fatalf("suggestion = %+v", s)
	}
	f.check(f.svc.Accept(f.ctx, f.jordan, s.ID))
	f.wantDues(f.jordan, bill, "2026-11-03 5000/5200 paid")
	if n := f.count(`transactions where id = $1`, tx); n != 1 {
		t.Fatal("the manually added transaction went")
	}
	if n := f.count(`payment_links`) + f.count(`transfer_pairs`) + f.count(`suggestions`) + f.count(`auto_confirm`); n != 0 {
		t.Fatalf("%d links, suggestions or streaks after paying a private bill", n)
	}
	h, err := f.svc.History(f.ctx, f.jordan, box)
	f.check(err)
	if last := h[len(h)-1]; last.Action != accounts.ActionLink || last.After == nil {
		t.Fatalf("history = %+v", last)
	}
}

func TestNoSuggestionForPending(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.mortgage()
	f.exec(`insert into transactions (account_id, simplefin_id, posted_on, amount_cents, description, pending, source)
		values ($1, 'p1', '2026-11-01', -150000, 'MORTGAGE PMT', true, 'synced')`, f.everyday)
	f.expected(f.everyday, "2026-11-01", -150000, "MORTGAGE PMT", accounts.RepeatNone)
	f.suggestRun(f.jordan)
	if n := f.count(`suggestions`); n != 0 {
		t.Fatalf("%d suggestions for a pending transaction", n)
	}
}

func TestOldTransactionsNotSuggested(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.mortgage()
	// Backfilled history long before today.
	f.tx(f.everyday, "2026-06-01", -150000, "MORTGAGE PMT")
	f.suggestRun(f.jordan)
	if n := f.count(`suggestions`); n != 0 {
		t.Fatalf("%d suggestions for old history", n)
	}
}

func TestTransferSuggestion(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Rainy Day")
	out := f.tx(f.everyday, "2026-11-03", -20000, "TRANSFER TO RAINY DAY")
	in := f.tx(savings, "2026-11-04", 20000, "TRANSFER FROM EVERYDAY")
	f.suggestRun(f.jordan)
	s := f.only(f.jordan, out)
	if s.TargetKind != accounts.TargetTransfer || s.TargetID != in || s.TargetName != "Rainy Day" {
		t.Fatalf("suggestion = %+v", s)
	}
	if got := f.suggestions(f.jordan); len(got) != 1 {
		t.Fatalf("suggestions = %+v, want none for the money in", got)
	}
	f.check(f.svc.Accept(f.ctx, f.jordan, s.ID))
	if n := f.count(`transfer_pairs where out_transaction_id = $1 and in_transaction_id = $2 and not automatic`, out, in); n != 1 {
		t.Fatal("not paired")
	}
	if n := f.count(`auto_confirm`); n != 0 {
		t.Fatal("a transfer counted toward a streak")
	}
}

// TestSuggestInOneCurrency: the same number in two currencies is not the same money, so a
// payment or a transfer is suggested, and links by itself, only in one currency. By hand
// it links in any.
func TestSuggestInOneCurrency(t *testing.T) {
	t.Parallel()
	for _, from := range []string{"USD", "EUR"} {
		to := map[string]string{"USD": "EUR", "EUR": "USD"}[from]
		for _, kind := range []string{accounts.TargetPayment, accounts.TargetTransfer} {
			t.Run(kind+" from "+from, func(t *testing.T) {
				f := newLinkFixture(t)
				var other, out, arrived int64
				if kind == accounts.TargetPayment {
					other = f.mortgageLoan()
					out = f.tx(f.everyday, "2026-11-01", -180000, "MORTGAGE PMT")
				} else {
					other = f.syncedAccount(f.jordan, accounts.KindSavings, "Rainy Day")
					out = f.tx(f.everyday, "2026-11-03", -20000, "TRANSFER TO RAINY DAY")
					arrived = f.tx(other, "2026-11-04", 20000, "TRANSFER FROM EVERYDAY")
				}
				in := func(account int64, currency string) {
					f.exec(`update accounts set currency = $2 where id = $1`, account, currency)
				}
				in(f.everyday, from)
				in(other, to)
				f.exec(`insert into auto_confirm (person_id, target_kind, target_id, streak, "on") values ($1, 'account', $2, 3, true)`, int64(f.jordan), other)
				f.suggestRun(f.jordan)
				if n := f.count(`suggestions`) + f.count(`payment_links`) + f.count(`transfer_pairs`); n != 0 {
					t.Fatalf("%d suggestions and links between two currencies", n)
				}

				in(other, from)
				f.exec(`delete from auto_confirm`)
				f.suggestRun(f.jordan)
				stored := f.only(f.jordan, out)
				if stored.TargetKind != kind || stored.Currency != from {
					t.Fatalf("in one currency: %+v", stored)
				}
				// One that was stored does not show once a bank says another currency, and
				// someone who read it before cannot accept it.
				in(other, to)
				if got := f.suggestions(f.jordan); len(got) != 0 {
					t.Errorf("after the bank's change: %+v", got)
				}
				var conflict *accounts.ConflictError
				if err := f.svc.Accept(f.ctx, f.jordan, stored.ID); !errors.As(err, &conflict) {
					t.Errorf("accepted between two currencies: %v", err)
				}
				if n := f.count(`payment_links`) + f.count(`transfer_pairs`) + f.count(`auto_confirm`); n != 0 {
					t.Errorf("%d links and streaks after the refusal", n)
				}
				if kind == accounts.TargetPayment {
					f.check(f.svc.LinkPayment(f.ctx, f.jordan, out, other, ptr[money.Cents](190000)))
				} else {
					f.check(f.svc.LinkTransfer(f.ctx, f.jordan, out, arrived))
				}
			})
		}
	}
}

func TestCardPaymentSuggestsPaymentOnly(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan := f.mortgageLoan()
	out := f.tx(f.everyday, "2026-11-01", -180000, "MORTGAGE PMT")
	in := f.tx(loan, "2026-11-02", 180000, "PAYMENT RECEIVED")
	f.suggestRun(f.jordan)
	s := f.only(f.jordan, out)
	if s.TargetKind != accounts.TargetPayment || s.TargetID != loan {
		t.Fatalf("suggestion = %+v", s)
	}
	f.check(f.svc.Accept(f.ctx, f.jordan, s.ID))
	if n := f.count(`transfer_pairs where out_transaction_id = $1 and in_transaction_id = $2`, out, in); n != 1 {
		t.Fatal("accepting the payment did not pair the transfer")
	}
}

func TestRemovedAccountDropsSuggestions(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan := f.mortgageLoan()
	savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Rainy Day")
	f.tx(f.everyday, "2026-11-01", -180000, "MORTGAGE PMT")
	f.tx(f.everyday, "2026-11-03", -20000, "TRANSFER TO RAINY DAY")
	f.tx(savings, "2026-11-04", 20000, "TRANSFER FROM EVERYDAY")
	f.suggestRun(f.jordan)
	if n := f.count(`suggestions where target_kind in ('payment', 'transfer')`); n < 2 {
		t.Fatalf("%d suggestions, want payments and a transfer", n)
	}
	f.check(f.svc.RemoveAccount(f.ctx, f.jordan, loan))
	f.check(f.svc.RemoveAccount(f.ctx, f.jordan, savings))
	if n := f.count(`suggestions`); n != 0 {
		t.Fatalf("%d suggestions to removed accounts", n)
	}
}

func TestPaymentNeedsAmountOrName(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	card := f.card(f.jordan, "Sapphire", 1)
	f.exec(`update accounts set created_at = '2026-10-01T00:00:00Z' where id = $1`, card)
	f.balance(card, "2026-10-01", -50000)
	f.balance(card, "2026-11-01", -100000)
	// A different amount, two days before the due date: range and date alone.
	plain := f.tx(f.everyday, "2026-11-29", -1234, "GROCERY OUTLET")
	named := f.tx(f.everyday, "2026-11-29", -1234, "SAPPHIRE AUTOPAY")
	f.suggestRun(f.jordan)
	if n := f.count(`suggestions where transaction_id = $1 and target_kind = 'payment'`, plain); n != 0 {
		t.Fatal("a payment was suggested from the amount range and date alone")
	}
	if s := f.only(f.jordan, named); s.TargetKind != accounts.TargetPayment || s.TargetID != card {
		t.Fatalf("suggestion for the row naming the card = %+v", s)
	}
}

func TestManualEntryGetsSuggestions(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	m := f.manual(f.jordan, "Cash Box")
	bill := *f.expected(m.ID, "2026-11-10", -3000, "Piano lesson", accounts.RepeatNone).BillID
	entry, err := f.svc.AddEntry(f.ctx, f.jordan, m.ID, accounts.EntryInput{PostedOn: day("2026-11-10"), Amount: -3000, Description: "Piano lesson"})
	f.check(err)
	if s := f.only(f.jordan, entry.ID); s.TargetKind != accounts.TargetBill || s.TargetID != f.dueID(bill, "2026-11-10") {
		t.Fatalf("suggestion = %+v", s)
	}
}

func TestSuggestionFailureNeverFailsSync(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start.Add(15*time.Hour))
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	f.bank.AddTransaction("a1", simplefin.Transaction{ID: "w1", Posted: start.Add(10 * time.Hour), Amount: -4500, Description: "CITY WATER"})
	conn := f.connect(jordan)
	// Each test has its own database: break suggestions in it.
	f.exec(`alter table suggestions rename to suggestions_gone`)
	r := f.syncNow(jordan, conn.ID)
	if r.Added != 1 {
		t.Fatalf("sync result = %+v", r)
	}
	if n := f.scalar(`select count(*) from transactions`); n != 1 {
		t.Fatalf("%d transactions stored", n)
	}
	if !strings.Contains(f.log.String(), "link suggestions failed") {
		t.Fatalf("log = %s", f.log.String())
	}
}

// Money in keeps the suggestion; money out links on its own
// (TestSyncMatchesOnItsOwn).
func TestSyncMakesSuggestions(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start.Add(15*time.Hour))
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	conn := f.connect(jordan)
	f.syncNow(jordan, conn.ID)
	acct := f.scalar(`select id from accounts where simplefin_id = 'a1'`)
	exp, err := f.svc.AddExpected(f.ctx, jordan, acct, accounts.EntryInput{PostedOn: day("2026-11-14"), Amount: 4500, Description: "Water"})
	f.check(err)

	f.bank.AddTransaction("a1", simplefin.Transaction{ID: "w1", Posted: start.Add(10 * time.Hour), Amount: 4500, Description: "CITY WATER"})
	f.clk.add(15 * time.Minute)
	f.syncNow(jordan, conn.ID)
	got, err := f.svc.Suggestions(f.ctx, jordan)
	f.check(err)
	if len(got) != 1 || got[0].TargetKind != accounts.TargetExpected || got[0].TargetID != exp.ID || got[0].Score != 90 {
		t.Fatalf("suggestions after sync = %+v", got)
	}
}

func TestLowPaymentKeepsTransfer(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan := f.mortgageLoan()
	// The exact amount due, but 10 days before the due date and a generic
	// description: the payment scores 50, below the threshold.
	out := f.tx(f.everyday, "2026-11-21", -180000, "ACH DEBIT")
	in := f.tx(loan, "2026-11-22", 180000, "PAYMENT RECEIVED")
	f.suggestRun(f.jordan)
	s := f.only(f.jordan, out)
	if s.TargetKind != accounts.TargetTransfer || s.TargetID != in {
		t.Fatalf("suggestion = %+v, want the transfer", s)
	}
}

func TestStaleSuggestionsGo(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill := *f.expected(f.everyday, "2026-11-03", -5000, "Gym membership", accounts.RepeatNone).BillID
	tx := f.tx(f.everyday, "2026-11-05", -5200, "GYM CLUB")
	// A second charge that fits keeps the first from linking on its own.
	f.tx(f.everyday, "2026-11-02", -5000, "GYM CLUB")
	// Three stale rows that score higher than any real candidate.
	for i := range 3 {
		f.exec(`insert into suggestions (transaction_id, person_id, target_kind, target_id, score) values ($1, $2, 'payment', $3, 99)`,
			tx, int64(f.jordan), 900000+i)
	}
	// A rejected row stays rejected.
	f.exec(`insert into suggestions (transaction_id, person_id, target_kind, target_id, score, state) values ($1, $2, 'payment', 999999, 99, 'rejected')`,
		tx, int64(f.jordan))
	f.suggestRun(f.jordan)
	if n := f.count(`suggestions where transaction_id = $1 and state = 'open' and target_kind = 'payment'`, tx); n != 0 {
		t.Fatalf("%d stale open suggestions left", n)
	}
	if n := f.count(`suggestions where state = 'rejected'`); n != 1 {
		t.Fatal("the rejected row went")
	}
	if s := f.only(f.jordan, tx); s.TargetKind != accounts.TargetBill || s.TargetID != f.dueID(bill, "2026-11-03") {
		t.Fatalf("suggestion = %+v", s)
	}
	// The bill goes: its suggestion goes at the next run.
	f.check(f.svc.DeleteBill(f.ctx, f.jordan, bill))
	f.suggestRun(f.jordan)
	if n := f.count(`suggestions where transaction_id = $1 and state = 'open'`, tx); n != 0 {
		t.Fatalf("%d open suggestions for a gone target", n)
	}
}

func TestPrivateDueNeedsNearDate(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.expected(f.everyday, "2026-10-06", -5000, "Gym membership", accounts.RepeatNone)
	f.tx(f.everyday, "2026-11-05", -5000, "GYM CLUB")
	f.suggestRun(f.jordan)
	if n := f.count(`suggestions`); n != 0 {
		t.Fatalf("%d suggestions for a due date 30 days away", n)
	}
}

// TestAutoPaymentNeedsAmountOrPastDescription: auto-confirm links a payment
// only on the exact amount due or a description linked to it before. A word
// shared with the account's name suggests it at most.
func TestAutoPaymentNeedsAmountOrPastDescription(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	card := f.card(f.jordan, "Platinum Card", 20)
	f.exec(`update accounts set created_at = '2026-10-01T00:00:00Z' where id = $1`, card)
	f.balance(card, "2026-10-15", -50000)
	first := f.tx(f.everyday, "2026-11-01", -1000, "PLATINUM AUTOPAY")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, first, card, nil))
	f.trust(f.jordan, accounts.AutoAccount, card)

	grocer := f.tx(f.everyday, "2026-11-13", -4500, "DEBIT CARD PURCHASE GROCER")
	autopay := f.tx(f.everyday, "2026-11-14", -4500, "PLATINUM AUTOPAY")
	f.suggestRun(f.jordan)
	if n := f.count(`payment_links where transaction_id = $1`, grocer); n != 0 {
		t.Fatal("a name word alone linked a payment automatically")
	}
	if s := f.only(f.jordan, grocer); s.TargetKind != accounts.TargetPayment || s.TargetID != card {
		t.Fatalf("suggestion for the name word = %+v", s)
	}
	if n := f.count(`payment_links where transaction_id = $1 and target_account_id = $2 and automatic`, autopay, card); n != 1 {
		t.Fatal("a past description did not link automatically")
	}
}

// TestAutoLinkRefreshesEveryonesAmountsDue: after an automatic link, a later
// transaction in the same run sees the amounts due it covered, for everyone.
func TestAutoLinkRefreshesEveryonesAmountsDue(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	card := f.visa()
	f.balance(card, "2026-10-15", -50000)
	f.share(card, f.casey, accounts.RightsEdit)
	f.share(f.everyday, f.casey, accounts.RightsEdit)
	f.trust(f.jordan, accounts.AutoAccount, card)

	pay := f.tx(f.everyday, "2026-11-14", -50000, "ONLINE PAYMENT")
	again := f.tx(f.everyday, "2026-11-15", -50000, "ONLINE PAYMENT")
	f.suggestRun(f.jordan)
	if n := f.count(`payment_links where transaction_id = $1 and automatic`, pay); n != 1 {
		t.Fatal("the exact amount due was not linked automatically")
	}
	if n := f.count(`suggestions where transaction_id = $1 and target_kind = 'payment'`, again); n != 0 {
		t.Fatalf("%d payment suggestions for an amount due already covered", n)
	}
}

// dateText is a suggestion date as YYYY-MM-DD, or "none".
func dateText(d *time.Time) string {
	if d == nil {
		return "none"
	}
	return d.Format(time.DateOnly)
}

func centsOf(c *money.Cents) money.Cents {
	if c == nil {
		return -1
	}
	return *c
}

func TestSuggestionDescribesBill(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.mortgage()
	tx := f.tx(f.everyday, "2026-11-02", -150000, "MORTGAGE PMT")
	f.share(f.everyday, f.casey, accounts.RightsEdit)
	f.suggestRun(f.jordan)

	// The bill's date and total, its group, and each person's own share:
	// Electric splits 60% to Jordan and 40% to Casey.
	for _, c := range []struct {
		who   money.PersonID
		share money.Cents
	}{{f.jordan, 90000}, {f.casey, 60000}} {
		s := f.only(c.who, tx)
		if dateText(s.TargetOn) != "2026-11-01" || centsOf(s.TargetAmount) != 150000 || centsOf(s.Share) != c.share ||
			s.GroupName == nil || *s.GroupName != "House" {
			t.Fatalf("person %d: on %s, amount %d, share %d, group %v", c.who, dateText(s.TargetOn),
				centsOf(s.TargetAmount), centsOf(s.Share), s.GroupName)
		}
	}
}

func TestSuggestionDescribesPayment(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	card := f.card(f.jordan, "Sapphire", 1)
	f.exec(`update accounts set created_at = '2026-10-01T00:00:00Z' where id = $1`, card)
	f.balance(card, "2026-10-01", -50000)
	f.balance(card, "2026-11-01", -100000)
	named := f.tx(f.everyday, "2026-11-29", -1234, "SAPPHIRE AUTOPAY")
	f.suggestRun(f.jordan)

	// The open amount due nearest the transaction's date, the one the match
	// compared with; no group or share.
	s := f.only(f.jordan, named)
	due, err := f.svc.DueFor(f.ctx, f.jordan, card)
	f.check(err)
	var want *accounts.Due
	for i := range due {
		d := &due[i]
		if !d.Covered && !d.Handled && d.Amount > 0 && dateText(&d.DueOn) == "2026-12-01" {
			want = d
		}
	}
	if want == nil {
		t.Fatalf("no open amount due on 2026-12-01: %+v", due)
	}
	if dateText(s.TargetOn) != "2026-12-01" || centsOf(s.TargetAmount) != want.Amount || s.Share != nil || s.GroupName != nil {
		t.Fatalf("payment suggestion: on %s, amount %d, share %v, group %v (want amount %d)", dateText(s.TargetOn),
			centsOf(s.TargetAmount), s.Share, s.GroupName, want.Amount)
	}
}

func TestSuggestionDescribesTransferAndExpected(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Rainy Day")
	out := f.tx(f.everyday, "2026-11-03", -20000, "TRANSFER TO RAINY DAY")
	f.tx(savings, "2026-11-04", 20000, "TRANSFER FROM EVERYDAY")
	f.suggestRun(f.jordan)
	s := f.only(f.jordan, out)
	if dateText(s.TargetOn) != "2026-11-04" || centsOf(s.TargetAmount) != 20000 || s.Share != nil || s.GroupName != nil {
		t.Fatalf("transfer: on %s, amount %d", dateText(s.TargetOn), centsOf(s.TargetAmount))
	}

	box := f.manual(f.jordan, "Cash Box").ID
	f.expected(box, "2026-11-03", -5000, "Gym membership", accounts.RepeatNone)
	entry, err := f.svc.AddEntry(f.ctx, f.jordan, box, accounts.EntryInput{PostedOn: day("2026-11-05"), Amount: -5200, Description: "GYM CLUB"})
	f.check(err)
	e := f.only(f.jordan, entry.ID)
	if dateText(e.TargetOn) != "2026-11-03" || centsOf(e.TargetAmount) != 5000 || e.Share != nil || e.GroupName != nil {
		t.Fatalf("expected: on %s, amount %d", dateText(e.TargetOn), centsOf(e.TargetAmount))
	}
}

// TestSuggestionBillTotalIsActualFirst: a suggestion made before a person typed the
// amount paid shows that total and its share. After an unlink it shows the expected one.
func TestSuggestionBillTotalIsActualFirst(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	r := f.mortgage()
	tx := f.tx(f.everyday, "2026-11-01", -150000, "MORTGAGE PMT")
	f.suggestRun(f.jordan)
	want := func(when string, total, share money.Cents) {
		t.Helper()
		if s := f.only(f.jordan, tx); centsOf(s.TargetAmount) != total || centsOf(s.Share) != share {
			t.Fatalf("%s: total %d, share %d, want %d and %d", when, centsOf(s.TargetAmount), centsOf(s.Share), total, share)
		}
	}
	want("open", 150000, 90000)
	f.must(f.changeDue(f.jordan, r, "2026-11-01", accounts.DueInput{Actual: cents(140000)}))
	want("typed", 140000, 84000)
	f.linkDue(f.jordan, tx, r, "2026-11-01")
	f.check(f.svc.Unlink(f.ctx, f.jordan, tx))
	want("unlinked", 150000, 90000)
}

func TestSuggestionBillWithoutShare(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	r := f.mortgage()
	tx := f.tx(f.everyday, "2026-11-01", -150000, "MORTGAGE PMT")
	f.suggestRun(f.jordan)
	// Portions that no longer add up to 100% cannot be split.
	f.exec(`update split_entry_portions set bp = 1000 where entry_id = $1`, f.billFor(r, "2026-11-01"))
	s := f.only(f.jordan, tx)
	if s.Share != nil || centsOf(s.TargetAmount) != 150000 || s.GroupName == nil {
		t.Fatalf("share %v, total %d, group %v", s.Share, centsOf(s.TargetAmount), s.GroupName)
	}
}

func TestSuggestionPaymentWithNoOpenDue(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	card := f.syncedAccount(f.jordan, accounts.KindCard, "Plain card")
	tx := f.tx(f.everyday, "2026-11-10", -5000, "PLAIN CARD PAYMENT")
	f.exec(`insert into suggestions (transaction_id, person_id, target_kind, target_id, score) values ($1, $2, 'payment', $3, 70)
		on conflict do nothing`, tx, int64(f.jordan), card)
	s := f.only(f.jordan, tx)
	if s.TargetKind != accounts.TargetPayment || s.TargetOn != nil || s.TargetAmount != nil || s.Paid != nil {
		t.Fatalf("payment with no amount due: on %s, amount %d, paid %v", dateText(s.TargetOn), centsOf(s.TargetAmount), s.Paid)
	}
}

func TestSuggestionPaymentPartlyPaid(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	card := f.card(f.jordan, "Sapphire", 1)
	f.exec(`update accounts set created_at = '2026-10-01T00:00:00Z' where id = $1`, card)
	f.balance(card, "2026-10-01", -50000)
	f.balance(card, "2026-11-01", -100000)
	// One payment covers November and $10 of December.
	first := f.tx(f.everyday, "2026-11-20", -51000, "SAPPHIRE PART")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, first, card, nil))
	named := f.tx(f.everyday, "2026-11-29", -1234, "SAPPHIRE AUTOPAY")
	f.suggestRun(f.jordan)

	due, err := f.svc.DueFor(f.ctx, f.jordan, card)
	f.check(err)
	var want *accounts.Due
	for i := range due {
		if dateText(&due[i].DueOn) == "2026-12-01" {
			want = &due[i]
		}
	}
	if want == nil || want.Paid != 1000 || want.Covered {
		t.Fatalf("the December amount due is not partly paid: %+v", want)
	}
	s := f.only(f.jordan, named)
	if dateText(s.TargetOn) != "2026-12-01" || centsOf(s.TargetAmount) != want.Amount || centsOf(s.Paid) != 1000 {
		t.Fatalf("on %s, amount %d, paid %d (want amount %d, paid 1000)", dateText(s.TargetOn),
			centsOf(s.TargetAmount), centsOf(s.Paid), want.Amount)
	}
}
