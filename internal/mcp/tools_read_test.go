package mcp

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/oidctest"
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

// decode reads a tool result's structured content into v.
func decode(t *testing.T, res *sdk.CallToolResult, v any) {
	t.Helper()
	if res.IsError {
		t.Fatalf("tool error: %v", res.Content)
	}
	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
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
