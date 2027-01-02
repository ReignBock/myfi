package mcp

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api"
	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/auth"
	"github.com/ReignBock/myfi/internal/origin"
	"github.com/ReignBock/myfi/internal/version"
)

// Tool is one MCP tool. Ops are the API operations it covers, by their
// operationId in api/openapi.yaml. The tool needs every bearer scope of every
// one of them. A Write tool also needs Allow changes. Register adds the tool to
// a server built for one request, through readTool or writeTool, which pass it
// the Tool itself.
type Tool struct {
	Name     string
	Ops      []string
	Write    bool
	Register func(*sdk.Server, env, Tool)
}

// registry lists every tool.
var registry = []Tool{
	overviewTool,
	getGroupTool,
	getMonthTool,
	listBillsTool,
	getBillTool,
	getAccountTool,
	listTransactionsTool,
	listSuggestionsTool,
	getHistoryTool,
	getFinanceDayTool,
	getIncomeTool,
	getLoanTool,
	getSavingsTool,

	createGroupTool,
	updateGroupTool,
	saveBillTypeTool,
	setMonthSettledTool,
	saveBillTool,
	saveSplitTool,
	saveSplitEntryTool,

	createAccountTool,
	updateAccountTool,
	shareAccountTool,
	planPaymentTool,
	saveEntryTool,
	confirmBalanceTool,
	addCommentTool,
	linkTransactionTool,
	answerSuggestionTool,
	setAutoConfirmTool,
	setFinanceDaysTool,
	syncNowTool,
	saveBudgetTool,
	saveSavingsTool,
	setSavingsDepositTool,
	setPayoffAccountTool,
}

// env is what a tool sees of one request: the services, the person it acts
// as, and their AI switches as read for this request.
type env struct {
	d      Deps
	log    *slog.Logger
	p      auth.Principal
	access accounts.AIAccess
}

type envKey struct{}

// opScopes maps each operationId that takes a bearer token to the scopes
// the token must hold, read from the embedded OpenAPI document. Operations
// that only take a session are left out, so no tool can use them.
var opScopes = loadOpScopes()

func loadOpScopes() map[string][]string {
	doc, err := gen.GetSpec()
	if err != nil {
		panic("mcp: read embedded spec: " + err.Error())
	}
	out := map[string][]string{}
	for _, item := range doc.Paths.Map() {
		for _, op := range item.Operations() {
			if op.Security == nil {
				continue
			}
			for _, req := range *op.Security {
				if scopes, ok := req["bearer"]; ok {
					// The embedded spec holds oapi-codegen's Go-cased IDs:
					// the file's ID with its first letter upper case.
					out[lowerFirst(op.OperationID)] = scopes
				}
			}
		}
	}
	return out
}

func lowerFirst(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToLower(r)) + s[n:]
}

// toolScopes is every scope the tool's operations need. It reports false
// when an operation takes no bearer token or is unknown.
func toolScopes(t Tool) ([]string, bool) {
	var out []string
	for _, op := range t.Ops {
		scopes, ok := opScopes[op]
		if !ok {
			return nil, false
		}
		for _, s := range scopes {
			if !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return out, len(t.Ops) > 0
}

// server builds the MCP server for one request. ServeHTTP put the request's env
// in its context. Every tool is registered, so a call to one the person may not
// use now gets the M6 refusal from the guard rather than an unknown-tool error.
// tools/list shows only the tools the person may use now.
func (h *handler) server(r *http.Request, cache *sdk.SchemaCache) *sdk.Server {
	e, ok := r.Context().Value(envKey{}).(env)
	if !ok {
		return nil
	}
	s := sdk.NewServer(&sdk.Implementation{Name: "myfi", Title: "myFi", Version: version.Version},
		&sdk.ServerOptions{
			SchemaCache:  cache,
			Capabilities: &sdk.ServerCapabilities{Tools: &sdk.ToolCapabilities{}},
		})
	usable := map[string]bool{}
	for _, t := range h.tools {
		t.Register(s, e, t)
		usable[t.Name] = e.refusal(t) == nil
	}
	s.AddReceivingMiddleware(listOnly(usable))
	return s
}

// somethingWrong is the tool error for a fault that is not the caller's.
const somethingWrong toolMessage = "Something went wrong in myFi."

// toolMessage is a tool error: a sentence for the model to read, sent as is.
type toolMessage string

func (m toolMessage) Error() string { return string(m) }

// addTool adds a tool whose run acts as e's person. It marks the context as
// the person's and as an AI request, whatever the SDK passes in, logs each
// call (person, tool, and whether it worked, never arguments or results), and
// turns a service error into a tool error with the API's text.
func addTool[In, Out any](s *sdk.Server, e env, t *sdk.Tool, run func(context.Context, In) (Out, error)) {
	sdk.AddTool(s, t, func(ctx context.Context, _ *sdk.CallToolRequest, in In) (*sdk.CallToolResult, Out, error) {
		ctx = origin.WithAI(auth.WithPrincipal(ctx, e.p))
		out, err := run(ctx, in)
		e.log.LogAttrs(ctx, slog.LevelInfo, "mcp tool",
			slog.Int64("person_id", int64(e.p.PersonID)),
			slog.String("tool", t.Name),
			slog.Bool("ok", err == nil))
		if err != nil {
			var zero Out
			return nil, zero, e.toolError(ctx, t.Name, err)
		}
		return nil, out, nil
	})
}

// toolError turns a service error into the text the API gives for it. A
// toolMessage, such as a guard refusal, is sent as is. A validation error names
// its field first, as the tool argument (argName). Any other error is logged
// and says only somethingWrong.
func (e env) toolError(ctx context.Context, tool string, err error) error {
	var m toolMessage
	if errors.As(err, &m) {
		return m
	}
	status, field, message := api.Describe(err)
	switch {
	case status == http.StatusInternalServerError || message == "":
		e.log.LogAttrs(ctx, slog.LevelError, "mcp tool error", slog.String("tool", tool), slog.Any("error", err))
		return somethingWrong
	case field != "":
		return toolMessage(argName(field) + ": " + message)
	default:
		return toolMessage(message)
	}
}

// argNames are the API fields whose tool argument is not the field's
// snake_case name without its Cents suffix.
var argNames = map[string]string{
	"rateBp":           "rate",
	"savingsRateBp":    "savings_rate",
	"postPromoRateBp":  "post_promo_rate",
	"minPaymentBp":     "min_payment_percent",
	"person":           "person_id",
	"outTransactionId": "transaction_id",
}

// argName turns an API field name into the tool argument a model sent, so
// it can fix that argument: "startingBalanceCents" is "starting_balance" and
// "promotions[1].endOn" is "promotions[1].end_on". The tools name their
// arguments by this rule.
func argName(field string) string {
	parts := strings.Split(field, ".")
	for i, p := range parts {
		name, index := p, ""
		if j := strings.IndexByte(p, '['); j >= 0 {
			name, index = p[:j], p[j:]
		}
		if n, ok := argNames[name]; ok {
			name = n
		} else {
			name = snakeCase(strings.TrimSuffix(name, "Cents"))
		}
		parts[i] = name + index
	}
	return strings.Join(parts, ".")
}

func snakeCase(s string) string {
	var b strings.Builder
	for i, r := range s {
		if unicode.IsUpper(r) {
			if i > 0 {
				b.WriteByte('_')
			}
			r = unicode.ToLower(r)
		}
		b.WriteRune(r)
	}
	return b.String()
}

// fieldAs names the field of a validation error as name gives it, after
// argName, for a tool whose argument differs from the API's field, such as
// one nested under "details.". Other errors pass unchanged.
func fieldAs(err error, name func(string) string) error {
	if err == nil {
		return nil
	}
	status, field, message := api.Describe(err)
	if status != http.StatusUnprocessableEntity || field == "" {
		return err
	}
	return toolMessage(name(argName(field)) + ": " + message)
}

// under names a field under prefix, such as "details.".
func under(prefix string) func(string) string {
	return func(f string) string { return prefix + f }
}
