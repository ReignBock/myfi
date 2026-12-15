package accounts_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/simplefin"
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

func (f *linkFixture) postedOn(txID int64) string {
	f.t.Helper()
	var on string
	if err := f.db.QueryRow(f.ctx, `select posted_on::text from transactions where id = $1`, txID).Scan(&on); err != nil {
		f.t.Fatal(err)
	}
	return on
}

func (f *linkFixture) budgetBill(txID int64) bool {
	f.t.Helper()
	return f.scalar(`select count(*) from transactions where id = $1 and budget_bill`, txID) == 1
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

// carInsurance gives Jordan's Everyday an expected car insurance payment of
// $1,200.00 every year on August 2 and a synced $1,284.00 charge the day
// after, today 2027-08-05, then runs the after-sync suggestions.
func (f *linkFixture) carInsurance() (exp accounts.Transaction, tx int64) {
	f.t.Helper()
	f.today("2027-08-05")
	exp = f.expected(f.everyday, "2027-08-02", -120000, "Car insurance", accounts.RepeatYearly)
	tx = f.tx(f.everyday, "2027-08-03", -128400, "STATE AUTO INS")
	f.suggestRun(f.jordan)
	return exp, tx
}

func TestSyncedChargeMatchesOnItsOwn(t *testing.T) {
	f := newLinkFixture(t)
	exp, tx := f.carInsurance()

	m := f.matchOf(f.jordan, f.everyday, tx)
	if m == nil {
		t.Fatal("the charge has no match")
	}
	if !m.Automatic || m.State != accounts.MatchDifferent || m.Expected != -120000 || m.Actual != -128400 || m.Difference != -8400 ||
		m.Description != "Car insurance" || !m.ExpectedOn.Equal(day("2027-08-02")) || m.Repeat != accounts.RepeatYearly ||
		m.ExpectedID == nil || *m.ExpectedID != exp.ID || m.Note != nil {
		t.Fatalf("match = %+v", m)
	}
	if on := f.postedOn(exp.ID); on != "2028-08-02" {
		t.Fatalf("the expected transaction is on %s, want 2028-08-02", on)
	}
	if !f.budgetBill(tx) {
		t.Fatal("the charge is not a budget bill")
	}
	if n := f.count(`suggestions`); n != 0 {
		t.Fatalf("%d suggestions after an automatic match", n)
	}
	h := f.history(f.everyday)
	last := h[len(h)-1]
	if last.Action != accounts.ActionExpectedMatched || last.ActorID != nil {
		t.Fatalf("history = %+v, want expected.matched by myFi", last)
	}
	// The expected transaction for the matched date is no longer in the list.
	for _, tr := range f.transactions(f.jordan, f.everyday) {
		if tr.Source == accounts.SourceExpected && tr.PostedOn.Equal(day("2027-08-02")) {
			t.Fatal("the matched date is still expected")
		}
	}
}

// Review Focus 1.
func TestTwoChargesFitOneExpectedStaySuggestions(t *testing.T) {
	f := newLinkFixture(t)
	exp := f.expected(f.everyday, "2026-11-10", -5000, "Gym membership", accounts.RepeatNone)
	a := f.tx(f.everyday, "2026-11-09", -5000, "GYM CLUB")
	b := f.tx(f.everyday, "2026-11-12", -5000, "GYM CLUB")
	f.suggestRun(f.jordan)
	if n := f.count(`expected_matches`); n != 0 {
		t.Fatalf("%d matches with two charges for one expected transaction", n)
	}
	if n := f.count(`transactions where id = $1`, exp.ID); n != 1 {
		t.Fatal("the expected transaction went")
	}
	for _, tx := range []int64{a, b} {
		if s := f.only(f.jordan, tx); s.TargetKind != accounts.TargetExpected || s.TargetID != exp.ID {
			t.Fatalf("suggestion for %d = %+v", tx, s)
		}
	}
}

// Review Focus 2.
func TestChargeFittingBillAndExpectedStaysSuggestion(t *testing.T) {
	f := newLinkFixture(t)
	r := f.mortgage()
	exp := f.expected(f.everyday, "2026-11-01", -150000, "Mortgage", accounts.RepeatMonthly)
	tx := f.tx(f.everyday, "2026-11-01", -150000, "MORTGAGE PMT")
	f.suggestRun(f.jordan)
	if n := f.count(`expected_matches`) + f.count(`bill_links`); n != 0 {
		t.Fatal("a charge with two candidates linked on its own")
	}
	got := map[string]int64{}
	for _, s := range f.suggestions(f.jordan) {
		if s.TransactionID == tx {
			got[s.TargetKind] = s.TargetID
		}
	}
	if len(got) != 2 || got[accounts.TargetBill] != f.billFor(r, "2026-11-01") || got[accounts.TargetExpected] != exp.ID {
		t.Fatalf("suggestions = %v, want the bill and the expected transaction", got)
	}
}

func TestMoneyInAndHandEnteredStaySuggestions(t *testing.T) {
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
	lesson := f.expected(m.ID, "2026-11-10", -5000, "Piano lesson", accounts.RepeatNone)
	entry, err := f.svc.AddEntry(f.ctx, f.jordan, m.ID, accounts.EntryInput{PostedOn: day("2026-11-10"), Amount: -5000, Description: "Piano lesson"})
	f.check(err)
	if n := f.count(`expected_matches`); n != 0 {
		t.Fatal("a hand-entered transaction matched on its own")
	}
	s := f.only(f.jordan, entry.ID)
	if s.TargetKind != accounts.TargetExpected || s.TargetID != lesson.ID {
		t.Fatalf("suggestion for the entry = %+v", s)
	}
	f.check(f.svc.Accept(f.ctx, f.jordan, s.ID))
	got := f.matchOf(f.jordan, m.ID, entry.ID)
	if got == nil || got.Automatic || got.State != accounts.MatchPaid || got.Difference != 0 || got.ExpectedID != nil {
		t.Fatalf("match = %+v", got)
	}
	if by := f.scalar(`select matched_by from expected_matches where transaction_id = $1`, entry.ID); by != int64(f.jordan) {
		t.Fatalf("matched_by = %d", by)
	}
	if n := f.count(`transactions where id = $1`, lesson.ID); n != 0 {
		t.Fatal("the one-off expected transaction is still listed")
	}
	h := f.history(m.ID)
	if last := h[len(h)-1]; last.Action != accounts.ActionExpectedMatched || last.ActorID == nil || *last.ActorID != f.jordan {
		t.Fatalf("history = %+v", last)
	}
	// A matched entry is linked: it cannot change until the match is undone.
	if _, err := f.svc.UpdateEntry(f.ctx, f.jordan, entry.ID, accounts.EntryInput{PostedOn: day("2026-11-10"), Amount: -4000, Description: "Piano"}); err == nil {
		t.Fatal("changed a matched entry")
	}
}

func TestAddingExpectedMatchesAnEarlierCharge(t *testing.T) {
	f := newLinkFixture(t)
	tx := f.tx(f.everyday, "2026-11-12", -4500, "CITY WATER")
	f.suggestRun(f.jordan)
	if n := f.count(`suggestions`); n != 0 {
		t.Fatalf("%d suggestions before the expected transaction", n)
	}
	exp := f.expected(f.everyday, "2026-11-14", -4500, "Water", accounts.RepeatNone)
	m := f.matchOf(f.jordan, f.everyday, tx)
	if m == nil || !m.Automatic || m.State != accounts.MatchPaid || m.Expected != -4500 {
		t.Fatalf("match = %+v", m)
	}
	if n := f.count(`transactions where id = $1`, exp.ID); n != 0 {
		t.Fatal("the one-off expected transaction is still listed")
	}

	// Changing an expected transaction so it fits matches too.
	late := f.tx(f.everyday, "2026-11-13", -9900, "CITY GAS")
	gas := f.expected(f.everyday, "2026-11-30", -9900, "Gas", accounts.RepeatMonthly)
	if f.matchOf(f.jordan, f.everyday, late) != nil {
		t.Fatal("matched an expected transaction 17 days away")
	}
	_, err := f.svc.UpdateEntry(f.ctx, f.jordan, gas.ID, accounts.EntryInput{PostedOn: day("2026-11-14"), Amount: -9900, Description: "Gas"})
	f.check(err)
	if m := f.matchOf(f.jordan, f.everyday, late); m == nil || !m.Automatic || m.ExpectedID == nil || *m.ExpectedID != gas.ID {
		t.Fatalf("match after the change = %+v", m)
	}
	if on := f.postedOn(gas.ID); on != "2026-12-14" {
		t.Fatalf("gas is on %s, want 2026-12-14", on)
	}
}

// Review Focus 3.
func TestUndoAutomaticYearlyMatch(t *testing.T) {
	f := newLinkFixture(t)
	f.share(f.everyday, f.casey, accounts.RightsView)
	exp, tx := f.carInsurance()
	if err := f.svc.Unlink(f.ctx, f.casey, tx); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("undo with view rights: %v", err)
	}
	f.check(f.svc.Unlink(f.ctx, f.jordan, tx))

	if f.matchOf(f.jordan, f.everyday, tx) != nil || f.count(`expected_matches`) != 0 {
		t.Fatal("the match is still there")
	}
	if on := f.postedOn(exp.ID); on != "2027-08-02" {
		t.Fatalf("the expected transaction is on %s, want 2027-08-02", on)
	}
	if n := f.count(`transactions where id = $1 and amount_cents = -120000 and repeat = 'yearly'`, exp.ID); n != 1 {
		t.Fatal("the expected transaction changed")
	}
	if f.budgetBill(tx) {
		t.Fatal("the charge is still a budget bill")
	}
	if s := f.only(f.jordan, tx); s.TargetKind != accounts.TargetExpected || s.TargetID != exp.ID {
		t.Fatalf("suggestion after undo = %+v", s)
	}
	// It never matches on its own again.
	f.suggestRun(f.jordan)
	if n := f.count(`expected_matches`); n != 0 {
		t.Fatal("the charge matched on its own again")
	}
	h := f.history(f.everyday)
	matched, undone := h[len(h)-2], h[len(h)-1]
	if matched.Action != accounts.ActionExpectedMatched || matched.ActorID != nil {
		t.Fatalf("match history = %+v", matched)
	}
	var before struct {
		Kind          string `json:"kind"`
		TransactionID int64  `json:"transactionId"`
		Automatic     bool   `json:"automatic"`
	}
	f.check(json.Unmarshal(undone.Before, &before))
	if undone.Action != accounts.ActionUnlink || undone.ActorID == nil || *undone.ActorID != f.jordan ||
		before.Kind != "expected" || before.TransactionID != tx || !before.Automatic {
		t.Fatalf("undo history = %+v (%s)", undone, undone.Before)
	}
	// Accepting the suggestion matches it again, by hand.
	f.check(f.svc.Accept(f.ctx, f.jordan, f.only(f.jordan, tx).ID))
	if m := f.matchOf(f.jordan, f.everyday, tx); m == nil || m.Automatic {
		t.Fatalf("match after accepting = %+v", m)
	}
}

func TestUndoOneOffRestoresIt(t *testing.T) {
	f := newLinkFixture(t)
	exp := f.expected(f.everyday, "2026-11-10", -5000, "Gym membership", accounts.RepeatNone)
	tx := f.tx(f.everyday, "2026-11-11", -5200, "GYM CLUB")
	f.suggestRun(f.jordan)
	if m := f.matchOf(f.jordan, f.everyday, tx); m == nil || m.State != accounts.MatchDifferent || m.Difference != -200 {
		t.Fatalf("match = %+v", m)
	}
	if n := f.count(`transactions where id = $1`, exp.ID); n != 0 {
		t.Fatal("the one-off expected transaction is still listed")
	}
	if err := f.svc.Unlink(f.ctx, f.riley, tx); !isNotFound(err) {
		t.Fatalf("undo with no rights: %v", err)
	}
	f.share(f.everyday, f.casey, accounts.RightsEdit)
	f.check(f.svc.Unlink(f.ctx, f.casey, tx))
	if n := f.count(`transactions where account_id = $1 and source = 'expected' and posted_on = '2026-11-10'
		and amount_cents = -5000 and description = 'Gym membership' and repeat = 'none' and repeat_anchor is null`, f.everyday); n != 1 {
		t.Fatal("the one-off expected transaction did not come back")
	}
	if f.count(`expected_matches`) != 0 || f.budgetBill(tx) {
		t.Fatal("the match is still there")
	}
	if s := f.only(f.casey, tx); s.TargetKind != accounts.TargetExpected {
		t.Fatalf("suggestion after undo = %+v", s)
	}
	if _, ok := isConflict(f.svc.Unlink(f.ctx, f.jordan, tx)); !ok {
		t.Fatal("undoing twice is not a conflict")
	}
}

func TestUndoOlderMatchIsAConflict(t *testing.T) {
	f := newLinkFixture(t)
	exp := f.expected(f.everyday, "2026-10-10", -5000, "Gym membership", accounts.RepeatMonthly)
	october := f.tx(f.everyday, "2026-10-10", -5000, "GYM CLUB")
	f.suggestRun(f.jordan)
	november := f.tx(f.everyday, "2026-11-10", -5000, "GYM CLUB")
	f.suggestRun(f.jordan)
	if f.count(`expected_matches where expected_id = $1`, exp.ID) != 2 {
		t.Fatal("both charges should match on their own")
	}
	if on := f.postedOn(exp.ID); on != "2026-12-10" {
		t.Fatalf("the expected transaction is on %s, want 2026-12-10", on)
	}
	if reason, ok := isConflict(f.svc.Unlink(f.ctx, f.jordan, october)); !ok || reason != "Undo the later match first." {
		t.Fatalf("undo of the older match: %q", reason)
	}
	f.check(f.svc.Unlink(f.ctx, f.jordan, november))
	if on := f.postedOn(exp.ID); on != "2026-11-10" {
		t.Fatalf("after one undo the expected transaction is on %s", on)
	}
	f.check(f.svc.Unlink(f.ctx, f.jordan, october))
	if on := f.postedOn(exp.ID); on != "2026-10-10" {
		t.Fatalf("after both undos the expected transaction is on %s", on)
	}
	if n := f.count(`transactions where source = 'expected'`); n != 1 {
		t.Fatalf("%d expected transactions, want the one", n)
	}
}

// A repeating expected transaction deleted after its match comes back with
// its repeat and anchor when the match is undone.
func TestUndoAfterRepeatingExpectedDeleted(t *testing.T) {
	f := newLinkFixture(t)
	exp, tx := f.carInsurance()
	f.check(f.svc.DeleteEntry(f.ctx, f.jordan, exp.ID))
	if m := f.matchOf(f.jordan, f.everyday, tx); m == nil || m.ExpectedID != nil || m.State != accounts.MatchDifferent {
		t.Fatalf("match after the delete = %+v", m)
	}
	f.check(f.svc.Unlink(f.ctx, f.jordan, tx))
	if n := f.count(`transactions where account_id = $1 and source = 'expected' and posted_on = '2027-08-02'
		and amount_cents = -120000 and repeat = 'yearly' and repeat_anchor = '2027-08-02'`, f.everyday); n != 1 {
		t.Fatal("the repeating expected transaction did not come back")
	}
}

// A real sync through the fake SimpleFIN Bridge matches a charge on its own.
func TestSyncMatchesOnItsOwn(t *testing.T) {
	f := newSyncFixture(t, time.UTC, start.Add(15*time.Hour))
	jordan := f.person("Jordan")
	f.bankAccount("a1", "Everyday Checking", 100000)
	conn := f.connect(jordan)
	f.syncNow(jordan, conn.ID)
	acct := f.scalar(`select id from accounts where simplefin_id = 'a1'`)
	exp, err := f.svc.AddExpected(f.ctx, jordan, acct, accounts.EntryInput{PostedOn: day("2026-11-14"), Amount: -4500,
		Description: "Water", Repeat: accounts.RepeatMonthly})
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
	if m == nil || !m.Automatic || m.State != accounts.MatchPaid || m.Difference != -45 || m.ExpectedID == nil || *m.ExpectedID != exp.ID {
		t.Fatalf("match after sync = %+v", m)
	}
	if got, err := f.svc.Suggestions(f.ctx, jordan); err != nil || len(got) != 0 {
		t.Fatalf("suggestions after sync = %+v, %v", got, err)
	}
}
