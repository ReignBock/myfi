// Package api implements the HTTP API described in api/openapi.yaml. The
// generated code in package gen holds the types and the routing.
package api

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReignBock/myfi/internal/api/gen"
	"github.com/ReignBock/myfi/internal/auth"
)

const basePath = "/api/v1"

// Server holds what the operations need. Later tasks add services.
type Server struct {
	DB *pgxpool.Pool
	// Loc is the install time zone. Now is the clock.
	Loc *time.Location
	Now func() time.Time
}

var _ gen.StrictServerInterface = (*Server)(nil)

// NewHandler returns the API handler for every path under /api/. Operations
// are served under /api/v1. Any other path under /api/ answers a problem 404.
// The caller supplies the principal in the request context (auth.WithPrincipal).
func NewHandler(s *Server, log *slog.Logger) http.Handler {
	if log == nil {
		log = slog.Default()
	}
	policies, err := loadPolicies()
	if err != nil {
		panic("api: read embedded spec: " + err.Error())
	}
	fail := func(w http.ResponseWriter, r *http.Request, err error) {
		log.LogAttrs(r.Context(), slog.LevelDebug, "api request error",
			slog.String("path", r.URL.Path), slog.Any("error", err))
		problemStatus(w, http.StatusBadRequest, err.Error())
	}
	si := gen.NewStrictHandlerWithOptions(s,
		[]gen.StrictMiddlewareFunc{requireAccess(policies)},
		gen.StrictHTTPServerOptions{
			RequestErrorHandlerFunc: fail,
			ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
				log.LogAttrs(r.Context(), slog.LevelError, "api error",
					slog.String("path", r.URL.Path), slog.Any("error", err))
				problemStatus(w, http.StatusInternalServerError, "")
			},
		})
	mux := http.NewServeMux()
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		problemStatus(w, http.StatusNotFound, "")
	})
	return gen.HandlerWithOptions(si, gen.StdHTTPServerOptions{
		BaseURL:          basePath,
		BaseRouter:       mux,
		ErrorHandlerFunc: fail,
	})
}

// policy is what an operation requires of its caller.
type policy struct {
	admin        bool     // tagged admin: administrator session only
	common       bool     // tagged common: person or administrator
	bearerOK     bool     // a bearer token may call it
	bearerScopes []string // scopes a token must hold
}

// loadPolicies reads each operation's tags and bearer scopes from the
// embedded OpenAPI file. oapi-codegen 2.9 does not put scopes in the context.
func loadPolicies() (map[string]policy, error) {
	doc, err := gen.GetSpec()
	if err != nil {
		return nil, err
	}
	out := map[string]policy{}
	for _, item := range doc.Paths.Map() {
		for _, op := range item.Operations() {
			out[op.OperationID] = policyOf(op, doc.Security)
		}
	}
	return out, nil
}

func policyOf(op *openapi3.Operation, inherited openapi3.SecurityRequirements) policy {
	sec := inherited
	if op.Security != nil {
		sec = *op.Security
	}
	p := policy{
		admin:  slices.Contains(op.Tags, "admin"),
		common: slices.Contains(op.Tags, "common"),
	}
	for _, req := range sec {
		if scopes, ok := req["bearer"]; ok {
			p.bearerOK = true
			p.bearerScopes = scopes
		}
	}
	return p
}

// requireAccess enforces the scope rule: no principal is 401. Administrator
// operations need an administrator session. Common operations accept any
// principal. All others need a person. A token must hold the operation's
// scopes. A session holds every scope.
func requireAccess(policies map[string]policy) gen.StrictMiddlewareFunc {
	return func(next gen.StrictHandlerFunc, operationID string) gen.StrictHandlerFunc {
		return func(ctx context.Context, w http.ResponseWriter, r *http.Request, req any) (any, error) {
			p, ok := auth.FromContext(ctx)
			if !ok {
				problemStatus(w, http.StatusUnauthorized, "Sign in to continue.")
				return nil, nil
			}
			pol, known := policies[operationID]
			if !known || !allowed(pol, p) {
				problemStatus(w, http.StatusForbidden, "This account cannot use this operation.")
				return nil, nil
			}
			return next(ctx, w, r, req)
		}
	}
}

func allowed(pol policy, p auth.Principal) bool {
	switch {
	case pol.admin:
		if p.Kind != auth.KindAdmin || p.Via != auth.ViaSession {
			return false
		}
	case !pol.common:
		if p.Kind != auth.KindPerson {
			return false
		}
	}
	if p.Via == auth.ViaToken {
		if !pol.bearerOK {
			return false
		}
		for _, s := range pol.bearerScopes {
			if !slices.Contains(p.Scopes, s) {
				return false
			}
		}
	}
	return true
}
