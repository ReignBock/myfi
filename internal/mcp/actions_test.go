package mcp

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/ReignBock/myfi/internal/oidctest"
)

// TestActionsRefuseArgumentsOfOthers: an argument that an action does not take is refused
// by its name, in every tool with an action, and nothing is saved.
func TestActionsRefuseArgumentsOfOthers(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.person(oidctest.Jordan, true, true)
	c := h.tools(oidctest.Jordan)
	before := h.tableCounts()
	calls := map[string][]struct {
		args map[string]any
		want string
	}{
		"update_group": {{map[string]any{"group_id": 1, "action": "rename", "name": "Home", "person_id": 2},
			"person_id: Action rename does not take this argument. It is for add_member and remove_member."}},
		"save_bill_type": {{map[string]any{"group_id": 1, "action": "archive", "bill_type_id": 1, "name": "Water"},
			"name: Action archive does not take this argument. It is for create and update."}},
		"set_month_settled": {{map[string]any{"group_id": 1, "action": "reopen", "month": "2026-11", "version": "x"},
			"version: Action reopen does not take this argument. It is for settle."}},
		"update_account": {{map[string]any{"account_id": 1, "action": "remove", "hidden": false},
			"hidden: Action remove does not take this argument. It is for update."}},
		"plan_payment": {{map[string]any{"account_id": 1, "action": "remove_plan", "due_on": "2026-11-20", "amount": "5"},
			"amount: Action remove_plan does not take this argument. It is for plan."}},
		"save_entry": {{map[string]any{"action": "add", "account_id": 1, "posted_on": "2026-11-10", "amount": "-5", "description": "Tram", "transaction_id": 1},
			"transaction_id: Action add does not take this argument. It is for update, delete, and handled."}},
		"link_transaction": {{map[string]any{"transaction_id": 1, "action": "unlink", "bill_id": 1},
			"bill_id: Action unlink does not take this argument. It is for bill."}},
		"answer_suggestion": nil, // both actions take the same
		"save_budget": {{map[string]any{"action": "set", "members": []int{1}, "amount": "5"},
			"amount: Action set does not take this argument. It is for add_pay and update_pay."}},
		"save_savings": {{map[string]any{"action": "dismiss_shortfall_warning", "account_id": 1},
			"account_id: Action dismiss_shortfall_warning does not take this argument. It is for set_rate, remove_rate, set_interest_pick, clear_interest_pick, and dismiss_rate_warning."}},
		"set_savings_deposit": {{map[string]any{"account_id": 1, "action": "remove", "amount": "5"},
			"amount: Action remove does not take this argument. It is for set."}},
		"save_bill": {
			{map[string]any{"action": "change", "bill_id": 1, "revision": 0, "due_on": "2026-11-20"},
				"due_on: Action change does not take this argument. It is for change_due."},
			{map[string]any{"action": "change", "bill_id": 1, "revision": 0, "payer_id": 2},
				"payer_id: Action change does not take this argument. It is for add and change_due. To change the running split, use save_split with split_bill."},
			{map[string]any{"action": "change", "bill_id": 1, "revision": 0, "portions": []any{map[string]any{"person_id": 1, "percent": "100"}}},
				"portions: Action change does not take this argument. It is for add and change_due. To change the running split, use save_split with split_bill."},
			{map[string]any{"action": "change_due", "bill_id": 1, "scheduled_on": "2026-11-20", "paid_from_account_id": 0},
				"paid_from_account_id: Action change_due does not take this argument. It is for add and change."},
			{map[string]any{"action": "add", "name": "Phone", "comment": ""},
				"comment: Action add does not take this argument. It is for change_due."},
			{map[string]any{"action": "add", "transaction_id": 1, "name": "Phone", "expected": "5", "first_on": "2026-11-20", "repeat": "never", "actual": "5"},
				"actual: The transaction sets what was paid. Leave it out."},
		},
		"save_split": {{map[string]any{"action": "split_bill", "bill_id": 1, "comment": "Hi"},
			"comment: Action split_bill does not take this argument. It is for split_transaction."}},
		"save_split_entry": {{map[string]any{"action": "remove", "group_id": 1, "entry_id": 1, "portions": []any{}},
			"portions: Action remove does not take this argument. It is for change."}},
	}
	for tool, list := range calls {
		for _, x := range list {
			c.refused(tool, x.args, x.want)
		}
	}
	h.sameCounts("after the refusals", before)

	// A tool with an action is in the list above.
	res, err := c.cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var have []string
	for _, tool := range res.Tools {
		if props, _ := tool.InputSchema.(map[string]any)["properties"].(map[string]any); props["action"] != nil {
			have = append(have, tool.Name)
		}
	}
	slices.Sort(have)
	if want := slices.Sorted(maps.Keys(calls)); !slices.Equal(have, want) {
		t.Errorf("tools with an action = %v, want %v", have, want)
	}
}

// saysItsActions checks that the text of each argument names every action that takes it.
func saysItsActions[In any](t *testing.T, a actionSet[In], s *jsonschema.Schema) {
	t.Helper()
	for _, arg := range a.order {
		text := s.Properties[arg].Description
		if strings.HasPrefix(text, "every action but ") {
			continue
		}
		for _, name := range a.taking(arg) {
			if !strings.Contains(text, name) {
				t.Errorf("%T: %s does not name %s: %s", *new(In), arg, name, text)
			}
		}
	}
}

func TestArgumentsNameTheirActions(t *testing.T) {
	t.Parallel()
	saysItsActions(t, updateGroupActions, updateGroupSchema)
	saysItsActions(t, saveBillTypeActions, saveBillTypeSchema)
	saysItsActions(t, setMonthSettledActions, setMonthSettledSchema)
	saysItsActions(t, updateAccountActions, updateAccountSchema)
	saysItsActions(t, planPaymentActions, planPaymentSchema)
	saysItsActions(t, saveEntryActions, saveEntrySchema)
	saysItsActions(t, linkTransactionActions, linkTransactionSchema)
	saysItsActions(t, saveBudgetActions, saveBudgetSchema)
	saysItsActions(t, saveSavingsActions, saveSavingsSchema)
	saysItsActions(t, setSavingsDepositActions, setSavingsDepositSchema)
	saysItsActions(t, saveBillActions, saveBillSchema)
	saysItsActions(t, saveSplitActions, saveSplitSchema)
	saysItsActions(t, saveSplitEntryActions, saveSplitEntrySchema)
}
