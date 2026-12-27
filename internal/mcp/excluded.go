package mcp

// Excluded lists each API operation that has no MCP tool, by its operationId in
// api/openapi.yaml, with the reason. Every operation is in a tool's Ops or
// here; TestEveryOperationHasAToolOrAReason checks it.
var Excluded = map[string]string{
	"connectSimplefin": "A SimpleFIN setup token is a credential and never passes through an AI. " +
		"People connect a bank in the app.",
	"disconnectSimplefin": "Undoing a disconnect needs a new setup token, which never passes through an AI. " +
		"People disconnect a bank in the app.",
	"getAiAccess": "The AI switches are read and changed only in the app. " +
		"A tool that reaches the AI is already allowed in.",
	"setAiAccess":     "The AI switches are changed only in the app, so an AI cannot grant itself access.",
	"setDateSettings": "How the app's screens show dates and times. MCP tools always send and return dates as YYYY-MM-DD.",
	"previewPayDates": "The app shows the next dates while a person fills in the pay form. " +
		"An AI app sees each next pay date in get_income.",
	"getRecurringPaidFrom": "The app reads the pick to fill its Paid from control. An AI app sees which account " +
		"a recurring bill's share comes out of in get_finance_day, and save_budget recurring_paid_from answers with the pick it set.",

	"listBills":              "Task 13 gives it a tool.",
	"addBill":                "Task 13 gives it a tool.",
	"readBill":               "Task 13 gives it a tool.",
	"changeBill":             "Task 13 gives it a tool.",
	"removeBill":             "Task 13 gives it a tool.",
	"stopBill":               "Task 13 gives it a tool.",
	"changeBillDue":          "Task 13 gives it a tool.",
	"splitBill":              "Task 13 gives it a tool.",
	"endBillSplit":           "Task 13 gives it a tool.",
	"setSplitPaidFrom":       "Task 13 gives it a tool.",
	"moveBillToAccount":      "Task 13 gives it a tool.",
	"listBillHistory":        "Task 13 gives it a tool.",
	"addBillFromTransaction": "Task 13 gives it a tool.",
	"splitTransaction":       "Task 13 gives it a tool.",
	"unsplitTransaction":     "Task 13 gives it a tool.",

	"adminListPeople":    "Administrators have no MCP access.",
	"adminRelinkPerson":  "Administrators have no MCP access.",
	"adminRemoveAccess":  "Administrators have no MCP access.",
	"adminRestoreAccess": "Administrators have no MCP access.",
	"adminGetHealth":     "Administrators have no MCP access.",
	"adminListLog":       "Administrators have no MCP access.",

	"authLogin":    "Browser sign-in. An AI app signs in through the provider, not through myFi's pages.",
	"authCallback": "Browser sign-in. An AI app signs in through the provider, not through myFi's pages.",
	"authLogout":   "Ends a browser session. MCP uses tokens, never sessions.",
}
