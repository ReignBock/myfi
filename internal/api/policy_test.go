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
	t.Parallel()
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
	t.Parallel()
	spec := strings.Replace(fixtureSpec, "      security:\n        - bearer: [write:splits]\n", "", 1)
	if _, err := loadPolicies(loadFixture(t, spec)); err == nil {
		t.Fatal("operation without security accepted")
	}
	if _, err := loadPolicies(loadFixture(t, fixtureSpec)); err != nil {
		t.Fatalf("admin without security and explicit security rejected: %v", err)
	}
}

func TestAccessIsCheckedBeforeParsing(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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

// sessionOnly are the accounts operations a bearer token never reaches: the
// switches that decide what an AI client may do, and the app's own date
// settings.
var sessionOnly = map[string]bool{"GetAiAccess": true, "SetAiAccess": true, "SetDateSettings": true}

// accountsOps returns every operation tagged accounts, with its path filled
// in with 1 for each parameter (a date for dueOn, fromOn and scheduledOn,
// account for targetKind).
func accountsOps(t *testing.T) []struct{ method, target, id string } {
	t.Helper()
	doc, err := gen.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	var out []struct{ method, target, id string }
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			if !slices.Contains(op.Tags, "accounts") {
				continue
			}
			target := basePath + path
			target = strings.ReplaceAll(target, "{dueOn}", "2026-12-10")
			target = strings.ReplaceAll(target, "{fromOn}", "2026-01-01")
			target = strings.ReplaceAll(target, "{scheduledOn}", "2026-12-10")
			target = strings.ReplaceAll(target, "{targetKind}", "account")
			for strings.Contains(target, "{") {
				i, j := strings.Index(target, "{"), strings.Index(target, "}")
				target = target[:i] + "1" + target[j+1:]
			}
			out = append(out, struct{ method, target, id string }{method, target, op.OperationID})
		}
	}
	if len(out) < 40 {
		t.Fatalf("only %d accounts operations", len(out))
	}
	return out
}

// TestAccountsPolicies: every accounts operation takes a session or a bearer
// token, reads need read:accounts and changes write:accounts, and a token
// with only read:accounts or only the splits scopes cannot change anything.
func TestAccountsPolicies(t *testing.T) {
	t.Parallel()
	doc, err := gen.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	pols, err := loadPolicies(doc)
	if err != nil {
		t.Fatal(err)
	}
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			if !slices.Contains(op.Tags, "accounts") {
				continue
			}
			want := "write:accounts"
			if method == http.MethodGet {
				want = "read:accounts"
			}
			if sessionOnly[op.OperationID] {
				if p := pols[op.OperationID]; p.bearerOK || p.admin || p.common {
					t.Errorf("%s %s: policy %+v, want session only", method, path, p)
				}
				continue
			}
			p := pols[op.OperationID]
			if p.admin || p.common || !p.bearerOK || !slices.Equal(p.bearerScopes, []string{want}) {
				t.Errorf("%s %s: policy %+v, want person only with bearer %s", method, path, p, want)
			}
			session := false
			for _, req := range *op.Security {
				_, ok := req["session"]
				session = session || ok
			}
			if !session {
				t.Errorf("%s %s: no session requirement", method, path)
			}
		}
	}
	h := NewHandler(&Server{}, nil)
	for _, op := range accountsOps(t) {
		scopes := [][]string{{"read:splits", "write:splits"}}
		if op.method != http.MethodGet {
			scopes = append(scopes, []string{"read:accounts"})
		} else {
			scopes = append(scopes, []string{"write:accounts"})
		}
		for _, s := range scopes {
			p := auth.Principal{Kind: auth.KindPerson, Via: auth.ViaToken, PersonID: 1, Scopes: s}
			if code := serveAs(h, op.method, op.target, &p); code != http.StatusForbidden {
				t.Errorf("%s %s with %v: %d, want 403", op.method, op.target, s, code)
			}
		}
	}
}

// TestAdminGets403OnAccounts: an administrator gets 403 on every accounts
// operation, before anything is read.
func TestAdminGets403OnAccounts(t *testing.T) {
	t.Parallel()
	h := NewHandler(&Server{}, nil)
	admin := auth.Principal{Kind: auth.KindAdmin, Via: auth.ViaSession, Sub: "admin|avery", Name: "Admin Avery"}
	for _, op := range accountsOps(t) {
		if code := serveAs(h, op.method, op.target, &admin); code != http.StatusForbidden {
			t.Errorf("%s %s: %d, want 403", op.method, op.target, code)
		}
	}
}

// TestMCPPrincipalRefusedEverywhere: a principal from an /mcp token never
// passes the API guard, whatever scopes it holds. MCP tools call the services
// directly; the API is not a second door for MCP tokens.
func TestMCPPrincipalRefusedEverywhere(t *testing.T) {
	t.Parallel()
	doc, err := gen.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	pols, err := loadPolicies(doc)
	if err != nil {
		t.Fatal(err)
	}
	all := []string{"read:splits", "write:splits", "read:accounts", "write:accounts"}
	for id, pol := range pols {
		for _, kind := range []auth.Kind{auth.KindPerson, auth.KindAdmin} {
			if allowed(pol, auth.Principal{Kind: kind, Via: auth.ViaMCP, PersonID: 1, Scopes: all}) {
				t.Errorf("%s allows an MCP principal of kind %d", id, kind)
			}
		}
	}
}

func serveAs(h http.Handler, method, target string, p *auth.Principal) int {
	req := httptest.NewRequestWithContext(context.Background(), method, target, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	if p != nil {
		req = req.WithContext(auth.WithPrincipal(req.Context(), *p))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

// TestNoSecretInAnyResponse walks every response schema of every operation
// and fails on a property whose name suggests a credential: a SimpleFIN
// access URL or setup token must never be in an answer.
func TestNoSecretInAnyResponse(t *testing.T) {
	t.Parallel()
	doc, err := gen.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	// pictureUrl is a person's profile picture from the identity provider.
	allowed := map[string]bool{"pictureUrl": true}
	bad := []string{"accessurl", "token", "url", "secret", "password", "credential", "setup"}
	seen := map[*openapi3.Schema]bool{}
	var walk func(where string, s *openapi3.SchemaRef)
	walk = func(where string, s *openapi3.SchemaRef) {
		if s == nil || s.Value == nil || seen[s.Value] {
			return
		}
		seen[s.Value] = true
		v := s.Value
		for name, p := range v.Properties {
			lower := strings.ToLower(name)
			for _, b := range bad {
				if strings.Contains(lower, b) && !allowed[name] {
					t.Errorf("%s: property %q", where, name)
				}
			}
			walk(where+"."+name, p)
		}
		walk(where+"[]", v.Items)
		if v.AdditionalProperties.Schema != nil {
			walk(where+"{}", v.AdditionalProperties.Schema)
		}
		for _, list := range [][]*openapi3.SchemaRef{v.AllOf, v.AnyOf, v.OneOf} {
			for _, x := range list {
				walk(where, x)
			}
		}
	}
	n := 0
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			for code, r := range op.Responses.Map() {
				if r.Value == nil {
					continue
				}
				for _, mt := range r.Value.Content {
					walk(method+" "+path+" "+code, mt.Schema)
					n++
				}
			}
		}
	}
	if c := doc.Components.Schemas["Connection"]; n == 0 || c == nil || !seen[c.Value] {
		t.Fatalf("walked %d responses; Connection not reached", n)
	}
}
