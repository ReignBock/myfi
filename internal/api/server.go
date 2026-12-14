// Package api implements the HTTP API described in api/openapi.yaml. The
// generated code in package gen holds the types and the routing.
package api

import (
	"fmt"
	"log/slog"
	"net/http"
	"slices"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/admin"
	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/auth"
	"github.com/ReignBock/myfi/internal/splits"
)

const basePath = "/api/v1"

// Server holds what the operations need. Handlers only translate between
// HTTP and the service, which owns the data, the install time zone, and the
// clock.
type Server struct {
	Splits   *splits.Service
	Admin    *admin.Service
	Accounts *accounts.Service
}

var _ gen.StrictServerInterface = (*Server)(nil)

// NewHandler returns the API handler for every path under /api/. Operations
// are served under /api/v1. Any other path under /api/ answers a problem 404.
// The caller supplies the principal in the request context (auth.WithPrincipal).
// The access check runs before the request is parsed.
//
// API answers carry no Cache-Control header, on purpose. The pages' service
// worker saves answers for offline reading and refuses any marked no-store or
// private (web/src/lib/offlineCache.ts). Adding `private` here would turn
// offline reading off.
func NewHandler(s *Server, log *slog.Logger) http.Handler {
	if log == nil {
		log = slog.Default()
	}
	doc, err := gen.GetSpec()
	if err != nil {
		panic("api: read embedded spec: " + err.Error())
	}
	policies, err := loadPolicies(doc)
	if err != nil {
		panic("api: " + err.Error())
	}
	fail := func(w http.ResponseWriter, r *http.Request, err error) {
		log.LogAttrs(r.Context(), slog.LevelDebug, "api request error",
			slog.String("path", r.URL.Path), slog.Any("error", err))
		problemStatus(w, http.StatusBadRequest, "The request is not valid.")
	}
	si := gen.NewStrictHandlerWithOptions(s, nil, gen.StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  fail,
		ResponseErrorHandlerFunc: serviceError(log),
	})
	mux := http.NewServeMux()
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		problemStatus(w, http.StatusNotFound, "")
	})
	inner := gen.HandlerWithOptions(si, gen.StdHTTPServerOptions{
		BaseURL:          basePath,
		BaseRouter:       mux,
		ErrorHandlerFunc: fail,
	})
	return guardRoutes(doc, policies, inner)
}

// policy is what an operation requires of its caller.
type policy struct {
	admin        bool     // tagged admin: administrator session only
	common       bool     // tagged common: person or administrator
	bearerOK     bool     // a bearer token may call it
	bearerScopes []string // scopes a token must hold
}

// loadPolicies reads each operation's tags and bearer scopes from the OpenAPI
// document, keyed by operation ID. The embedded spec holds the Go-cased IDs
// that oapi-codegen uses for the generated methods. oapi-codegen 2.9 does not
// put scopes in the request context. It fails closed: an operation that is not
// tagged admin must list its security explicitly, so nothing inherits access,
// and an empty security list or requirement, or a second bearer requirement,
// is an error.
func loadPolicies(doc *openapi3.T) (map[string]policy, error) {
	out := map[string]policy{}
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			admin := slices.Contains(op.Tags, "admin")
			if op.Security == nil && !admin {
				return nil, fmt.Errorf("%s %s (%s) has no security and is not tagged admin", method, path, op.OperationID)
			}
			p := policy{admin: admin, common: slices.Contains(op.Tags, "common")}
			if op.Security != nil {
				// An empty list or an empty requirement reads as "open" to
				// clients, but the guard always wants a principal. Refuse them
				// so the document never claims more access than there is.
				if len(*op.Security) == 0 {
					return nil, fmt.Errorf("%s %s (%s) has an empty security list", method, path, op.OperationID)
				}
				for _, req := range *op.Security {
					if len(req) == 0 {
						return nil, fmt.Errorf("%s %s (%s) has an empty security requirement", method, path, op.OperationID)
					}
					scopes, ok := req["bearer"]
					if !ok {
						continue
					}
					// Two bearer requirements would leave it unclear which
					// scopes apply. Refuse rather than pick one.
					if p.bearerOK {
						return nil, fmt.Errorf("%s %s (%s) lists bearer more than once", method, path, op.OperationID)
					}
					p.bearerOK = true
					p.bearerScopes = scopes
				}
			}
			out[op.OperationID] = p
		}
	}
	return out, nil
}

// guardRoutes checks access for every documented operation before inner
// parses parameters or the body. Other requests go to inner unchanged.
func guardRoutes(doc *openapi3.T, policies map[string]policy, inner http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", inner)
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			pol := policies[op.OperationID]
			mux.HandleFunc(method+" "+basePath+path, func(w http.ResponseWriter, r *http.Request) {
				if status := authorize(pol, r); status != 0 {
					if status == http.StatusUnauthorized {
						problemStatus(w, status, "Sign in to continue.")
					} else {
						problemStatus(w, status, "This account cannot use this operation.")
					}
					return
				}
				inner.ServeHTTP(w, r)
			})
		}
	}
	return mux
}

// authorize returns 0 when the request may proceed, else 401 or 403.
func authorize(pol policy, r *http.Request) int {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		return http.StatusUnauthorized
	}
	if !allowed(pol, p) {
		return http.StatusForbidden
	}
	return 0
}

// allowed applies the scope rule. Administrator operations need an
// administrator session. Common operations accept any principal. All others
// need a person. A token must hold the operation's scopes. Only a session
// holds every scope. An unknown kind or route is refused.
func allowed(pol policy, p auth.Principal) bool {
	if p.Kind != auth.KindPerson && p.Kind != auth.KindAdmin {
		return false
	}
	switch p.Via {
	case auth.ViaSession:
	case auth.ViaToken:
		if !pol.bearerOK {
			return false
		}
		for _, s := range pol.bearerScopes {
			if !slices.Contains(p.Scopes, s) {
				return false
			}
		}
	default:
		return false
	}
	switch {
	case pol.admin:
		return p.Kind == auth.KindAdmin && p.Via == auth.ViaSession
	case pol.common:
		return true
	default:
		return p.Kind == auth.KindPerson
	}
}
