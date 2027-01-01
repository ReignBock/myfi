package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/oidctest"
)

const noBillRights = "Your rights on this bill do not allow this."

// raw is the JSON of a tool's answer, to check what it leaves out.
func raw(t *testing.T, res *sdk.CallToolResult) string {
	t.Helper()
	if res.IsError {
		t.Fatalf("tool error: %v", toolText(t, res))
	}
	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// tools calls the bill tools as one person.
type tools struct {
	t  *testing.T
	cs *sdk.ClientSession
}

func (h *harness) tools(u oidctest.User) tools { return tools{h.t, h.writer(u)} }

func (c tools) saveBill(args map[string]any) saveBillOut {
	c.t.Helper()
	var out saveBillOut
	decode(c.t, callTool(c.t, c.cs, "save_bill", args), &out)
	return out
}

func (c tools) saveSplit(args map[string]any) saveSplitOut {
	c.t.Helper()
	var out saveSplitOut
	decode(c.t, callTool(c.t, c.cs, "save_split", args), &out)
	return out
}

func (c tools) bill(id int64) billOut {
	c.t.Helper()
	var out getBillOut
	decode(c.t, callTool(c.t, c.cs, "get_bill", map[string]any{"bill_id": id}), &out)
	if out.Bill == nil {
		c.t.Fatalf("no bill %d", id)
	}
	return *out.Bill
}

func (c tools) bills() map[string]billOut {
	c.t.Helper()
	var list listBillsOut
	decode(c.t, callTool(c.t, c.cs, "list_bills", nil), &list)
	out := map[string]billOut{}
	for _, b := range list.Bills {
		out[b.Name] = b
	}
	return out
}

func (c tools) refused(tool string, args map[string]any, want string) {
	c.t.Helper()
	wantError(c.t, callTool(c.t, c.cs, tool, args), want)
}

func percents(ps []portionOut) []string {
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		out = append(out, p.Percent)
	}
	slices.Sort(out)
	return out
}

func (f splitsFixture) portions(jordan, casey string) []map[string]any {
	return []map[string]any{{"person_id": f.jordan, "percent": jordan}, {"person_id": f.casey, "percent": casey}}
}

// TestBillTools adds a bill, reads it, and changes it, with amounts as text and
// their currency beside them.
func TestBillTools(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	checking := h.manual(jordan, "Everyday", accounts.KindChecking, 100000)
	c := h.tools(oidctest.Jordan)

	made := c.saveBill(map[string]any{"action": "add", "name": "City Utilities", "expected": "138.40", "first_on": "2026-11-10",
		"repeat": "monthly", "paid_from_account_id": checking, "actual": "$140"}).Bill
	if made == nil || made.Expected != "138.40" || made.Currency != "USD" || made.Repeat != "monthly" || made.FirstOn != "2026-11-10" ||
		*made.PaidFromAccountID != checking || made.PaidFromName != "Everyday" {
		t.Fatalf("made = %+v", made)
	}
	listed, ok := c.bills()["City Utilities"]
	if !ok || listed.ID != made.ID || listed.Expected != "138.40" ||
		listed.Next == nil || listed.Next.ScheduledOn != "2026-12-10" || listed.Next.Left != "138.40" ||
		listed.Next.Status != "not_paid" || listed.Next.Currency != "USD" || listed.Dues != nil {
		t.Fatalf("listed = %+v", listed)
	}
	if !slices.Contains(listed.Can, "change") || !slices.Contains(listed.Can, "stop") || slices.Contains(listed.Can, "delete") {
		t.Errorf("can = %v", listed.Can)
	}
	b := c.bill(made.ID)
	if len(b.Dues) != 2 || b.Dues[0].Actual != "140.00" || b.Dues[0].Status != "paid" || b.Dues[1].Expected != "138.40" {
		t.Fatalf("dues = %+v", b.Dues)
	}

	var paid struct {
		Bills []billOut
		Paid  *paidMonthOut
	}
	decode(t, callTool(t, c.cs, "list_bills", map[string]any{"paid_month": "2026-11"}), &paid)
	if paid.Bills != nil || paid.Paid == nil || len(paid.Paid.Bills) != 1 || paid.Paid.Bills[0].Paid != "140.00" || paid.Paid.Bills[0].Status != "paid" ||
		paid.Paid.BillsPaid["USD"] != "140.00" || paid.Paid.CardPayments != nil {
		t.Fatalf("paid = %+v", paid.Paid)
	}
	wantError(t, callTool(t, c.cs, "list_bills", map[string]any{"paid_month": "November"}), "paid_month: Enter a month as YYYY-MM.")

	// What is left out of a change stays as it is.
	b = *c.saveBill(map[string]any{"action": "change", "bill_id": b.ID, "revision": b.Revision, "name": "Utilities"}).Bill
	if b.Name != "Utilities" || b.Expected != "138.40" || b.Repeat != "monthly" || b.FirstOn != "2026-11-10" || *b.PaidFromAccountID != checking {
		t.Errorf("renamed = %+v", b)
	}
	b = *c.saveBill(map[string]any{"action": "change", "bill_id": b.ID, "revision": b.Revision, "expected": "150", "paid_from_account_id": 0}).Bill
	if b.Expected != "150.00" || b.PaidFromAccountID != nil || b.Currency != "USD" {
		t.Errorf("without its account = %+v", b)
	}
	c.refused("save_bill", map[string]any{"action": "change", "bill_id": b.ID, "revision": b.Revision - 1, "name": "Late"},
		"This bill changed. Check it and save again.")
	c.refused("save_bill", map[string]any{"action": "change", "bill_id": b.ID, "name": "Late"},
		"revision: Send the revision of the bill you were shown.")
	c.refused("save_bill", map[string]any{"action": "change", "bill_id": b.ID, "revision": b.Revision, "actual": "5"},
		"actual: Action change does not take this argument. It is for add and change_due.")
	c.refused("save_bill", map[string]any{"action": "change", "bill_id": b.ID, "revision": b.Revision, "payer_id": jordan},
		"payer_id: Action change does not take this argument. It is for add and change_due. To change the running split, use save_split with split_bill.")

	// One due date alone.
	due := func(args map[string]any) *billDueOut {
		t.Helper()
		maps.Copy(args, map[string]any{"action": "change_due", "bill_id": b.ID, "scheduled_on": "2026-12-10"})
		return c.saveBill(args).Due
	}
	if d := due(map[string]any{"expected": "99.95", "due_on": "2026-12-12", "comment": "Cold month"}); d.Expected != "99.95" ||
		d.DueOn != "2026-12-12" || d.ScheduledOn != "2026-12-10" || d.Comment != "Cold month" {
		t.Errorf("changed due date = %+v", d)
	}
	if d := due(map[string]any{"handled": true}); d.Status != "handled" || d.Comment != "Cold month" {
		t.Errorf("paid another way = %+v", d)
	}
	if d := due(map[string]any{"handled": false, "comment": ""}); d.Status != "not_paid" || d.Comment != "" {
		t.Errorf("open again = %+v", d)
	}
	if d := due(map[string]any{"actual": "101.10"}); d.Actual != "101.10" || d.Status != "paid" {
		t.Errorf("paid = %+v", d)
	}
	if d := due(map[string]any{"clear_actual": true}); d.Actual != "" || d.Status != "not_paid" {
		t.Errorf("cleared = %+v", d)
	}
	if out := c.saveBill(map[string]any{"action": "remove_due", "bill_id": b.ID, "scheduled_on": "2026-12-10"}); !out.Removed {
		t.Errorf("removed = %+v", out)
	}
	if next := c.bill(b.ID).Next; next == nil || next.ScheduledOn != "2027-01-10" {
		t.Errorf("next after the removed one = %+v", next)
	}
	c.refused("save_bill", map[string]any{"action": "remove_due", "bill_id": b.ID, "scheduled_on": "2026-11-10"},
		"This due date is paid, so it cannot be removed.")
	c.refused("save_bill", map[string]any{"action": "change_due", "bill_id": b.ID}, "scheduled_on: Choose the due date.")
	c.refused("save_bill", map[string]any{"action": "change_due", "bill_id": b.ID, "scheduled_on": "2026-12-11"}, notFound)

	// Its history has the bill's ID, and amounts under plain names.
	var hist getBillOut
	decode(t, callTool(t, c.cs, "get_bill", map[string]any{"bill_id": b.ID, "history": true, "limit": 2}), &hist)
	if len(hist.History) != 2 || hist.History[0].Action != "bill.dueremoved" || !hist.History[0].ViaAI || hist.Bill != nil ||
		hist.NextBefore == nil || *hist.NextBefore != hist.History[1].ID || len(hist.People) != 1 {
		t.Fatalf("history = %+v", hist)
	}
	decode(t, callTool(t, c.cs, "get_bill", map[string]any{"bill_id": b.ID, "history": true, "before": *hist.NextBefore, "limit": 100}), &hist)
	if i := slices.IndexFunc(hist.History, func(e historyEntryOut) bool { return e.After["comment"] == "Cold month" }); i < 0 ||
		hist.History[i].After["expected"] != "99.95" || hist.History[i].After["currency"] != "USD" || hist.History[i].After["billId"] != float64(b.ID) {
		t.Errorf("older history = %+v", hist.History)
	}
	h.wantAI("bill_history", "bill.added", "bill.changed", "bill.due", "bill.dueremoved")

	// It has a payment, so it can only be stopped.
	wantErrorPrefix(t, callTool(t, c.cs, "save_bill", map[string]any{"action": "delete", "bill_id": b.ID}), "This bill ")
	if out := c.saveBill(map[string]any{"action": "stop", "bill_id": b.ID}); !out.Stopped {
		t.Errorf("stopped = %+v", out)
	}
	if got := c.bill(b.ID); got.StoppedOn != "2026-11-15" || got.Place != "stopped" {
		t.Errorf("stopped bill = %+v", got)
	}
	gym := c.saveBill(map[string]any{"action": "add", "name": "Gym", "expected": "20", "first_on": "2026-11-20", "repeat": "never"}).Bill
	if out := c.saveBill(map[string]any{"action": "delete", "bill_id": gym.ID}); !out.Deleted {
		t.Errorf("deleted = %+v", out)
	}
	c.refused("get_bill", map[string]any{"bill_id": gym.ID}, notFound)

	for _, args := range []map[string]any{{"expected": "12.345"}, {"expected": "-5"}, {"expected": "free"}} {
		maps.Copy(args, map[string]any{"action": "add", "name": "Gym", "first_on": "2026-11-20", "repeat": "never"})
		wantErrorPrefix(t, callTool(t, c.cs, "save_bill", args), "expected: ")
	}
	c.refused("save_bill", map[string]any{"action": "add", "name": "Gym", "expected": "20", "repeat": "never"}, "first_on: Enter the due date.")
	c.refused("save_bill", map[string]any{"action": "add", "name": "Gym", "expected": "20", "first_on": "2026-11-20"},
		"repeat: Choose never, monthly, or yearly.")
	c.refused("save_bill", map[string]any{"action": "add", "name": "Gym", "expected": "20", "first_on": "2026-11-20", "repeat": "never", "payer_id": jordan},
		"group_id: Choose the group.")
	wantEnum(t, callTool(t, c.cs, "save_bill", map[string]any{"action": "pay"}), "action", "pay")
}

// TestSaveBillFromTransaction: a transaction becomes the first payment of a new
// bill, and links to another by the IDs that the tools give.
func TestSaveBillFromTransaction(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	checking := h.manual(jordan, "Everyday", accounts.KindChecking, 100000)
	h.entry(jordan, checking, "2026-11-12", -2000, "GYM CLUB")
	next := h.entry(jordan, checking, "2026-11-14", -2100, "GYM CLUB")
	c := h.tools(oidctest.Jordan)
	list := func() map[int64]transactionOut {
		t.Helper()
		var out listTransactionsOut
		decode(t, callTool(t, c.cs, "list_transactions", map[string]any{"account_id": checking}), &out)
		got := map[int64]transactionOut{}
		for _, x := range out.Transactions {
			if x.Currency != "USD" {
				t.Errorf("transaction without its currency: %+v", x)
			}
			got[x.ID] = x
		}
		return got
	}
	var first int64
	for id := range list() {
		if id != next {
			first = id
		}
	}
	made := c.saveBill(map[string]any{"action": "add", "transaction_id": first, "name": "Gym", "expected": "20", "first_on": "2026-11-12", "repeat": "monthly"}).Bill
	b := c.bill(made.ID)
	if b.Dues[0].Status != "paid" || len(b.Dues[0].Transactions) != 1 || *b.Dues[0].Transactions[0].TransactionID != first ||
		b.Dues[0].Transactions[0].Amount != "20.00" || *b.PaidFromAccountID != checking {
		t.Fatalf("bill = %+v", b)
	}
	if l := list()[first].Links; len(l) != 1 || *l[0].BillID != b.ID || l[0].ScheduledOn != b.Dues[0].ScheduledOn {
		t.Errorf("links = %+v", l)
	}
	decode(t, callTool(t, c.cs, "link_transaction", map[string]any{"action": "bill", "transaction_id": next, "bill_id": b.ID,
		"scheduled_on": b.Next.ScheduledOn}), &struct{}{})
	if b = c.bill(b.ID); b.Dues[1].Actual != "21.00" {
		t.Errorf("after the link = %+v", b.Dues)
	}
	wantErrorPrefix(t, callTool(t, c.cs, "save_bill", map[string]any{"action": "add", "transaction_id": first, "name": "Gym", "expected": "20",
		"first_on": "2026-11-12", "repeat": "monthly"}), "This transaction ")
}

// TestBillAmountStaysInItsCurrency: a tool never takes a number from one currency
// to another. The person names the amount in the new one.
func TestBillAmountStaysInItsCurrency(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	checking := h.manual(jordan, "Everyday", accounts.KindChecking, 100000)
	euros := h.manual(jordan, "Lisbon", accounts.KindChecking, 100000)
	h.exec(`update accounts set currency = 'EUR' where id = $1`, euros)
	c := h.tools(oidctest.Jordan)
	b := *c.saveBill(map[string]any{"action": "add", "name": "Flat", "expected": "65", "first_on": "2026-11-20", "repeat": "monthly",
		"paid_from_account_id": checking}).Bill
	move := map[string]any{"action": "change", "bill_id": b.ID, "revision": b.Revision, "paid_from_account_id": euros}
	c.refused("save_bill", move, "expected: The bill is in USD and this account in EUR. Give the amount in EUR.")
	if got := c.bill(b.ID); got.Currency != "USD" || got.Revision != b.Revision {
		t.Errorf("after the refusal = %+v", got)
	}
	move["expected"] = "60"
	b = *c.saveBill(move).Bill
	if b.Currency != "EUR" || b.Expected != "60.00" || b.Next.Currency != "EUR" || b.Next.Expected != "60.00" {
		t.Errorf("in euros = %+v", b)
	}
	b = *c.saveBill(map[string]any{"action": "change", "bill_id": b.ID, "revision": b.Revision, "name": "Lisbon flat"}).Bill
	if b.Currency != "EUR" || b.Expected != "60.00" || *b.PaidFromAccountID != euros {
		t.Errorf("renamed = %+v", b)
	}
}

func amountOf(r map[string]any, key string) string { return fmt.Sprint(r[key], " ", r["currency"]) }

func (c tools) history(args map[string]any) []historyEntryOut {
	c.t.Helper()
	var out getHistoryOut
	decode(c.t, callTool(c.t, c.cs, "get_history", args), &out)
	return out.Entries
}

// oldest is the first change of a kind that a history lists newest first.
func oldest(t *testing.T, list []historyEntryOut, action string) historyEntryOut {
	t.Helper()
	for _, e := range slices.Backward(list) {
		if e.Action == action {
			return e
		}
	}
	t.Fatalf("no %s in %+v", action, list)
	return historyEntryOut{}
}

// TestHistoryNamesEachCurrency: an amount in history has the currency it had then, and
// an older record that does not say is not given today's.
func TestHistoryNamesEachCurrency(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	f := h.splitsFixture()
	h.setAI(f.jordan, true, true)
	checking := h.manual(f.jordan, "Everyday", accounts.KindChecking, 100000)
	euros := h.manual(f.jordan, "Lisbon", accounts.KindChecking, 100000)
	h.exec(`update accounts set currency = 'EUR' where id = $1`, euros)
	loan := h.loan(f.jordan)
	c := h.tools(oidctest.Jordan)
	b := *c.saveBill(map[string]any{"action": "add", "name": "Flat", "expected": "65", "first_on": "2026-11-20", "repeat": "monthly",
		"paid_from_account_id": checking}).Bill
	c.saveBill(map[string]any{"action": "change", "bill_id": b.ID, "revision": b.Revision, "paid_from_account_id": euros, "expected": "60"})
	paid := h.entry(f.jordan, euros, "2026-11-12", -5000, "LENDER")
	decode(t, callTool(t, c.cs, "link_transaction", map[string]any{"action": "payment", "transaction_id": paid, "target_account_id": loan, "arrived": "54.00"}), &struct{}{})

	ofBill := func() []historyEntryOut {
		var out getBillOut
		decode(t, callTool(t, c.cs, "get_bill", map[string]any{"bill_id": b.ID, "history": true}), &out)
		return out.History
	}
	everything := func() []historyEntryOut {
		return slices.DeleteFunc(c.history(map[string]any{"everything": true}), func(e historyEntryOut) bool { return e.Where != "Flat" && e.Where != "Car loan" })
	}
	want := func(what string, r map[string]any, key, want string) {
		t.Helper()
		if got := amountOf(r, key); got != want {
			t.Errorf("%s = %s, want %s", what, got, want)
		}
	}
	for place, list := range map[string][]historyEntryOut{"bill": ofBill(), "everything": everything()} {
		want(place+": added", oldest(t, list, "bill.added").After, "expected", "65.00 USD")
		want(place+": before", oldest(t, list, "bill.changed").Before, "expected", "65.00 USD")
		want(place+": after", oldest(t, list, "bill.changed").After, "expected", "60.00 EUR")
	}
	for place, list := range map[string][]historyEntryOut{"loan": c.history(map[string]any{"account_id": loan}), "everything": everything()} {
		want(place+": link", oldest(t, list, "link").After, "amount", "-50.00 EUR")
		want(place+": details", oldest(t, list, "details.set").After, "payment", "334.30 USD")
	}
	group := oldest(t, c.history(map[string]any{"group_id": f.group}), "bill.paid")
	want("group", group.After, "actual", "123.45 USD")

	for _, table := range []string{"account_history", "bill_history", "history"} {
		h.exec(`update ` + table + ` set before = before - 'currency', after = after - 'currency'`)
	}
	want("an older bill", oldest(t, ofBill(), "bill.added").After, "expected", "65.00 not known")
	want("an older change", oldest(t, everything(), "bill.added").After, "expected", "65.00 not known")
	want("older details", oldest(t, c.history(map[string]any{"account_id": loan}), "details.set").After, "payment", "334.30 not known")
	want("an older entry of a group", oldest(t, c.history(map[string]any{"group_id": f.group}), "bill.paid").After, "actual", "123.45 USD")
}

// TestChangeDueKeepsItsCurrency: a due date from a split that ended stays in dollars on a
// bill in euros, and change_due reads its amounts so.
func TestChangeDueKeepsItsCurrency(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	f := h.splitsFixture()
	h.setAI(f.jordan, true, true)
	euros := h.manual(f.jordan, "Lisbon", accounts.KindChecking, 100000)
	h.exec(`update accounts set currency = 'EUR' where id = $1`, euros)
	c := h.tools(oidctest.Jordan)
	b := c.saveBill(map[string]any{"action": "add", "name": "Flat", "expected": "65", "actual": "65", "first_on": "2026-11-10", "repeat": "monthly",
		"group_id": f.group, "bill_type_id": f.billType, "payer_id": f.jordan}).Bill
	b = c.saveSplit(map[string]any{"action": "end_bill_split", "bill_id": b.ID}).Bill
	c.saveBill(map[string]any{"action": "change", "bill_id": b.ID, "revision": b.Revision, "paid_from_account_id": euros, "expected": "60"})
	due := c.saveBill(map[string]any{"action": "change_due", "bill_id": b.ID, "scheduled_on": "2026-11-10", "actual": "62"}).Due
	if due.Actual != "62.00" || due.Currency != "USD" {
		t.Errorf("due date = %+v", due)
	}
	if got := c.bill(b.ID); got.Currency != "EUR" || got.Dues[0].Currency != "USD" || got.Dues[0].Actual != "62.00" || got.Dues[1].Currency != "EUR" {
		t.Errorf("bill = %+v", got)
	}
	for _, arg := range []string{"expected", "actual"} {
		if text := saveBillSchema.Properties[arg].Description; !strings.Contains(text, "in the due date's own currency") {
			t.Errorf("%s = %s", arg, text)
		}
	}
}

// TestSplitAnswersNamePeople: every answer with a split names its people, as get_bill does.
func TestSplitAnswersNamePeople(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	f := h.splitsFixture()
	h.setAI(f.jordan, true, true)
	c := h.tools(oidctest.Jordan)
	want := func(what, payer string, portions []portionOut) {
		t.Helper()
		var names []string
		for _, p := range portions {
			names = append(names, p.PersonName)
		}
		slices.Sort(names)
		if payer != "Jordan" || !slices.Equal(names, []string{"Casey", "Jordan"}) {
			t.Errorf("%s: %q pays, percentages of %v", what, payer, names)
		}
	}
	b := c.saveBill(map[string]any{"action": "add", "name": "Flat", "expected": "65", "first_on": "2026-11-20", "repeat": "monthly",
		"group_id": f.group, "bill_type_id": f.billType, "payer_id": f.jordan}).Bill
	want("add", b.Split.PayerName, b.Split.Portions)
	want("add, next", b.Next.Entry.PayerName, b.Next.Entry.Portions)
	listed := c.bills()["Flat"]
	want("list_bills", listed.Split.PayerName, listed.Split.Portions)
	due := c.saveBill(map[string]any{"action": "change_due", "bill_id": b.ID, "scheduled_on": "2026-11-20", "expected": "70"}).Due
	want("change_due", due.Entry.PayerName, due.Entry.Portions)
	b = c.saveSplit(map[string]any{"action": "split_bill", "bill_id": b.ID, "portions": f.portions("40", "60")}).Bill
	want("split_bill", b.Split.PayerName, b.Split.Portions)
	dinner := h.entry(f.jordan, h.manual(f.jordan, "Everyday", accounts.KindChecking, 100000), "2026-11-12", -6000, "THAI PALACE")
	e := c.saveSplit(map[string]any{"action": "split_transaction", "transaction_id": dinner, "group_id": f.group, "bill_type_id": f.billType}).Entry
	want("split_transaction", e.PayerName, e.Portions)
	if len(e.Links) != 1 || !slices.Contains(e.Can, "text") {
		t.Errorf("split_transaction = %+v", e)
	}
}

// TestSplitTransactionWithAnotherGroup: the payment leaves the first group's month, and
// the name and comment stay unless others are given.
func TestSplitTransactionWithAnotherGroup(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	f := h.splitsFixture()
	h.setAI(f.jordan, true, true)
	c := h.tools(oidctest.Jordan)
	cabin, err := h.Splits.CreateGroup(t.Context(), f.jordan, "Cabin")
	if err != nil {
		t.Fatal(err)
	}
	food, err := h.Splits.CreateBillType(t.Context(), f.jordan, cabin.ID, "Food", []money.Portion{{Person: f.jordan, BP: 10000}})
	if err != nil {
		t.Fatal(err)
	}
	dinner := h.entry(f.jordan, h.manual(f.jordan, "Everyday", accounts.KindChecking, 100000), "2026-11-12", -6000, "THAI PALACE")
	split := map[string]any{"action": "split_transaction", "transaction_id": dinner, "group_id": f.group, "bill_type_id": f.billType}
	if e := c.saveSplit(split).Entry; e.Name != "THAI PALACE" {
		t.Errorf("without a name = %+v", e)
	}
	split["name"], split["comment"] = "Dinner", "Birthday"
	c.saveSplit(split)
	delete(split, "name")
	delete(split, "comment")
	if e := c.saveSplit(split).Entry; e.Name != "Dinner" || e.Comment != "Birthday" {
		t.Errorf("again without a name = %+v", e)
	}
	inHouse := func() bool {
		var month getMonthOut
		decode(t, callTool(t, c.cs, "get_month", map[string]any{"group_id": f.group, "month": "2026-11"}), &month)
		return slices.ContainsFunc(month.MonthView.Bills, func(e entryOut) bool { return e.Name == "Dinner" })
	}
	if !inHouse() {
		t.Error("House does not have the dinner")
	}
	split["group_id"], split["bill_type_id"] = cabin.ID, food.ID
	if e := c.saveSplit(split).Entry; e.GroupID != cabin.ID || e.Name != "Dinner" || inHouse() {
		t.Errorf("in the other group = %+v, House still has it: %v", e, inHouse())
	}
}

// TestDeleteAPaidBill: a paid bill that does not repeat goes once its payment is undone.
// The refusal says what to undo.
func TestDeleteAPaidBill(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	paid := h.entry(jordan, h.manual(jordan, "Everyday", accounts.KindChecking, 100000), "2026-11-12", -20000, "PLUMBER")
	c := h.tools(oidctest.Jordan)
	add := map[string]any{"action": "add", "name": "Plumber", "expected": "200", "first_on": "2026-11-12", "repeat": "never", "actual": "200"}
	b := c.saveBill(add).Bill
	gone := map[string]any{"action": "delete", "bill_id": b.ID}
	c.refused("save_bill", gone, "This bill has an actual amount. Clear it, then delete the bill.")
	c.saveBill(map[string]any{"action": "change_due", "bill_id": b.ID, "scheduled_on": "2026-11-12", "clear_actual": true})
	if !c.saveBill(gone).Deleted {
		t.Error("not deleted once cleared")
	}
	delete(add, "actual")
	add["transaction_id"] = paid
	gone["bill_id"] = c.saveBill(add).Bill.ID
	c.refused("save_bill", gone, "A linked transaction pays this bill. Unlink it, then delete the bill.")
	decode(t, callTool(t, c.cs, "link_transaction", map[string]any{"action": "unlink", "transaction_id": paid}), &struct{}{})
	if !c.saveBill(gone).Deleted {
		t.Error("not deleted once unlinked")
	}
}

// TestMoveMarksOldDueDates: a loan's own due date in a month that stays on the entered
// bill is marked paid another way, and unmark_handled is refused for it. A bill with no account to move to has none in move_to.
func TestMoveMarksOldDueDates(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	c := h.tools(oidctest.Jordan)
	b := c.saveBill(map[string]any{"action": "add", "name": "Car", "expected": "334.30", "first_on": "2026-11-10", "repeat": "monthly", "actual": "334.30"}).Bill
	if got := c.bill(b.ID); len(got.MoveTo) != 0 || !slices.Contains(got.Can, "move_to_account") {
		t.Errorf("with no account: move to %+v, can %v", got.MoveTo, got.Can)
	}
	loan := h.loan(jordan)
	h.exec(`update accounts set created_at = '2026-11-01' where id = $1`, loan)
	moved := c.saveBill(map[string]any{"action": "move_to_account", "bill_id": b.ID, "account_id": loan}).Bill
	dues := c.bill(moved.ID).Dues
	if dues[0].ScheduledOn != "2026-11-10" || dues[0].Status != "handled" || len(dues[0].Can) != 0 || dues[1].Status != "not_paid" {
		t.Errorf("due dates = %+v", dues)
	}
	c.refused("plan_payment", map[string]any{"action": "unmark_handled", "account_id": loan, "due_on": "2026-11-10"}, "This month stays on the bill that moved to this account.")
	// save_bill says so before the move.
	if text := toolTexts(t, c.cs)["save_bill"]; !strings.Contains(text, "moved true in get_account, and unmark_handled is refused for them") {
		t.Error("save_bill does not say that the marks of move_to_account stay while the stopped bill has the month")
	}
	if old := c.bill(b.ID); old.StoppedOn == "" || len(old.Dues) != 1 || old.Dues[0].Actual != "334.30" {
		t.Errorf("entered bill = %+v", old)
	}
}

// TestHandleAnAccountsDueDate: can handled on the due date of an account's payment takes
// the arguments its text names: account_id, due_on, and for a payoff also payoff and
// promotion_id.
func TestHandleAnAccountsDueDate(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	card := h.card(jordan)
	h.exec(`update accounts set created_at = '2026-10-01' where id = $1`, card)
	if _, err := h.Accounts.AddPromotion(t.Context(), jordan, card, accounts.PromotionInput{Name: "Tires", PurchaseOn: day("2026-06-01"), EndOn: day("2026-11-20"),
		PaymentCents: 5000, PostPromoRateBP: 2499, Balance: 20000, PurchaseCents: 60000, PayoffDays: ptr(10)}); err != nil {
		t.Fatal(err)
	}
	h.exec(`update confirmed_balances set on_day = '2026-11-01' where promotion_id is not null`)
	loan := h.loan(jordan)
	h.exec(`update accounts set created_at = '2026-11-01' where id = $1`, loan)
	c := h.tools(oidctest.Jordan)
	kinds := map[bool]int{}
	for _, b := range c.bills() {
		for _, d := range c.bill(b.ID).Dues {
			if !slices.Contains(d.Can, "handled") {
				continue
			}
			kinds[d.Payoff]++
			args := map[string]any{"action": "mark_handled", "account_id": *b.AccountID, "due_on": d.DueOn}
			if d.Payoff {
				args["payoff"], args["promotion_id"] = true, *d.PromotionID
			}
			decode(t, callTool(t, c.cs, "plan_payment", args), &struct{}{})
			for _, now := range c.bill(b.ID).Dues {
				if now.DueOn == d.DueOn && now.Payoff == d.Payoff && now.Status != "handled" {
					t.Errorf("%s on %s = %+v", b.Name, d.DueOn, now)
				}
			}
			args["action"] = "unmark_handled"
			decode(t, callTool(t, c.cs, "plan_payment", args), &struct{}{})
			for _, now := range c.bill(b.ID).Dues {
				if now.DueOn == d.DueOn && now.Payoff == d.Payoff && now.Status != d.Status {
					t.Errorf("%s on %s after the undo = %+v", b.Name, d.DueOn, now)
				}
			}
		}
	}
	if kinds[true] == 0 || kinds[false] == 0 {
		t.Errorf("payoffs and payments that can be handled = %v", kinds)
	}
}

// TestPreviewUnmark: preview_unmark lists the payments that unmark_handled moves, and changes
// nothing. The due date they then pay says that it is movable.
func TestPreviewUnmark(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	loan, everyday := h.loan(jordan), h.manual(jordan, "Everyday", accounts.KindChecking, 500000)
	h.exec(`update accounts set created_at = '2026-10-20' where id = $1`, loan)
	h.exec(`update account_details set due_day = 5 where account_id = $1`, loan)
	h.exec(`update due_terms set due_day = 5 where account_id = $1`, loan)
	h.exec(`update bills set first_on = '2026-01-05', due_day = 5 where account_id = $1`, loan)
	c := h.tools(oidctest.Jordan)
	args := func(action string) map[string]any {
		return map[string]any{"action": action, "account_id": loan, "due_on": "2026-11-05"}
	}
	type result struct {
		Handled bool `json:"handled"`
		Moves   []struct {
			PostedOn  string   `json:"posted_on"`
			Amount    string   `json:"amount"`
			Yours     bool     `json:"yours"`
			CountsFor []string `json:"counts_for"`
		} `json:"moves"`
	}
	do := func(action string) (out result) {
		t.Helper()
		decode(t, callTool(t, c.cs, "plan_payment", args(action)), &out)
		return out
	}
	do("mark_handled")
	if got := do("preview_unmark"); len(got.Moves) != 0 {
		t.Errorf("with no payment = %+v", got)
	}
	decode(t, callTool(t, c.cs, "save_entry", map[string]any{"action": "add", "account_id": everyday, "other_account_id": loan, "posted_on": "2026-11-18",
		"amount": "-334.30", "description": "Car lender"}), &struct{}{})
	got := do("preview_unmark")
	if len(got.Moves) != 1 || got.Moves[0].PostedOn != "2026-11-18" || got.Moves[0].Amount != "334.30" || !got.Moves[0].Yours || !slices.Equal(got.Moves[0].CountsFor, []string{"2026-11-05"}) {
		t.Errorf("preview = %+v", got)
	}
	if do("unmark_handled").Handled {
		t.Error("still handled")
	}
	var a struct {
		Due []struct {
			DueOn   string `json:"due_on"`
			Movable bool   `json:"movable"`
		} `json:"due"`
	}
	decode(t, callTool(t, c.cs, "get_account", map[string]any{"account_id": loan}), &a)
	if len(a.Due) < 2 || a.Due[0].DueOn != "2026-11-05" || !a.Due[0].Movable || a.Due[1].Movable {
		t.Errorf("due = %+v", a.Due)
	}
}

// TestRefsThatNoToolTakes: an ID that no tool takes is left out, and a group's entry comes
// with its group.
func TestRefsThatNoToolTakes(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	s := h.budgetSeed()
	c := h.tools(oidctest.Jordan)
	phone := c.saveBill(map[string]any{"action": "add", "name": "Phone", "expected": "65", "first_on": "2026-11-14", "repeat": "never", "paid_from_account_id": s.checking}).Bill
	g, err := h.Splits.CreateGroup(context.Background(), s.jordan, "House")
	if err != nil {
		t.Fatal(err)
	}
	bt, err := h.Splits.CreateBillType(context.Background(), s.jordan, g.ID, "Water", []money.Portion{{Person: s.jordan, BP: 10000}})
	if err != nil {
		t.Fatal(err)
	}
	water := c.saveBill(map[string]any{"action": "add", "name": "Water Co", "expected": "45.50", "first_on": "2026-11-14", "repeat": "never",
		"paid_from_account_id": s.checking, "group_id": g.ID, "bill_type_id": bt.ID, "payer_id": s.jordan}).Bill
	h.exec(`delete from suggestions`)
	h.exec(`insert into suggestions (transaction_id, person_id, target_kind, target_id, score)
		select $1, $2, 'bill', d.id, 90 from bill_dues d where d.bill_id = $3`, h.entry(s.jordan, s.checking, "2026-11-01", -6000, "TRAM"), int64(s.jordan), phone.ID)
	var got listSuggestionsOut
	decode(t, callTool(t, c.cs, "list_suggestions", nil), &got)
	if len(got.Suggestions) != 1 || got.Suggestions[0].TargetID != 0 || *got.Suggestions[0].BillID != phone.ID || got.Suggestions[0].ScheduledOn != "2026-11-14" {
		t.Errorf("suggestions = %+v", got.Suggestions)
	}
	var fd getFinanceDayOut
	decode(t, callTool(t, c.cs, "get_finance_day", nil), &fd)
	i := slices.IndexFunc(fd.Panels, func(p panelOut) bool { return p.Mine })
	found := map[int64]bool{}
	for _, it := range fd.Panels[i].ToPay {
		if it.BillID == nil {
			continue
		}
		found[*it.BillID] = true
		if it.RefID != 0 {
			t.Errorf("pay item = %+v", it)
		}
	}
	if !found[phone.ID] || !found[water.ID] {
		t.Errorf("not every bill is to pay: %+v", fd.Panels[i].ToPay)
	}
}

// TestGroupHistoryOpensItsEntries: group_id and entry_id of a change open the payment in
// get_month, from a group's history and from everything.
func TestGroupHistoryOpensItsEntries(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	f := h.splitsFixture()
	h.setAI(f.jordan, true, true)
	c := h.tools(oidctest.Jordan)
	for what, args := range map[string]map[string]any{"group": {"group_id": f.group}, "everything": {"everything": true}} {
		e := oldest(t, c.history(args), "bill.paid")
		if e.GroupID == nil || *e.GroupID != f.group || e.EntryID == nil || *e.EntryID != f.entry {
			t.Errorf("%s = %+v", what, e)
		}
	}
}

// TestSaveSplitTool splits a bill, changes and ends its split.
func TestSaveSplitTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	f := h.splitsFixture()
	h.setAI(f.jordan, true, true)
	h.setAI(f.casey, true, true)
	checking := h.manual(f.jordan, "Everyday", accounts.KindChecking, 100000)
	c := h.tools(oidctest.Jordan)
	b := c.saveBill(map[string]any{"action": "add", "name": "Rent", "expected": "1850", "first_on": "2026-11-20", "repeat": "monthly"}).Bill

	split := map[string]any{"action": "split_bill", "bill_id": b.ID, "group_id": f.group, "bill_type_id": f.billType, "payer_id": f.jordan,
		"portions": f.portions("60", "40"), "from_on": "2026-11-20"}
	got := c.saveSplit(split).Bill
	if got == nil || got.Split == nil || got.Split.GroupID != f.group || got.Split.GroupName != "House" || got.Split.FromOn != "2026-11-20" ||
		!slices.Equal(percents(got.Split.Portions), []string{"40.00", "60.00"}) {
		t.Fatalf("split = %+v", got)
	}
	read := c.bill(b.ID)
	e := read.Dues[0].Entry
	if e == nil || e.EntryID == 0 || e.GroupID != f.group || e.PayerName != "Jordan" || e.Portions[0].PersonName == "" || read.Split.PayerName != "Jordan" {
		t.Fatalf("entry = %+v", e)
	}
	// The entry's IDs open it in get_month.
	var month getMonthOut
	decode(t, callTool(t, c.cs, "get_month", map[string]any{"group_id": e.GroupID, "entry_id": e.EntryID}), &month)
	if month.Entry == nil || *month.Entry.BillID != b.ID || month.Entry.ScheduledOn != "2026-11-20" || len(month.Entry.Can) != 0 {
		t.Errorf("get_month = %+v", month.Entry)
	}

	// Only the payer changes: the percentages stay.
	got = c.saveSplit(map[string]any{"action": "split_bill", "bill_id": b.ID, "payer_id": f.casey}).Bill
	if got.Split.PayerID != int64(f.casey) || !slices.Equal(percents(got.Split.Portions), []string{"40.00", "60.00"}) || got.Split.FromOn != "2026-11-20" {
		t.Errorf("new payer = %+v", got.Split)
	}
	c.refused("save_split", map[string]any{"action": "set_paid_from", "bill_id": b.ID, "paid_from_account_id": checking}, noBillRights)
	c.saveSplit(map[string]any{"action": "split_bill", "bill_id": b.ID, "payer_id": f.jordan})
	c.refused("save_split", map[string]any{"action": "set_paid_from", "bill_id": b.ID},
		"paid_from_account_id: Choose the account, or 0 for none.")
	if out := c.saveSplit(map[string]any{"action": "set_paid_from", "bill_id": b.ID, "paid_from_account_id": checking}); !out.PaidFromSet {
		t.Errorf("paid from = %+v", out)
	}
	if read = c.bill(b.ID); read.PaidFromAccountID == nil || *read.PaidFromAccountID != checking {
		t.Errorf("paid from %+v", read.PaidFromAccountID)
	}
	c.saveSplit(map[string]any{"action": "set_paid_from", "bill_id": b.ID, "paid_from_account_id": 0})
	if read = c.bill(b.ID); read.PaidFromAccountID != nil {
		t.Errorf("paid from %d after none", *read.PaidFromAccountID)
	}

	// One due date's own payer and percentages.
	due := c.saveBill(map[string]any{"action": "change_due", "bill_id": b.ID, "scheduled_on": "2026-11-20", "payer_id": f.casey,
		"portions": f.portions("25", "75")}).Due
	if due.Entry.PayerID != int64(f.casey) || !slices.Equal(percents(due.Entry.Portions), []string{"25.00", "75.00"}) {
		t.Errorf("due date = %+v", due.Entry)
	}
	wantErrorPrefix(t, callTool(t, c.cs, "save_split", map[string]any{"action": "split_bill", "bill_id": b.ID, "portions": f.portions("60", "30")}), "portions: ")
	c.refused("save_split", map[string]any{"action": "split_bill", "bill_id": b.ID, "portions": f.portions("60.125", "39.875")},
		"portions[0].percent: Write the rate as a percent, like 12.99, from 0 to 100.")

	// The member who does not own it ends the split and sees the bill no longer.
	casey := h.tools(oidctest.Casey)
	if out := casey.saveSplit(map[string]any{"action": "end_bill_split", "bill_id": b.ID}); !out.Ended || !out.OutOfSight || out.Bill != nil {
		t.Errorf("ended = %+v", out)
	}
	casey.refused("get_bill", map[string]any{"bill_id": b.ID}, notFound)
	c.refused("save_split", map[string]any{"action": "end_bill_split", "bill_id": b.ID}, "No group splits this bill.")
	c.refused("save_split", map[string]any{"action": "set_paid_from", "bill_id": b.ID, "paid_from_account_id": 0}, "No group splits this bill.")
	if read = c.bill(b.ID); read.Split != nil || read.Dues[0].Entry != nil {
		t.Errorf("after the split = %+v", read)
	}
	h.wantAI("history", "bill.added", "bill.removed")

	// A bill can be split as it is added.
	b = c.saveBill(map[string]any{"action": "add", "name": "Internet", "expected": "80", "first_on": "2026-11-21", "repeat": "monthly",
		"group_id": f.group, "bill_type_id": f.billType, "payer_id": f.jordan, "portions": f.portions("70", "30")}).Bill
	if b.Split == nil || !slices.Equal(percents(b.Split.Portions), []string{"30.00", "70.00"}) {
		t.Errorf("added with a split = %+v", b)
	}
	wantEnum(t, callTool(t, c.cs, "save_split", map[string]any{"action": "share"}), "action", "share")
}

// TestSplitLoanTellsNothingOfTheAccount: get_bill and list_bills on a split loan show
// a member of the group no balance and no rate, and no ID of the account.
func TestSplitLoanTellsNothingOfTheAccount(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	f := h.splitsFixture()
	h.setAI(f.jordan, true, true)
	h.setAI(f.casey, true, true)
	loan := h.loan(f.jordan)
	h.exec(`update accounts set created_at = '2026-11-01' where id = $1`, loan)
	c := h.tools(oidctest.Jordan)
	own, ok := c.bills()["Car loan"]
	if !ok || own.Kind != "loan" || own.AccountID == nil || *own.AccountID != loan {
		t.Fatalf("loan bill = %+v", own)
	}
	c.saveSplit(map[string]any{"action": "split_bill", "bill_id": own.ID, "group_id": f.group, "bill_type_id": f.billType,
		"payer_id": f.jordan, "from_on": own.Next.ScheduledOn})

	casey := h.tools(oidctest.Casey)
	b := casey.bill(own.ID)
	if b.Kind != "loan" || b.Name != "Car loan" || len(b.Dues) == 0 || b.Dues[0].Expected != "334.30" || b.AccountID != nil || b.PaidFromAccountID != nil {
		t.Errorf("bill = %+v", b)
	}
	times := regexp.MustCompile(`"at":"[^"]*"`)
	for _, text := range []string{raw(t, callTool(t, casey.cs, "get_bill", map[string]any{"bill_id": own.ID})),
		raw(t, callTool(t, casey.cs, "list_bills", nil)),
		raw(t, callTool(t, casey.cs, "get_bill", map[string]any{"bill_id": own.ID, "history": true}))} {
		text = times.ReplaceAllString(text, "") // their digits are of no account
		for _, secret := range []string{"balance", "rate", "8412", "6.00", "account_id", "accountId", "term"} {
			if strings.Contains(text, secret) {
				t.Errorf("a member reads %q in %s", secret, text)
			}
		}
	}
	for _, who := range []tools{c, casey} {
		who.refused("save_bill", map[string]any{"action": "stop", "bill_id": own.ID}, "This bill follows its account. Change the account instead.")
	}
}

// TestBillWithoutItsName: someone who only sees the account that pays a split bill gets
// no name, group or person of it.
func TestBillWithoutItsName(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	f := h.splitsFixture()
	h.setAI(f.jordan, true, true)
	riley := h.person(oidctest.Riley, true, true)
	checking := h.manual(f.jordan, "Everyday", accounts.KindChecking, 100000)
	h.share(f.jordan, checking, riley, accounts.RightsEdit)
	b := h.tools(oidctest.Jordan).saveBill(map[string]any{"action": "add", "name": "Rent", "expected": "1850", "first_on": "2026-11-20",
		"repeat": "monthly", "paid_from_account_id": checking, "group_id": f.group, "bill_type_id": f.billType, "payer_id": f.jordan}).Bill

	c := h.tools(oidctest.Riley)
	got := c.bill(b.ID)
	if got.Name != accounts.LabelSplitBill || !got.NameHidden || got.Split != nil || got.Next == nil || got.Next.Expected != "1850.00" || len(got.Can) != 0 {
		t.Errorf("bill = %+v", got)
	}
	for _, text := range []string{raw(t, callTool(t, c.cs, "get_bill", map[string]any{"bill_id": b.ID})), raw(t, callTool(t, c.cs, "list_bills", nil))} {
		for _, secret := range []string{"Rent", "House", "Jordan", "Casey", "Electric", "monthly", "group_id", "entry_id"} {
			if strings.Contains(text, secret) {
				t.Errorf("Riley reads %q in %s", secret, text)
			}
		}
	}
	c.refused("get_bill", map[string]any{"bill_id": b.ID, "history": true}, noBillRights)
	c.refused("save_bill", map[string]any{"action": "change", "bill_id": b.ID, "revision": got.Revision, "name": "Mine"}, noBillRights)
	c.refused("save_bill", map[string]any{"action": "delete", "bill_id": b.ID}, noBillRights)
	c.refused("save_split", map[string]any{"action": "end_bill_split", "bill_id": b.ID}, noBillRights)
}

// TestSplitTransactionTools splits a transaction alone, and changes and removes the
// split by the entry's IDs.
func TestSplitTransactionTools(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	f := h.splitsFixture()
	h.setAI(f.jordan, true, true)
	h.setAI(f.casey, true, true)
	checking := h.manual(f.jordan, "Everyday", accounts.KindChecking, 100000)
	dinner := h.entry(f.jordan, checking, "2026-11-12", -6000, "THAI PALACE")
	c := h.tools(oidctest.Jordan)
	split := map[string]any{"action": "split_transaction", "transaction_id": dinner, "group_id": f.group, "bill_type_id": f.billType}
	e := c.saveSplit(split).Entry
	if e == nil || e.Name != "THAI PALACE" || e.Actual != "60.00" || e.GroupID != f.group || e.PayerID != int64(f.jordan) ||
		!slices.Equal(percents(e.Portions), []string{"50.00", "50.00"}) {
		t.Fatalf("entry = %+v", e)
	}

	// Any member changes it, also one who cannot see the account.
	casey := h.tools(oidctest.Casey)
	change := func(c tools, args map[string]any) *entryOut {
		t.Helper()
		var out saveSplitEntryOut
		maps.Copy(args, map[string]any{"action": "change", "group_id": e.GroupID, "entry_id": e.EntryID})
		decode(t, callTool(t, c.cs, "save_split_entry", args), &out)
		return out.Entry
	}
	got := change(casey, map[string]any{"name": "Dinner", "comment": "Birthday", "portions": f.portions("30", "70")})
	if got.Name != "Dinner" || got.Comment != "Birthday" || !slices.Equal(percents(got.Portions), []string{"30.00", "70.00"}) ||
		got.TransactionID != nil || got.AccountID != nil || !slices.Contains(got.Can, "text") || slices.Contains(got.Can, "amount") {
		t.Errorf("changed = %+v", got)
	}
	if got = change(c, map[string]any{"comment": ""}); got.Comment != "" || got.Name != "Dinner" || got.TransactionID == nil || *got.TransactionID != dinner {
		t.Errorf("without its comment = %+v", got)
	}
	casey.refused("save_split_entry", map[string]any{"action": "change", "group_id": e.GroupID, "entry_id": e.EntryID, "actual": "5"},
		"The amount and the date come from the linked transaction.")
	var gone saveSplitEntryOut
	decode(t, callTool(t, casey.cs, "save_split_entry", map[string]any{"action": "remove", "group_id": e.GroupID, "entry_id": e.EntryID}), &gone)
	if !gone.Removed || gone.Entry != nil {
		t.Errorf("removed = %+v", gone)
	}
	c.refused("get_month", map[string]any{"group_id": e.GroupID, "entry_id": e.EntryID}, notFound)

	c.saveSplit(split)
	if out := c.saveSplit(map[string]any{"action": "unsplit_transaction", "transaction_id": dinner}); !out.Ended {
		t.Errorf("unsplit = %+v", out)
	}
	c.refused("save_split", map[string]any{"action": "unsplit_transaction", "transaction_id": dinner}, "This transaction is not split.")
	wantEnum(t, callTool(t, c.cs, "save_split_entry", map[string]any{"action": "add", "group_id": e.GroupID, "entry_id": e.EntryID}), "action", "add")
	h.wantAI("history", "bill.deleted")
}

// TestLinkToAnEndedSplit: a member who does not see a bill pays the entry that its ended
// split left, from the list that get_month gives.
func TestLinkToAnEndedSplit(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	f := h.splitsFixture()
	h.setAI(f.jordan, true, true)
	h.setAI(f.casey, true, true)
	checking := h.manual(f.jordan, "Everyday", accounts.KindChecking, 100000)
	paid := h.entry(f.jordan, checking, "2026-11-14", -4600, "WATER")
	casey, c := h.tools(oidctest.Casey), h.tools(oidctest.Jordan)
	// Casey's bill: a paid entry stays when the split ends. Jordan then clears the amount.
	casey.saveBill(map[string]any{"action": "change_due", "bill_id": f.water, "scheduled_on": "2026-11-20", "actual": "45.50"})
	casey.saveSplit(map[string]any{"action": "end_bill_split", "bill_id": f.water})
	var month getMonthOut
	decode(t, callTool(t, c.cs, "get_month", map[string]any{"group_id": f.group, "month": "2026-11"}), &month)
	i := slices.IndexFunc(month.MonthView.Bills, func(e entryOut) bool { return e.Name == "Water Co" })
	if i < 0 || month.MonthView.Bills[i].BillID != nil {
		t.Fatalf("month = %+v", month.MonthView)
	}
	entry := month.MonthView.Bills[i]
	c.refused("save_split_entry", map[string]any{"action": "change", "group_id": entry.GroupID, "entry_id": entry.EntryID, "date": "2036-01-01"},
		"date: The date must be from 2024-11-15 to 2027-11-15.")
	var out saveSplitEntryOut
	decode(t, callTool(t, c.cs, "save_split_entry", map[string]any{"action": "change", "group_id": entry.GroupID, "entry_id": entry.EntryID,
		"clear_actual": true}), &out)
	if out.Entry.Actual != "" {
		t.Errorf("cleared = %+v", out.Entry)
	}

	decode(t, callTool(t, c.cs, "get_month", map[string]any{"to_link": true}), &month)
	if len(month.ToLink) != 1 || month.ToLink[0].EntryID != entry.EntryID || month.ToLink[0].GroupID != f.group || month.ToLink[0].Name != "Water Co" ||
		month.ToLink[0].Expected != "45.50" || month.ToLink[0].Date != "2026-11-20" || month.ToLink[0].GroupName != "House" {
		t.Fatalf("to link = %+v", month.ToLink)
	}
	link := map[string]any{"action": "entry", "transaction_id": paid, "group_id": f.group}
	c.refused("link_transaction", link, "entry_id: Choose the payment.")
	link["entry_id"] = month.ToLink[0].EntryID
	decode(t, callTool(t, c.cs, "link_transaction", link), &struct{}{})
	decode(t, callTool(t, c.cs, "get_month", map[string]any{"group_id": f.group, "entry_id": entry.EntryID}), &month)
	if month.Entry.Actual != "46.00" || len(month.Entry.Links) != 1 {
		t.Errorf("paid entry = %+v", month.Entry)
	}
	delete(link, "group_id")
	c.refused("link_transaction", link, "group_id: Choose the group.")
	c.refused("get_month", nil, "group_id: Choose the group.")
	c.refused("get_month", map[string]any{"to_link": true, "group_id": f.group}, "Give to_link alone.")
}

// TestMoveBillToAccountTool makes a bill the payment of a loan that get_bill offers.
func TestMoveBillToAccountTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	loan := h.loan(jordan)
	c := h.tools(oidctest.Jordan)
	b := c.saveBill(map[string]any{"action": "add", "name": "Car", "expected": "334.30", "first_on": "2026-12-10", "repeat": "monthly"}).Bill
	read := c.bill(b.ID)
	if len(read.MoveTo) != 1 || read.MoveTo[0].AccountID != loan || read.MoveTo[0].Name != "Car loan" || !slices.Contains(read.Can, "move_to_account") {
		t.Fatalf("move to = %+v, can %v", read.MoveTo, read.Can)
	}
	got := c.saveBill(map[string]any{"action": "move_to_account", "bill_id": b.ID, "account_id": read.MoveTo[0].AccountID}).Bill
	if got == nil || got.ID == b.ID || got.Kind != "loan" || *got.AccountID != loan {
		t.Errorf("account's bill = %+v", got)
	}
	c.refused("save_bill", map[string]any{"action": "move_to_account", "bill_id": got.ID}, "This bill follows its account. Change the account instead.")
}

// TestBillToolsNeedChanges: without Allow changes or the write scope nobody saves a bill
// or a split. The text names what is missing.
func TestBillToolsNeedChanges(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	f := h.splitsFixture()
	calls := map[string]map[string]any{
		"save_bill":        {"action": "stop", "bill_id": f.water},
		"save_split":       {"action": "end_bill_split", "bill_id": f.water},
		"save_split_entry": {"action": "remove", "group_id": f.group, "entry_id": f.entry},
	}
	before := h.tableCounts()
	cs := h.connect(h.token(oidctest.Jordan, allScopes...))
	for name, args := range calls {
		wantError(t, callTool(t, cs, name, args), string(changesOff))
	}
	h.sameCounts("with Allow changes off", before)
	h.setAI(f.jordan, true, true)
	before = h.tableCounts()
	cs = h.connect(h.token(oidctest.Jordan, "read:splits", "read:accounts"))
	for name, scope := range map[string]string{"save_bill": "write:accounts", "save_split": "write:accounts", "save_split_entry": "write:splits"} {
		wantError(t, callTool(t, cs, name, calls[name]), string(noPermission(scope)))
	}
	h.sameCounts("without the write scope", before)
	b, _, err := h.Accounts.GetBill(context.Background(), f.casey, f.water)
	if err != nil || b.Split == nil || b.Schedule.StoppedOn != nil {
		t.Errorf("the bill changed: %+v, %v", b, err)
	}
}

// TestLookAheadNamesTheEntry: a change of the look-ahead that is a split bill gives the
// group and the entry, which get_month takes.
func TestLookAheadNamesTheEntry(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	s := h.budgetSeed()
	h.setAI(s.jordan, true, true)
	g, err := h.Splits.CreateGroup(context.Background(), s.jordan, "House")
	if err != nil {
		t.Fatal(err)
	}
	bt, err := h.Splits.CreateBillType(context.Background(), s.jordan, g.ID, "Water", []money.Portion{{Person: s.jordan, BP: 10000}})
	if err != nil {
		t.Fatal(err)
	}
	c := h.tools(oidctest.Jordan)
	b := c.saveBill(map[string]any{"action": "add", "name": "Water Co", "expected": "45.50", "first_on": "2026-11-21", "repeat": "never",
		"paid_from_account_id": s.checking, "group_id": g.ID, "bill_type_id": bt.ID, "payer_id": s.jordan}).Bill
	var fd getFinanceDayOut
	decode(t, callTool(t, c.cs, "get_finance_day", nil), &fd)
	i := slices.IndexFunc(fd.Panels, func(p panelOut) bool { return p.Mine })
	var found bool
	for _, p := range fd.Panels[i].LookAhead.Points {
		for _, x := range p.Changes {
			if x.BillID != b.ID {
				continue
			}
			found = true
			var month getMonthOut
			decode(t, callTool(t, c.cs, "get_month", map[string]any{"group_id": x.GroupID, "entry_id": x.EntryID}), &month)
			if month.Entry == nil || month.Entry.Name != "Water Co" || x.RefID != 0 {
				t.Errorf("change %+v opens %+v", x, month.Entry)
			}
		}
	}
	if !found {
		t.Errorf("no change of the bill: %+v", fd.Panels[i].LookAhead)
	}
}
