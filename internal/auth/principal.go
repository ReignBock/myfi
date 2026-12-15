// Package auth defines who a request acts as and carries that identity in the
// request context.
package auth

import (
	"context"

	"github.com/ReignBock/myfi/internal/money"
)

// Kind says what sort of account a principal is.
type Kind int

// Principal kinds. An administrator is never a person and has no finances.
const (
	KindPerson Kind = iota + 1
	KindAdmin
)

// Via says how the principal signed in.
type Via int

// Sign-in routes. Bearer tokens carry scopes. Sessions hold every scope.
// ViaMCP is a bearer token for the /mcp endpoint. The API guard refuses it.
const (
	ViaSession Via = iota + 1
	ViaToken
	ViaMCP
)

// Principal is the authenticated caller. PersonID is zero for an administrator.
type Principal struct {
	Kind     Kind
	Via      Via
	PersonID money.PersonID
	Sub      string
	Name     string
	Scopes   []string
}

type ctxKey struct{}

// WithPrincipal returns a context that carries p.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// FromContext returns the principal in ctx, if any.
func FromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(Principal)
	return p, ok
}
