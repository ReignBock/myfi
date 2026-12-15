package mcp

import (
	"context"
	"slices"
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
var readTools = []string{"get_account", "get_group", "get_history", "get_month", "list_suggestions",
	"list_transactions", "overview"}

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
