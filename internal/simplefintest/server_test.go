package simplefintest_test

import (
	"context"
	"testing"

	"github.com/ReignBock/myfi/internal/simplefin"
	"github.com/ReignBock/myfi/internal/simplefintest"
)

// fetch claims a setup token and reads the accounts with its access URL.
func fetch(t *testing.T, token string) simplefin.Set {
	t.Helper()
	ctx := context.Background()
	c := &simplefin.Client{}
	access, err := c.Claim(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	set, err := c.Accounts(ctx, access, simplefin.Query{})
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func TestScopedErrorOnlyForItsToken(t *testing.T) {
	s := simplefintest.NewServer(t)
	s.AddConnection(simplefin.Connection{ID: "c1", Name: "Example Bank", OrgID: "o1"})
	s.AddScopedError(simplefin.Error{Code: "con.auth", Message: "Sign in again", ConnID: "c2"})

	if got := fetch(t, s.SetupToken()).Errors; len(got) != 0 {
		t.Fatalf("a plain token got errors %+v, want none", got)
	}
	got := fetch(t, s.ErrorsSetupToken()).Errors
	if len(got) != 1 || got[0].Code != "con.auth" || got[0].ConnID != "c2" {
		t.Fatalf("the errors token got %+v, want the con.auth error", got)
	}
}

func TestGlobalErrorForEveryToken(t *testing.T) {
	s := simplefintest.NewServer(t)
	s.AddError(simplefin.Error{Code: "gen.down", Message: "Try later"})

	for name, token := range map[string]string{"plain": s.SetupToken(), "errors": s.ErrorsSetupToken()} {
		if got := fetch(t, token).Errors; len(got) != 1 || got[0].Code != "gen.down" {
			t.Fatalf("%s token got %+v, want the global error", name, got)
		}
	}
}
