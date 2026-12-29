package mcp

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ReignBock/myfi/internal/oidctest"
)

// stubWrite is a write tool registered only in these tests. It creates a
// group, which writes a history row, and counts its runs.
func stubWrite(runs *atomic.Int64) Tool {
	t := Tool{Name: "stub_write", Ops: []string{"createGroup"}, Write: true}
	t.Register = func(s *sdk.Server, e env, t Tool) {
		writeTool(s, e, t, &sdk.Tool{Description: "Creates a group. Test only."},
			func(ctx context.Context, _ struct{}) (struct{}, error) {
				runs.Add(1)
				_, err := e.d.Splits.CreateGroup(ctx, e.p.PersonID, "Stub group")
				return struct{}{}, err
			})
	}
	return t
}

// readTools are the read tools every person with both read scopes sees.
var readTools = []string{"get_account", "get_bill", "get_finance_day", "get_group", "get_history", "get_income", "get_loan", "get_month", "get_savings",
	"list_bills", "list_suggestions", "list_transactions", "overview"}

func (h *harness) count(table string) int {
	h.t.Helper()
	var n int
	if err := h.DB.QueryRow(context.Background(), `select count(*) from `+table).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func toolText(t *testing.T, res *sdk.CallToolResult) string {
	t.Helper()
	if !res.IsError {
		t.Fatalf("want a tool error, got %+v", res.StructuredContent)
	}
	if len(res.Content) == 0 {
		t.Fatal("a tool error with no content")
	}
	text, ok := res.Content[0].(*sdk.TextContent)
	if !ok {
		t.Fatalf("tool error content is %T, want text", res.Content[0])
	}
	return text.Text
}

func TestReadOnlyTokenHidesWriteTools(t *testing.T) {
	t.Parallel()
	var runs atomic.Int64
	h := newHarness(t, stubWrite(&runs))
	h.person(oidctest.Jordan, true, true)

	got := toolNames(t, h.connect(h.token(oidctest.Jordan, "read:splits", "read:accounts")))
	slices.Sort(got)
	if !slices.Equal(got, readTools) {
		t.Errorf("read-only token sees %v, want %v", got, readTools)
	}
	got = toolNames(t, h.connect(h.token(oidctest.Jordan, allScopes...)))
	if !slices.Contains(got, "stub_write") {
		t.Errorf("full token with changes on sees %v, want stub_write too", got)
	}
}

// Review Focus 1: a write tool called while Allow changes is off.
func TestWriteToolRefusedWhenChangesOff(t *testing.T) {
	t.Parallel()
	var runs atomic.Int64
	h := newHarness(t, stubWrite(&runs))
	jordan := h.person(oidctest.Jordan, true, false)
	cs := h.connect(h.token(oidctest.Jordan, allScopes...))

	if got := toolNames(t, cs); slices.Contains(got, "stub_write") {
		t.Errorf("changes off lists %v", got)
	}
	text := toolText(t, callTool(t, cs, "stub_write", nil))
	if text != "Changes are off. Turn on Allow changes in myFi under Profile, AI access." {
		t.Errorf("text = %q", text)
	}
	if runs.Load() != 0 || h.count("split_groups") != 0 || h.count("history") != 0 {
		t.Errorf("a refused call changed something: runs %d, groups %d, history %d",
			runs.Load(), h.count("split_groups"), h.count("history"))
	}

	// Changes on, but the token lacks the write scope.
	h.setAI(jordan, true, true)
	cs = h.connect(h.token(oidctest.Jordan, "read:splits", "read:accounts", "write:accounts"))
	text = toolText(t, callTool(t, cs, "stub_write", nil))
	if text != "This connection does not have permission write:splits. Sign in again and approve it." {
		t.Errorf("text = %q", text)
	}
	if runs.Load() != 0 || h.count("split_groups") != 0 {
		t.Errorf("a refused call ran")
	}

	// Changes on and every scope: the tool runs.
	cs = h.connect(h.token(oidctest.Jordan, allScopes...))
	decode(t, callTool(t, cs, "stub_write", nil), &struct{}{})
	if runs.Load() != 1 || h.count("split_groups") != 1 {
		t.Errorf("an allowed call did not run")
	}
}

func TestReadToolRefusedWithoutItsScope(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.person(oidctest.Jordan, true, false)
	cs := h.connect(h.token(oidctest.Jordan, "read:splits"))
	if got := toolNames(t, cs); slices.Contains(got, "overview") || !slices.Contains(got, "get_group") {
		t.Errorf("read:splits alone sees %v", got)
	}
	text := toolText(t, callTool(t, cs, "overview", nil))
	if text != "This connection does not have permission read:accounts. Sign in again and approve it." {
		t.Errorf("text = %q", text)
	}
}

// sampleArgs builds arguments that pass a tool's input schema, so a call
// reaches the guard and is not stopped by the SDK's own validation: every
// required property, with the first enum value, the schema's minimum, or a
// plain value of its type.
func sampleArgs(t *testing.T, schema any) map[string]any {
	t.Helper()
	b, err := json.Marshal(schema)
	if err != nil {
		t.Fatal(err)
	}
	var s map[string]any
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	args, ok := sampleValue(s).(map[string]any)
	if !ok {
		t.Fatalf("input schema is not an object: %s", b)
	}
	return args
}

func sampleValue(s map[string]any) any {
	if enum, ok := s["enum"].([]any); ok && len(enum) > 0 {
		return enum[0]
	}
	typ, _ := s["type"].(string)
	if types, ok := s["type"].([]any); ok {
		for _, v := range types {
			if v != "null" {
				typ, _ = v.(string)
				break
			}
		}
	}
	switch typ {
	case "object":
		out := map[string]any{}
		props, _ := s["properties"].(map[string]any)
		required, _ := s["required"].([]any)
		for _, r := range required {
			name, _ := r.(string)
			prop, _ := props[name].(map[string]any)
			out[name] = sampleValue(prop)
		}
		return out
	case "array":
		return []any{}
	case "string":
		return "1"
	case "integer", "number":
		if m, ok := s["minimum"].(float64); ok {
			return m
		}
		return 1
	case "boolean":
		return true
	}
	return nil
}

// tableCounts counts the rows of every table in the database.
func (h *harness) tableCounts() map[string]int {
	h.t.Helper()
	rows, err := h.DB.Query(context.Background(),
		`select tablename from pg_tables where schemaname = current_schema()`)
	if err != nil {
		h.t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			h.t.Fatal(err)
		}
		tables = append(tables, name)
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	out := map[string]int{}
	for _, table := range tables {
		out[table] = h.count(`"` + table + `"`)
	}
	return out
}

// Every write tool in the registry is refused with Allow changes off, and
// with changes on but without its write scope, and the refused call writes
// nothing. It reads the registry, so a new write tool is covered too.
func TestEveryWriteToolRefused(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	casey := h.person(oidctest.Casey, true, true)
	ctx := context.Background()
	// Rows a call with ID 1 could change if it got past the guard.
	g, err := h.Splits.CreateGroup(ctx, jordan, "House")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Splits.AddMember(ctx, jordan, g.ID, casey); err != nil {
		t.Fatal(err)
	}

	// The schemas come from tools/list with changes on and every scope.
	schemas := map[string]any{}
	res, err := h.connect(h.token(oidctest.Jordan, allScopes...)).ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		schemas[tool.Name] = tool.InputSchema
	}
	var writes []Tool
	for _, tool := range registry {
		if tool.Write {
			writes = append(writes, tool)
		}
		if _, ok := schemas[tool.Name]; !ok {
			t.Fatalf("%s is not listed with changes on and every scope", tool.Name)
		}
	}
	if len(writes) == 0 {
		t.Fatal("the registry has no write tools")
	}
	counts := h.tableCounts()
	for _, table := range []string{"history", "account_history", "person_history", "split_groups", "accounts"} {
		if _, ok := counts[table]; !ok {
			t.Fatalf("no table %s", table)
		}
	}

	readScopes := []string{"read:splits", "read:accounts"}
	args := map[string]map[string]any{}
	for _, tool := range writes {
		args[tool.Name] = sampleArgs(t, schemas[tool.Name])
	}

	// Allow changes off: hidden from the list and refused when called.
	h.setAI(jordan, true, false)
	cs := h.connect(h.token(oidctest.Jordan, allScopes...))
	listed := toolNames(t, cs)
	before := h.tableCounts()
	for _, tool := range writes {
		if slices.Contains(listed, tool.Name) {
			t.Errorf("%s: listed with changes off", tool.Name)
		}
		if got := errorText(callTool(t, cs, tool.Name, args[tool.Name])); got != string(changesOff) {
			t.Errorf("%s with changes off: %q", tool.Name, got)
		}
	}
	h.sameCounts("changes off", before)

	// Allow changes on, but the token has only the read scopes.
	h.setAI(jordan, true, true)
	cs = h.connect(h.token(oidctest.Jordan, readScopes...))
	before = h.tableCounts()
	for _, tool := range writes {
		scopes, ok := toolScopes(tool)
		if !ok {
			t.Fatalf("%s: no scopes", tool.Name)
		}
		missing := ""
		for _, s := range scopes {
			if !slices.Contains(readScopes, s) {
				missing = s
				break
			}
		}
		if !strings.HasPrefix(missing, "write:") {
			t.Errorf("%s: needs no write scope (%v)", tool.Name, scopes)
			continue
		}
		if got := errorText(callTool(t, cs, tool.Name, args[tool.Name])); got != string(noPermission(missing)) {
			t.Errorf("%s without %s: %q", tool.Name, missing, got)
		}
	}
	h.sameCounts("no write scope", before)
}

// sameCounts fails the test when any table's row count differs from before.
func (h *harness) sameCounts(when string, before map[string]int) {
	h.t.Helper()
	for table, n := range h.tableCounts() {
		if n != before[table] {
			h.t.Errorf("%s: %s has %d rows, had %d", when, table, n, before[table])
		}
	}
}

// errorText is a tool result's error text, or "ran" when the call worked.
func errorText(res *sdk.CallToolResult) string {
	if !res.IsError {
		return "ran"
	}
	if len(res.Content) > 0 {
		if text, ok := res.Content[0].(*sdk.TextContent); ok {
			return text.Text
		}
	}
	return "an error with no text"
}
