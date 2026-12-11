package auth_test

import (
	"net/http"
	"testing"

	"github.com/ReignBock/myfi/internal/oidctest"
)

// A person taken out of every user group at the provider loses access on
// every device and for every token at their next sign-in.
func TestUserGroupRemovedEndsAccess(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.signIn(a.Client, "/", "Jordan")
	other := a.newClient()
	a.signIn(other, "/", "Jordan")
	tok := a.P.AccessToken(oidctest.Jordan, apiAudience, "read:splits")
	if resp, body := a.bearerGet("Bearer "+tok, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("token before the change: %d %s", resp.StatusCode, body)
	}

	a.P.SetGroups("jordan")
	if got := a.landed(a.signIn(other, "/", "Jordan")); got != "/no-access" {
		t.Fatalf("landed on %s, want /no-access", got)
	}
	if status, _ := a.me(a.Client); status != http.StatusUnauthorized {
		t.Errorf("other client's session: %d, want 401", status)
	}
	if status, _ := a.me(other); status != http.StatusUnauthorized {
		t.Errorf("signing-in client's old session: %d, want 401", status)
	}
	resp, body := a.bearerGet("Bearer "+tok, nil)
	assertUnauthorized(t, resp, body, tok)
	if n := a.count(`select count(*) from people where sub = 'jordan' and groups = '{}'`); n != 1 {
		t.Error("the person's groups were not updated")
	}
	if n := a.count(`select count(*) from sessions`); n != 0 {
		t.Errorf("%d sessions left", n)
	}
}

// A person later added to an admin group gets admin access only: their
// person sessions and tokens stop working.
func TestPersonBecomesAdmin(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.signIn(a.Client, "/", "Jordan")
	tok := a.P.AccessToken(oidctest.Jordan, apiAudience, "read:splits")

	a.P.SetGroups("jordan", "admins", "family")
	admin := a.newClient()
	if got := a.landed(a.signIn(admin, "/", "Jordan")); got != "/admin" {
		t.Fatalf("landed on %s, want /admin", got)
	}
	if status, me := a.me(admin); status != http.StatusOK || me["kind"] != "admin" {
		t.Errorf("me: %d %v", status, me)
	}
	if status, _ := a.me(a.Client); status != http.StatusUnauthorized {
		t.Errorf("earlier person session: %d, want 401", status)
	}
	resp, body := a.bearerGet("Bearer "+tok, nil)
	assertUnauthorized(t, resp, body, tok)
	if n := a.count(`select count(*) from people where sub = 'jordan' and groups = '{admins,family}'`); n != 1 {
		t.Error("the person's groups were not updated")
	}
}

// An administrator taken out of the admin groups loses their admin sessions
// at their next sign-in.
func TestAdminGroupRemovedEndsAdminSession(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.signIn(a.Client, "/", "Admin Avery")
	if status, me := a.me(a.Client); status != http.StatusOK || me["kind"] != "admin" {
		t.Fatalf("me before the change: %d %v", status, me)
	}

	a.P.SetGroups("admin-avery", "family")
	person := a.newClient()
	if got := a.landed(a.signIn(person, "/", "Admin Avery")); got != "/" {
		t.Fatalf("landed on %s, want /", got)
	}
	if status, _ := a.me(a.Client); status != http.StatusUnauthorized {
		t.Errorf("earlier admin session: %d, want 401", status)
	}
	if status, me := a.me(person); status != http.StatusOK || me["kind"] != "person" {
		t.Errorf("me after the change: %d %v", status, me)
	}
}
