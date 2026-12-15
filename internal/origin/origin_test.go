package origin_test

import (
	"context"
	"testing"

	"github.com/ReignBock/myfi/internal/origin"
)

func TestOriginDefaultsFalse(t *testing.T) {
	ctx := context.Background()
	if origin.IsAI(ctx) {
		t.Fatal("a plain context reads as AI")
	}
	if !origin.IsAI(origin.WithAI(ctx)) {
		t.Fatal("WithAI context does not read as AI")
	}
}
