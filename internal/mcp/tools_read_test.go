package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/oidctest"
	"github.com/ReignBock/myfi/internal/splits"
)

// manual adds a manual account for p.
func (h *harness) manual(p money.PersonID, name, kind string, balance money.Cents) int64 {
	h.t.Helper()
	a, err := h.Accounts.CreateManual(context.Background(), p, accounts.ManualInput{Name: name, Kind: kind,
		StartingBalance: balance, StartingOn: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)})
	if err != nil {
		h.t.Fatal(err)
	}
	return a.ID
}

// callTool calls a tool and fails the test on a protocol error.
func callTool(t *testing.T, cs *sdk.ClientSession, name string, args map[string]any) *sdk.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res
}

// decode reads a tool result's structured content into v, a pointer. v is
// zeroed first, so nothing from an earlier result stays in it.
func decode(t *testing.T, res *sdk.CallToolResult, v any) {
	t.Helper()
	if res.IsError {
		t.Fatalf("tool error: %v", res.Content)
	}
	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	reflect.ValueOf(v).Elem().SetZero()
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%s: %v", b, err)
	}
}

func TestOverviewToolListsAccounts(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, false)
	h.person(oidctest.Casey, false, false)
	checking := h.manual(jordan, "Everyday checking", accounts.KindChecking, 123456)
	card := h.manual(jordan, "Travel card", accounts.KindCard, -25005)

	cs := h.connect(h.token(oidctest.Jordan, "read:splits", "read:accounts"))
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(tools.Tools, func(t *sdk.Tool) bool { return t.Name == "overview" })
	if i < 0 {
		t.Fatalf("no overview tool in %v", tools.Tools)
	}
	if a := tools.Tools[i].Annotations; a == nil || !a.ReadOnlyHint {
		t.Errorf("overview annotations = %+v, want read-only", a)
	}

	var out struct {
		You struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"you"`
		Today    string `json:"today"`
		TimeZone string `json:"time_zone"`
		People   []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"people"`
		Cash     string `json:"cash"`
		Accounts []struct {
			ID        int64  `json:"id"`
			Name      string `json:"name"`
			Kind      string `json:"kind"`
			Balance   string `json:"balance"`
			Predicted bool   `json:"predicted"`
			Rights    string `json:"rights"`
		} `json:"accounts"`
		FinanceDays    []int `json:"finance_days"`
		Connections    []any `json:"connections"`
		NeedsAttention []any `json:"needs_attention"`
	}
	decode(t, callTool(t, cs, "overview", nil), &out)

	if out.You.ID != int64(jordan) || out.You.Name != "Jordan" || out.Today != "2026-11-15" || out.TimeZone != "UTC" {
		t.Errorf("you/today = %+v %q %q", out.You, out.Today, out.TimeZone)
	}
	if len(out.People) != 2 {
		t.Errorf("people = %+v", out.People)
	}
	if out.Cash != "1234.56" {
		t.Errorf("cash = %q, want 1234.56", out.Cash)
	}
	got := map[int64]string{}
	for _, a := range out.Accounts {
		got[a.ID] = a.Name + " " + a.Kind + " " + a.Balance + " " + a.Rights
	}
	want := map[int64]string{
		checking: "Everyday checking checking 1234.56 owner",
		card:     "Travel card card -250.05 owner",
	}
	if len(got) != len(want) || got[checking] != want[checking] || got[card] != want[card] {
		t.Errorf("accounts = %v, want %v", got, want)
	}
	if out.FinanceDays == nil || out.Connections == nil || out.NeedsAttention == nil {
		t.Errorf("empty lists must be [], not null: %+v", out)
	}
}

func TestOverviewToolRefusesABadView(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.person(oidctest.Jordan, true, false)
	cs := h.connect(h.token(oidctest.Jordan, "read:splits", "read:accounts"))
	res := callTool(t, cs, "overview", map[string]any{"view": "everything"})
	if !res.IsError {
		t.Fatal("a bad view was accepted")
	}
	text := res.Content[0].(*sdk.TextContent).Text
	if text != "view: Choose ours or mine." {
		t.Errorf("error text = %q", text)
	}
}

func TestToolCallLogOmitsArguments(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, false)
	h.manual(jordan, "Secret savings name", accounts.KindSavings, 987654)
	tok := h.token(oidctest.Jordan, "read:splits", "read:accounts")
	cs := h.connect(tok)
	decode(t, callTool(t, cs, "overview", map[string]any{"view": "mine"}), &struct{}{})
	if res := callTool(t, cs, "overview", map[string]any{"view": "argument-marker"}); !res.IsError {
		t.Fatal("a bad view was accepted")
	}

	var lines []map[string]any
	for line := range strings.Lines(h.Logs.String()) {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		if rec["msg"] == "mcp tool" {
			lines = append(lines, rec)
		}
	}
	if len(lines) != 2 {
		t.Fatalf("%d mcp tool lines, want 2: %s", len(lines), h.Logs.String())
	}
	for i, rec := range lines {
		keys := make([]string, 0, len(rec))
		for k := range rec {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		if !slices.Equal(keys, []string{"level", "msg", "ok", "person_id", "time", "tool"}) {
			t.Errorf("line %d keys = %v", i, keys)
		}
		if rec["level"] != "INFO" || rec["tool"] != "overview" || rec["person_id"] != float64(jordan) {
			t.Errorf("line %d = %v", i, rec)
		}
	}
	if lines[0]["ok"] != true || lines[1]["ok"] != false {
		t.Errorf("ok values = %v, %v", lines[0]["ok"], lines[1]["ok"])
	}
	logs := h.Logs.String()
	for _, leak := range []string{tok, "argument-marker", "Secret savings name", "9876.54"} {
		if strings.Contains(logs, leak) {
			t.Errorf("the log holds %q", leak)
		}
	}
}

// dollars matches a dollar string such as "1234.56" or "-0.05".
var dollars = regexp.MustCompile(`^-?[0-9]+\.[0-9]{2}$`)

func checkDollars(t *testing.T, what, s string) {
	t.Helper()
	if !dollars.MatchString(s) {
		t.Errorf("%s = %q, want a dollar string", what, s)
	}
}

func ptr[T any](v T) *T { return &v }

func day(s string) time.Time {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return d
}

// splitsFixture is a group "House" of Jordan and Casey, with a bill type
// "Electric" split 50/50, a $123.45 bill Jordan paid on Nov 5, and a
// recurring "Water Co" bill Casey pays, expected at $45.50 on the 20th.
type splitsFixture struct {
	jordan, casey                money.PersonID
	group, billType, bill, recur int64
}

func (h *harness) splitsFixture() splitsFixture {
	h.t.Helper()
	ctx := context.Background()
	f := splitsFixture{jordan: h.person(oidctest.Jordan, true, false), casey: h.person(oidctest.Casey, false, false)}
	g, err := h.Splits.CreateGroup(ctx, f.jordan, "House")
	if err != nil {
		h.t.Fatal(err)
	}
	f.group = g.ID
	if _, err := h.Splits.AddMember(ctx, f.jordan, f.group, f.casey); err != nil {
		h.t.Fatal(err)
	}
	bt, err := h.Splits.CreateBillType(ctx, f.jordan, f.group, "Electric",
		[]money.Portion{{Person: f.jordan, BP: 5000}, {Person: f.casey, BP: 5000}})
	if err != nil {
		h.t.Fatal(err)
	}
	f.billType = bt.ID
	b, err := h.Splits.CreateBill(ctx, f.jordan, f.group, splits.BillInput{BillTypeID: bt.ID, Payee: "Power Co",
		Payer: f.jordan, Date: day("2026-11-05"), Actual: ptr(money.Cents(12345))})
	if err != nil {
		h.t.Fatal(err)
	}
	f.bill = b.ID
	r, err := h.Splits.CreateRecurring(ctx, f.jordan, f.group, splits.RecurringInput{BillTypeID: bt.ID, Payee: "Water Co",
		Payer: f.casey, Expected: 4550, DayOfMonth: 20, StartMonth: months.Month{Year: 2026, Month: time.November}})
	if err != nil {
		h.t.Fatal(err)
	}
	f.recur = r.ID
	return f
}

func TestGetGroupTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	f := h.splitsFixture()
	cs := h.connect(h.token(oidctest.Jordan, "read:splits"))

	var list struct {
		Groups []struct {
			ID           int64       `json:"id"`
			Name         string      `json:"name"`
			Members      []personOut `json:"members"`
			CurrentMonth string      `json:"current_month"`
		} `json:"groups"`
	}
	decode(t, callTool(t, cs, "get_group", nil), &list)
	if len(list.Groups) != 1 || list.Groups[0].ID != f.group || list.Groups[0].Name != "House" ||
		len(list.Groups[0].Members) != 2 || list.Groups[0].CurrentMonth != "2026-11" {
		t.Fatalf("groups = %+v", list.Groups)
	}

	var one struct {
		Group struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"group"`
		BillTypes []struct {
			ID       int64  `json:"id"`
			Name     string `json:"name"`
			Portions []struct {
				PersonID   int64  `json:"person_id"`
				PersonName string `json:"person_name"`
				Percent    string `json:"percent"`
			} `json:"portions"`
		} `json:"bill_types"`
		RecurringBills []struct {
			ID           int64  `json:"id"`
			Payee        string `json:"payee"`
			BillTypeID   int64  `json:"bill_type_id"`
			BillTypeName string `json:"bill_type_name"`
			PayerID      int64  `json:"payer_id"`
			PayerName    string `json:"payer_name"`
			Expected     string `json:"expected"`
			DayOfMonth   int    `json:"day_of_month"`
			StartMonth   string `json:"start_month"`
		} `json:"recurring_bills"`
	}
	decode(t, callTool(t, cs, "get_group", map[string]any{"group_id": f.group}), &one)
	if one.Group.ID != f.group || one.Group.Name != "House" {
		t.Errorf("group = %+v", one.Group)
	}
	if len(one.BillTypes) != 1 || one.BillTypes[0].ID != f.billType || one.BillTypes[0].Name != "Electric" ||
		len(one.BillTypes[0].Portions) != 2 {
		t.Fatalf("bill types = %+v", one.BillTypes)
	}
	for _, p := range one.BillTypes[0].Portions {
		if p.Percent != "50.00" || p.PersonName == "" {
			t.Errorf("portion = %+v, want 50.00 with a name", p)
		}
	}
	want := []string{fmt.Sprint(f.recur), "Water Co", fmt.Sprint(f.billType), "Electric", fmt.Sprint(f.casey), "Casey",
		"45.50", "20", "2026-11"}
	if len(one.RecurringBills) != 1 {
		t.Fatalf("recurring = %+v", one.RecurringBills)
	}
	r := one.RecurringBills[0]
	got := []string{fmt.Sprint(r.ID), r.Payee, fmt.Sprint(r.BillTypeID), r.BillTypeName, fmt.Sprint(r.PayerID), r.PayerName,
		r.Expected, fmt.Sprint(r.DayOfMonth), r.StartMonth}
	if !slices.Equal(got, want) {
		t.Errorf("recurring = %v, want %v", got, want)
	}

	if text := toolText(t, callTool(t, cs, "get_group", map[string]any{"group_id": f.group + 100})); text != "Not found, or not shared with you." {
		t.Errorf("missing group: %q", text)
	}
}

func TestGetMonthTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	f := h.splitsFixture()
	cs := h.connect(h.token(oidctest.Jordan, "read:splits"))

	var list struct {
		Months []struct {
			Month     string `json:"month"`
			Settled   bool   `json:"settled"`
			BillCount int    `json:"bill_count"`
		} `json:"months"`
	}
	decode(t, callTool(t, cs, "get_month", map[string]any{"group_id": f.group}), &list)
	if len(list.Months) == 0 || list.Months[0].Month != "2026-11" || list.Months[0].BillCount < 1 {
		t.Fatalf("months = %+v", list.Months)
	}

	type bill struct {
		ID           int64  `json:"id"`
		Payee        string `json:"payee"`
		BillTypeName string `json:"bill_type_name"`
		PayerName    string `json:"payer_name"`
		Date         string `json:"date"`
		Actual       string `json:"actual"`
		Expected     string `json:"expected"`
		Portions     []struct {
			Percent    string `json:"percent"`
			PersonName string `json:"person_name"`
		} `json:"portions"`
		Links []any `json:"links"`
	}
	type monthView struct {
		Month    string `json:"month"`
		Version  string `json:"version"`
		Bills    []bill `json:"bills"`
		Balances []struct {
			PersonID   int64  `json:"person_id"`
			PersonName string `json:"person_name"`
			Paid       string `json:"paid"`
			Share      string `json:"share"`
			Balance    string `json:"balance"`
		} `json:"balances"`
		Transfers []struct {
			FromID   int64  `json:"from_person_id"`
			FromName string `json:"from_person_name"`
			ToID     int64  `json:"to_person_id"`
			ToName   string `json:"to_person_name"`
			Amount   string `json:"amount"`
		} `json:"transfers"`
	}
	var wrap struct {
		MonthView monthView `json:"month_view"`
	}
	decode(t, callTool(t, cs, "get_month", map[string]any{"group_id": f.group, "month": "2026-11"}), &wrap)
	month := wrap.MonthView
	if month.Month != "2026-11" || month.Version == "" {
		t.Errorf("month = %q version %q", month.Month, month.Version)
	}
	i := slices.IndexFunc(month.Bills, func(b bill) bool { return b.ID == f.bill })
	if i < 0 {
		t.Fatalf("bills = %+v", month.Bills)
	}
	if b := month.Bills[i]; b.Payee != "Power Co" || b.Actual != "123.45" || b.BillTypeName != "Electric" ||
		b.PayerName != "Jordan" || b.Date != "2026-11-05" || len(b.Portions) != 2 || b.Portions[0].Percent != "50.00" {
		t.Errorf("bill = %+v", b)
	}
	for _, b := range month.Bills {
		if b.Payee == "Water Co" && b.Expected != "45.50" {
			t.Errorf("recurring bill = %+v, want expected 45.50", b)
		}
	}
	if len(month.Balances) != 2 {
		t.Fatalf("balances = %+v", month.Balances)
	}
	for _, b := range month.Balances {
		checkDollars(t, "paid", b.Paid)
		checkDollars(t, "share", b.Share)
		checkDollars(t, "balance", b.Balance)
		if b.PersonName == "" {
			t.Errorf("balance without a name: %+v", b)
		}
	}
	if len(month.Transfers) != 1 || month.Transfers[0].FromID != int64(f.casey) || month.Transfers[0].ToName != "Jordan" {
		t.Fatalf("transfers = %+v", month.Transfers)
	}
	checkDollars(t, "transfer", month.Transfers[0].Amount)

	var one struct {
		Bill bill `json:"bill"`
	}
	decode(t, callTool(t, cs, "get_month", map[string]any{"group_id": f.group, "bill_id": f.bill}), &one)
	if one.Bill.ID != f.bill || one.Bill.Actual != "123.45" || one.Bill.Links == nil ||
		one.Bill.PayerName != "Jordan" || len(one.Bill.Portions) != 2 || one.Bill.Portions[0].PersonName == "" {
		t.Errorf("bill = %+v", one.Bill)
	}

	if text := toolText(t, callTool(t, cs, "get_month", map[string]any{"group_id": f.group, "month": "November"})); !strings.HasPrefix(text, "month: ") {
		t.Errorf("bad month: %q", text)
	}
}

// loan adds Jordan's manual 6.00% car loan, owing $8,412.00 on Nov 1, with a
// payment of $334.30 due on the 10th. Its balances are predicted.
func (h *harness) loan(p money.PersonID) int64 {
	h.t.Helper()
	id := h.manual(p, "Car loan", accounts.KindLoan, -841200)
	if err := h.Accounts.SetDetails(context.Background(), p, id, accounts.Details{DueDay: 10, RateBP: 600,
		PaymentCents: ptr(money.Cents(33430)), TermMonths: ptr(60)}); err != nil {
		h.t.Fatal(err)
	}
	return id
}

func TestGetAccountTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, false)
	loan := h.loan(jordan)
	cs := h.connect(h.token(oidctest.Jordan, "read:splits", "read:accounts"))

	var out struct {
		Account struct {
			ID        int64  `json:"id"`
			Name      string `json:"name"`
			Balance   string `json:"balance"`
			Predicted bool   `json:"predicted"`
		} `json:"account"`
		Details *struct {
			DueDay     int    `json:"due_day"`
			Rate       string `json:"rate"`
			Payment    string `json:"payment"`
			TermMonths int    `json:"term_months"`
		} `json:"details"`
		Promotions []any `json:"promotions"`
		Due        []struct {
			DueOn     string `json:"due_on"`
			Amount    string `json:"amount"`
			Paid      string `json:"paid"`
			SinceOn   string `json:"since_on"`
			Predicted bool   `json:"predicted"`
		} `json:"due"`
		Predictions []struct {
			OnDay           string `json:"on_day"`
			Balance         string `json:"balance"`
			Predicted       bool   `json:"predicted"`
			LastConfirmed   string `json:"last_confirmed"`
			LastConfirmedOn string `json:"last_confirmed_on"`
		} `json:"predictions"`
		Payments    []any `json:"payments"`
		Shares      []any `json:"shares"`
		AutoConfirm *struct {
			On      bool `json:"on"`
			Streak  int  `json:"streak"`
			Offered bool `json:"offered"`
		} `json:"auto_confirm"`
	}
	decode(t, callTool(t, cs, "get_account", map[string]any{"account_id": loan}), &out)
	if out.Account.ID != loan || out.Account.Name != "Car loan" {
		t.Errorf("account = %+v", out.Account)
	}
	checkDollars(t, "balance", out.Account.Balance)
	if out.Details == nil || out.Details.DueDay != 10 || out.Details.Rate != "6.00" || out.Details.Payment != "334.30" ||
		out.Details.TermMonths != 60 {
		t.Errorf("details = %+v", out.Details)
	}
	if len(out.Predictions) == 0 {
		t.Fatal("no predictions")
	}
	for _, p := range out.Predictions {
		if !p.Predicted {
			t.Errorf("prediction %+v is not marked predicted", p)
		}
		checkDollars(t, "prediction balance", p.Balance)
		checkDollars(t, "last confirmed", p.LastConfirmed)
	}
	if out.Predictions[0].LastConfirmed != "-8412.00" {
		t.Errorf("last confirmed = %q", out.Predictions[0].LastConfirmed)
	}
	if len(out.Due) == 0 {
		t.Fatal("nothing due")
	}
	for _, d := range out.Due {
		checkDollars(t, "due amount", d.Amount)
		checkDollars(t, "due paid", d.Paid)
		if _, err := time.Parse(time.DateOnly, d.SinceOn); err != nil {
			t.Errorf("due since_on = %q", d.SinceOn)
		}
	}
	if out.Promotions == nil || out.Payments == nil || out.Shares == nil {
		t.Errorf("empty lists must be []: %+v", out)
	}
	if out.AutoConfirm == nil || out.AutoConfirm.On {
		t.Errorf("auto-confirm = %+v, want off", out.AutoConfirm)
	}
}

func TestListTransactionsTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := context.Background()
	jordan := h.person(oidctest.Jordan, true, false)
	checking := h.manual(jordan, "Everyday checking", accounts.KindChecking, 100000)
	tx, err := h.Accounts.AddEntry(ctx, jordan, checking, accounts.EntryInput{PostedOn: day("2026-11-10"),
		Amount: -4599, Description: "Grocer"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Accounts.Comment(ctx, jordan, tx.ID, "Weekly shop"); err != nil {
		t.Fatal(err)
	}
	cs := h.connect(h.token(oidctest.Jordan, "read:splits", "read:accounts"))

	type txOut struct {
		ID          int64  `json:"id"`
		AccountID   int64  `json:"account_id"`
		PostedOn    string `json:"posted_on"`
		Amount      string `json:"amount"`
		Description string `json:"description"`
		Source      string `json:"source"`
		Links       []any  `json:"links"`
		Comments    []struct {
			ID         int64  `json:"id"`
			PersonName string `json:"person_name"`
			Body       string `json:"body"`
		} `json:"comments"`
	}
	var out struct {
		Transactions []txOut `json:"transactions"`
		NextCursor   string  `json:"next_cursor"`
	}
	decode(t, callTool(t, cs, "list_transactions", map[string]any{"account_id": checking, "include_comments": true}), &out)
	i := slices.IndexFunc(out.Transactions, func(x txOut) bool { return x.ID == tx.ID })
	if i < 0 {
		t.Fatalf("transactions = %+v", out.Transactions)
	}
	got := out.Transactions[i]
	if got.Amount != "-45.99" || got.Description != "Grocer" || got.PostedOn != "2026-11-10" || got.AccountID != checking ||
		got.Links == nil {
		t.Errorf("transaction = %+v", got)
	}
	if len(got.Comments) != 1 || got.Comments[0].Body != "Weekly shop" || got.Comments[0].PersonName != "Jordan" {
		t.Errorf("comments = %+v", got.Comments)
	}
	for _, x := range out.Transactions {
		checkDollars(t, "amount", x.Amount)
	}

	var plain struct {
		Transactions []map[string]any `json:"transactions"`
	}
	decode(t, callTool(t, cs, "list_transactions", map[string]any{"account_id": checking}), &plain)
	for _, x := range plain.Transactions {
		if _, ok := x["comments"]; ok {
			t.Errorf("comments without include_comments: %v", x)
		}
	}
	if text := toolText(t, callTool(t, cs, "list_transactions", map[string]any{"account_id": checking, "cursor": "nonsense!"})); !strings.HasPrefix(text, "cursor: ") {
		t.Errorf("bad cursor: %q", text)
	}
	decode(t, callTool(t, cs, "list_transactions", map[string]any{"account_id": checking, "until": "2026-11-09"}), &out)
	if slices.ContainsFunc(out.Transactions, func(x txOut) bool { return x.PostedOn > "2026-11-09" }) {
		t.Errorf("until = %+v", out.Transactions)
	}
	if text := toolText(t, callTool(t, cs, "list_transactions", map[string]any{"account_id": checking, "until": "soon"})); !strings.HasPrefix(text, "until: ") {
		t.Errorf("bad until: %q", text)
	}
}

func TestListSuggestionsTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, false)
	checking := h.manual(jordan, "Everyday checking", accounts.KindChecking, 100000)
	card := h.card(jordan)
	tx, err := h.Accounts.AddEntry(context.Background(), jordan, checking, accounts.EntryInput{PostedOn: day("2026-11-12"),
		Amount: -5000, Description: "Card payment"})
	if err != nil {
		t.Fatal(err)
	}
	h.exec(`insert into suggestions (transaction_id, person_id, target_kind, target_id, score) values ($1, $2, 'payment', $3, 90)
		on conflict (transaction_id, person_id, target_kind, target_id) do update set score = 90`,
		tx.ID, int64(jordan), card)
	cs := h.connect(h.token(oidctest.Jordan, "read:splits", "read:accounts"))

	var out struct {
		Suggestions []struct {
			ID            int64   `json:"id"`
			TransactionID int64   `json:"transaction_id"`
			AccountID     int64   `json:"account_id"`
			AccountName   string  `json:"account_name"`
			PostedOn      string  `json:"posted_on"`
			Amount        string  `json:"amount"`
			Description   string  `json:"description"`
			TargetKind    string  `json:"target_kind"`
			TargetID      int64   `json:"target_id"`
			TargetName    string  `json:"target_name"`
			TargetOn      string  `json:"target_on"`
			TargetAmount  string  `json:"target_amount"`
			Share         *string `json:"share"`
			Paid          string  `json:"paid"`
			Score         int     `json:"score"`
		} `json:"suggestions"`
	}
	decode(t, callTool(t, cs, "list_suggestions", nil), &out)
	if len(out.Suggestions) != 1 {
		t.Fatalf("suggestions = %+v", out.Suggestions)
	}
	s := out.Suggestions[0]
	if s.TransactionID != tx.ID || s.AccountID != checking || s.AccountName != "Everyday checking" || s.Amount != "-50.00" ||
		s.TargetKind != "payment" || s.TargetID != card || s.TargetName != "Travel card" || s.Score != 90 || s.PostedOn != "2026-11-12" ||
		s.TargetOn != "2027-01-10" || s.TargetAmount != "255.26" || s.Share != nil || s.Paid != "0.00" {
		t.Errorf("suggestion = %+v", s)
	}
}

type historyOut struct {
	Entries []struct {
		ID        int64          `json:"id"`
		Action    string         `json:"action"`
		ActorID   int64          `json:"actor_id"`
		ActorName string         `json:"actor_name"`
		ViaAI     bool           `json:"via_ai"`
		Where     string         `json:"where"`
		Before    map[string]any `json:"before"`
		After     map[string]any `json:"after"`
	} `json:"entries"`
	NextBefore int64 `json:"next_before"`
}

func (o historyOut) actions() []string {
	var out []string
	for _, e := range o.Entries {
		out = append(out, e.Action)
	}
	return out
}

func TestGetHistoryTool(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	f := h.splitsFixture()
	loan := h.loan(f.jordan)
	if err := h.Accounts.SetFinanceDays(context.Background(), f.jordan, []int{1, 15}); err != nil {
		t.Fatal(err)
	}
	if err := h.Accounts.SetFinanceDays(context.Background(), f.jordan, []int{5, 20}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Accounts.CreateBill(context.Background(), f.jordan, accounts.BillInput{Name: "Phone", Expected: 6500,
		FirstOn: h.Splits.Now(), Repeat: bills.Monthly}); err != nil {
		t.Fatal(err)
	}
	// R6: an AI access change is in Jordan's profile history, but only an
	// app session reads it.
	h.setAI(f.jordan, true, false)
	cs := h.connect(h.token(oidctest.Jordan, "read:splits", "read:accounts"))

	var group historyOut
	decode(t, callTool(t, cs, "get_history", map[string]any{"group_id": f.group}), &group)
	newestFirst(t, "group", group)
	if !slices.Contains(group.actions(), "group.created") {
		t.Errorf("group actions = %v", group.actions())
	}
	found := false
	for _, e := range group.Entries {
		if e.After != nil && e.After["payee"] == "Power Co" && e.Action == "bill.created" {
			found = true
			if e.After["actualDollars"] != "123.45" || e.ActorName != "Jordan" {
				t.Errorf("bill record = %+v", e)
			}
			if _, ok := e.After["actualCents"]; ok {
				t.Errorf("record keeps cents: %v", e.After)
			}
		}
	}
	if !found {
		t.Errorf("no bill.created record for Power Co: %+v", group.Entries)
	}

	var limited historyOut
	decode(t, callTool(t, cs, "get_history", map[string]any{"group_id": f.group, "limit": 1}), &limited)
	if len(limited.Entries) != 1 || limited.NextBefore != limited.Entries[0].ID {
		t.Errorf("limit 1 = %+v", limited)
	}

	var acct historyOut
	decode(t, callTool(t, cs, "get_history", map[string]any{"account_id": loan}), &acct)
	newestFirst(t, "account", acct)
	i := slices.Index(acct.actions(), "details.set")
	if i < 0 {
		t.Fatalf("account actions = %v", acct.actions())
	}
	if a := acct.Entries[i].After; a["ratePercent"] != "6.00" || a["paymentDollars"] != "334.30" {
		t.Errorf("details record = %v", a)
	}
	j := slices.Index(acct.actions(), "account.created")
	if j < 0 || acct.Entries[j].After["startingBalanceDollars"] != "-8412.00" {
		t.Errorf("account.created = %+v", acct.Entries)
	}

	var profile historyOut
	decode(t, callTool(t, cs, "get_history", nil), &profile)
	newestFirst(t, "profile", profile)
	if !slices.Contains(profile.actions(), "financedays.set") || slices.Contains(profile.actions(), "aiaccess.set") {
		t.Errorf("profile actions = %v, want financedays.set and no aiaccess.set", profile.actions())
	}

	text := toolText(t, callTool(t, cs, "get_history", map[string]any{"group_id": f.group, "account_id": loan}))
	if text != "Give only one of group_id, account_id and everything." {
		t.Errorf("both: %q", text)
	}

	var all historyOut
	decode(t, callTool(t, cs, "get_history", map[string]any{"everything": true, "limit": 100}), &all)
	for _, want := range []string{"group.created", "details.set", "financedays.set"} {
		if !slices.Contains(all.actions(), want) {
			t.Errorf("everything = %v, want %s", all.actions(), want)
		}
	}
	if i := slices.Index(all.actions(), "bill.added"); i < 0 || all.Entries[i].Where != "Phone" {
		t.Errorf("everything has no bill.added on Phone: %+v", all.Entries)
	}
	if slices.Contains(all.actions(), "aiaccess.set") {
		t.Error("everything shows aiaccess.set")
	}
	if text := toolText(t, callTool(t, cs, "get_history", map[string]any{"everything": true, "cursor": "x"})); !strings.HasPrefix(text, "cursor: ") {
		t.Errorf("bad cursor: %q", text)
	}
}

func TestPrivateAccountNotFoundThroughMCP(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.person(oidctest.Jordan, true, false)
	casey := h.person(oidctest.Casey, true, false)
	private := h.loan(casey)
	cs := h.connect(h.token(oidctest.Jordan, "read:splits", "read:accounts"))
	for _, tool := range []string{"get_account", "list_transactions", "get_history"} {
		text := toolText(t, callTool(t, cs, tool, map[string]any{"account_id": private}))
		if text != "Not found, or not shared with you." {
			t.Errorf("%s: %q", tool, text)
		}
	}
	var o struct {
		Accounts []struct {
			ID int64 `json:"id"`
		} `json:"accounts"`
	}
	decode(t, callTool(t, cs, "overview", nil), &o)
	for _, a := range o.Accounts {
		if a.ID == private {
			t.Errorf("overview lists Casey's private account")
		}
	}
}

// newestFirst checks that a history has at least two entries, newest first.
func newestFirst(t *testing.T, what string, o historyOut) {
	t.Helper()
	if len(o.Entries) < 2 {
		t.Fatalf("%s history has %d entries, want at least 2", what, len(o.Entries))
	}
	for i := 1; i < len(o.Entries); i++ {
		if o.Entries[i].ID >= o.Entries[i-1].ID {
			t.Errorf("%s history is not newest first: %v", what, o.actions())
		}
	}
}

// get_account reads a recurring bill's auto-confirm switch.
func TestGetAccountRecurringAutoConfirm(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	f := h.splitsFixture()
	cs := h.connect(h.token(oidctest.Jordan, "read:splits", "read:accounts"))

	var out struct {
		Account     map[string]any `json:"account"`
		AutoConfirm *struct {
			On      bool `json:"on"`
			Streak  int  `json:"streak"`
			Offered bool `json:"offered"`
		} `json:"auto_confirm"`
	}
	decode(t, callTool(t, cs, "get_account", map[string]any{"recurring_bill_id": f.recur}), &out)
	if out.Account != nil || out.AutoConfirm == nil || out.AutoConfirm.On || out.AutoConfirm.Offered {
		t.Errorf("fresh switch = %+v %+v", out.Account, out.AutoConfirm)
	}
	h.exec(`insert into auto_confirm (person_id, target_kind, target_id, "on", streak) values ($1, 'bill', $2, true, 3)`,
		int64(f.jordan), f.recur)
	decode(t, callTool(t, cs, "get_account", map[string]any{"recurring_bill_id": f.recur}), &out)
	if out.AutoConfirm == nil || !out.AutoConfirm.On || out.AutoConfirm.Streak != 3 || !out.AutoConfirm.Offered {
		t.Errorf("switch on = %+v", out.AutoConfirm)
	}

	if text := toolText(t, callTool(t, cs, "get_account", map[string]any{"recurring_bill_id": f.recur + 100})); text != "Not found, or not shared with you." {
		t.Errorf("missing recurring bill: %q", text)
	}
	for _, args := range []map[string]any{nil, {"account_id": 1, "recurring_bill_id": f.recur}} {
		if text := toolText(t, callTool(t, cs, "get_account", args)); text != "Give account_id or recurring_bill_id, exactly one." {
			t.Errorf("%v: %q", args, text)
		}
	}
}
