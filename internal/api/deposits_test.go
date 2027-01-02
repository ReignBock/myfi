package api_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ReignBock/myfi/internal/api/apitest"
	"github.com/ReignBock/myfi/internal/money"
)

type depositBody struct {
	Amount   int64      `json:"amountCents"`
	From     *int64     `json:"fromAccountId"`
	FromName *string    `json:"fromAccountName"`
	Person   personBody `json:"person"`
	Mine     *bool      `json:"mine"`
	Counts   *bool      `json:"counts"`
	Reason   *string    `json:"reason"`
	Period   *struct {
		Arrived int64 `json:"arrivedCents"`
		Left    int64 `json:"leftCents"`
		Done    *bool `json:"done"`
		Ticked  *bool `json:"ticked"`
	} `json:"period"`
}

type depositStepBody struct {
	AccountID   int64  `json:"accountId"`
	AccountName string `json:"accountName"`
	From        int64  `json:"fromAccountId"`
	FromName    string `json:"fromAccountName"`
	Amount      int64  `json:"amountCents"`
	Left        int64  `json:"leftCents"`
	Done        bool   `json:"done"`
	Ticked      bool   `json:"ticked"`
	Arrived     bool   `json:"arrived"`
}

// depositSeed is Jordan's savings account "Rainy day" with $500.00, which Casey can view and
// Riley can edit, and Jordan's checking account "Secret checking", which only Jordan sees.
// Sam sees nothing. Jordan's finance day is the 1st.
type depositSeed struct {
	jordan, casey, riley, sam money.PersonID
	savings, from             int64
}

func newDepositSeed(t *testing.T, e *apitest.Env) depositSeed {
	t.Helper()
	s := depositSeed{jordan: e.Person("Jordan"), casey: e.Person("Casey"), riley: e.Person("Riley"), sam: e.Person("Sam")}
	s.savings = createManual(t, e, s.jordan, "Rainy day", "savings", 50000, "2026-11-15").ID
	// No other number in an answer has the digits of this ID.
	if _, err := e.DB.Exec(t.Context(), `alter sequence accounts_id_seq restart with 987654321`); err != nil {
		t.Fatal(err)
	}
	s.from = createManual(t, e, s.jordan, "Secret checking", "checking", 100000, "2026-11-15").ID
	shareWith(t, e, s.jordan, s.savings, s.casey, "view")
	shareWith(t, e, s.jordan, s.savings, s.riley, "edit")
	setDays(t, e, s.jordan, 1)
	return s
}

func shareWith(t *testing.T, e *apitest.Env, owner money.PersonID, account int64, to money.PersonID, rights string) {
	t.Helper()
	wantStatus(t, e.As(owner).Do("PUT", at("/accounts/%d/shares/%d", account, to), map[string]any{"rights": rights}), 204)
}

func (s depositSeed) path(more string) string {
	return at("/accounts/%d/savings-deposit%s", s.savings, more)
}

// set sets Jordan's deposit from Secret checking.
func (s depositSeed) set(t *testing.T, e *apitest.Env, amount int64) {
	t.Helper()
	wantStatus(t, e.As(s.jordan).Do("PUT", s.path(""), map[string]any{"amountCents": amount, "fromAccountId": s.from}), 204)
}

// deposit returns the deposit as a person reads it, nil without one.
func (s depositSeed) deposit(t *testing.T, e *apitest.Env, who money.PersonID) *depositBody {
	t.Helper()
	res := e.As(who).Do("GET", at("/accounts/%d/savings", s.savings), nil)
	wantStatus(t, res, 200)
	var b struct {
		Deposit *depositBody `json:"deposit"`
	}
	res.Decode(&b)
	return b.Deposit
}

// TestSavingsDepositAccess: who can call each operation on a savings account, and with
// which token.
func TestSavingsDepositAccess(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	s := newDepositSeed(t, e)
	rileys := createManual(t, e, s.riley, "Riley's checking", "checking", 100000, "2026-11-15").ID
	s.set(t, e, 20000)
	card, promo := storeCard(t, e, s.jordan)
	shareWith(t, e, s.jordan, card, s.casey, "view")
	shareWith(t, e, s.jordan, card, s.riley, "edit")

	ops := []struct {
		name, method, path string
		body               any
		view, edit, owner  int // the status for a view share, an edit share and the owner
	}{
		{"tick", "PUT", s.path("/done"), map[string]any{"done": true}, 403, 403, 204},
		{"dismiss", "POST", s.path("/dismiss"), map[string]any{"kind": "raise"}, 409, 409, 409},
		{"payoff account", "PUT", at("/accounts/%d/payoff-account", card), map[string]any{"promotionId": promo.ID, "payoffAccountId": s.savings}, 403, 204, 204},
		{"set", "PUT", s.path(""), map[string]any{"amountCents": 15000, "fromAccountId": rileys}, 403, 204, 422},
		{"remove", "DELETE", s.path(""), nil, 403, 204, 404},
	}
	for _, op := range ops {
		status := func(who string, c *apitest.Client, want int) {
			t.Helper()
			if res := c.Do(op.method, op.path, op.body); res.Status != want {
				t.Errorf("%s by %s = %d, want %d: %s", op.name, who, res.Status, want, res.Body)
			}
		}
		status("nobody", e.Anonymous(), 401)
		status("an administrator", e.AsAdmin(), 403)
		for _, scope := range []string{"read:accounts", "read:splits", "write:splits"} {
			status("a token with "+scope, e.AsToken(s.jordan, scope), 403)
		}
		status("a stranger", e.As(s.sam), 404)
		status("a stranger's token", e.AsToken(s.sam, "write:accounts"), 404)
		status("a view share", e.As(s.casey), op.view)
		status("an edit share's token", e.AsToken(s.riley, "write:accounts"), op.edit)
		status("the owner", e.As(s.jordan), op.owner)
	}
}

func TestSavingsDepositFlow(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	s := newDepositSeed(t, e)
	if d := s.deposit(t, e, s.jordan); d != nil {
		t.Fatalf("deposit before one is set = %+v", d)
	}
	for field, body := range map[string]map[string]any{
		"amountCents":   {"amountCents": 0, "fromAccountId": s.from},
		"fromAccountId": {"amountCents": 20000, "fromAccountId": s.savings},
	} {
		if p := wantProblem(t, e.As(s.jordan).Do("PUT", s.path(""), body), 422); p.Field != field {
			t.Errorf("field = %q, want %q", p.Field, field)
		}
	}
	// Riley can edit the savings account, and cannot take the money from one unseen.
	if p := wantProblem(t, e.As(s.riley).Do("PUT", s.path(""), map[string]any{"amountCents": 20000, "fromAccountId": s.from}), 422); p.Field != "fromAccountId" {
		t.Errorf("from an unseen account: field = %q", p.Field)
	}
	wantProblem(t, e.As(s.jordan).Do("PUT", at("/accounts/%d/savings-deposit", s.from), map[string]any{"amountCents": 20000, "fromAccountId": s.from}), 409)
	wantProblem(t, e.As(s.jordan).Do("PUT", s.path("/done"), map[string]any{"done": true}), 404)

	s.set(t, e, 20000)
	wantStatus(t, e.As(s.jordan).Do("POST", at("/accounts/%d/entries", s.savings), map[string]any{"postedOn": "2026-11-15", "amountCents": 5000, "description": "Transfer"}), 201)
	d := s.deposit(t, e, s.jordan)
	if d == nil || d.Amount != 20000 || d.From == nil || *d.From != s.from || d.FromName == nil || *d.FromName != "Secret checking" ||
		d.Person.ID != int64(s.jordan) || d.Person.Name != "Jordan" || !isTrue(d.Mine) || !isTrue(d.Counts) || d.Reason != nil ||
		d.Period == nil || d.Period.Arrived != 5000 || d.Period.Left != 15000 || !isFalse(d.Period.Done) || !isFalse(d.Period.Ticked) {
		t.Fatalf("deposit = %+v", d)
	}
	wantStatus(t, e.As(s.jordan).Do("PUT", s.path("/done"), map[string]any{"done": true}), 204)
	// Nothing in the body keeps the mark.
	for _, body := range []map[string]any{{}, {"done": nil}} {
		wantProblem(t, e.As(s.jordan).Do("PUT", s.path("/done"), body), 400)
	}
	if p := s.deposit(t, e, s.jordan).Period; p.Left != 0 || !isTrue(p.Done) || !isTrue(p.Ticked) || p.Arrived != 5000 {
		t.Fatalf("ticked = %+v", p)
	}
	wantStatus(t, e.As(s.jordan).Do("PUT", s.path("/done"), map[string]any{"done": false}), 204)
	if p := s.deposit(t, e, s.jordan).Period; p.Left != 15000 || !isFalse(p.Ticked) {
		t.Fatalf("no longer ticked = %+v", p)
	}

	scalar(t, e, `with gone as (delete from finance_days where person_id = $1 returning 1) select count(*) from gone`, int64(s.jordan))
	if d := s.deposit(t, e, s.jordan); !isFalse(d.Counts) || d.Reason == nil || *d.Reason != "no-finance-days" || d.Period != nil {
		t.Fatalf("without finance days = %+v", d)
	}
	hide := func(hidden bool) {
		t.Helper()
		wantStatus(t, e.As(s.jordan).Do("PATCH", at("/accounts/%d", s.from), map[string]any{"hidden": hidden}), 200)
	}
	hide(true)
	if d := s.deposit(t, e, s.jordan); !isFalse(d.Counts) || d.Reason == nil || *d.Reason != "hidden" {
		t.Fatalf("with a hidden From account = %+v", d)
	}
	// Casey, who cannot see the From account, reads that the deposit does not count, and no more.
	if d := s.deposit(t, e, s.casey); !isFalse(d.Counts) || d.Reason != nil || d.Period != nil || d.From != nil {
		t.Fatalf("Casey's with a hidden From account = %+v", d)
	}
	hide(false)
	wantProblem(t, e.As(s.jordan).Do("PUT", s.path("/done"), map[string]any{"done": true}), 409)

	wantStatus(t, e.As(s.jordan).Do("DELETE", s.path(""), nil), 204)
	if d := s.deposit(t, e, s.jordan); d != nil {
		t.Fatalf("deposit after it was removed = %+v", d)
	}
	wantProblem(t, e.As(s.jordan).Do("DELETE", s.path(""), nil), 404)
}

// TestFromAccountStaysHidden: nothing that Casey, who sees only the savings account, can
// read has the ID or the name of the From account.
func TestFromAccountStaysHidden(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	s := newDepositSeed(t, e)
	s.set(t, e, 20000)
	setDays(t, e, s.casey, 1)
	setDays(t, e, s.riley, 1)
	desk(t, e, s.jordan)
	id, name := fmt.Sprint(s.from), "Secret checking"
	reads := []string{at("/accounts/%d/savings", s.savings), at("/finance-day"), at("/finance-day?on=2026-12-01"), at("/overview"), at("/attention"),
		at("/savings-coverage"), at("/accounts/%d/history", s.savings), at("/history"), at("/accounts")}
	for _, path := range reads {
		for who, person := range map[string]money.PersonID{"Casey": s.casey, "Riley": s.riley} {
			res := e.As(person).Do("GET", path, nil)
			wantStatus(t, res, 200)
			if body := string(res.Body); strings.Contains(body, id) || strings.Contains(body, name) {
				t.Errorf("%s reads the From account in %s: %s", who, path, body)
			}
		}
	}
	// Jordan reads it in each place that names it.
	for _, path := range reads[:4] {
		if body := string(e.As(s.jordan).Do("GET", path, nil).Body); !strings.Contains(body, id) || !strings.Contains(body, name) {
			t.Errorf("Jordan does not read the From account in %s: %s", path, body)
		}
	}
	d := s.deposit(t, e, s.casey)
	if d == nil || d.Amount != 20000 || d.From != nil || d.FromName != nil || d.Person.Name != "Jordan" || !isFalse(d.Mine) || !isTrue(d.Counts) {
		t.Fatalf("Casey's deposit = %+v", d)
	}
	var h []struct {
		Action string         `json:"action"`
		After  map[string]any `json:"after"`
	}
	e.As(s.casey).Do("GET", at("/accounts/%d/history", s.savings), nil).Decode(&h)
	if last := h[len(h)-1]; last.Action != "deposit.set" || last.After["fromAccountHidden"] != true || last.After["amountCents"] != float64(20000) ||
		last.After["personId"] != float64(s.jordan) {
		t.Fatalf("Casey's history = %+v", last)
	}
}

func TestDepositOnTheFinanceDay(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	s := newDepositSeed(t, e)
	type stepsBody struct {
		Left   int64 `json:"leftAfterCents"`
		Panels []struct {
			Members  []personBody      `json:"members"`
			Deposits []depositStepBody `json:"deposits"`
		} `json:"panels"`
		Deposits []depositStepBody `json:"deposits"`
	}
	read := func(who money.PersonID, path string) stepsBody {
		t.Helper()
		res := e.As(who).Do("GET", at(path), nil)
		wantStatus(t, res, 200)
		var b stepsBody
		res.Decode(&b)
		return b
	}
	if o := read(s.jordan, "/overview"); o.Deposits == nil || len(o.Deposits) != 0 || o.Left != 150000 {
		t.Fatalf("overview without a deposit = %+v", o)
	}
	s.set(t, e, 20000)
	want := depositStepBody{AccountID: s.savings, AccountName: "Rainy day", From: s.from, FromName: "Secret checking", Amount: 20000, Left: 20000}
	check := func(when string, left int64) {
		t.Helper()
		if o := read(s.jordan, "/overview"); len(o.Deposits) != 1 || o.Deposits[0] != want || o.Left != left {
			t.Fatalf("%s: overview = %+v, want %+v", when, o, want)
		}
		steps := 0
		for _, p := range read(s.jordan, "/finance-day").Panels {
			if p.Deposits == nil {
				t.Fatalf("%s: a panel with no list of deposits", when)
			}
			for _, d := range p.Deposits {
				steps++
				if d != want || len(p.Members) != 1 || p.Members[0].ID != int64(s.jordan) {
					t.Fatalf("%s: step = %+v of %+v, want %+v", when, d, p.Members, want)
				}
			}
		}
		if steps != 1 {
			t.Fatalf("%s: %d steps, want 1", when, steps)
		}
	}
	check("nothing moved", 130000)
	wantStatus(t, e.As(s.jordan).Do("PUT", s.path("/done"), map[string]any{"done": true}), 204)
	want.Left, want.Done, want.Ticked = 0, true, true
	check("ticked", 150000)

	// The look-ahead moves the deposit on each later finance day.
	var out, in bool
	for _, p := range financeDay(t, e, s.jordan, "").Panels {
		for _, pt := range p.LookAhead.Points {
			for _, it := range pt.Items {
				if it.Kind != "deposit" || it.RefID == nil || *it.RefID != s.savings {
					continue
				}
				out = out || *it.AccountID == s.from && it.Amount == -20000
				in = in || *it.AccountID == s.savings && it.Amount == 20000
			}
		}
	}
	if !out || !in {
		t.Fatalf("the look-ahead has the deposit out %v, in %v", out, in)
	}

	// The deposit is Jordan's alone, also for someone who sees both accounts.
	shareWith(t, e, s.jordan, s.from, s.riley, "edit")
	setDays(t, e, s.riley, 1)
	if o := read(s.riley, "/overview"); len(o.Deposits) != 0 {
		t.Fatalf("Riley's overview = %+v", o.Deposits)
	}

	wantStatus(t, e.As(s.jordan).Do("POST", at("/accounts/%d/entries", s.savings), map[string]any{"postedOn": "2026-11-15", "amountCents": 20000, "description": "Transfer"}), 201)
	if o := read(s.jordan, "/overview"); len(o.Deposits) != 1 || !o.Deposits[0].Arrived {
		t.Fatalf("after the money arrived = %+v", o.Deposits)
	}
}

type depositAttentionBody struct {
	Kind      string `json:"kind"`
	Level     string `json:"level"`
	AccountID *int64 `json:"accountId"`
	Amount    *int64 `json:"amountCents"`
	Expected  *int64 `json:"expectedCents"`
	Count     *int   `json:"count"`
	Predicted *bool  `json:"predicted"`
	From      *int64 `json:"fromAccountId"`
}

func depositSuggestions(t *testing.T, e *apitest.Env, who money.PersonID) []depositAttentionBody {
	t.Helper()
	var all, out []depositAttentionBody
	e.As(who).Do("GET", at("/attention"), nil).Decode(&all)
	for _, a := range all {
		if strings.HasPrefix(a.Kind, "deposit") {
			out = append(out, a)
		}
	}
	return out
}

func TestDepositSuggestions(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	s := newDepositSeed(t, e)
	s.set(t, e, 10000)
	is := func(a depositAttentionBody, kind string, amount, expected int64, count int) bool {
		return a.Kind == kind && a.Level == "warning" && a.AccountID != nil && *a.AccountID == s.savings && a.Amount != nil && *a.Amount == amount &&
			a.Expected != nil && *a.Expected == expected && a.Count != nil && *a.Count == count && isFalse(a.Predicted) && a.From != nil && *a.From == s.from
	}

	// $500.00 and $100.00 twice do not pay the $800.00 of the desk.
	d := desk(t, e, s.jordan)
	if got := depositSuggestions(t, e, s.jordan); len(got) != 1 || !is(got[0], "depositRaise", 20000, 10000, 1) {
		t.Fatalf("raise = %+v", got)
	}
	if got := depositSuggestions(t, e, s.riley); len(got) != 0 {
		t.Fatalf("Riley, whose deposit it is not = %+v", got)
	}
	if p := wantProblem(t, e.As(s.jordan).Do("POST", s.path("/dismiss"), map[string]any{"kind": "depositRaise"}), 422); p.Field != "kind" {
		t.Errorf("an unknown kind: field = %q", p.Field)
	}
	wantProblem(t, e.As(s.jordan).Do("POST", s.path("/dismiss"), map[string]any{"kind": "correct"}), 409)
	wantStatus(t, e.As(s.jordan).Do("POST", s.path("/dismiss"), map[string]any{"kind": "raise"}), 204)
	if got := depositSuggestions(t, e, s.jordan); len(got) != 0 {
		t.Fatalf("after dismissing = %+v", got)
	}

	// Without the desk, $150.00 in each of the last three periods is not the $100.00 set.
	wantStatus(t, e.As(s.jordan).Do("DELETE", at("/accounts/%d", d), nil), 204)
	scalar(t, e, `update savings_deposits set set_on = '2026-08-01' returning 0`)
	scalar(t, e, `update person_history set at = '2026-07-01' where person_id = $1 returning 0`, int64(s.jordan))
	for _, on := range []string{"2026-08-03", "2026-09-03", "2026-10-03"} {
		syncedTx(t, e, s.savings, on, 15000, "TRANSFER")
	}
	if got := depositSuggestions(t, e, s.jordan); len(got) != 1 || !is(got[0], "depositCorrect", 15000, 10000, 0) {
		t.Fatalf("correct = %+v", got)
	}
	// Without a deposit there is no amount to compare with, and nobody knows where it came from.
	wantStatus(t, e.As(s.jordan).Do("DELETE", s.path(""), nil), 204)
	if got := depositSuggestions(t, e, s.jordan); len(got) != 1 || got[0].Kind != "depositCorrect" || *got[0].Amount != 15000 || got[0].Expected != nil || got[0].From != nil {
		t.Fatalf("correct without a deposit = %+v", got)
	}
	wantStatus(t, e.As(s.jordan).Do("POST", s.path("/dismiss"), map[string]any{"kind": "correct"}), 204)
	if got := depositSuggestions(t, e, s.jordan); len(got) != 0 {
		t.Fatalf("after dismissing = %+v", got)
	}
}

type planPayoffBody struct {
	PromotionID *int64 `json:"promotionId"`
	Payoff      *struct {
		AccountID int64  `json:"accountId"`
		Name      string `json:"name"`
		Chosen    *bool  `json:"chosen"`
	} `json:"payoffAccount"`
	Pick *bool `json:"pickPayoffAccount"`
}

func TestPayoffAccountEndpoint(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey, riley := e.Person("Jordan"), e.Person("Casey"), e.Person("Riley")
	card, promo := storeCard(t, e, jordan)
	rainy := createManual(t, e, jordan, "Rainy day", "savings", 50000, "2026-11-15").ID
	other := createManual(t, e, jordan, "Other savings", "savings", 50000, "2026-11-15").ID
	shareWith(t, e, jordan, card, casey, "edit")
	shareWith(t, e, jordan, card, riley, "view")
	shareWith(t, e, jordan, rainy, riley, "view")
	path := at("/accounts/%d/payoff-account", card)
	plan := func(who money.PersonID) (planPayoffBody, string) {
		t.Helper()
		res := e.As(who).Do("GET", at("/accounts/%d/promotion-plans", card), nil)
		wantStatus(t, res, 200)
		var plans []planPayoffBody
		res.Decode(&plans)
		if len(plans) != 1 {
			t.Fatalf("plans = %s", res.Body)
		}
		return plans[0], string(res.Body)
	}
	if p, _ := plan(jordan); p.Payoff != nil || !isTrue(p.Pick) {
		t.Fatalf("before a choice = %+v", p)
	}
	before := map[money.PersonID]string{}
	for _, who := range []money.PersonID{casey, riley} {
		if _, before[who] = plan(who); strings.Contains(before[who], "ayoffAccount") {
			t.Fatalf("someone who cannot choose reads %s", before[who])
		}
	}

	wantProblem(t, e.As(jordan).Do("PUT", path, map[string]any{"promotionId": promo.ID}), 400)
	wantProblem(t, e.As(jordan).Do("PUT", path, map[string]any{"payoffAccountId": rainy}), 409)
	wantProblem(t, e.As(jordan).Do("PUT", path, map[string]any{"promotionId": 9999, "payoffAccountId": rainy}), 404)
	for _, acct := range []int64{card, 9999} {
		if p := wantProblem(t, e.As(jordan).Do("PUT", path, map[string]any{"promotionId": promo.ID, "payoffAccountId": acct}), 422); p.Field != "payoffAccountId" {
			t.Errorf("field = %q", p.Field)
		}
	}
	// Casey can edit the card, and cannot choose an account unseen.
	if p := wantProblem(t, e.As(casey).Do("PUT", path, map[string]any{"promotionId": promo.ID, "payoffAccountId": rainy}), 422); p.Field != "payoffAccountId" {
		t.Errorf("an unseen account: field = %q", p.Field)
	}

	wantStatus(t, e.As(jordan).Do("PUT", path, map[string]any{"promotionId": promo.ID, "payoffAccountId": other}), 204)
	if p, _ := plan(jordan); p.PromotionID == nil || p.Payoff == nil || p.Payoff.AccountID != other || p.Payoff.Name != "Other savings" || !isTrue(p.Payoff.Chosen) || p.Pick != nil {
		t.Fatalf("chosen = %+v", p)
	}
	// Those who do not see it read the same as before there was one.
	for _, who := range []money.PersonID{casey, riley} {
		if _, now := plan(who); now != before[who] {
			t.Fatalf("with an unseen payoff account: %s, before it: %s", now, before[who])
		}
	}
	wantStatus(t, e.As(jordan).Do("PUT", path, map[string]any{"promotionId": promo.ID, "payoffAccountId": rainy}), 204)
	if p, _ := plan(riley); p.Payoff == nil || p.Payoff.AccountID != rainy || p.Pick != nil {
		t.Fatalf("Riley, who sees it = %+v", p)
	}
	wantStatus(t, e.As(jordan).Do("PUT", path, map[string]any{"promotionId": promo.ID, "payoffAccountId": nil}), 204)
	if p, _ := plan(jordan); p.Payoff != nil || !isTrue(p.Pick) {
		t.Fatalf("taken back = %+v", p)
	}
}
