package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/auth"
)

const fixtureSpec = `
openapi: 3.0.3
info: {title: fixture, version: "1"}
paths:
  /things/{id}:
    post:
      operationId: PostThing
      tags: [common]
      security:
        - bearer: [write:splits]
      parameters:
        - {name: id, in: path, required: true, schema: {type: integer}}
      responses: {"204": {description: ok}}
  /secret:
    get:
      operationId: GetSecret
      tags: [admin]
      responses: {"204": {description: ok}}
`

func loadFixture(t *testing.T, spec string) *openapi3.T {
	t.Helper()
	doc, err := openapi3.NewLoader().LoadFromData([]byte(spec))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestEveryGeneratedOperationHasAPolicy(t *testing.T) {
	doc, err := gen.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	pols, err := loadPolicies(doc)
	if err != nil {
		t.Fatal(err)
	}
	// Policy keys are the Go-cased operation IDs oapi-codegen embeds, which
	// are also the generated method names.
	typ := reflect.TypeOf((*gen.StrictServerInterface)(nil)).Elem()
	for i := range typ.NumMethod() {
		if _, ok := pols[typ.Method(i).Name]; !ok {
			t.Errorf("operation %s has no policy", typ.Method(i).Name)
		}
	}
	if len(pols) != typ.NumMethod() {
		t.Errorf("%d policies for %d operations", len(pols), typ.NumMethod())
	}
}

func TestLoadPoliciesFailsClosedWithoutSecurity(t *testing.T) {
	spec := strings.Replace(fixtureSpec, "      security:\n        - bearer: [write:splits]\n", "", 1)
	if _, err := loadPolicies(loadFixture(t, spec)); err == nil {
		t.Fatal("operation without security accepted")
	}
	if _, err := loadPolicies(loadFixture(t, fixtureSpec)); err != nil {
		t.Fatalf("admin without security and explicit security rejected: %v", err)
	}
}

func TestAccessIsCheckedBeforeParsing(t *testing.T) {
	doc := loadFixture(t, fixtureSpec)
	pols, err := loadPolicies(doc)
	if err != nil {
		t.Fatal(err)
	}
	reached := false
	h := guardRoutes(doc, pols, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		w.WriteHeader(http.StatusNoContent)
	}))
	do := func(method, path string, p *auth.Principal) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader("{not json"))
		if p != nil {
			req = req.WithContext(auth.WithPrincipal(req.Context(), *p))
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	person := &auth.Principal{Kind: auth.KindPerson, Via: auth.ViaSession, PersonID: 1}
	if rec := do("POST", "/api/v1/things/not-a-number", nil); rec.Code != 401 || reached {
		t.Fatalf("anonymous: %d reached=%v", rec.Code, reached)
	}
	if rec := do("GET", "/api/v1/secret", person); rec.Code != 403 || reached {
		t.Fatalf("person on admin: %d reached=%v", rec.Code, reached)
	}
	tok := &auth.Principal{Kind: auth.KindPerson, Via: auth.ViaToken, PersonID: 1, Scopes: []string{"read:splits"}}
	if rec := do("POST", "/api/v1/things/x", tok); rec.Code != 403 || reached {
		t.Fatalf("token without scope: %d reached=%v", rec.Code, reached)
	}
	if rec := do("POST", "/api/v1/things/1", person); rec.Code != 204 || !reached {
		t.Fatalf("allowed: %d reached=%v", rec.Code, reached)
	}
}

// The /auth routes are documented in the OpenAPI file but served by package
// auth. oapi-codegen's exclude-tags drops them from the embedded spec, so the
// route guard never sees them and needs no policy for them.
func TestEmbeddedSpecHasNoAuthOperations(t *testing.T) {
	doc, err := gen.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			if strings.HasPrefix(path, "/auth/") || slices.Contains(op.Tags, "auth") {
				t.Errorf("embedded spec has %s %s (%s)", method, path, op.OperationID)
			}
		}
	}
}

func TestLoadPoliciesFailsClosedOnAmbiguousSecurity(t *testing.T) {
	for name, repl := range map[string]string{
		"two bearer requirements": "      security:\n        - bearer: [write:splits]\n        - bearer: [read:splits]\n",
		"empty security list":     "      security: []\n",
		"empty requirement":       "      security:\n        - bearer: [write:splits]\n        - {}\n",
	} {
		spec := strings.Replace(fixtureSpec, "      security:\n        - bearer: [write:splits]\n", repl, 1)
		if _, err := loadPolicies(loadFixture(t, spec)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// Every operation in the embedded spec answers 401 to a request with no
// principal, through the real handler. New operations are covered as they
// are added to the spec.
func TestAnonymousGets401OnEveryOperation(t *testing.T) {
	doc, err := gen.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(&Server{}, nil)
	n := 0
	for path, item := range doc.Paths.Map() {
		for method := range item.Operations() {
			target := basePath + path
			for strings.Contains(target, "{") {
				i, j := strings.Index(target, "{"), strings.Index(target, "}")
				target = target[:i] + "1" + target[j+1:]
			}
			req := httptest.NewRequestWithContext(context.Background(), method, target, strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized || rec.Header().Get("Content-Type") != "application/problem+json" {
				t.Errorf("%s %s: %d %q", method, target, rec.Code, rec.Header().Get("Content-Type"))
			}
			n++
		}
	}
	if n == 0 {
		t.Fatal("no operations checked")
	}
}
