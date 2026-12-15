package auth_test

import (
	"context"
	"slices"
	"testing"

	"github.com/ReignBock/myfi/internal/auth"
	"github.com/ReignBock/myfi/internal/oidctest"
)

func (a *app) mcpResource() string { return auth.MCPResource(a.Auth.PublicURL()) }

func TestMCPPrincipalActsAsThePerson(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.personWithRow("Jordan")
	tok := a.P.AccessToken(oidctest.Jordan, a.mcpResource(), "read:splits", "read:accounts")
	p, reason, err := a.Auth.MCPPrincipal(context.Background(), tok)
	if err != nil || reason != "" {
		t.Fatalf("reason %q, err %v", reason, err)
	}
	if p.Kind != auth.KindPerson || p.Via != auth.ViaMCP || p.Sub != "jordan" || p.Name != "Jordan" || p.PersonID == 0 ||
		!slices.Equal(p.Scopes, []string{"read:splits", "read:accounts"}) {
		t.Errorf("principal = %+v", p)
	}
}

func TestMCPPrincipalWantsTheMCPAudience(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.personWithRow("Jordan")
	for name, aud := range map[string]string{"API audience": apiAudience, "client ID": a.P.ClientID, "public URL": a.TS.URL} {
		tok := a.P.AccessToken(oidctest.Jordan, aud, "read:splits")
		_, reason, err := a.Auth.MCPPrincipal(context.Background(), tok)
		if err != nil || reason != auth.ReasonVerification {
			t.Errorf("%s: reason %q, err %v", name, reason, err)
		}
	}
}

func TestMCPPrincipalReasons(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.personWithRow("Jordan")
	a.personWithRow("Casey")
	a.exec(`update people set access_removed_at = now() where sub = 'casey'`)
	// Avery signs in as an administrator, which makes no person row.
	a.signIn(a.newClient(), "", "Admin Avery")

	for _, c := range []struct {
		user oidctest.User
		want string
	}{
		{oidctest.AdminAvery, auth.ReasonAdmin},
		{oidctest.Casey, auth.ReasonAccessRemoved},
		{oidctest.Riley, auth.ReasonNoPerson},
	} {
		tok := a.P.AccessToken(c.user, a.mcpResource(), "read:splits")
		_, reason, err := a.Auth.MCPPrincipal(context.Background(), tok)
		if err != nil || reason != c.want {
			t.Errorf("%s: reason %q, want %q (err %v)", c.user.Name, reason, c.want, err)
		}
	}

	// A person whose last sign-in put them in an admin group is an
	// administrator too.
	a.exec(`update people set groups = '{family,admins}' where sub = 'jordan'`)
	tok := a.P.AccessToken(oidctest.Jordan, a.mcpResource(), "read:splits")
	if _, reason, _ := a.Auth.MCPPrincipal(context.Background(), tok); reason != auth.ReasonAdmin {
		t.Errorf("stored admin groups: reason %q", reason)
	}
}

// An MCP token is not an API token.
func TestMCPTokenRefusedByTheAPI(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.personWithRow("Jordan")
	tok := a.P.AccessToken(oidctest.Jordan, a.mcpResource(), "read:splits")
	resp, body := a.bearerGet("Bearer "+tok, nil)
	assertUnauthorized(t, resp, body, tok)
}
