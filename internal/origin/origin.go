// Package origin marks a request context as made through the AI endpoint, so
// history can record that a change came from an AI client.
package origin

import "context"

type key struct{}

// WithAI returns ctx marked as an AI request. Only the /mcp handler sets it.
func WithAI(ctx context.Context) context.Context {
	return context.WithValue(ctx, key{}, true)
}

// IsAI reports whether ctx came through the AI endpoint.
func IsAI(ctx context.Context) bool {
	v, _ := ctx.Value(key{}).(bool)
	return v
}
