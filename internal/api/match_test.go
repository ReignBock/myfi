package api_test

import (
	"slices"
	"testing"

	"github.com/ReignBock/myfi/internal/api/apitest"
	"github.com/ReignBock/myfi/internal/money"
)

type matchBody struct {
	Description string `json:"description"`
	ExpectedOn  string `json:"expectedOn"`
	Expected    int64  `json:"expectedCents"`
	Difference  int64  `json:"differenceCents"`
	Repeat      string `json:"repeat"`
	Automatic   bool   `json:"automatic"`
	State       string `json:"state"`
	Undoable    *bool  `json:"undoable"`
	AmountOffer *bool  `json:"amountOffer"`
}

// matchSeed is Jordan's synced checking, shared with Casey (edit) and Riley
// (view), on the test clock (2026-11-15, finance days on the 1st and 15th).
// myFi matched two charges by itself: water $53.40 against $45.00 expected
// (different) and internet $200.00 as expected (paid).
type matchSeed struct {
	jordan, casey, riley money.PersonID
	checking             int64
	water, waterCharge   int64
	internetCharge       int64
}

func newMatchSeed(t *testing.T, e *apitest.Env) matchSeed {
	t.Helper()
	s := matchSeed{jordan: e.Person("Jordan"), casey: e.Person("Casey"), riley: e.Person("Riley")}
	setDays(t, e, s.jordan, 1, 15)
	s.checking = syncedAccount(t, e, s.jordan, "Everyday", "checking", 300000)
	wantStatus(t, e.As(s.jordan).Do("PUT", at("/accounts/%d/shares/%d", s.checking, s.casey), map[string]any{"rights": "edit"}), 204)
	wantStatus(t, e.As(s.jordan).Do("PUT", at("/accounts/%d/shares/%d", s.checking, s.riley), map[string]any{"rights": "view"}), 204)
	s.waterCharge = syncedTx(t, e, s.checking, "2026-11-14", -5340, "CITY WATER")
	s.internetCharge = syncedTx(t, e, s.checking, "2026-11-13", -20000, "FIBER NET")
	var water txBody
	res := e.As(s.jordan).Do("POST", at("/accounts/%d/expected", s.checking), map[string]any{"postedOn": "2026-11-16",
		"amountCents": -4500, "description": "Water", "repeat": "monthly"})
	wantStatus(t, res, 201)
	res.Decode(&water)
	s.water = *water.BillID
	wantStatus(t, e.As(s.jordan).Do("POST", at("/accounts/%d/expected", s.checking), map[string]any{"postedOn": "2026-11-17",
		"amountCents": -20000, "description": "Internet", "repeat": "monthly"}), 201)
	if n := scalar(t, e, `select count(*) from bill_links where automatic`); n != 2 {
		t.Fatalf("%d automatic links, want 2", n)
	}
	return s
}

// transactionOf reads one transaction from its account's list as who.
func transactionOf(t *testing.T, e *apitest.Env, who money.PersonID, acct, id int64) txBody {
	t.Helper()
	res := e.As(who).Do("GET", at("/accounts/%d/transactions", acct), nil)
	wantStatus(t, res, 200)
	var page txPageBody
	res.Decode(&page)
	for _, tx := range page.Transactions {
		if tx.ID == id {
			return tx
		}
	}
	t.Fatalf("no transaction %d in %+v", id, page.Transactions)
	return txBody{}
}

func TestTransactionShowsMatch(t *testing.T) {
	e := apitest.New(t)
	s := newMatchSeed(t, e)

	tx := transactionOf(t, e, s.riley, s.checking, s.waterCharge)
	m := tx.Match
	if m == nil || m.Description != "Water" || m.ExpectedOn != "2026-11-16" || m.Expected != -4500 || m.Difference != -840 ||
		m.Repeat != "monthly" || !m.Automatic || m.State != "different" || !isFalse(m.Undoable) || !isFalse(m.AmountOffer) {
		t.Fatalf("water match = %+v", m)
	}
	// Only someone who can edit the bill can undo it or change its amount.
	if m := transactionOf(t, e, s.jordan, s.checking, s.waterCharge).Match; m == nil || !isTrue(m.Undoable) || !isTrue(m.AmountOffer) {
		t.Fatalf("water match for Jordan = %+v", m)
	}
	if tx.Amount != -5340 || len(tx.Links) != 1 || tx.Links[0].Kind != "expected" || tx.Links[0].TargetName != "Water" ||
		!tx.Links[0].Automatic || tx.Links[0].GroupID != nil || tx.Links[0].TargetAccountID != nil {
		t.Fatalf("water charge = %+v", tx)
	}
	if m := transactionOf(t, e, s.riley, s.checking, s.internetCharge).Match; m == nil || m.State != "paid" ||
		m.Difference != 0 || m.Expected != -20000 {
		t.Fatalf("internet match = %+v", m)
	}
	// The bill's next due date waits in the list, with no match itself.
	var page txPageBody
	e.As(s.riley).Do("GET", at("/accounts/%d/transactions", s.checking), nil).Decode(&page)
	i := slices.IndexFunc(page.Transactions, func(x txBody) bool { return x.BillID != nil && *x.BillID == s.water })
	if i < 0 || page.Transactions[i].Match != nil || page.Transactions[i].PostedOn != "2026-12-16" || len(page.Transactions[i].Links) != 0 {
		t.Fatalf("water's next due date: %+v", page.Transactions)
	}
}

func TestUpdateMatch(t *testing.T) {
	e := apitest.New(t)
	s := newMatchSeed(t, e)
	path := at("/transactions/%d/match", s.waterCharge)
	patch := func(who money.PersonID, body map[string]any) *apitest.Response {
		return e.As(who).Do("PATCH", path, body)
	}
	state := func() *matchBody {
		t.Helper()
		return transactionOf(t, e, s.jordan, s.checking, s.waterCharge).Match
	}

	// Rights: view gets 403, none 404, a token without write:accounts 403.
	wantProblem(t, patch(s.riley, map[string]any{"acknowledge": true}), 403)
	wantProblem(t, e.AsToken(s.casey, "read:accounts").Do("PATCH", path, map[string]any{"acknowledge": true}), 403)
	wantStatus(t, e.As(s.jordan).Do("PUT", at("/accounts/%d/shares/%d", s.checking, s.riley), map[string]any{"rights": "none"}), 204)
	wantProblem(t, patch(s.riley, map[string]any{"acknowledge": true}), 404)
	// An amount answer before Got it is a conflict; an unknown answer is 400.
	wantProblem(t, patch(s.casey, map[string]any{"amount": "keep"}), 409)
	wantProblem(t, patch(s.casey, map[string]any{"amount": "maybe"}), 400)
	if m := state(); m.State != "different" {
		t.Fatalf("after refusals = %+v", m)
	}

	// Got it: the offer waits for change or keep. Got it again does nothing.
	wantStatus(t, patch(s.casey, map[string]any{"acknowledge": true}), 204)
	if m := state(); m.State != "offer" {
		t.Fatalf("acknowledged = %+v", m)
	}
	wantStatus(t, patch(s.casey, map[string]any{"acknowledge": true}), 204)

	// Change sets the expected amount to the actual amount; a second
	// answer is a conflict.
	wantStatus(t, patch(s.casey, map[string]any{"amount": "change"}), 204)
	if m := state(); m.State != "done" || m.Expected != -4500 {
		t.Fatalf("answered = %+v", m)
	}
	if amt := scalar(t, e, `select expected_cents from bills where id = $1`, s.water); amt != 5340 {
		t.Fatalf("expected amount = %d, want 5340", amt)
	}
	wantProblem(t, patch(s.jordan, map[string]any{"amount": "keep"}), 409)
	for _, a := range []string{"match.acknowledged", "match.amount"} {
		if n := scalar(t, e, `select count(*) from account_history where account_id = $1 and action = $2`, s.checking, a); n == 0 {
			t.Errorf("no %s in the account history", a)
		}
	}

	// Got it on a match paid as expected is 422 on acknowledge.
	paid := at("/transactions/%d/match", s.internetCharge)
	if p := wantProblem(t, e.As(s.jordan).Do("PATCH", paid, map[string]any{"acknowledge": true}), 422); p.Field != "acknowledge" {
		t.Fatalf("paid = %+v", p)
	}
	// A transaction with no match is a conflict.
	other := syncedTx(t, e, s.checking, "2026-11-12", -900, "BAKERY")
	wantProblem(t, e.As(s.jordan).Do("PATCH", at("/transactions/%d/match", other), map[string]any{"acknowledge": true}), 409)
}

func TestFinanceDayListsMatched(t *testing.T) {
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	setDays(t, e, jordan, 1, 15)
	checking := syncedAccount(t, e, jordan, "Everyday", "checking", 300000)
	water := syncedTx(t, e, checking, "2026-11-14", -4500, "CITY WATER")
	// Internet was due in the last period and cost 5% more: still listed.
	internet := syncedTx(t, e, checking, "2026-11-09", -21000, "FIBER NET")
	for _, x := range []map[string]any{
		{"postedOn": "2026-11-16", "amountCents": -4500, "description": "Water", "repeat": "monthly"},
		{"postedOn": "2026-11-10", "amountCents": -20000, "description": "Internet", "repeat": "monthly"},
	} {
		wantStatus(t, e.As(jordan).Do("POST", at("/accounts/%d/expected", checking), x), 201)
	}
	matched := func() []payItemBody {
		t.Helper()
		var out []payItemBody
		for _, it := range panelWith(t, financeDay(t, e, jordan, ""), jordan).ToPay {
			if it.Kind == "bill" && it.BillID != nil && it.Match != nil {
				out = append(out, it)
			}
		}
		return out
	}

	got := matched()
	if len(got) != 2 {
		t.Fatalf("matched items = %+v", got)
	}
	// The open match sorts first.
	in, w := got[0], got[1]
	if in.Name != "Internet" || in.On != "2026-11-10" || in.Amount != 21000 || in.Match == nil || in.Match.State != "different" ||
		in.Match.Difference != -1000 || in.Transaction == nil || in.Transaction.ID != internet {
		t.Fatalf("internet = %+v", in)
	}
	if w.Name != "Water" || w.On != "2026-11-16" || w.Amount != 4500 || w.Covered == nil || !*w.Covered ||
		w.Expected == nil || *w.Expected || w.Overdue == nil || *w.Overdue || w.RefKind != "" || w.RefID != nil ||
		w.Match == nil || w.Match.State != "paid" || w.Match.Expected != -4500 ||
		w.Transaction == nil || w.Transaction.ID != water || w.Transaction.Amount != -4500 ||
		w.Transaction.Match == nil || w.Transaction.Match.State != "paid" {
		t.Fatalf("water = %+v", w)
	}

	// Once answered, a match from the last period leaves step 3.
	wantStatus(t, e.As(jordan).Do("PATCH", at("/transactions/%d/match", internet),
		map[string]any{"acknowledge": true, "amount": "keep"}), 204)
	if got := matched(); len(got) != 1 || got[0].Name != "Water" {
		t.Fatalf("after keep = %+v", got)
	}
}
