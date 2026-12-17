package mcp

// Excluded lists each API operation that has no MCP tool, by its operationId
// in api/openapi.yaml, with the reason. Every operation is in a tool's Ops
// or here (M15); TestEveryOperationHasAToolOrAReason checks it.
var Excluded = map[string]string{
	"connectSimplefin": "A SimpleFIN setup token is a credential and never passes through an AI. " +
		"People connect a bank in the app (design section 9).",
	"disconnectSimplefin": "Undoing a disconnect needs a new setup token, which never passes through an AI. " +
		"People disconnect a bank in the app (design section 9).",
	"getAiAccess": "The AI switches are read and changed only in the app (design section 4). " +
		"A tool that reaches the AI is already allowed in.",
	"setAiAccess":     "The AI switches are changed only in the app, so an AI cannot grant itself access (design section 4).",
	"setDateSettings": "How the app's screens show dates and times. MCP tools always send and return dates as YYYY-MM-DD.",
	"getRecurringPaidFrom": "The app reads the pick to fill its Paid from control. An AI app sees which account " +
		"a recurring bill's share comes out of in get_finance_day, and save_budget recurring_paid_from answers with the pick it set.",

	"adminListPeople":    "Administrators have no MCP access (design section 5).",
	"adminRelinkPerson":  "Administrators have no MCP access (design section 5).",
	"adminRemoveAccess":  "Administrators have no MCP access (design section 5).",
	"adminRestoreAccess": "Administrators have no MCP access (design section 5).",
	"adminGetHealth":     "Administrators have no MCP access (design section 5).",
	"adminListLog":       "Administrators have no MCP access (design section 5).",

	"authLogin":    "Browser sign-in. An AI app signs in through the provider, not through myFi's pages.",
	"authCallback": "Browser sign-in. An AI app signs in through the provider, not through myFi's pages.",
	"authLogout":   "Ends a browser session. MCP uses tokens, never sessions.",
}
