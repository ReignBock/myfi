package mcp

import (
	"context"
	"slices"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// changesOff is the M6 tool error for a write tool while Allow changes is
// off.
const changesOff toolMessage = "Changes are off. Turn on Allow changes in myFi under Profile, AI access."

// noPermission is the M6 tool error for a tool whose scope the token lacks.
func noPermission(scope string) toolMessage {
	return toolMessage("This connection does not have permission " + scope + ". Sign in again and approve it.")
}

// refusal reports why e's person may not use t now, as the M6 tool error, or
// nil when they may. A Write tool needs Allow changes, and every tool needs
// every scope its operations need (M7). Listing and calling both ask it, so
// what tools/list shows and what a call allows never differ.
func (e env) refusal(t Tool) error {
	scopes, ok := toolScopes(t)
	if !ok {
		return somethingWrong
	}
	if t.Write && !e.access.Changes {
		return changesOff
	}
	for _, s := range scopes {
		if !slices.Contains(e.p.Scopes, s) {
			return noPermission(s)
		}
	}
	return nil
}

// guard runs run only when e's person may use t now. Otherwise it returns
// the refusal and runs nothing, so nothing changes and no history is
// written. Hiding a tool from tools/list is a convenience; this is the
// control (design section 9).
func guard[In, Out any](e env, t Tool, run func(context.Context, In) (Out, error)) func(context.Context, In) (Out, error) {
	return func(ctx context.Context, in In) (Out, error) {
		if err := e.refusal(t); err != nil {
			var zero Out
			return zero, err
		}
		return run(ctx, in)
	}
}

// readTool adds read tool t, marked read-only, behind the guard. st carries
// the title, description and other hints; its name is t's.
func readTool[In, Out any](s *sdk.Server, e env, t Tool, st *sdk.Tool, run func(context.Context, In) (Out, error)) {
	if t.Write {
		panic("mcp: readTool called for write tool " + t.Name)
	}
	st.Name = t.Name
	if st.Annotations == nil {
		st.Annotations = &sdk.ToolAnnotations{}
	}
	st.Annotations.ReadOnlyHint = true
	addTool(s, e, st, guard(e, t, run))
}

// writeTool adds write tool t behind the guard: at call time it checks Allow
// changes and t's scopes again, and refuses with the M6 text before run
// starts. st carries the title, description and hints; its name is t's.
func writeTool[In, Out any](s *sdk.Server, e env, t Tool, st *sdk.Tool, run func(context.Context, In) (Out, error)) {
	if !t.Write {
		panic("mcp: writeTool called for read tool " + t.Name)
	}
	st.Name = t.Name
	addTool(s, e, st, guard(e, t, run))
}

// listOnly is middleware that trims tools/list to the tools marked usable.
// Every tool stays registered, so calling a hidden one reaches the guard.
func listOnly(usable map[string]bool) sdk.Middleware {
	return func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			res, err := next(ctx, method, req)
			if list, ok := res.(*sdk.ListToolsResult); ok && err == nil {
				list.Tools = slices.DeleteFunc(list.Tools, func(t *sdk.Tool) bool { return !usable[t.Name] })
			}
			return res, err
		}
	}
}
