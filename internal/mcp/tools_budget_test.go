package mcp

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/auth"
	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/oidctest"
	"github.com/ReignBock/myfi/internal/splits"
)

type fdPoint struct {
	On        string `json:"on"`
	Balance   string `json:"balance"`
	Cause     string `json:"cause"`
	Expected  bool   `json:"expected"`
	Predicted bool   `json:"predicted"`
	Changes   []struct {
		Kind      string   `json:"kind"`
		Label     string   `json:"label"`
		AccountID int64    `json:"account_id"`
		RefID     int64    `json:"ref_id"`
		BillID    int64    `json:"bill_id"`
		Dates     []string `json:"dates"`
		Amount    string   `json:"amount"`
		Expected  bool     `json:"expected"`
	} `json:"changes"`
}

type fdTx struct {
	ID          int64  `json:"id"`
	AccountID   int64  `json:"account_id"`
	PostedOn    string `json:"posted_on"`
	Amount      string `json:"amount"`
	Description string `json:"description"`
}

type fdPanel struct {
	Members []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"members"`
	Mine     bool `json:"mine"`
	CanEdit  bool `json:"can_edit"`
	Accounts []struct {
		ID      int64  `json:"id"`
		Name    string `json:"name"`
		Balance string `json:"balance"`
	} `json:"accounts"`
	SpendingAmount       string `json:"spending_amount"`
	PeriodSpendingAmount string `json:"period_spending_amount"`
	DefaultAccountID     *int64 `json:"default_account_id"`
	Summary              struct {
		In                   string `json:"in"`
		Out                  string `json:"out"`
		Spending             string `json:"spending"`
		Bills                string `json:"bills"`
		InTransactions       []fdTx `json:"in_transactions"`
		SpendingTransactions []fdTx `json:"spending_transactions"`
	} `json:"summary"`
	ToPay []struct {
		Kind          string       `json:"kind"`
		On            string       `json:"on"`
		Name          string       `json:"name"`
		Amount        string       `json:"amount"`
		Expected      bool         `json:"expected"`
		Overdue       bool         `json:"overdue"`
		RefKind       string       `json:"ref_kind"`
		RefID         int64        `json:"ref_id"`
		Covered       bool         `json:"covered"`
		TransactionID int64        `json:"transaction_id"`
		BillID        int64        `json:"bill_id"`
		ScheduledOn   string       `json:"scheduled_on"`
		Match         *matchResult `json:"match"`
	} `json:"to_pay"`
	LookAhead *struct {
		Points   []fdPoint `json:"points"`
		Lowest   fdPoint   `json:"lowest"`
		Accounts []struct {
			AccountID int64   `json:"account_id"`
			Lowest    fdPoint `json:"lowest"`
		} `json:"accounts"`
	} `json:"look_ahead"`
	Upcoming *struct {
		Balance      fdPoint `json:"balance"`
		ToPay        string  `json:"to_pay"`
		UnknownCount int     `json:"unknown_count"`
		Pay          string  `json:"pay"`
	} `json:"upcoming"`
}

type fdResult struct {
	FinanceDaysSet bool      `json:"finance_days_set"`
	On             string    `json:"on"`
	PeriodStartOn  string    `json:"period_start_on"`
	PeriodEndOn    string    `json:"period_end_on"`
	NextOn         string    `json:"next_on"`
	LookAheadShown bool      `json:"look_ahead_shown"`
	Panels         []fdPanel `json:"panels"`
	History        []struct {
		ID     int64          `json:"id"`
		Action string         `json:"action"`
		ViaAI  bool           `json:"via_ai"`
		After  map[string]any `json:"after"`
	} `json:"history"`
	NextBefore int64 `json:"next_before"`
}

// budgetSeed is Jordan's Mine panel on the test clock (2026-11-15, finance
// days on the 1st and 15th): checking with pay in and a coffee out, a $500
// spending amount, a monthly salary and a yearly expected bill.
type budgetSeed struct {
	jordan, casey, riley money.PersonID
	checking, joint      int64
	coffee, insurance    int64
}

func (h *harness) budgetSeed() budgetSeed {
	h.t.Helper()
	ctx := context.Background()
	s := budgetSeed{jordan: h.person(oidctest.Jordan, true, true), casey: h.person(oidctest.Casey, true, true),
		riley: h.person(oidctest.Riley, true, true)}
	for _, p := range []money.PersonID{s.jordan, s.casey} {
		if err := h.Accounts.SetFinanceDays(ctx, p, []int{1, 15}); err != nil {
			h.t.Fatal(err)
		}
	}
	s.checking = h.manual(s.jordan, "Everyday checking", accounts.KindChecking, 300000)
	h.entry(s.jordan, s.checking, "2026-11-03", 100000, "Payroll")
	s.coffee = h.entry(s.jordan, s.checking, "2026-11-05", -2500, "Coffee")
	if err := h.Accounts.SetBudget(ctx, s.jordan, []money.PersonID{s.jordan}, ptr(money.Cents(50000)), &s.checking); err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.Accounts.AddPaySource(ctx, s.jordan, s.checking, accounts.PaySourceInput{Name: "Salary",
		Amount: 250000, Schedule: "monthly", Day1: 1, StartOn: day("2026-11-01")}); err != nil {
		h.t.Fatal(err)
	}
	insurance, err := h.Accounts.CreateBill(ctx, s.jordan, accounts.BillInput{Name: "Car insurance", Expected: 12000, FirstOn: day("2026-11-20"),
		Repeat: bills.Yearly, PaidFrom: &s.checking})
	if err != nil {
		h.t.Fatal(err)
	}
	s.insurance = insurance.ID
	// A joint account Jordan shares with Casey, not with Riley.
	s.joint = h.manual(s.jordan, "Joint savings", accounts.KindSavings, 80000)
	h.share(s.jordan, s.joint, s.casey, accounts.RightsEdit)
	h.entry(s.jordan, s.joint, "2026-11-06", -4000, "Hardware store")
	return s
}

func (r fdResult) panel(t *testing.T, members ...money.PersonID) fdPanel {
	t.Helper()
	for _, p := range r.Panels {
		var ids []money.PersonID
		for _, m := range p.Members {
			ids = append(ids, money.PersonID(m.ID))
		}
		if slices.Equal(ids, members) {
			return p
		}
	}
	t.Fatalf("no panel %v in %+v", members, r.Panels)
	return fdPanel{}
}

func TestGetFinanceDayTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	s := h.budgetSeed()
	cs := h.connect(h.token(oidctest.Jordan, "read:accounts"))

	var fd fdResult
	decode(t, callTool(t, cs, "get_finance_day", nil), &fd)
	if !fd.FinanceDaysSet || fd.On != "2026-11-15" || fd.PeriodStartOn != "2026-11-01" || fd.PeriodEndOn != "2026-11-14" ||
		fd.NextOn != "2026-12-01" || !fd.LookAheadShown || len(fd.Panels) != 2 {
		t.Fatalf("finance day = %+v", fd)
	}
	p := fd.panel(t, s.jordan)
	if !p.Mine || !p.CanEdit || len(p.Accounts) != 1 || p.Accounts[0].ID != s.checking || p.SpendingAmount != "500.00" ||
		p.DefaultAccountID == nil || *p.DefaultAccountID != s.checking {
		t.Fatalf("panel = %+v", p)
	}
	if sm := p.Summary; sm.In != "1000.00" || sm.Out != "25.00" || sm.Spending != "25.00" || sm.Bills != "0.00" ||
		len(sm.SpendingTransactions) != 1 || sm.SpendingTransactions[0].ID != s.coffee ||
		sm.SpendingTransactions[0].Amount != "-25.00" || len(sm.InTransactions) != 1 {
		t.Fatalf("summary = %+v", sm)
	}
	if len(p.ToPay) != 1 || p.ToPay[0].Kind != "bill" || p.ToPay[0].Amount != "120.00" || !p.ToPay[0].Expected ||
		p.ToPay[0].BillID != s.insurance || p.ToPay[0].TransactionID != 0 || p.ToPay[0].Name != "Car insurance" {
		t.Fatalf("to pay = %+v", p.ToPay)
	}
	la := p.LookAhead
	if la == nil || len(la.Points) != 25 || len(la.Accounts) != 1 || la.Accounts[0].AccountID != s.checking {
		t.Fatalf("look-ahead = %+v", la)
	}
	first, second := la.Points[0], la.Points[1]
	if first.On != "2026-11-15" || first.Balance != "3475.00" || first.Cause != "Spending Budget" || !first.Expected ||
		len(first.Changes) != 1 || first.Changes[0].Kind != "spending" || first.Changes[0].Amount != "-500.00" {
		t.Fatalf("first point = %+v", first)
	}
	if second.On != "2026-12-01" || second.Balance != "5355.00" || len(second.Changes) != 3 {
		t.Fatalf("second point = %+v", second)
	}
	var kinds []string
	for _, c := range second.Changes {
		kinds = append(kinds, c.Kind)
		if !c.Expected || len(c.Dates) != 1 {
			t.Errorf("change = %+v", c)
		}
	}
	if slices.Sort(kinds); !slices.Equal(kinds, []string{"bill", "pay", "spending"}) {
		t.Errorf("second point changes = %v", kinds)
	}
	if la.Lowest.On == "" || la.Lowest.Balance == "" || la.Lowest.Cause == "" || !la.Lowest.Expected {
		t.Errorf("lowest = %+v", la.Lowest)
	}

	// The joint panel: Jordan and Casey see it, Riley does not.
	if joint := fd.panel(t, s.jordan, s.casey); len(joint.Accounts) != 1 || joint.Accounts[0].ID != s.joint ||
		joint.Summary.Spending != "40.00" {
		t.Errorf("joint panel = %+v", joint)
	}
	var riley fdResult
	decode(t, callTool(t, h.connect(h.token(oidctest.Riley, "read:accounts")), "get_finance_day", nil), &riley)
	if riley.FinanceDaysSet || len(riley.Panels) != 0 {
		t.Errorf("Riley sees %+v", riley)
	}

	// A past finance day has no look-ahead; a later one is refused.
	decode(t, callTool(t, cs, "get_finance_day", map[string]any{"on": "2026-11-10"}), &fd)
	if fd.On != "2026-11-01" || fd.LookAheadShown || fd.panel(t, s.jordan).LookAhead != nil {
		t.Errorf("past finance day = %+v", fd)
	}
	var next fdResult
	decode(t, callTool(t, cs, "get_finance_day", map[string]any{"on": "2026-12-01"}), &next)
	if u := next.panel(t, s.jordan).Upcoming; next.On != "2026-12-01" || next.LookAheadShown || u == nil ||
		u.Balance.Balance != second.Balance || u.ToPay != "0.00" || u.Pay != "2500.00" || u.UnknownCount != 0 {
		t.Errorf("upcoming = %+v", next)
	}
	wantError(t, callTool(t, cs, "get_finance_day", map[string]any{"on": "2026-12-15"}),
		"on: Choose your next finance day or an earlier day.")
	wantError(t, callTool(t, cs, "get_finance_day", map[string]any{"on": "someday"}), "on: Enter a date as YYYY-MM-DD.")

	// A panel's change history, newest first, with amounts as dollars.
	decode(t, callTool(t, cs, "get_finance_day", map[string]any{"history_members": []int64{int64(s.jordan)}}), &fd)
	if len(fd.Panels) != 0 || len(fd.History) < 2 || fd.History[0].ID < fd.History[len(fd.History)-1].ID {
		t.Fatalf("history = %+v", fd)
	}
	var actions []string
	for _, e := range fd.History {
		actions = append(actions, e.Action)
		if e.Action == "budget.amount" && e.After["amount"] != "500.00" {
			t.Errorf("budget.amount record = %v", e.After)
		}
	}
	for _, a := range []string{"budget.amount", "budget.default"} {
		if !slices.Contains(actions, a) {
			t.Errorf("history actions = %v, want %s", actions, a)
		}
	}
	// History mode leaves out finance_days_set, which it does not read.
	var raw map[string]any
	decode(t, callTool(t, cs, "get_finance_day", map[string]any{"history_members": []int64{int64(s.jordan)}}), &raw)
	if _, ok := raw["finance_days_set"]; ok {
		t.Errorf("history has finance_days_set: %v", raw["finance_days_set"])
	}
	decode(t, callTool(t, cs, "get_finance_day", map[string]any{"history_members": []int64{int64(s.jordan)}, "limit": 1}), &fd)
	if len(fd.History) != 1 || fd.NextBefore != fd.History[0].ID {
		t.Errorf("history page = %+v", fd)
	}
	// Riley cannot read Jordan's Mine panel history.
	wantError(t, callTool(t, h.connect(h.token(oidctest.Riley, "read:accounts")), "get_finance_day",
		map[string]any{"history_members": []int64{int64(s.jordan)}}), notFound)
}

// The tool shows the same numbers as the API for the same data.
func TestGetFinanceDayMatchesAPI(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	s := h.budgetSeed()
	h.card(s.jordan)

	r := h.do(http.MethodGet, "/api/v1/finance-day", "", map[string]string{"Cookie": auth.SessionCookie + "=" + h.sessionCookie(s.jordan)})
	if r.Status != http.StatusOK {
		t.Fatalf("API: %d %s", r.Status, r.Body)
	}
	type apiPoint struct {
		On      string `json:"on"`
		Balance int64  `json:"balanceCents"`
		Cause   string `json:"cause"`
	}
	var api struct {
		On     string `json:"on"`
		Panels []struct {
			Members []struct {
				ID int64 `json:"id"`
			} `json:"members"`
			RawSummary struct {
				In       int64 `json:"inCents"`
				Out      int64 `json:"outCents"`
				Spending int64 `json:"spendingCents"`
				Bills    int64 `json:"billsCents"`
			} `json:"summary"`
			ToPay []struct {
				Amount int64 `json:"amountCents"`
			} `json:"toPay"`
			LookAhead struct {
				Points []apiPoint `json:"points"`
				Lowest apiPoint   `json:"lowest"`
			} `json:"lookAhead"`
		} `json:"panels"`
	}
	if err := json.Unmarshal([]byte(r.Body), &api); err != nil {
		t.Fatal(err)
	}
	var fd fdResult
	decode(t, callTool(t, h.connect(h.token(oidctest.Jordan, "read:accounts")), "get_finance_day", nil), &fd)
	if fd.On != api.On || len(fd.Panels) != len(api.Panels) || len(fd.Panels) == 0 {
		t.Fatalf("tool %+v, API %+v", fd, api)
	}
	dollars := func(c int64) string { return money.FormatDollars(money.Cents(c)) }
	for i, ap := range api.Panels {
		p := fd.Panels[i]
		if len(p.Members) != len(ap.Members) || p.Members[0].ID != ap.Members[0].ID {
			t.Fatalf("panel %d members: %+v, API %+v", i, p.Members, ap.Members)
		}
		sm := ap.RawSummary
		if p.Summary.In != dollars(sm.In) || p.Summary.Out != dollars(sm.Out) || p.Summary.Spending != dollars(sm.Spending) ||
			p.Summary.Bills != dollars(sm.Bills) {
			t.Errorf("panel %d summary %+v, API %+v", i, p.Summary, sm)
		}
		if len(p.ToPay) != len(ap.ToPay) {
			t.Errorf("panel %d to pay %d, API %d", i, len(p.ToPay), len(ap.ToPay))
		} else {
			for k := range ap.ToPay {
				if p.ToPay[k].Amount != dollars(ap.ToPay[k].Amount) {
					t.Errorf("panel %d to pay %d: %s, API %d", i, k, p.ToPay[k].Amount, ap.ToPay[k].Amount)
				}
			}
		}
		if p.LookAhead == nil || len(p.LookAhead.Points) != len(ap.LookAhead.Points) {
			t.Fatalf("panel %d look-ahead %+v, API %d points", i, p.LookAhead, len(ap.LookAhead.Points))
		}
		for k, pt := range ap.LookAhead.Points {
			if got := p.LookAhead.Points[k]; got.On != pt.On || got.Balance != dollars(pt.Balance) || got.Cause != pt.Cause {
				t.Errorf("panel %d point %d: %+v, API %+v", i, k, got, pt)
			}
		}
		if lw, al := p.LookAhead.Lowest, ap.LookAhead.Lowest; lw.On != al.On || lw.Balance != dollars(al.Balance) || lw.Cause != al.Cause {
			t.Errorf("panel %d lowest %+v, API %+v", i, lw, al)
		}
	}
}

type budgetResult struct {
	Panel *struct {
		Members          []int64 `json:"members"`
		SpendingAmount   string  `json:"spending_amount"`
		DefaultAccountID *int64  `json:"default_account_id"`
	} `json:"panel"`
	PaySource *struct {
		ID        int64  `json:"id"`
		AccountID int64  `json:"account_id"`
		Name      string `json:"name"`
		Amount    string `json:"amount"`
		Schedule  string `json:"schedule"`
		Day1      int    `json:"day1"`
		Day2      int    `json:"day2"`
		StartOn   string `json:"start_on"`
		StoppedOn string `json:"stopped_on"`
	} `json:"pay_source"`
	Removed bool `json:"removed"`
}

func TestSaveBudgetSet(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	h.person(oidctest.Casey, true, true)
	checking := h.manual(jordan, "Everyday checking", accounts.KindChecking, 100000)
	savings := h.manual(jordan, "Rainy day", accounts.KindSavings, 50000)
	cs := h.writer(oidctest.Jordan)
	set := func(cs *sdk.ClientSession, args map[string]any) *sdk.CallToolResult {
		args["action"] = "set"
		if _, ok := args["members"]; !ok {
			args["members"] = []int64{int64(jordan)}
		}
		return callTool(t, cs, "save_budget", args)
	}

	var out budgetResult
	decode(t, set(cs, map[string]any{"spending_amount": "$1,200", "default_account_id": checking}), &out)
	if out.Panel == nil || out.Panel.SpendingAmount != "1200.00" || out.Panel.DefaultAccountID == nil ||
		*out.Panel.DefaultAccountID != checking || !slices.Equal(out.Panel.Members, []int64{int64(jordan)}) {
		t.Fatalf("set = %+v", out.Panel)
	}
	// R5: an omitted field keeps its value.
	decode(t, set(cs, map[string]any{"spending_amount": "900"}), &out)
	if out.Panel.SpendingAmount != "900.00" || out.Panel.DefaultAccountID == nil || *out.Panel.DefaultAccountID != checking {
		t.Errorf("amount only = %+v", out.Panel)
	}
	decode(t, set(cs, map[string]any{"default_account_id": savings}), &out)
	if out.Panel.SpendingAmount != "900.00" || *out.Panel.DefaultAccountID != savings {
		t.Errorf("default only = %+v", out.Panel)
	}
	// 0 clears the default.
	decode(t, set(cs, map[string]any{"default_account_id": 0}), &out)
	if out.Panel.SpendingAmount != "900.00" || out.Panel.DefaultAccountID != nil {
		t.Errorf("cleared = %+v", out.Panel)
	}
	h.wantAI("budget_history", "budget.amount", "budget.default")

	wantError(t, set(cs, map[string]any{"spending_amount": "lots"}),
		"spending_amount: Write the amount in dollars, like 1234.56, without a sign.")
	wantError(t, set(cs, map[string]any{"default_account_id": 999999}),
		"default_account_id: Choose a checking or savings account in this panel.")
	wantError(t, set(cs, map[string]any{"members": []int64{}}), "members: Choose the panel's people.")
	wantError(t, set(h.writer(oidctest.Casey), map[string]any{"spending_amount": "1"}), notFound)
	wantEnum(t, callTool(t, cs, "save_budget", map[string]any{"action": "spend"}), "action", "spend")
}

func TestSaveBudgetPaySources(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	casey := h.person(oidctest.Casey, true, true)
	checking := h.manual(jordan, "Everyday checking", accounts.KindChecking, 100000)
	card := h.card(jordan)
	h.share(jordan, checking, casey, accounts.RightsView)
	cs := h.writer(oidctest.Jordan)
	call := func(cs *sdk.ClientSession, args map[string]any) *sdk.CallToolResult {
		return callTool(t, cs, "save_budget", args)
	}

	var out budgetResult
	decode(t, call(cs, map[string]any{"action": "add_pay", "account_id": checking, "name": "Salary", "amount": "2,500",
		"schedule": "semimonthly", "day1": 20, "day2": 5, "start_on": "2026-11-05"}), &out)
	ps := out.PaySource
	if ps == nil || ps.ID == 0 || ps.AccountID != checking || ps.Name != "Salary" || ps.Amount != "2500.00" ||
		ps.Schedule != "semimonthly" || ps.Day1 != 5 || ps.Day2 != 20 || ps.StartOn != "2026-11-05" || ps.StoppedOn != "" {
		t.Fatalf("added = %+v", ps)
	}
	id := ps.ID
	// Nov 20, 2026 is a Friday, and Dec 5 a Saturday.
	var income struct {
		Sources []struct {
			ID     int64  `json:"id"`
			Next   string `json:"next_on"`
			Closed string `json:"closed_day"`
		} `json:"sources"`
		Month string `json:"month_amount"`
	}
	decode(t, callTool(t, cs, "get_income", nil), &income)
	if len(income.Sources) != 1 || income.Sources[0].ID != id || income.Sources[0].Next != "2026-11-20" ||
		income.Sources[0].Closed != "before" || income.Month != "5000.00" {
		t.Errorf("income = %+v", income)
	}
	// R5: an omitted field keeps its value.
	decode(t, call(cs, map[string]any{"action": "update_pay", "pay_source_id": id, "amount": "2600"}), &out)
	if ps := out.PaySource; ps.Amount != "2600.00" || ps.Name != "Salary" || ps.Schedule != "semimonthly" || ps.Day1 != 5 ||
		ps.Day2 != 20 || ps.StartOn != "2026-11-05" {
		t.Errorf("amount only = %+v", ps)
	}
	decode(t, call(cs, map[string]any{"action": "update_pay", "pay_source_id": id, "stopped_on": "2027-01-01"}), &out)
	if out.PaySource.StoppedOn != "2027-01-01" || out.PaySource.Amount != "2600.00" {
		t.Errorf("stopped = %+v", out.PaySource)
	}
	decode(t, call(cs, map[string]any{"action": "update_pay", "pay_source_id": id, "stopped_on": "none"}), &out)
	if out.PaySource.StoppedOn != "" {
		t.Errorf("stop cleared = %+v", out.PaySource)
	}
	// A new schedule takes only the days given with it.
	decode(t, call(cs, map[string]any{"action": "update_pay", "pay_source_id": id, "schedule": "biweekly"}), &out)
	if out.PaySource.Schedule != "biweekly" || out.PaySource.Day1 != 0 || out.PaySource.Day2 != 0 {
		t.Errorf("biweekly = %+v", out.PaySource)
	}
	// The harness's today is 2026-11-15.
	decode(t, call(cs, map[string]any{"action": "update_pay", "pay_source_id": id, "schedule": "weekly", "start_on": "2026-11-12", "closed_day": "keep"}), &out)
	var answered struct {
		Answered bool `json:"answered"`
	}
	decode(t, call(cs, map[string]any{"action": "answer_pay", "pay_source_id": id, "pay_on": "2026-11-12"}), &answered)
	if !answered.Answered {
		t.Error("the pay date is not answered")
	}
	wantError(t, call(cs, map[string]any{"action": "answer_pay", "pay_source_id": id, "pay_on": "2026-11-13"}), "pay_on: This pay has no such date.")
	decode(t, call(cs, map[string]any{"action": "remove_pay", "pay_source_id": id}), &out)
	if !out.Removed {
		t.Errorf("removed = %+v", out)
	}
	var changes struct {
		History []struct {
			Action string `json:"action"`
		} `json:"history"`
	}
	decode(t, callTool(t, cs, "get_income", map[string]any{"history": true}), &changes)
	if n := len(changes.History); n < 3 || changes.History[0].Action != "pay.removed" || changes.History[n-1].Action != "pay.added" {
		t.Errorf("income history = %+v", changes)
	}
	h.wantAI("budget_history", "pay.added", "pay.updated", "pay.missed", "pay.removed")

	add := func(args map[string]any) map[string]any {
		base := map[string]any{"action": "add_pay", "account_id": checking, "name": "Bonus", "amount": "100",
			"schedule": "monthly", "day1": 1, "start_on": "2026-12-01"}
		for k, v := range args {
			base[k] = v
		}
		return base
	}
	wantError(t, call(cs, add(map[string]any{"day1": 40})), "day1: Choose a day from 1 to 31.")
	wantError(t, call(cs, add(map[string]any{"amount": "-5"})), "amount: Write the amount in dollars, like 1234.56, without a sign.")
	wantError(t, call(cs, add(map[string]any{"start_on": "Dec 1"})), "start_on: Enter a date as YYYY-MM-DD.")
	wantError(t, call(cs, add(map[string]any{"account_id": card})), "account_id: Pay arrives in a checking or savings account.")
	wantEnum(t, call(cs, add(map[string]any{"schedule": "daily"})), "schedule", "daily")
	wantError(t, call(h.writer(oidctest.Casey), add(nil)), noRights)
	wantError(t, call(cs, map[string]any{"action": "update_pay", "pay_source_id": id, "amount": "1"}), notFound)
	wantError(t, call(cs, map[string]any{"action": "remove_pay"}), "pay_source_id: Choose the pay source.")
}

func TestSaveEntryRepeatAndHandled(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	casey := h.person(oidctest.Casey, true, true)
	checking := h.manual(jordan, "Everyday checking", accounts.KindChecking, 100000)
	h.share(jordan, checking, casey, accounts.RightsView)
	manualTx := h.entry(jordan, checking, "2026-11-10", -4599, "Grocer")
	cs := h.writer(oidctest.Jordan)
	type result struct {
		Transaction *struct {
			ID       int64  `json:"id"`
			PostedOn string `json:"posted_on"`
			Repeat   string `json:"repeat"`
		} `json:"transaction"`
		Handled bool `json:"handled"`
	}

	var out result
	decode(t, callTool(t, cs, "save_entry", map[string]any{"action": "add_expected", "account_id": checking,
		"posted_on": "2026-11-12", "amount": "80", "description": "Refund", "repeat": "monthly"}), &out)
	if out.Transaction == nil || out.Transaction.Repeat != "monthly" {
		t.Fatalf("added = %+v", out.Transaction)
	}
	refund := out.Transaction.ID
	// Changing without repeat keeps it.
	decode(t, callTool(t, cs, "save_entry", map[string]any{"action": "update", "transaction_id": refund,
		"posted_on": "2026-11-12", "amount": "85", "description": "Refund"}), &out)
	if out.Transaction.Repeat != "monthly" {
		t.Errorf("updated = %+v", out.Transaction)
	}
	decode(t, callTool(t, cs, "save_entry", map[string]any{"action": "handled", "transaction_id": refund}), &out)
	if !out.Handled || out.Transaction != nil {
		t.Errorf("handled = %+v", out)
	}
	var on string
	if err := h.DB.QueryRow(context.Background(), `select posted_on::text from transactions where id = $1`, refund).Scan(&on); err != nil || on != "2026-12-12" {
		t.Errorf("after handled: %q %v", on, err)
	}
	h.wantAI("account_history", "transaction.added", "transaction.changed", "expected.handled")

	wantError(t, callTool(t, cs, "save_entry", map[string]any{"action": "handled", "transaction_id": manualTx}),
		"transaction_id: Only an expected transaction can be marked paid another way.")
	wantError(t, callTool(t, cs, "save_entry", map[string]any{"action": "add", "account_id": checking,
		"posted_on": "2026-11-12", "amount": "-1", "description": "Gum", "repeat": "yearly"}),
		"repeat: Only expected transactions repeat.")
	out.Transaction = nil
	decode(t, callTool(t, cs, "save_entry", map[string]any{"action": "add", "account_id": checking,
		"posted_on": "2026-11-12", "amount": "-1", "description": "Gum", "repeat": "none"}), &out)
	if out.Transaction == nil {
		t.Error("add with repeat none added nothing")
	}
	wantEnum(t, callTool(t, cs, "save_entry", map[string]any{"action": "add_expected", "account_id": checking,
		"posted_on": "2026-11-12", "amount": "-1", "description": "Gum", "repeat": "weekly"}), "repeat", "weekly")
	wantError(t, callTool(t, h.writer(oidctest.Casey), "save_entry", map[string]any{"action": "handled",
		"transaction_id": refund}), noRights)
}

func TestUpdateAccountPaidFrom(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := context.Background()
	jordan := h.person(oidctest.Jordan, true, true)
	casey := h.person(oidctest.Casey, true, true)
	card := h.card(jordan)
	mine := h.manual(jordan, "Everyday checking", accounts.KindChecking, 100000)
	theirs := h.manual(casey, "Casey checking", accounts.KindChecking, 100000)
	h.share(casey, theirs, jordan, accounts.RightsEdit)
	cs := h.writer(oidctest.Jordan)
	setDetails := func(extra map[string]any) *sdk.CallToolResult {
		details := map[string]any{"due_day": 10, "rate": "24.99", "min_payment": "35"}
		for k, v := range extra {
			details[k] = v
		}
		return callTool(t, cs, "update_account", map[string]any{"account_id": card, "action": "set_details", "details": details})
	}
	paidFrom := func() *int64 {
		var id *int64
		if err := h.DB.QueryRow(ctx, `select paid_from_account_id from account_details where account_id = $1`, card).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}

	var acct struct {
		Details *struct {
			PaidFromAccountID *int64 `json:"paid_from_account_id"`
		} `json:"details"`
	}
	decode(t, setDetails(map[string]any{"paid_from_account_id": mine}), &struct{}{})
	decode(t, callTool(t, cs, "get_account", map[string]any{"account_id": card}), &acct)
	if acct.Details == nil || acct.Details.PaidFromAccountID == nil || *acct.Details.PaidFromAccountID != mine {
		t.Errorf("details = %+v", acct.Details)
	}
	h.wantAI("account_history", "details.set")
	wantError(t, setDetails(map[string]any{"paid_from_account_id": card}),
		"details.paid_from_account_id: Choose a visible checking or savings account in US dollars that you can edit.")

	// R13: once Casey stops sharing, Jordan keeps the paying account unless
	// they clear it on purpose.
	decode(t, setDetails(map[string]any{"paid_from_account_id": theirs}), &struct{}{})
	h.share(casey, theirs, jordan, "")
	decode(t, setDetails(map[string]any{"min_payment": "40"}), &struct{}{})
	if id := paidFrom(); id == nil || *id != theirs {
		t.Errorf("kept = %v", id)
	}
	decode(t, setDetails(map[string]any{"paid_from_clear": true}), &struct{}{})
	if id := paidFrom(); id != nil {
		t.Errorf("cleared = %v", *id)
	}
}

// matchInsurance enters Jordan's car insurance payment of amount cents on
// 2026-11-18 and accepts the suggestion to link it to the car insurance
// bill. It returns the payment.
func (h *harness) matchInsurance(s budgetSeed, amount money.Cents) int64 {
	h.t.Helper()
	ctx := context.Background()
	paid := h.entry(s.jordan, s.checking, "2026-11-18", amount, "Car insurance")
	got, err := h.Accounts.Suggestions(ctx, s.jordan)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, sg := range got {
		if sg.TransactionID == paid && sg.TargetKind == accounts.TargetBill && sg.BillID != nil && *sg.BillID == s.insurance {
			if err := h.Accounts.Accept(ctx, s.jordan, sg.ID); err != nil {
				h.t.Fatal(err)
			}
			return paid
		}
	}
	h.t.Fatalf("no suggestion to match the car insurance: %+v", got)
	return 0
}

type matchResult struct {
	Description string `json:"description"`
	ExpectedOn  string `json:"expected_on"`
	Expected    string `json:"expected"`
	Difference  string `json:"difference"`
	Repeat      string `json:"repeat"`
	Automatic   bool   `json:"automatic"`
	State       string `json:"state"`
	Undoable    *bool  `json:"undoable"`
}

func TestGetFinanceDayListsMatched(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	s := h.budgetSeed()
	paid := h.matchInsurance(s, -12000)
	cs := h.connect(h.token(oidctest.Jordan, "read:accounts"))
	var fd fdResult
	decode(t, callTool(t, cs, "get_finance_day", nil), &fd)
	var found bool
	for _, it := range fd.panel(t, s.jordan).ToPay {
		if it.Match == nil {
			continue
		}
		found = true
		m := it.Match
		if it.Kind != "bill" || it.BillID != s.insurance || it.ScheduledOn != "2026-11-20" || it.On != "2026-11-20" || it.Name != "Car insurance" || it.Amount != "120.00" || it.TransactionID != paid ||
			!it.Covered || it.Expected || it.RefKind != "" || m == nil || m.State != "paid" || m.Expected != "-120.00" ||
			m.Difference != "0.00" || m.Repeat != "yearly" || m.Automatic || m.Undoable == nil || !*m.Undoable {
			t.Errorf("paid bill = %+v, match %+v", it, m)
		}
	}
	if !found {
		t.Errorf("step 3 lists no paid bill: %+v", fd.panel(t, s.jordan).ToPay)
	}
}

// TestFinanceDayNamesAMovedDueDate: the finance day gives the two values that
// link_transaction takes, also for a due date that moved to another day.
func TestFinanceDayNamesAMovedDueDate(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	s := h.budgetSeed()
	h.setAI(s.jordan, true, true)
	if _, err := h.Accounts.UpdateDue(context.Background(), s.jordan, s.insurance, day("2026-11-20"), accounts.DueInput{On: ptr(day("2026-11-23"))}); err != nil {
		t.Fatal(err)
	}
	cs := h.writer(oidctest.Jordan)
	var fd fdResult
	decode(t, callTool(t, cs, "get_finance_day", nil), &fd)
	items := fd.panel(t, s.jordan).ToPay
	i := 0
	for i < len(items) && items[i].BillID != s.insurance {
		i++
	}
	if i == len(items) || items[i].On != "2026-11-23" || items[i].ScheduledOn != "2026-11-20" {
		t.Fatalf("to pay = %+v", items)
	}
	paid := h.entry(s.jordan, s.checking, "2026-11-23", -12000, "INSURANCE CO")
	args := map[string]any{"action": "bill", "transaction_id": paid, "bill_id": items[i].BillID, "scheduled_on": items[i].ScheduledOn}
	var out struct {
		Linked bool `json:"linked"`
	}
	decode(t, callTool(t, cs, "link_transaction", args), &out)
	if !out.Linked {
		t.Error("not linked")
	}
}

// TestFinanceDayKeepsBillsApart: two private bills with one name are two changes
// of the look-ahead, and both are named.
func TestFinanceDayKeepsBillsApart(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	s := h.budgetSeed()
	ids := []int64{s.insurance}
	second, err := h.Accounts.CreateBill(context.Background(), s.jordan, accounts.BillInput{Name: "Car insurance", Expected: 9000,
		FirstOn: day("2026-11-21"), Repeat: bills.Yearly, PaidFrom: &s.checking})
	if err != nil {
		t.Fatal(err)
	}
	ids = append(ids, second.ID)
	var fd fdResult
	decode(t, callTool(t, h.connect(h.token(oidctest.Jordan, "read:accounts")), "get_finance_day", nil), &fd)
	got := map[int64]string{}
	for _, c := range fd.panel(t, s.jordan).LookAhead.Points[1].Changes {
		if c.Kind == "bill" {
			got[c.BillID] = c.Amount
		}
	}
	if len(got) != 2 || got[ids[0]] != "-120.00" || got[ids[1]] != "-90.00" {
		t.Fatalf("bills %v changed %v", ids, got)
	}
}

// TestOverdueBillAlert: overview names an overdue bill to its owner, and a
// split one to its payer alone.
func TestOverdueBillAlert(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := context.Background()
	s := h.budgetSeed()
	in := accounts.BillInput{Name: "Phone", Expected: 6500, FirstOn: day("2026-11-10"), Repeat: bills.Never, PaidFrom: &s.joint}
	private, err := h.Accounts.CreateBill(ctx, s.jordan, in)
	if err != nil {
		t.Fatal(err)
	}
	h.share(s.jordan, s.joint, s.riley, accounts.RightsEdit)
	g, err := h.Splits.CreateGroup(ctx, s.jordan, "House")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Splits.AddMember(ctx, s.jordan, g.ID, s.casey); err != nil {
		t.Fatal(err)
	}
	bt, err := h.Splits.CreateBillType(ctx, s.jordan, g.ID, "Water", []money.Portion{{Person: s.jordan, BP: 5000}, {Person: s.casey, BP: 5000}})
	if err != nil {
		t.Fatal(err)
	}
	in.Name, in.Split = "Water Co", &splits.SplitInput{GroupID: g.ID, BillTypeID: bt.ID, Payer: s.jordan}
	split, err := h.Accounts.CreateBill(ctx, s.jordan, in)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		who  oidctest.User
		want map[int64]int64
	}{
		{oidctest.Jordan, map[int64]int64{private.ID: 0, split.ID: g.ID}},
		{oidctest.Casey, map[int64]int64{private.ID: 0}},
		{oidctest.Riley, map[int64]int64{private.ID: 0}},
	} {
		var out struct {
			NeedsAttention []attentionOut `json:"needs_attention"`
		}
		res := callTool(t, h.writer(c.who), "overview", nil)
		decode(t, res, &out)
		got := map[int64]int64{}
		for _, a := range out.NeedsAttention {
			if a.Kind != accounts.KindAttentionBill {
				continue
			}
			got[*a.BillID] = 0
			if a.GroupID != nil {
				got[*a.BillID] = *a.GroupID
			}
			if (a.EntryID != nil) != (a.GroupID != nil) {
				t.Errorf("%s reads %+v", c.who.Name, a)
			}
			if a.EntryID != nil {
				// entry_id opens the payment in get_month.
				var view getMonthOut
				decode(t, callTool(t, h.writer(c.who), "get_month", map[string]any{"group_id": *a.GroupID, "entry_id": *a.EntryID}), &view)
				if view.Entry == nil || view.Entry.Name != "Water Co" {
					t.Errorf("get_month shows %+v", view.Entry)
				}
			}
			if a.Level != accounts.LevelAlert || a.On != "2026-11-10" || a.Amount != "65.00" || a.Name == "" {
				t.Errorf("%s reads %+v", c.who.Name, a)
			}
		}
		if !maps.Equal(got, c.want) {
			t.Errorf("%s has alerts %v, want %v", c.who.Name, got, c.want)
		}
	}
	// Riley sees the account, not the group.
	var fd fdResult
	if err := h.Accounts.SetFinanceDays(ctx, s.riley, []int{1, 15}); err != nil {
		t.Fatal(err)
	}
	decode(t, callTool(t, h.connect(h.token(oidctest.Riley, "read:accounts")), "get_finance_day", nil), &fd)
	var found bool
	for _, it := range fd.panel(t, s.jordan, s.casey, s.riley).ToPay {
		if it.Name == "Water Co" || it.BillID == split.ID {
			t.Errorf("Riley reads %+v", it)
		}
		found = found || it.Name == accounts.LabelSplitBill && it.BillID == 0 && it.Amount == "65.00"
	}
	if !found {
		t.Errorf("Riley has no Split bill: %+v", fd.Panels)
	}
}

// TestBillAmountsNameTheirCurrency: overview and list_suggestions say that the amounts
// of a bill paid in euros are in euros.
func TestBillAmountsNameTheirCurrency(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, false)
	euros := h.manual(jordan, "Lisbon", accounts.KindChecking, 100000)
	h.exec(`update accounts set currency = 'EUR' where id = $1`, euros)
	for name, on := range map[string]string{"Flat": "2026-11-10", "Phone": "2026-11-14"} {
		if _, err := h.Accounts.CreateBill(context.Background(), jordan, accounts.BillInput{Name: name, Expected: 6500,
			FirstOn: day(on), Repeat: bills.Never, PaidFrom: &euros}); err != nil {
			t.Fatal(err)
		}
	}
	h.exec(`delete from suggestions`)
	h.exec(`insert into suggestions (transaction_id, person_id, target_kind, target_id, score)
		select $1, $2, 'bill', d.id, 90 from bill_dues d join bills b on b.id = d.bill_id where b.name = 'Phone'`,
		h.entry(jordan, euros, "2026-11-01", -6000, "TRAM"), int64(jordan))
	cs := h.connect(h.token(oidctest.Jordan, "read:splits", "read:accounts"))

	var waiting struct {
		NeedsAttention []struct {
			Kind     string `json:"kind"`
			Name     string `json:"name"`
			Currency string `json:"currency"`
		} `json:"needs_attention"`
	}
	decode(t, callTool(t, cs, "overview", nil), &waiting)
	got := map[string]string{}
	for _, a := range waiting.NeedsAttention {
		got[a.Kind+" "+a.Name] = a.Currency
	}
	if want := map[string]string{"bill Flat": "EUR", "bill Phone": "EUR"}; !maps.Equal(got, want) {
		t.Errorf("needs attention = %v, want %v", got, want)
	}
	var out struct {
		Suggestions []struct {
			TargetName string `json:"target_name"`
			Currency   string `json:"currency"`
		} `json:"suggestions"`
	}
	decode(t, callTool(t, cs, "list_suggestions", nil), &out)
	if len(out.Suggestions) != 1 || out.Suggestions[0].TargetName != "Phone" || out.Suggestions[0].Currency != "EUR" {
		t.Errorf("suggestions = %+v", out.Suggestions)
	}
}
