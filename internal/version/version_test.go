package version_test

import (
	"testing"

	"github.com/ReignBock/myfi/internal/version"
)

func TestVersionDefault(t *testing.T) {
	if version.Version != "dev" {
		t.Fatalf("Version = %q, want %q", version.Version, "dev")
	}
}
