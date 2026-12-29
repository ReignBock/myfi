package accounts_test

import (
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/origin"
)

func TestRecordMarksAI(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan := f.person("Jordan")
	a := f.manual(jordan, "Checking")
	name := "Household"
	if _, err := f.svc.UpdateAccount(f.ctx, jordan, a.ID, accounts.AccountUpdate{DisplayName: &name}); err != nil {
		t.Fatal(err)
	}
	name = "Bills"
	if _, err := f.svc.UpdateAccount(origin.WithAI(f.ctx), jordan, a.ID, accounts.AccountUpdate{DisplayName: &name}); err != nil {
		t.Fatal(err)
	}
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = 'account.renamed' and not via_ai`, a.ID); n != 1 {
		t.Fatalf("plain rename rows = %d, want 1", n)
	}
	if n := f.scalar(`select count(*) from account_history where account_id = $1 and action = 'account.renamed' and via_ai`, a.ID); n != 1 {
		t.Fatalf("AI rename rows = %d, want 1", n)
	}
}
