package mcp

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// action is one thing that a tool with an action argument does. takes has the optional
// arguments that it reads, with spaces between them. Every action takes the required ones.
type action struct{ name, takes string }

// actionSet is the actions of a tool with the arguments In.
type actionSet[In any] struct {
	list []action
	// optional has the index in In of each optional argument, and order their names as In
	// has them.
	optional map[string]int
	order    []string
	action   int // the index of the action argument
	// pointers has, by action and argument, what a refusal of the argument adds.
	pointers map[[2]string]string
}

// actionsOf makes the actions of a tool. It panics on an argument that In does not have
// and on an optional one that no action takes. Made once at start.
func actionsOf[In any](list ...action) actionSet[In] {
	a := actionSet[In]{list: list, optional: map[string]int{}, action: -1, pointers: map[[2]string]string{}}
	t := reflect.TypeFor[In]()
	for i := range t.NumField() {
		name, rest, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		switch {
		case name == "action":
			a.action = i
		case rest != "":
			a.optional[name] = i
			a.order = append(a.order, name)
		}
	}
	if a.action < 0 {
		panic("mcp: " + t.Name() + " has no action")
	}
	for _, x := range list {
		for name := range strings.FieldsSeq(x.takes) {
			if _, ok := a.optional[name]; !ok {
				panic("mcp: " + t.Name() + " has no optional argument " + name)
			}
		}
	}
	for _, name := range a.order {
		if len(a.taking(name)) == 0 {
			panic("mcp: no action of " + t.Name() + " takes " + name)
		}
	}
	return a
}

// pointing makes the refusal of each of args, with spaces between them, end with text when
// the action does not take it: where to make that change instead.
func (a actionSet[In]) pointing(action, args, text string) actionSet[In] {
	for arg := range strings.FieldsSeq(args) {
		a.pointers[[2]string{action, arg}] = " " + text
	}
	return a
}

func (a actionSet[In]) names() []string {
	out := make([]string, len(a.list))
	for i, x := range a.list {
		out[i] = x.name
	}
	return out
}

// taking returns the actions that take an optional argument.
func (a actionSet[In]) taking(arg string) []string {
	var out []string
	for _, x := range a.list {
		if slices.Contains(strings.Fields(x.takes), arg) {
			out = append(out, x.name)
		}
	}
	return out
}

// schema is In's input schema with action limited to the tool's, and each property of
// more to its values.
func (a actionSet[In]) schema(more map[string][]string) *jsonschema.Schema {
	enums := map[string][]string{"action": a.names()}
	for name, values := range more {
		enums[name] = values
	}
	return enumSchema[In](enums)
}

// check refuses an argument that the action does not take, by name: left alone it would
// do nothing, and the person would think it did.
func (a actionSet[In]) check(in In) error {
	v := reflect.ValueOf(in)
	name := v.Field(a.action).String()
	i := slices.IndexFunc(a.list, func(x action) bool { return x.name == name })
	if i < 0 {
		return toolMessage("action: Choose " + listed(a.names(), "or") + ".")
	}
	takes := strings.Fields(a.list[i].takes)
	for _, arg := range a.order {
		if !v.Field(a.optional[arg]).IsZero() && !slices.Contains(takes, arg) {
			return toolMessage(fmt.Sprintf("%s: Action %s does not take this argument. It is for %s.%s",
				arg, name, listed(a.taking(arg), "and"), a.pointers[[2]string{name, arg}]))
		}
	}
	return nil
}

// listed joins names as a sentence has them: "a", "a and b" or "a, b, and c".
func listed(names []string, last string) string {
	switch n := len(names); n {
	case 1:
		return names[0]
	case 2:
		return names[0] + " " + last + " " + names[1]
	default:
		return strings.Join(names[:n-1], ", ") + ", " + last + " " + names[n-1]
	}
}

// actionTool is writeTool for a tool with actions: run gets only arguments that its action
// takes.
func actionTool[In, Out any](s *sdk.Server, e env, t Tool, st *sdk.Tool, actions actionSet[In], run func(context.Context, In) (Out, error)) {
	writeTool(s, e, t, st, func(ctx context.Context, in In) (Out, error) {
		if err := actions.check(in); err != nil {
			var none Out
			return none, err
		}
		return run(ctx, in)
	})
}
