package mcp

import (
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/oidctest"
)

type depositResult struct {
	Deposit *struct {
		Amount     string    `json:"amount"`
		From       *int64    `json:"from_account_id"`
		FromName   string    `json:"from_account_name"`
		Person     personOut `json:"person"`
		Mine       bool      `json:"mine"`
		Counts     bool      `json:"counts"`
		Reason     string    `json:"reason"`
		Arrived    string    `json:"arrived"`
		Left       string    `json:"left"`
		Done       bool      `json:"done"`
		MarkedDone bool      `json:"marked_done"`
	} `json:"deposit"`
}

type depositStepResult struct {
	AccountID  int64  `json:"account_id"`
	Name       string `json:"account_name"`
	From       int64  `json:"from_account_id"`
	FromName   string `json:"from_account_name"`
	Amount     string `json:"amount"`
	Left       string `json:"left"`
	Done       bool   `json:"done"`
	MarkedDone bool   `json:"marked_done"`
	Arrived    bool   `json:"arrived"`
}

// depositSeed is Jordan's savings account with $200.00, which Casey can view, and a checking
// account that only Jordan sees. Jordan's finance days are the 1st and the 15th.
func (h *harness) depositSeed(changes bool) (jordan, casey money.PersonID, savings, from int64) {
	h.t.Helper()
	jordan, casey = h.person(oidctest.Jordan, true, changes), h.person(oidctest.Casey, true, changes)
	savings = h.manual(jordan, "Rainy day", accounts.KindSavings, 20000)
	from = h.manual(jordan, "Everyday", accounts.KindChecking, 100000)
	h.share(jordan, savings, casey, accounts.RightsView)
	if err := h.Accounts.SetFinanceDays(h.t.Context(), jordan, []int{1, 15}); err != nil {
		h.t.Fatal(err)
	}
	return jordan, casey, savings, from
}

func TestSetSavingsDepositTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan, _, savings, from := h.depositSeed(true)
	cs, caseys := h.writer(oidctest.Jordan), h.writer(oidctest.Casey)
	call := func(cs *sdk.ClientSession, args map[string]any) *sdk.CallToolResult {
		t.Helper()
		args["account_id"] = savings
		return callTool(t, cs, "set_savings_deposit", args)
	}
	read := func(cs *sdk.ClientSession) depositResult {
		t.Helper()
		var out depositResult
		decode(t, callTool(t, cs, "get_savings", map[string]any{"account_id": savings}), &out)
		return out
	}
	if d := read(cs).Deposit; d != nil {
		t.Fatalf("deposit before one is set = %+v", d)
	}
	set := map[string]any{"action": "set", "amount": "150.00", "from_account_id": from}
	wantError(t, call(caseys, set), "Your rights on this account do not allow this.")
	wantErrorPrefix(t, call(cs, map[string]any{"action": "set", "from_account_id": from}), "amount: ")
	wantErrorPrefix(t, call(cs, map[string]any{"action": "set", "amount": "150.00"}), "from_account_id: ")
	wantErrorPrefix(t, call(cs, map[string]any{"action": "remove", "amount": "150.00"}), "amount: Action remove does not take")
	wantError(t, call(cs, map[string]any{"action": "done"}), "done: Choose true or false.")
	wantError(t, call(cs, map[string]any{"action": "dismiss"}), "kind: Choose raise or correct.")

	var done struct {
		Action string `json:"action"`
		Done   bool   `json:"done"`
	}
	if decode(t, call(cs, set), &done); done.Action != "set" || !done.Done {
		t.Fatalf("set = %+v", done)
	}
	d := read(cs).Deposit
	if d == nil || d.Amount != "150.00" || d.From == nil || *d.From != from || d.FromName != "Everyday" || d.Person.Name != "Jordan" || !d.Mine ||
		!d.Counts || d.Reason != "" || d.Arrived != "0.00" || d.Left != "150.00" || d.Done || d.MarkedDone {
		t.Fatalf("deposit = %+v", d)
	}
	// Casey sees the deposit, and not the account it comes from.
	if d := read(caseys).Deposit; d == nil || d.Amount != "150.00" || d.From != nil || d.FromName != "" || d.Mine {
		t.Fatalf("Casey's deposit = %+v", d)
	}

	// The finance day and the overview list it, with what is left.
	var fd struct {
		Panels []struct {
			Deposits  []depositStepResult `json:"deposits"`
			LookAhead struct {
				Points []struct {
					Changes []struct {
						Kind  string `json:"kind"`
						RefID int64  `json:"ref_id"`
					} `json:"changes"`
				} `json:"points"`
			} `json:"look_ahead"`
		} `json:"panels"`
	}
	decode(t, callTool(t, cs, "get_finance_day", nil), &fd)
	want := depositStepResult{AccountID: savings, Name: "Rainy day", From: from, FromName: "Everyday", Amount: "150.00", Left: "150.00"}
	var steps []depositStepResult
	moves := false
	for _, p := range fd.Panels {
		steps = append(steps, p.Deposits...)
		for _, pt := range p.LookAhead.Points {
			for _, c := range pt.Changes {
				moves = moves || c.Kind == "deposit" && c.RefID == savings
			}
		}
	}
	if !slices.Equal(steps, []depositStepResult{want}) || !moves {
		t.Fatalf("steps = %+v, in the look-ahead %v, want %+v", steps, moves, want)
	}

	decode(t, call(cs, map[string]any{"action": "done", "done": true}), &done)
	want.Left, want.Done, want.MarkedDone = "0.00", true, true
	var o struct {
		Deposits []depositStepResult `json:"deposits"`
		Left     string              `json:"left_after_due"`
	}
	if decode(t, callTool(t, cs, "overview", nil), &o); !slices.Equal(o.Deposits, []depositStepResult{want}) || o.Left != "1200.00" {
		t.Fatalf("overview = %+v, want %+v", o, want)
	}
	decode(t, call(cs, map[string]any{"action": "done", "done": false}), &done)
	if d := read(cs).Deposit; d.Done || d.MarkedDone {
		t.Fatalf("no longer done = %+v", d)
	}
	if _, err := h.Accounts.AddEntry(t.Context(), jordan, savings, accounts.EntryInput{PostedOn: day("2026-11-15"), Amount: 15000, Description: "Transfer"}); err != nil {
		t.Fatal(err)
	}
	if decode(t, callTool(t, cs, "overview", nil), &o); len(o.Deposits) != 1 || !o.Deposits[0].Arrived {
		t.Fatalf("after the money arrived = %+v", o.Deposits)
	}
	decode(t, call(cs, map[string]any{"action": "remove"}), &done)
	if d := read(cs).Deposit; d != nil {
		t.Fatalf("deposit after it was removed = %+v", d)
	}
	wantError(t, call(cs, map[string]any{"action": "remove"}), notFound)
}

func TestDismissDepositSuggestionTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan, _, savings, from := h.depositSeed(true)
	id := h.manual(jordan, "Lamp", accounts.KindPromotion, -50000)
	if err := h.Accounts.SetDetails(t.Context(), jordan, id, accounts.Details{DueDay: 31, PaymentCents: ptr(money.Cents(0)),
		PromoEndOn: ptr(day("2026-12-20")), PostPromoRateBP: ptr(money.RateBP(2499))}); err != nil {
		t.Fatal(err)
	}
	if err := h.Accounts.SetSavingsDeposit(t.Context(), jordan, savings, 5000, from); err != nil {
		t.Fatal(err)
	}
	cs := h.writer(oidctest.Jordan)
	suggested := func() []attentionOut {
		t.Helper()
		var o struct {
			NeedsAttention []attentionOut `json:"needs_attention"`
		}
		decode(t, callTool(t, cs, "overview", nil), &o)
		return slices.DeleteFunc(o.NeedsAttention, func(a attentionOut) bool { return !strings.HasPrefix(a.Kind, "deposit") })
	}
	// $200.00, $50.00 for now and $125.00 on December 1 and 15 pay the $500.00.
	got := suggested()
	if len(got) != 1 {
		t.Fatalf("suggestions = %+v", got)
	}
	if a := got[0]; a.Kind != accounts.KindAttentionDepositRaise || *a.AccountID != savings || a.Amount != "125.00" || a.Expected != "50.00" ||
		a.Count != 1 || a.Predicted || a.FromAccountID == nil || *a.FromAccountID != from {
		t.Fatalf("raise = %+v", a)
	}
	dismiss := func(kind string) *sdk.CallToolResult {
		return callTool(t, cs, "set_savings_deposit", map[string]any{"account_id": savings, "action": "dismiss", "kind": kind})
	}
	wantError(t, dismiss("correct"), "This suggestion no longer shows.")
	var out map[string]any
	decode(t, dismiss("raise"), &out)
	if got := suggested(); len(got) != 0 {
		t.Fatalf("after dismissing = %+v", got)
	}
}

func TestSetPayoffAccountTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan, casey, savings, _ := h.depositSeed(true)
	other := h.manual(jordan, "Other savings", accounts.KindSavings, 1000)
	sofa := h.sofa(jordan)
	h.share(jordan, sofa, casey, accounts.RightsEdit)
	cs, caseys := h.writer(oidctest.Jordan), h.writer(oidctest.Casey)
	type planResult struct {
		Payoff *struct {
			ID     int64  `json:"account_id"`
			Name   string `json:"name"`
			Chosen bool   `json:"chosen"`
		} `json:"payoff_account"`
		Pick *bool `json:"pick_payoff_account"`
	}
	plan := func(cs *sdk.ClientSession) planResult {
		t.Helper()
		var out struct {
			Plans []planResult `json:"promotion_plans"`
		}
		decode(t, callTool(t, cs, "get_loan", map[string]any{"account_id": sofa}), &out)
		if len(out.Plans) != 1 {
			t.Fatalf("plans = %+v", out.Plans)
		}
		return out.Plans[0]
	}
	call := func(cs *sdk.ClientSession, args map[string]any) *sdk.CallToolResult {
		args["account_id"] = sofa
		return callTool(t, cs, "set_payoff_account", args)
	}
	if p := plan(cs); p.Payoff != nil || p.Pick == nil || !*p.Pick {
		t.Fatalf("before a choice = %+v", p)
	}
	wantError(t, call(cs, map[string]any{}), "payoff_account_id: Give the savings account, or clear true.")
	wantError(t, call(cs, map[string]any{"payoff_account_id": other, "clear": true}), "clear: Give payoff_account_id or clear, not both.")
	wantErrorPrefix(t, call(caseys, map[string]any{"payoff_account_id": other}), "payoff_account_id: ")
	wantError(t, call(cs, map[string]any{"payoff_account_id": other, "promotion_id": 9999}), notFound)

	var out map[string]any
	decode(t, call(cs, map[string]any{"payoff_account_id": other}), &out)
	if p := plan(cs); p.Payoff == nil || p.Payoff.ID != other || p.Payoff.Name != "Other savings" || !p.Payoff.Chosen || p.Pick != nil {
		t.Fatalf("chosen = %+v", p)
	}
	if p := plan(caseys); p.Payoff != nil || p.Pick != nil {
		t.Fatalf("Casey, who does not see it = %+v", p)
	}
	decode(t, call(cs, map[string]any{"payoff_account_id": savings}), &out)
	if p := plan(caseys); p.Payoff == nil || p.Payoff.ID != savings {
		t.Fatalf("Casey, who sees it = %+v", p)
	}
	decode(t, call(cs, map[string]any{"clear": true}), &out)
	if p := plan(cs); p.Payoff != nil || p.Pick == nil {
		t.Fatalf("taken back = %+v", p)
	}
}

// TestDepositToolsNeedAllowChanges: neither tool is there, or runs, without Allow changes.
func TestDepositToolsNeedAllowChanges(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan, _, savings, from := h.depositSeed(false)
	sofa := h.sofa(jordan)
	cs := h.connect(h.token(oidctest.Jordan, allScopes...))
	before := h.tableCounts()
	for name, args := range map[string]map[string]any{
		"set_savings_deposit": {"account_id": savings, "action": "set", "amount": "150.00", "from_account_id": from},
		"set_payoff_account":  {"account_id": sofa, "payoff_account_id": savings},
	} {
		if slices.Contains(toolNames(t, cs), name) {
			t.Errorf("%s is listed", name)
		}
		if got := errorText(callTool(t, cs, name, args)); got != string(changesOff) {
			t.Errorf("%s = %q", name, got)
		}
	}
	h.sameCounts("changes off", before)
}
