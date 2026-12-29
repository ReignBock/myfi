package accounts_test

import (
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/simplefin"
	"github.com/ReignBock/myfi/internal/splits"
)

// matchOf returns the match on a transaction as who reads the account, nil
// when it has none.
func (f *linkFixture) matchOf(who money.PersonID, acct, txID int64) *accounts.ExpectedMatch {
	f.t.Helper()
	for _, t := range f.transactions(who, acct) {
		if t.ID == txID {
			return t.Match
		}
	}
	f.t.Fatalf("transaction %d not found", txID)
	return nil
}

func (f *linkFixture) history(acct int64) []accounts.HistoryEntry {
	f.t.Helper()
	h, err := f.svc.History(f.ctx, money.PersonID(f.scalar(`select owner_id from accounts where id = $1`, acct)), acct)
	f.check(err)
	return h
}

func isConflict(err error) (string, bool) {
	var c *accounts.ConflictError
	if errors.As(err, &c) {
		return c.Reason, true
	}
	return "", false
}

// carInsurance gives Jordan's Everyday an car insurance bill of
// $1,200.00 every year on August 2 and a synced $1,284.00 charge the day
// after, today 2027-08-05, then runs the after-sync suggestions.
func (f *linkFixture) carInsurance() (bill, tx int64) {
	f.t.Helper()
	f.today("2027-08-05")
	bill = *f.expected(f.everyday, "2027-08-02", -120000, "Car insurance", accounts.RepeatYearly).BillID
	tx = f.tx(f.everyday, "2027-08-03", -128400, "STATE AUTO INS")
	f.suggestRun(f.jordan)
	return bill, tx
}

func TestSyncedChargeMatchesOnItsOwn(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill, tx := f.carInsurance()

	m := f.matchOf(f.jordan, f.everyday, tx)
	if m == nil {
		t.Fatal("the charge has no match")
	}
	if !m.Automatic || m.State != accounts.MatchDifferent || m.Expected != -120000 || m.Actual != -128400 || m.Difference != -8400 ||
		m.Description != "Car insurance" || !m.ExpectedOn.Equal(day("2027-08-02")) || m.Repeat != accounts.RepeatYearly ||
		m.ExpectedID != nil || !m.AmountOffer {
		t.Fatalf("match = %+v", m)
	}
	f.wantDues(f.jordan, bill, "2027-08-02 120000/128400 paid", "2028-08-02 120000 notPaid")
	if n := f.count(`suggestions`); n != 0 {
		t.Fatalf("%d suggestions after an automatic match", n)
	}
	h := f.history(f.everyday)
	last := h[len(h)-1]
	if last.Action != accounts.ActionLink || last.ActorID != nil || rec(t, last.After, "payee") != "Car insurance" || rec(t, last.After, "automatic") != true {
		t.Fatalf("history = %+v (%s), want a link by myFi", last, last.After)
	}
	// The paid due date is no longer in the list.
	for _, tr := range f.transactions(f.jordan, f.everyday) {
		if tr.Source == accounts.SourceExpected && tr.PostedOn.Equal(day("2027-08-02")) {
			t.Fatal("the paid due date is still expected")
		}
	}
}

// Review Focus 1.
func TestTwoChargesFitOneExpectedStaySuggestions(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill := *f.expected(f.everyday, "2026-11-10", -5000, "Gym membership", accounts.RepeatNone).BillID
	a := f.tx(f.everyday, "2026-11-09", -5000, "GYM CLUB")
	b := f.tx(f.everyday, "2026-11-12", -5000, "GYM CLUB")
	f.suggestRun(f.jordan)
	if n := f.count(`bill_links`); n != 0 {
		t.Fatalf("%d links with two charges for one due date", n)
	}
	f.wantOpen(bill, "2026-11-10")
	for _, tx := range []int64{a, b} {
		if s := f.only(f.jordan, tx); s.TargetKind != accounts.TargetBill || s.TargetID != f.dueID(bill, "2026-11-10") {
			t.Fatalf("suggestion for %d = %+v", tx, s)
		}
	}
}

// Review Focus 2.
func TestChargeFittingTwoBillsStaysSuggestion(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	r := f.mortgage()
	own := *f.expected(f.everyday, "2026-11-01", -150000, "Mortgage", accounts.RepeatMonthly).BillID
	tx := f.tx(f.everyday, "2026-11-01", -150000, "MORTGAGE PMT")
	f.suggestRun(f.jordan)
	if n := f.count(`bill_links`); n != 0 {
		t.Fatal("a charge with two candidates linked on its own")
	}
	got := map[int64]bool{}
	for _, s := range f.suggestions(f.jordan) {
		if s.TransactionID == tx {
			got[s.TargetID] = s.GroupID != nil
		}
	}
	split := f.scalar(`select bill_due_id from split_entries where id = $1`, f.billFor(r, "2026-11-01"))
	if want := map[int64]bool{split: true, f.dueID(own, "2026-11-01"): false}; !maps.Equal(got, want) {
		t.Fatalf("suggestions = %v, want the split and the private due date, %v", got, want)
	}
}

func TestMoneyInAndHandEnteredStaySuggestions(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	refund := f.expected(f.everyday, "2026-11-10", 30000, "Refund", accounts.RepeatNone)
	in := f.tx(f.everyday, "2026-11-11", 30000, "REFUND")
	f.suggestRun(f.jordan)
	if n := f.count(`expected_matches`); n != 0 {
		t.Fatal("money in matched on its own")
	}
	if s := f.only(f.jordan, in); s.TargetKind != accounts.TargetExpected || s.TargetID != refund.ID {
		t.Fatalf("suggestion for the refund = %+v", s)
	}

	m := f.manual(f.jordan, "Cash Box")
	lesson := *f.expected(m.ID, "2026-11-10", -5000, "Piano lesson", accounts.RepeatNone).BillID
	entry, err := f.svc.AddEntry(f.ctx, f.jordan, m.ID, accounts.EntryInput{PostedOn: day("2026-11-10"), Amount: -5000, Description: "Piano lesson"})
	f.check(err)
	if n := f.count(`bill_links`); n != 0 {
		t.Fatal("a manually added transaction matched on its own")
	}
	s := f.only(f.jordan, entry.ID)
	if s.TargetKind != accounts.TargetBill || s.TargetID != f.dueID(lesson, "2026-11-10") {
		t.Fatalf("suggestion for the entry = %+v", s)
	}
	f.check(f.svc.Accept(f.ctx, f.jordan, s.ID))
	got := f.matchOf(f.jordan, m.ID, entry.ID)
	if got == nil || got.Automatic || got.State != accounts.MatchPaid || got.Difference != 0 || got.ExpectedID != nil {
		t.Fatalf("match = %+v", got)
	}
	if by := f.scalar(`select linked_by from bill_links where transaction_id = $1`, entry.ID); by != int64(f.jordan) {
		t.Fatalf("linked_by = %d", by)
	}
	f.wantDues(f.jordan, lesson, "2026-11-10 5000/5000 paid")
	h := f.history(m.ID)
	if last := h[len(h)-1]; last.Action != accounts.ActionLink || last.ActorID == nil || *last.ActorID != f.jordan {
		t.Fatalf("history = %+v", last)
	}
	// A linked entry cannot change until the link is removed.
	if _, err := f.svc.UpdateEntry(f.ctx, f.jordan, entry.ID, accounts.EntryInput{PostedOn: day("2026-11-10"), Amount: -4000, Description: "Piano"}); err == nil {
		t.Fatal("changed a linked entry")
	}
}

func TestAddingExpectedMatchesAnEarlierCharge(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	tx := f.tx(f.everyday, "2026-11-12", -4500, "CITY WATER")
	f.suggestRun(f.jordan)
	if n := f.count(`suggestions`); n != 0 {
		t.Fatalf("%d suggestions before the bill", n)
	}
	water := *f.expected(f.everyday, "2026-11-14", -4500, "Water", accounts.RepeatNone).BillID
	m := f.matchOf(f.jordan, f.everyday, tx)
	if m == nil || !m.Automatic || m.State != accounts.MatchPaid || m.Expected != -4500 {
		t.Fatalf("match = %+v", m)
	}
	f.wantDues(f.jordan, water, "2026-11-14 4500/4500 paid")

	// Changing a bill so it fits links too.
	late := f.tx(f.everyday, "2026-11-13", -9900, "CITY GAS")
	in := f.paidFrom(accounts.BillInput{Name: "Gas", Expected: 9900, FirstOn: day("2026-11-30"), Repeat: bills.Monthly}, f.everyday)
	gas := f.addBill(f.jordan, in)
	if f.matchOf(f.jordan, f.everyday, late) != nil {
		t.Fatal("linked to a due date 17 days away")
	}
	in.FirstOn = day("2026-11-15")
	_, err := f.update(f.jordan, gas.ID, in)
	f.check(err)
	if m := f.matchOf(f.jordan, f.everyday, late); m == nil || !m.Automatic || m.Description != "Gas" {
		t.Fatalf("match after the change = %+v", m)
	}
	f.wantOpen(gas.ID, "2026-12-15")

	// So does moving one due date.
	early := f.tx(f.everyday, "2026-11-12", -20000, "PLUMBER")
	plumbing := f.addBill(f.jordan, f.paidFrom(plumber("2026-11-28"), f.everyday))
	on := day("2026-11-16")
	_, err = f.changeDue(f.jordan, plumbing.ID, "2026-11-28", accounts.DueInput{On: &on})
	f.check(err)
	if m := f.matchOf(f.jordan, f.everyday, early); m == nil || !m.Automatic {
		t.Fatalf("match after the move = %+v", m)
	}
}

// Review Focus 3.
func TestUndoAutomaticYearlyMatch(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.share(f.everyday, f.casey, accounts.RightsView)
	bill, tx := f.carInsurance()
	if err := f.svc.Unlink(f.ctx, f.casey, tx); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("undo with view rights: %v", err)
	}
	f.check(f.svc.Unlink(f.ctx, f.jordan, tx))

	if f.matchOf(f.jordan, f.everyday, tx) != nil || f.count(`bill_links`) != 0 {
		t.Fatal("the link is still there")
	}
	f.wantDues(f.jordan, bill, "2027-08-02 120000 overdue", "2028-08-02 120000 notPaid")
	due := f.dueID(bill, "2027-08-02")
	if s := f.only(f.jordan, tx); s.TargetKind != accounts.TargetBill || s.TargetID != due {
		t.Fatalf("suggestion after undo = %+v", s)
	}
	// It never links on its own again.
	f.suggestRun(f.jordan)
	if n := f.count(`bill_links`); n != 0 {
		t.Fatal("the charge linked on its own again")
	}
	h := f.history(f.everyday)
	linked, undone := h[len(h)-2], h[len(h)-1]
	if linked.Action != accounts.ActionLink || linked.ActorID != nil {
		t.Fatalf("link history = %+v", linked)
	}
	if undone.Action != accounts.ActionUnlink || undone.ActorID == nil || *undone.ActorID != f.jordan ||
		rec(t, undone.Before, "kind") != "bill" || rec(t, undone.Before, "transactionId") != float64(tx) || rec(t, undone.Before, "automatic") != true {
		t.Fatalf("undo history = %+v (%s)", undone, undone.Before)
	}
	// Accepting the suggestion links it again, manually.
	f.check(f.svc.Accept(f.ctx, f.jordan, f.only(f.jordan, tx).ID))
	if m := f.matchOf(f.jordan, f.everyday, tx); m == nil || m.Automatic {
		t.Fatalf("match after accepting = %+v", m)
	}
	if by := f.scalar(`select linked_by from bill_links where transaction_id = $1`, tx); by != int64(f.jordan) {
		t.Fatalf("linked_by after accepting = %d", by)
	}
	f.wantOpen(bill, "2028-08-02")
}

func TestUndoOneOffRestoresIt(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill := *f.expected(f.everyday, "2026-11-10", -5000, "Gym membership", accounts.RepeatNone).BillID
	tx := f.tx(f.everyday, "2026-11-11", -5200, "GYM CLUB")
	f.suggestRun(f.jordan)
	if m := f.matchOf(f.jordan, f.everyday, tx); m == nil || m.State != accounts.MatchDifferent || m.Difference != -200 || !m.Undoable {
		t.Fatalf("match = %+v", m)
	}
	f.wantDues(f.jordan, bill, "2026-11-10 5000/5200 paid")
	if err := f.svc.Unlink(f.ctx, f.riley, tx); !isNotFound(err) {
		t.Fatalf("undo with no rights: %v", err)
	}
	f.share(f.everyday, f.casey, accounts.RightsEdit)
	f.check(f.svc.Unlink(f.ctx, f.casey, tx))
	f.wantDues(f.jordan, bill, "2026-11-10 5000 overdue")
	if f.count(`bill_links`) != 0 {
		t.Fatal("the link is still there")
	}
	if s := f.only(f.casey, tx); s.TargetKind != accounts.TargetBill {
		t.Fatalf("suggestion after undo = %+v", s)
	}
	if _, ok := isConflict(f.svc.Unlink(f.ctx, f.jordan, tx)); !ok {
		t.Fatal("undoing twice is not a conflict")
	}
}

// Each due date stands alone: an older payment can be undone before a newer one.
func TestUndoOlderPayment(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill := *f.expected(f.everyday, "2026-10-10", -5000, "Gym membership", accounts.RepeatMonthly).BillID
	october := f.tx(f.everyday, "2026-10-10", -5000, "GYM CLUB")
	november := f.tx(f.everyday, "2026-11-10", -5000, "GYM CLUB")
	f.suggestRun(f.jordan)
	f.wantDues(f.jordan, bill, "2026-10-10 5000/5000 paid", "2026-11-10 5000/5000 paid", "2026-12-10 5000 notPaid")
	for _, tx := range []int64{october, november} {
		if m := f.matchOf(f.jordan, f.everyday, tx); m == nil || !m.Automatic || !m.Undoable {
			t.Fatalf("match of %d = %+v, want undoable", tx, m)
		}
	}
	f.check(f.svc.Unlink(f.ctx, f.jordan, october))
	f.wantDues(f.jordan, bill, "2026-10-10 5000 overdue", "2026-11-10 5000/5000 paid", "2026-12-10 5000 notPaid")
	f.check(f.svc.Unlink(f.ctx, f.jordan, november))
	f.wantOpen(bill, "2026-10-10", "2026-11-10", "2026-12-10")
}

// A bill stopped after a payment offers no new amount, and an undone payment
// leaves its due date to pay.
func TestUndoAfterTheBillStops(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill, tx := f.carInsurance()
	if _, ok := isConflict(f.svc.DeleteBill(f.ctx, f.jordan, bill)); !ok {
		t.Fatal("deleted a bill with a payment")
	}
	f.check(f.svc.StopBill(f.ctx, f.jordan, bill))
	if m := f.matchOf(f.jordan, f.everyday, tx); m == nil || m.State != accounts.MatchDifferent || m.AmountOffer {
		t.Fatalf("match after the stop = %+v", m)
	}
	if _, ok := isConflict(f.updateMatch(f.jordan, tx, accounts.MatchUpdate{Acknowledge: true, Amount: ptr(accounts.AmountChange)})); !ok {
		t.Fatal("changed the amount of a stopped bill")
	}
	f.check(f.svc.Unlink(f.ctx, f.jordan, tx))
	f.wantOpen(bill, "2027-08-02")
}

// A real sync through the fake SimpleFIN Bridge matches a charge on its own.
func TestSyncMatchesOnItsOwn(t *testing.T) {
	t.Parallel()
	f := newSyncFixture(t, time.UTC, start.Add(15*time.Hour))
	f.svc = f.svc.WithSplits(splits.NewService(f.db, time.UTC, f.clk.now))
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	conn := f.connect(jordan)
	f.syncNow(jordan, conn.ID)
	acct := f.scalar(`select id from accounts where simplefin_id = 'a1'`)
	_, err := f.svc.CreateBill(f.ctx, jordan, accounts.BillInput{Name: "Water", Expected: 4500, FirstOn: day("2026-11-14"), Repeat: bills.Monthly, PaidFrom: &acct})
	f.check(err)

	// $45.45 against $45.00 is exactly 1% off: paid as expected.
	f.bank.AddTransaction("a1", simplefin.Transaction{ID: "w1", Posted: start.Add(10 * time.Hour), Amount: -4545, Description: "CITY WATER"})
	f.clk.add(15 * time.Minute)
	f.syncNow(jordan, conn.ID)
	tx := f.scalar(`select id from transactions where simplefin_id = 'w1'`)
	var m *accounts.ExpectedMatch
	list, err := f.svc.Transactions(f.ctx, jordan, acct, nil)
	f.check(err)
	for _, tr := range list {
		if tr.ID == tx {
			m = tr.Match
		}
	}
	if m == nil || !m.Automatic || m.State != accounts.MatchPaid || m.Difference != -45 || m.Description != "Water" {
		t.Fatalf("match after sync = %+v", m)
	}
	if got, err := f.svc.Suggestions(f.ctx, jordan); err != nil || len(got) != 0 {
		t.Fatalf("suggestions after sync = %+v, %v", got, err)
	}
}

func (f *linkFixture) updateMatch(who money.PersonID, txID int64, in accounts.MatchUpdate) error {
	f.t.Helper()
	return f.svc.UpdateMatch(f.ctx, who, txID, in)
}

// Review Focus 4: $121.20 against $120.00 is paid, $121.21 is different,
// and the same below ($118.80 paid, $118.79 different).
func TestMatchStates(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-11-15")
	phone := *f.expected(f.everyday, "2026-11-10", -12000, "Phone", accounts.RepeatMonthly).BillID
	charges := []struct {
		on     string
		amount money.Cents
		state  string
	}{
		{"2026-11-10", -12120, accounts.MatchPaid},
		{"2026-12-10", -12121, accounts.MatchDifferent},
		{"2027-01-10", -11880, accounts.MatchPaid},
		{"2027-02-10", -11879, accounts.MatchDifferent},
	}
	ids := make([]int64, len(charges))
	for i, c := range charges {
		f.moveTo(c.on)
		ids[i] = f.tx(f.everyday, c.on, c.amount, "PHONE CO")
		f.suggestRun(f.jordan)
		m := f.matchOf(f.jordan, f.everyday, ids[i])
		if m == nil || m.State != c.state || m.Description != "Phone" {
			t.Fatalf("match of %s = %+v, want %s", c.on, m, c.state)
		}
	}

	if got := validationField(f.updateMatch(f.jordan, ids[0], accounts.MatchUpdate{Acknowledge: true})); got != "acknowledge" {
		t.Fatalf("acknowledging a paid match: field %q, want acknowledge", got)
	}
	// Got it on the newest match leaves the amount offer.
	f.check(f.updateMatch(f.jordan, ids[3], accounts.MatchUpdate{Acknowledge: true}))
	if m := f.matchOf(f.jordan, f.everyday, ids[3]); m.State != accounts.MatchOffer {
		t.Fatalf("after Got it the state is %s, want offer", m.State)
	}
	// A second Got it does nothing.
	before := len(f.history(f.everyday))
	f.check(f.updateMatch(f.jordan, ids[3], accounts.MatchUpdate{Acknowledge: true}))
	if n := len(f.history(f.everyday)); n != before {
		t.Fatalf("a second Got it recorded %d entries", n-before)
	}
	f.check(f.updateMatch(f.jordan, ids[3], accounts.MatchUpdate{Amount: ptr("keep")}))
	if m := f.matchOf(f.jordan, f.everyday, ids[3]); m.State != accounts.MatchDone {
		t.Fatalf("after Keep the state is %s, want done", m.State)
	}
	if v, _ := f.readBill(f.jordan, phone); *v.Expected != 12000 {
		t.Fatal("Keep changed the expected amount")
	}
	h := f.history(f.everyday)
	if got := []string{h[len(h)-2].Action, h[len(h)-1].Action}; got[0] != accounts.ActionMatchAcknowledged || got[1] != accounts.ActionMatchAmount {
		t.Fatalf("history = %v", got)
	}
	if got := validationField(f.updateMatch(f.jordan, ids[1], accounts.MatchUpdate{Amount: ptr("later")})); got != "amount" {
		t.Fatalf("an unknown answer: field %q, want amount", got)
	}
	// A paid match has nothing to answer.
	if _, ok := isConflict(f.updateMatch(f.jordan, ids[2], accounts.MatchUpdate{Amount: ptr("keep")})); !ok {
		t.Fatal("answering a paid match is not a conflict")
	}
	// Neither is a transaction with no match.
	other := f.tx(f.everyday, "2027-02-11", -700, "COFFEE")
	if _, ok := isConflict(f.updateMatch(f.jordan, other, accounts.MatchUpdate{Acknowledge: true})); !ok {
		t.Fatal("Got it on a transaction with no match is not a conflict")
	}
}

func TestChangeSetsTheRepeatingAmount(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill, tx := f.carInsurance()
	// Change needs Got it first, or in the same answer.
	if _, ok := isConflict(f.updateMatch(f.jordan, tx, accounts.MatchUpdate{Amount: ptr("change")})); !ok {
		t.Fatal("Change before Got it is not a conflict")
	}
	f.check(f.updateMatch(f.jordan, tx, accounts.MatchUpdate{Acknowledge: true, Amount: ptr("change")}))
	f.wantDues(f.jordan, bill, "2027-08-02 120000/128400 paid", "2028-08-02 128400 notPaid")
	m := f.matchOf(f.jordan, f.everyday, tx)
	if m.State != accounts.MatchDone || m.Expected != -120000 || m.AmountOffer {
		t.Fatalf("match after Change = %+v", m)
	}
	h := f.history(f.everyday)
	last := h[len(h)-1]
	var before, after struct {
		TransactionID int64        `json:"transactionId"`
		BillID        int64        `json:"billId"`
		Answer        string       `json:"answer"`
		Amount        *money.Cents `json:"amountCents"`
	}
	f.check(json.Unmarshal(last.Before, &before))
	f.check(json.Unmarshal(last.After, &after))
	if last.Action != accounts.ActionMatchAmount || last.ActorID == nil || *last.ActorID != f.jordan ||
		before.TransactionID != tx || before.BillID != bill || before.Amount == nil || *before.Amount != -120000 ||
		after.Answer != "changed" || after.Amount == nil || *after.Amount != -128400 {
		t.Fatalf("history = %+v (%s, %s)", last, last.Before, last.After)
	}
	if h[len(h)-2].Action != accounts.ActionMatchAcknowledged {
		t.Fatalf("history before = %s", h[len(h)-2].Action)
	}
	if reason, ok := isConflict(f.updateMatch(f.jordan, tx, accounts.MatchUpdate{Amount: ptr("keep")})); !ok || reason == "" {
		t.Fatal("a second answer is not a conflict")
	}

	// A bill that does not repeat gets no offer.
	f.expected(f.everyday, "2027-08-04", -5000, "Gym membership", accounts.RepeatNone)
	gym := f.tx(f.everyday, "2027-08-04", -5200, "GYM CLUB")
	f.suggestRun(f.jordan)
	if m := f.matchOf(f.jordan, f.everyday, gym); m == nil || m.State != accounts.MatchDifferent || m.AmountOffer {
		t.Fatalf("one-off match before Got it = %+v", m)
	}
	f.check(f.updateMatch(f.jordan, gym, accounts.MatchUpdate{Acknowledge: true}))
	if m := f.matchOf(f.jordan, f.everyday, gym); m == nil || m.State != accounts.MatchDone {
		t.Fatalf("one-off match after Got it = %+v", m)
	}
	if _, ok := isConflict(f.updateMatch(f.jordan, gym, accounts.MatchUpdate{Amount: ptr("change")})); !ok {
		t.Fatal("Change on a one-off match is not a conflict")
	}
}

// Review Focus 5: Casey edits, Riley views. Both see the match in step 3;
// Riley's Got it is refused; Casey's clears it for Riley too.
func TestGotItIsSharedAndNeedsEditRights(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	_, tx := f.carInsurance()
	if err := f.updateMatch(f.riley, tx, accounts.MatchUpdate{Acknowledge: true}); !isNotFound(err) {
		t.Fatalf("Got it with no rights: %v", err)
	}
	f.share(f.everyday, f.casey, accounts.RightsEdit)
	f.share(f.everyday, f.riley, accounts.RightsView)
	f.days(f.casey, 1, 15)
	f.days(f.riley, 1, 15)
	members := []money.PersonID{f.jordan, f.casey, f.riley}
	stateFor := func(who money.PersonID) string {
		t.Helper()
		for _, it := range f.panelDay(f.financeDay(who, ""), members...).ToPay {
			if it.Match != nil && it.Transaction != nil && it.Transaction.ID == tx {
				return it.Match.State
			}
		}
		return ""
	}
	for _, who := range []money.PersonID{f.casey, f.riley} {
		if got := stateFor(who); got != accounts.MatchDifferent {
			t.Fatalf("person %d sees the match as %q, want different", who, got)
		}
	}
	if err := f.updateMatch(f.riley, tx, accounts.MatchUpdate{Acknowledge: true}); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("Got it with view rights: %v", err)
	}
	for _, in := range []accounts.MatchUpdate{{Amount: ptr("keep")}} {
		if err := f.updateMatch(f.riley, tx, in); !errors.Is(err, accounts.ErrForbidden) {
			t.Fatalf("%+v with view rights: %v", in, err)
		}
	}
	f.check(f.updateMatch(f.casey, tx, accounts.MatchUpdate{Acknowledge: true}))
	if got := stateFor(f.riley); got != accounts.MatchOffer {
		t.Fatalf("after Casey's Got it Riley sees %q, want offer", got)
	}
	f.check(f.updateMatch(f.casey, tx, accounts.MatchUpdate{Amount: ptr("keep")}))
	if m := f.matchOf(f.riley, f.everyday, tx); m == nil || m.State != accounts.MatchDone {
		t.Fatalf("Riley's match after Casey's Keep = %+v", m)
	}
	h := f.history(f.everyday)
	if last := h[len(h)-2]; last.Action != accounts.ActionMatchAcknowledged || last.ActorID == nil || *last.ActorID != f.casey {
		t.Fatalf("history = %+v", last)
	}
}

// gymTwice gives Jordan a $50 monthly gym bill from October 10, whose first two
// due dates $53.00 charges paid, today 2026-11-20.
func (f *linkFixture) gymTwice() (october, november int64) {
	f.t.Helper()
	f.today("2026-11-20")
	bill := *f.expected(f.everyday, "2026-10-10", -5000, "Gym membership", accounts.RepeatMonthly).BillID
	october = f.tx(f.everyday, "2026-10-10", -5300, "GYM CLUB")
	november = f.tx(f.everyday, "2026-11-10", -5300, "GYM CLUB")
	f.suggestRun(f.jordan)
	f.wantOpen(bill, "2026-12-10")
	return october, november
}

// The newest payment is the one linked last, not the one for the latest date.
func TestNewestPaymentIsByLinkOrder(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	bill := *f.expected(f.everyday, "2026-10-10", -5000, "Gym membership", accounts.RepeatMonthly).BillID
	november := f.tx(f.everyday, "2026-11-10", -5300, "GYM CLUB")
	f.suggestRun(f.jordan)
	october := f.tx(f.everyday, "2026-10-11", -5400, "GYM CLUB")
	f.suggestRun(f.jordan)
	f.wantOpen(bill, "2026-12-10")
	if m := f.matchOf(f.jordan, f.everyday, october); !m.AmountOffer {
		t.Fatalf("the payment linked last = %+v", m)
	}
	if m := f.matchOf(f.jordan, f.everyday, november); m.AmountOffer {
		t.Fatalf("the payment linked first = %+v", m)
	}
}

// An older acknowledged match has nothing left to answer: only the newest
// payment of a repeating bill offers Change or Keep.
func TestOnlyTheNewestMatchOffers(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.days(f.jordan, 1, 15)
	october, november := f.gymTwice()
	// Only the newest offers the amount, before Got it as after.
	for _, tx := range []int64{october, november} {
		if m := f.matchOf(f.jordan, f.everyday, tx); m.State != accounts.MatchDifferent || m.AmountOffer != (tx == november) {
			t.Fatalf("match of %d before Got it = %+v", tx, m)
		}
		f.check(f.updateMatch(f.jordan, tx, accounts.MatchUpdate{Acknowledge: true}))
	}
	if m := f.matchOf(f.jordan, f.everyday, october); m.State != accounts.MatchDone {
		t.Fatalf("older match after Got it is %s, want done", m.State)
	}
	if m := f.matchOf(f.jordan, f.everyday, november); m.State != accounts.MatchOffer {
		t.Fatalf("newer match after Got it is %s, want offer", m.State)
	}
	// The finance day of Nov 15 lists the newer match only.
	got := matchedItems(f.panelDay(f.financeDay(f.jordan, ""), f.jordan).ToPay)
	if len(got) != 1 || got[0].Transaction.ID != november || got[0].Match.State != accounts.MatchOffer {
		t.Fatalf("matched items on Nov 15 = %+v", got)
	}
	// An answer on the older match would set the amount from a stale charge.
	for _, a := range []string{accounts.AmountChange, accounts.AmountKeep} {
		if _, ok := isConflict(f.updateMatch(f.jordan, october, accounts.MatchUpdate{Amount: ptr(a)})); !ok {
			t.Fatalf("%s on the older match is not a conflict", a)
		}
	}
	f.check(f.updateMatch(f.jordan, november, accounts.MatchUpdate{Amount: ptr(accounts.AmountKeep)}))
}

// A money-in match has nothing to answer: it is done, and Got it and Change or
// Keep are conflicts. A note is still allowed.
func TestMoneyInMatchIsDone(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-11-12")
	for _, c := range []struct {
		desc             string
		on               string
		expected, amount money.Cents
	}{
		{"Interest", "2026-11-10", 1000, 1050}, // 5% off
		{"Rebate", "2026-11-11", 2000, 2010},   // within 1%
	} {
		exp := f.expected(f.everyday, c.on, c.expected, c.desc, accounts.RepeatMonthly)
		tx := f.tx(f.everyday, c.on, c.amount, strings.ToUpper(c.desc))
		f.suggestRun(f.jordan)
		f.check(f.svc.Accept(f.ctx, f.jordan, f.only(f.jordan, tx).ID))
		m := f.matchOf(f.jordan, f.everyday, tx)
		if m == nil || m.State != accounts.MatchDone || m.ExpectedID == nil || *m.ExpectedID != exp.ID {
			t.Fatalf("%s match = %+v, want done", c.desc, m)
		}
		if _, ok := isConflict(f.updateMatch(f.jordan, tx, accounts.MatchUpdate{Acknowledge: true})); !ok {
			t.Fatalf("Got it on the %s match is not a conflict", c.desc)
		}
		if _, ok := isConflict(f.updateMatch(f.jordan, tx, accounts.MatchUpdate{Amount: ptr(accounts.AmountChange)})); !ok {
			t.Fatalf("Change on the %s match is not a conflict", c.desc)
		}
		if n := f.count(`expected_matches where transaction_id = $1 and acknowledged_at is null and amount_answer is null`, tx); n != 1 {
			t.Fatalf("the %s match changed", c.desc)
		}
		if n := f.count(`transactions where id = $1 and amount_cents = $2`, exp.ID, int64(exp.Amount)); n != 1 {
			t.Fatalf("the %s expected amount changed", c.desc)
		}
	}
}

// A Change answer runs matching again: a charge that fits only the new amount
// links on its own. A due date before today keeps the amount it had.
func TestChangeMatchesAgain(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-11-10")
	bill := *f.expected(f.everyday, "2026-10-10", -5000, "Gym membership", accounts.RepeatMonthly).BillID
	october := f.tx(f.everyday, "2026-10-10", -5900, "GYM CLUB")
	f.suggestRun(f.jordan)
	// $70.00 is more than 20% over $50.00, but not over $59.00.
	november := f.tx(f.everyday, "2026-11-10", -7000, "GYM CLUB")
	f.suggestRun(f.jordan)
	if f.matchOf(f.jordan, f.everyday, november) != nil {
		t.Fatal("November linked before the change")
	}
	f.check(f.updateMatch(f.jordan, october, accounts.MatchUpdate{Acknowledge: true, Amount: ptr(accounts.AmountChange)}))
	m := f.matchOf(f.jordan, f.everyday, november)
	if m == nil || !m.Automatic || m.Expected != -5900 {
		t.Fatalf("November's match after the change = %+v", m)
	}
	f.wantDues(f.jordan, bill, "2026-10-10 5000/5900 paid", "2026-11-10 5900/7000 paid", "2026-12-10 5900 notPaid")
}
