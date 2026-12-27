package mcp

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/oidctest"
)

// historyTables are the history tables and the column naming each row's
// action.
var historyTables = map[string]string{"history": "kind", "account_history": "action", "person_history": "action",
	"budget_history": "action", "bill_history": "action"}

// writer is u's session with every scope. u's AI access and Allow changes
// must be on. The first call marks where the test's setup ends: wantAI
// checks only history written after it.
func (h *harness) writer(u oidctest.User) *sdk.ClientSession {
	h.t.Helper()
	if h.aiSince == nil {
		h.aiSince = map[string]int64{}
		for table := range historyTables {
			var last int64
			if err := h.DB.QueryRow(context.Background(), `select coalesce(max(id), 0) from `+table).Scan(&last); err != nil {
				h.t.Fatal(err)
			}
			h.aiSince[table] = last
		}
	}
	return h.connect(h.token(u, allScopes...))
}

// wantAI fails unless table has a row for each action written after setup,
// and every row written after setup carries via_ai: through MCP, nothing is
// recorded without the AI mark.
func (h *harness) wantAI(table string, actions ...string) {
	h.t.Helper()
	ctx := context.Background()
	col, since := historyTables[table], h.aiSince[table]
	if h.aiSince == nil || col == "" {
		h.t.Fatalf("wantAI(%s) before any writer session", table)
	}
	for _, a := range actions {
		var n int
		if err := h.DB.QueryRow(ctx, `select count(*) from `+table+` where id > $1 and `+col+` = $2`, since, a).Scan(&n); err != nil {
			h.t.Fatal(err)
		}
		if n == 0 {
			h.t.Errorf("%s: no %s row after setup", table, a)
		}
	}
	rows, err := h.DB.Query(ctx, `select `+col+` from `+table+` where id > $1 and not via_ai order by id`, since)
	if err != nil {
		h.t.Fatal(err)
	}
	var unmarked []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			h.t.Fatal(err)
		}
		unmarked = append(unmarked, a)
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	if len(unmarked) > 0 {
		h.t.Errorf("%s rows after setup without via_ai: %v", table, unmarked)
	}
}

// wantError fails unless res is a tool error with exactly want.
func wantError(t *testing.T, res *sdk.CallToolResult, want string) {
	t.Helper()
	if got := toolText(t, res); got != want {
		t.Errorf("error = %q, want %q", got, want)
	}
}

// wantErrorPrefix fails unless res is a tool error that starts with prefix.
func wantErrorPrefix(t *testing.T, res *sdk.CallToolResult, prefix string) {
	t.Helper()
	if got := toolText(t, res); !strings.HasPrefix(got, prefix) {
		t.Errorf("error = %q, want it to start with %q", got, prefix)
	}
}

const notFound = "Not found, or not shared with you."

type groupResult struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Members []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"members"`
	CurrentMonth string `json:"current_month"`
}

func (g groupResult) memberIDs() []int64 {
	var out []int64
	for _, m := range g.Members {
		out = append(out, m.ID)
	}
	return out
}

func TestCreateGroupTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	cs := h.writer(oidctest.Jordan)

	var g groupResult
	decode(t, callTool(t, cs, "create_group", map[string]any{"name": "Cabin"}), &g)
	if g.ID == 0 || g.Name != "Cabin" || !slices.Equal(g.memberIDs(), []int64{int64(jordan)}) || g.CurrentMonth != "2026-11" {
		t.Errorf("group = %+v", g)
	}
	h.wantAI("history", "group.created")

	wantErrorPrefix(t, callTool(t, cs, "create_group", map[string]any{"name": " "}), "name: ")
	cs = h.connect(h.token(oidctest.Jordan, "read:splits", "read:accounts", "write:accounts"))
	wantError(t, callTool(t, cs, "create_group", map[string]any{"name": "Boat"}),
		"This connection does not have permission write:splits. Sign in again and approve it.")
	if n := h.count("split_groups"); n != 1 {
		t.Errorf("groups = %d, want 1", n)
	}
}

func TestUpdateGroupTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	f := h.splitsFixture()
	h.setAI(f.jordan, true, true)
	riley := h.person(oidctest.Riley, true, true)
	cs := h.writer(oidctest.Jordan)
	call := func(args map[string]any) *sdk.CallToolResult {
		args["group_id"] = f.group
		return callTool(t, cs, "update_group", args)
	}

	var g groupResult
	decode(t, call(map[string]any{"action": "rename", "name": "Home"}), &g)
	if g.Name != "Home" {
		t.Errorf("renamed = %+v", g)
	}
	decode(t, call(map[string]any{"action": "add_member", "person_id": riley}), &g)
	if !slices.Contains(g.memberIDs(), int64(riley)) {
		t.Errorf("added = %+v", g)
	}
	decode(t, call(map[string]any{"action": "remove_member", "person_id": riley}), &g)
	if slices.Contains(g.memberIDs(), int64(riley)) || len(g.Members) != 2 {
		t.Errorf("removed = %+v", g)
	}
	h.wantAI("history", "group.renamed", "member.added", "member.removed")

	wantErrorPrefix(t, call(map[string]any{"action": "rename", "name": ""}), "name: ")
	wantError(t, call(map[string]any{"action": "add_member", "person_id": 9999}),
		"person_id: No person with access has this ID.")
	wantEnum(t, call(map[string]any{"action": "archive"}), "action", "archive")
	wantError(t, callTool(t, h.writer(oidctest.Riley), "update_group",
		map[string]any{"group_id": f.group, "action": "rename", "name": "Mine"}), notFound)
}

type billTypeResult struct {
	BillType *struct {
		ID       int64  `json:"id"`
		Name     string `json:"name"`
		Portions []struct {
			PersonID   int64  `json:"person_id"`
			PersonName string `json:"person_name"`
			Percent    string `json:"percent"`
		} `json:"portions"`
	} `json:"bill_type"`
	Archived bool `json:"archived"`
}

func TestSaveBillTypeTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	f := h.splitsFixture()
	h.setAI(f.jordan, true, true)
	h.person(oidctest.Riley, true, true)
	cs := h.writer(oidctest.Jordan)
	call := func(args map[string]any) *sdk.CallToolResult {
		args["group_id"] = f.group
		return callTool(t, cs, "save_bill_type", args)
	}
	split := func(a, b string) []map[string]any {
		return []map[string]any{{"person_id": f.jordan, "percent": a}, {"person_id": f.casey, "percent": b}}
	}

	var out billTypeResult
	decode(t, call(map[string]any{"action": "create", "name": "Internet", "portions": split("60", "40%")}), &out)
	if out.BillType == nil || out.BillType.Name != "Internet" || len(out.BillType.Portions) != 2 ||
		out.BillType.Portions[0].Percent != "60.00" || out.BillType.Portions[1].Percent != "40.00" ||
		out.BillType.Portions[0].PersonName != "Jordan" || out.BillType.Portions[1].PersonName != "Casey" {
		t.Fatalf("created = %+v", out.BillType)
	}
	id := out.BillType.ID
	decode(t, call(map[string]any{"action": "update", "bill_type_id": id, "name": "Internet and phone",
		"portions": split("50.5", "49.5")}), &out)
	if out.BillType.Name != "Internet and phone" || out.BillType.Portions[0].Percent != "50.50" {
		t.Errorf("updated = %+v", out.BillType)
	}
	decode(t, call(map[string]any{"action": "archive", "bill_type_id": id}), &out)
	if !out.Archived || out.BillType != nil {
		t.Errorf("archived = %+v", out)
	}
	h.wantAI("history", "billtype.created", "billtype.updated", "billtype.archived")

	wantErrorPrefix(t, call(map[string]any{"action": "create", "name": "Odd", "portions": split("60", "30")}), "portions: ")
	wantError(t, call(map[string]any{"action": "create", "name": "Odd", "portions": split("60.125", "39.875")}),
		"portions[0].percent: Write the rate as a percent, like 12.99, from 0 to 100.")
	wantError(t, callTool(t, h.writer(oidctest.Riley), "save_bill_type", map[string]any{"group_id": f.group,
		"action": "create", "name": "Mine", "portions": split("50", "50")}), notFound)
}

type recurringResult struct {
	RecurringBill *struct {
		ID         int64  `json:"id"`
		Payee      string `json:"payee"`
		PayerID    int64  `json:"payer_id"`
		Expected   string `json:"expected"`
		DayOfMonth int    `json:"day_of_month"`
		StartMonth string `json:"start_month"`
	} `json:"recurring_bill"`
	Stopped bool `json:"stopped"`
}

func TestSaveRecurringBillTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	f := h.splitsFixture()
	h.setAI(f.jordan, true, true)
	h.person(oidctest.Riley, true, true)
	cs := h.writer(oidctest.Jordan)
	bill := func(action, expected string) map[string]any {
		return map[string]any{"group_id": f.group, "action": action, "bill_type_id": f.billType, "payee": "Trash Co",
			"payer_id": f.casey, "expected": expected, "day_of_month": 3, "start_month": "2026-12"}
	}

	var out recurringResult
	decode(t, callTool(t, cs, "save_recurring_bill", bill("create", "30.25")), &out)
	r := out.RecurringBill
	if r == nil || r.Payee != "Trash Co" || r.PayerID != int64(f.casey) || r.Expected != "30.25" || r.DayOfMonth != 3 ||
		r.StartMonth != "2026-12" {
		t.Fatalf("created = %+v", r)
	}
	args := bill("update", "$1,030.25")
	args["recurring_bill_id"] = r.ID
	decode(t, callTool(t, cs, "save_recurring_bill", args), &out)
	if out.RecurringBill.Expected != "1030.25" {
		t.Errorf("updated = %+v", out.RecurringBill)
	}
	decode(t, callTool(t, cs, "save_recurring_bill", map[string]any{"group_id": f.group, "action": "stop",
		"recurring_bill_id": r.ID}), &out)
	if !out.Stopped {
		t.Errorf("stopped = %+v", out)
	}
	h.wantAI("history", "recurring.created", "recurring.updated", "recurring.stopped")

	wantError(t, callTool(t, cs, "save_recurring_bill", bill("create", "-5")),
		"expected: Write the amount in dollars, like 1234.56, without a sign.")
	args = bill("create", "5")
	args["start_month"] = "December"
	wantError(t, callTool(t, cs, "save_recurring_bill", args), "start_month: Enter a month as YYYY-MM.")
	wantError(t, callTool(t, h.writer(oidctest.Riley), "save_recurring_bill", bill("create", "5")), notFound)
}

type billResult struct {
	Bill *struct {
		ID       int64  `json:"id"`
		Payee    string `json:"payee"`
		PayerID  int64  `json:"payer_id"`
		Date     string `json:"date"`
		Month    string `json:"month"`
		Actual   string `json:"actual"`
		Comment  string `json:"comment"`
		Portions []struct {
			PersonID int64  `json:"person_id"`
			Percent  string `json:"percent"`
		} `json:"portions"`
	} `json:"bill"`
	Deleted bool `json:"deleted"`
}

func TestSaveBillTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	f := h.splitsFixture()
	h.setAI(f.jordan, true, true)
	h.person(oidctest.Riley, true, true)
	cs := h.writer(oidctest.Jordan)
	bill := func(action string) map[string]any {
		return map[string]any{"group_id": f.group, "action": action, "bill_type_id": f.billType, "payee": "Gas Co",
			"payer_id": f.casey, "date": "2026-11-08", "actual": "80.10"}
	}

	var out billResult
	decode(t, callTool(t, cs, "save_bill", bill("create")), &out)
	b := out.Bill
	if b == nil || b.Payee != "Gas Co" || b.PayerID != int64(f.casey) || b.Date != "2026-11-08" || b.Month != "2026-11" ||
		b.Actual != "80.10" || len(b.Portions) != 2 || b.Portions[0].Percent != "50.00" {
		t.Fatalf("created = %+v", b)
	}
	args := bill("update")
	args["bill_id"], args["actual"], args["comment"] = b.ID, "81.10", "Meter fixed"
	args["portions"] = []map[string]any{{"person_id": f.jordan, "percent": "75"}, {"person_id": f.casey, "percent": "25"}}
	decode(t, callTool(t, cs, "save_bill", args), &out)
	if out.Bill.Actual != "81.10" || out.Bill.Comment != "Meter fixed" || out.Bill.Portions[0].Percent != "75.00" {
		t.Errorf("updated = %+v", out.Bill)
	}
	decode(t, callTool(t, cs, "save_bill", map[string]any{"group_id": f.group, "action": "delete", "bill_id": b.ID}), &out)
	if !out.Deleted || out.Bill != nil {
		t.Errorf("deleted = %+v", out)
	}
	h.wantAI("history", "bill.created", "bill.updated", "bill.deleted")

	args = bill("create")
	args["date"] = "11/08/2026"
	wantError(t, callTool(t, cs, "save_bill", args), "date: Enter a date as YYYY-MM-DD.")
	args = bill("create")
	delete(args, "actual")
	wantError(t, callTool(t, cs, "save_bill", args), "actual: The amount is required.")
	args = bill("create")
	args["actual"] = "80.105"
	wantError(t, callTool(t, cs, "save_bill", args), "actual: Write the amount in dollars, like 1234.56, without a sign.")
	wantError(t, callTool(t, h.writer(oidctest.Riley), "save_bill", bill("create")), notFound)
}

func TestSetMonthSettledTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	f := h.splitsFixture()
	h.setAI(f.jordan, true, true)
	h.person(oidctest.Riley, true, true)
	cs := h.writer(oidctest.Jordan)
	nov := months.Month{Year: 2026, Month: time.November}
	v, err := h.Splits.GetMonth(context.Background(), f.jordan, f.group, nov)
	if err != nil {
		t.Fatal(err)
	}
	type monthResult struct {
		MonthView *struct {
			Month   string `json:"month"`
			Settled *struct {
				ByID int64 `json:"by_id"`
			} `json:"settled"`
			CanReopen bool `json:"can_reopen"`
		} `json:"month_view"`
	}

	wantError(t, callTool(t, cs, "set_month_settled", map[string]any{"group_id": f.group, "month": "2026-11",
		"action": "settle"}), "version: The version of the reviewed month is required.")
	wantError(t, callTool(t, cs, "set_month_settled", map[string]any{"group_id": f.group, "month": "2026-11",
		"action": "settle", "version": "stale"}), "the month changed; review it again")
	wantError(t, callTool(t, h.writer(oidctest.Riley), "set_month_settled", map[string]any{"group_id": f.group,
		"month": "2026-11", "action": "settle", "version": v.Version}), notFound)

	var out monthResult
	decode(t, callTool(t, cs, "set_month_settled", map[string]any{"group_id": f.group, "month": "2026-11",
		"action": "settle", "version": v.Version}), &out)
	if out.MonthView == nil || out.MonthView.Month != "2026-11" || out.MonthView.Settled == nil ||
		out.MonthView.Settled.ByID != int64(f.jordan) || !out.MonthView.CanReopen {
		t.Fatalf("settled = %+v", out.MonthView)
	}
	decode(t, callTool(t, cs, "set_month_settled", map[string]any{"group_id": f.group, "month": "2026-11",
		"action": "reopen"}), &out)
	if out.MonthView.Settled != nil {
		t.Errorf("reopened = %+v", out.MonthView)
	}
	h.wantAI("history", "month.settled", "month.reopened")
	for _, m := range []string{"2026-13", "Nov 2026", ""} {
		wantError(t, callTool(t, cs, "set_month_settled", map[string]any{"group_id": f.group, "month": m,
			"action": "reopen"}), "month: Enter a month as YYYY-MM.")
	}
	wantEnum(t, callTool(t, cs, "set_month_settled", map[string]any{"group_id": f.group, "month": "2026-11",
		"action": "close"}), "action", "close")
}

// wantEnum fails unless res is the SDK's refusal of value for argument arg,
// which the input schema limits to a list (an enum).
func wantEnum(t *testing.T, res *sdk.CallToolResult, arg, value string) {
	t.Helper()
	want := "validating /properties/" + arg + ": enum: " + value + " does not equal any of: ["
	if got := toolText(t, res); !strings.Contains(got, want) {
		t.Errorf("error = %q, want it to contain %q", got, want)
	}
}

// A signed amount takes its "-" right before the amount, as the refusal
// text shows: "- 50" is refused, not read as -50.00.
func TestSignedDollarsArg(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		in   string
		want money.Cents
	}{{"-50", -5000}, {"-$50", -5000}, {"50", 5000}, {"$50", 5000}, {" -1,234.5 ", -123450}, {"0", 0}} {
		if got, err := signedDollarsArg("amount", c.in); err != nil || got != c.want {
			t.Errorf("%q = %d, %v; want %d", c.in, got, err, c.want)
		}
	}
	for _, in := range []string{"- 50", "-\t50", "- $50", "--50", "-", "-+50", "+50", "$-50"} {
		_, err := signedDollarsArg("amount", in)
		if err == nil || err.Error() != "amount: "+signedDollars {
			t.Errorf("%q: err %v, want the signed form", in, err)
		}
	}
}
