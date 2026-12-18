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
	// Accepting the suggestion matches it again, manually.
	f.check(f.svc.Accept(f.ctx, f.jordan, f.only(f.jordan, tx).ID))
	if m := f.matchOf(f.jordan, f.everyday, tx); m == nil || m.Automatic || m.ExpectedID == nil || *m.ExpectedID != exp.ID {
		t.Fatalf("match after accepting = %+v", m)
	}
	if by := f.scalar(`select matched_by from expected_matches where transaction_id = $1`, tx); by != int64(f.jordan) {
		t.Fatalf("matched_by after accepting = %d", by)
	}
	if on := f.postedOn(exp.ID); on != "2028-08-02" {
		t.Fatalf("after accepting the expected transaction is on %s, want 2028-08-02", on)
	}
}

func TestUndoOneOffRestoresIt(t *testing.T) {
	f := newLinkFixture(t)
	exp := f.expected(f.everyday, "2026-11-10", -5000, "Gym membership", accounts.RepeatNone)
	tx := f.tx(f.everyday, "2026-11-11", -5200, "GYM CLUB")
	f.suggestRun(f.jordan)
	if m := f.matchOf(f.jordan, f.everyday, tx); m == nil || m.State != accounts.MatchDifferent || m.Difference != -200 || !m.Undoable {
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
	if m := f.matchOf(f.jordan, f.everyday, october); m == nil || m.Undoable {
		t.Fatalf("the older match = %+v, want not undoable", m)
	}
	if m := f.matchOf(f.jordan, f.everyday, november); m == nil || !m.Undoable {
		t.Fatalf("the newest match = %+v, want undoable", m)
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

func (f *linkFixture) updateMatch(who money.PersonID, txID int64, in accounts.MatchUpdate) error {
	f.t.Helper()
	return f.svc.UpdateMatch(f.ctx, who, txID, in)
}

// Review Focus 4: $121.20 against $120.00 is paid, $121.21 is different,
// and the same below ($118.80 paid, $118.79 different).
func TestMatchStates(t *testing.T) {
	f := newLinkFixture(t)
	f.today("2026-11-15")
	phone := f.expected(f.everyday, "2026-11-10", -12000, "Phone", accounts.RepeatMonthly)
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
		f.today(c.on)
		ids[i] = f.tx(f.everyday, c.on, c.amount, "PHONE CO")
		f.suggestRun(f.jordan)
		m := f.matchOf(f.jordan, f.everyday, ids[i])
		if m == nil || m.State != c.state || m.ExpectedID == nil || *m.ExpectedID != phone.ID {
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
	if n := f.count(`transactions where id = $1 and amount_cents = -12000`, phone.ID); n != 1 {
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
	f := newLinkFixture(t)
	exp, tx := f.carInsurance()
	// Change needs Got it first, or in the same answer.
	if _, ok := isConflict(f.updateMatch(f.jordan, tx, accounts.MatchUpdate{Amount: ptr("change")})); !ok {
		t.Fatal("Change before Got it is not a conflict")
	}
	f.check(f.updateMatch(f.jordan, tx, accounts.MatchUpdate{Acknowledge: true, Amount: ptr("change")}))
	if n := f.count(`transactions where id = $1 and posted_on = '2028-08-02' and amount_cents = -128400 and repeat = 'yearly'`, exp.ID); n != 1 {
		t.Fatal("the 2028 expected transaction is not -$1,284.00")
	}
	m := f.matchOf(f.jordan, f.everyday, tx)
	if m.State != accounts.MatchDone || m.Expected != -120000 {
		t.Fatalf("match after Change = %+v", m)
	}
	h := f.history(f.everyday)
	last := h[len(h)-1]
	var before, after struct {
		TransactionID int64        `json:"transactionId"`
		ExpectedID    int64        `json:"expectedId"`
		Answer        string       `json:"answer"`
		Amount        *money.Cents `json:"amountCents"`
	}
	f.check(json.Unmarshal(last.Before, &before))
	f.check(json.Unmarshal(last.After, &after))
	if last.Action != accounts.ActionMatchAmount || last.ActorID == nil || *last.ActorID != f.jordan ||
		before.TransactionID != tx || before.ExpectedID != exp.ID || before.Amount == nil || *before.Amount != -120000 ||
		after.Answer != "changed" || after.Amount == nil || *after.Amount != -128400 {
		t.Fatalf("history = %+v (%s, %s)", last, last.Before, last.After)
	}
	if h[len(h)-2].Action != accounts.ActionMatchAcknowledged {
		t.Fatalf("history before = %s", h[len(h)-2].Action)
	}
	if reason, ok := isConflict(f.updateMatch(f.jordan, tx, accounts.MatchUpdate{Amount: ptr("keep")})); !ok || reason == "" {
		t.Fatal("a second answer is not a conflict")
	}

	// A one-off expected transaction gets no offer.
	f.expected(f.everyday, "2027-08-04", -5000, "Gym membership", accounts.RepeatNone)
	gym := f.tx(f.everyday, "2027-08-04", -5200, "GYM CLUB")
	f.suggestRun(f.jordan)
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
			if it.Kind == accounts.PayMatched && it.Transaction != nil && it.Transaction.ID == tx {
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
	for _, in := range []accounts.MatchUpdate{{Amount: ptr("keep")}, {Note: ptr("Riley's note")}} {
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

func TestMatchNote(t *testing.T) {
	f := newLinkFixture(t)
	_, tx := f.carInsurance()
	noteOf := func() *string {
		t.Helper()
		return f.matchOf(f.jordan, f.everyday, tx).Note
	}
	f.check(f.updateMatch(f.jordan, tx, accounts.MatchUpdate{Note: ptr("  The rate went up at renewal.  ")}))
	if n := noteOf(); n == nil || *n != "The rate went up at renewal." {
		t.Fatalf("note = %v", n)
	}
	f.check(f.updateMatch(f.jordan, tx, accounts.MatchUpdate{Note: ptr("A new driver on the policy.")}))
	if n := noteOf(); n == nil || *n != "A new driver on the policy." {
		t.Fatalf("changed note = %v", n)
	}
	// A note changes nothing else.
	if m := f.matchOf(f.jordan, f.everyday, tx); m.State != accounts.MatchDifferent {
		t.Fatalf("state after a note = %s", m.State)
	}
	for _, bad := range []string{"   ", strings.Repeat("x", 501)} {
		if got := validationField(f.updateMatch(f.jordan, tx, accounts.MatchUpdate{Note: ptr(bad)})); got != "note" {
			t.Fatalf("note of %d characters: field %q, want note", len(bad), got)
		}
	}
	f.check(f.updateMatch(f.jordan, tx, accounts.MatchUpdate{Note: ptr(strings.Repeat("x", 500))}))
	f.check(f.updateMatch(f.jordan, tx, accounts.MatchUpdate{ClearNote: true}))
	if n := noteOf(); n != nil {
		t.Fatalf("note after clearing = %q", *n)
	}
	var notes []accounts.HistoryEntry
	for _, h := range f.history(f.everyday) {
		if h.Action == accounts.ActionMatchNote {
			notes = append(notes, h)
		}
	}
	if len(notes) != 4 || string(notes[0].Before) != `{"transactionId": `+itoa(tx)+`}` ||
		string(notes[3].After) != `{"transactionId": `+itoa(tx)+`}` {
		t.Fatalf("note history = %d entries, first before %s, last after %s", len(notes), notes[0].Before, notes[len(notes)-1].After)
	}
}

// gymTwice gives Jordan's Everyday a monthly $50.00 gym membership from
// October 10 and two $53.00 charges that match it on their own, October's
// first, today 2026-11-20.
func (f *linkFixture) gymTwice() (exp accounts.Transaction, october, november int64) {
	f.t.Helper()
	f.today("2026-11-20")
	exp = f.expected(f.everyday, "2026-10-10", -5000, "Gym membership", accounts.RepeatMonthly)
	october = f.tx(f.everyday, "2026-10-10", -5300, "GYM CLUB")
	f.suggestRun(f.jordan)
	november = f.tx(f.everyday, "2026-11-10", -5300, "GYM CLUB")
	f.suggestRun(f.jordan)
	if f.count(`expected_matches where expected_id = $1`, exp.ID) != 2 {
		f.t.Fatal("both charges should match on their own")
	}
	return exp, october, november
}

// The newest match is the one made last, not the one with the latest
// expected date: moving the expected transaction back to an earlier date
// and matching it again makes the earlier date the newest match.
func TestNewestMatchIsByMatchOrder(t *testing.T) {
	f := newLinkFixture(t)
	f.today("2026-11-12")
	exp := f.expected(f.everyday, "2026-11-10", -5000, "Gym membership", accounts.RepeatMonthly)
	first := f.tx(f.everyday, "2026-11-10", -5000, "GYM CLUB")
	f.suggestRun(f.jordan)
	_, err := f.svc.UpdateEntry(f.ctx, f.jordan, exp.ID, accounts.EntryInput{PostedOn: day("2026-11-05"), Amount: -5000,
		Description: "Gym membership", Repeat: accounts.RepeatMonthly})
	f.check(err)
	second := f.tx(f.everyday, "2026-11-06", -5000, "GYM CLUB")
	f.suggestRun(f.jordan)
	if m := f.matchOf(f.jordan, f.everyday, second); m == nil || !m.ExpectedOn.Equal(day("2026-11-05")) {
		t.Fatalf("second match = %+v", m)
	}
	if reason, ok := isConflict(f.svc.Unlink(f.ctx, f.jordan, first)); !ok || reason != "Undo the later match first." {
		t.Fatalf("undo of the first match: %q", reason)
	}
	f.check(f.svc.Unlink(f.ctx, f.jordan, second))
	f.check(f.svc.Unlink(f.ctx, f.jordan, first))
	if on := f.postedOn(exp.ID); on != "2026-11-10" {
		t.Fatalf("after both undos the expected transaction is on %s, want 2026-11-10", on)
	}
}

// An older acknowledged match has nothing left to answer: only the newest
// match of a repeating expected transaction offers Change or Keep.
func TestOnlyTheNewestMatchOffers(t *testing.T) {
	f := newLinkFixture(t)
	f.days(f.jordan, 1, 15)
	_, october, november := f.gymTwice()
	for _, tx := range []int64{october, november} {
		if m := f.matchOf(f.jordan, f.everyday, tx); m.State != accounts.MatchDifferent {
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

// A money-in match has nothing to answer (design section 3): it is done,
// and Got it and Change or Keep are conflicts. A note is still allowed.
func TestMoneyInMatchIsDone(t *testing.T) {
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
		f.check(f.updateMatch(f.jordan, tx, accounts.MatchUpdate{Note: ptr("Paid in early.")}))
		if n := f.count(`expected_matches where transaction_id = $1 and acknowledged_at is null and amount_answer is null
			and note = 'Paid in early.'`, tx); n != 1 {
			t.Fatalf("the %s match changed beyond its note", c.desc)
		}
		if n := f.count(`transactions where id = $1 and amount_cents = $2`, exp.ID, int64(exp.Amount)); n != 1 {
			t.Fatalf("the %s expected amount changed", c.desc)
		}
	}
}

// Undoing both matches of a deleted repeating expected transaction brings
// it back once, at the older match's date.
func TestUndoTwoMatchesOfDeletedExpectedRestoresOnce(t *testing.T) {
	f := newLinkFixture(t)
	exp, october, november := f.gymTwice()
	f.check(f.svc.DeleteEntry(f.ctx, f.jordan, exp.ID))
	f.check(f.svc.Unlink(f.ctx, f.jordan, november))
	f.check(f.svc.Unlink(f.ctx, f.jordan, october))
	if n := f.count(`transactions where account_id = $1 and source = 'expected'`, f.everyday); n != 1 {
		t.Fatalf("%d expected transactions after both undos, want 1", n)
	}
	if n := f.count(`transactions where account_id = $1 and source = 'expected' and posted_on = '2026-10-10'
		and amount_cents = -5000 and description = 'Gym membership' and repeat = 'monthly' and repeat_anchor = '2026-10-10'`,
		f.everyday); n != 1 {
		t.Fatal("the expected transaction is not back at October 10")
	}
}

// A Change answer runs matching again: a charge that fits only the new
// amount matches on its own.
func TestChangeMatchesAgain(t *testing.T) {
	f := newLinkFixture(t)
	f.today("2026-11-12")
	exp := f.expected(f.everyday, "2026-10-10", -5000, "Gym membership", accounts.RepeatMonthly)
	october := f.tx(f.everyday, "2026-10-10", -5900, "GYM CLUB")
	f.suggestRun(f.jordan)
	// $70.00 is more than 20% over $50.00, but not over $59.00.
	november := f.tx(f.everyday, "2026-11-10", -7000, "GYM CLUB")
	f.suggestRun(f.jordan)
	if f.matchOf(f.jordan, f.everyday, november) != nil {
		t.Fatal("November matched before the change")
	}
	f.check(f.updateMatch(f.jordan, october, accounts.MatchUpdate{Acknowledge: true, Amount: ptr(accounts.AmountChange)}))
	m := f.matchOf(f.jordan, f.everyday, november)
	if m == nil || !m.Automatic || m.Expected != -5900 || m.ExpectedID == nil || *m.ExpectedID != exp.ID {
		t.Fatalf("November match after the change = %+v", m)
	}
	if on := f.postedOn(exp.ID); on != "2026-12-10" {
		t.Fatalf("the expected transaction is on %s, want 2026-12-10", on)
	}
}
