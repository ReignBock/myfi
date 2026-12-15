package mcp

import (
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

// specOperations reads every operation ID from api/openapi.yaml, as written
// there. The embedded spec leaves out the auth operations, so this reads the
// file itself.
func specOperations(t *testing.T) map[string]bool {
	t.Helper()
	doc, err := openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	ops := map[string]bool{}
	for _, item := range doc.Paths.Map() {
		for _, op := range item.Operations() {
			ops[op.OperationID] = true
		}
	}
	return ops
}

// M15: every API operation has a tool or a reason it has none.
func TestEveryOperationHasAToolOrAReason(t *testing.T) {
	t.Skip("Task 9 completes the tool list")
	ops := specOperations(t)
	covered := map[string]string{}
	for _, tool := range registry {
		for _, op := range tool.Ops {
			if !ops[op] {
				t.Errorf("tool %s names unknown operation %s", tool.Name, op)
			}
			if _, ok := Excluded[op]; ok {
				t.Errorf("%s is in tool %s and in Excluded", op, tool.Name)
			}
			covered[op] = tool.Name
		}
	}
	for op := range Excluded {
		if !ops[op] {
			t.Errorf("Excluded names unknown operation %s", op)
		}
	}
	for op := range ops {
		_, excluded := Excluded[op]
		if covered[op] == "" && !excluded {
			t.Errorf("operation %s has no tool and no reason", op)
		}
	}
}

// Every operation a tool names exists, takes a bearer token, and appears in
// one tool only. A tool that broke this would never be listed.
func TestRegisteredOperationsAreBearerOperations(t *testing.T) {
	ops := specOperations(t)
	seen := map[string]string{}
	names := map[string]bool{}
	for _, tool := range registry {
		if names[tool.Name] {
			t.Errorf("two tools named %s", tool.Name)
		}
		names[tool.Name] = true
		if len(tool.Ops) == 0 {
			t.Errorf("tool %s names no operation", tool.Name)
		}
		for _, op := range tool.Ops {
			if !ops[op] {
				t.Errorf("tool %s: unknown operation %s", tool.Name, op)
			}
			if _, ok := opScopes[op]; !ok {
				t.Errorf("tool %s: operation %s takes no bearer token", tool.Name, op)
			}
			if other, dup := seen[op]; dup {
				t.Errorf("operation %s is in tools %s and %s", op, other, tool.Name)
			}
			seen[op] = tool.Name
		}
		if _, ok := toolScopes(tool); !ok {
			t.Errorf("tool %s has no usable scopes", tool.Name)
		}
	}
	for op := range Excluded {
		if !ops[op] {
			t.Errorf("Excluded names unknown operation %s", op)
		}
	}
}
