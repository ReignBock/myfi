package accounts_test

import (
	"slices"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// TestHistoryOfChangesOfOneDay: the group's history has what each change of the details did
// to the due dates. One that stays is never removed and added.
func TestHistoryOfChangesOfOneDay(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.moveTo("2026-12-10")
	sofa, terms := f.sofaPromo("2026-12-01", 15, 25000, "2027-05-25")
	bill := f.billOf(sofa)
	f.split(f.jordan, bill, f.halves("2026-12-15"))
	// lines returns what the history got since the last call, with who did it.
	var last int64
	lines := func() []string {
		t.Helper()
		var out []string
		var newest int64
		f.check(f.db.QueryRow(f.ctx, `select coalesce(max(h.id), 0), coalesce(array_agg(concat_ws(' ', h.kind, coalesce(h.after, h.before) ->> 'date',
				concat(h.before ->> 'expectedCents', '>', h.after ->> 'expectedCents'), coalesce(p.display_name, 'nobody'),
				case when h.entry_id is null or h.after is null or exists (select 1 from split_entries e where e.id = h.entry_id and e.deleted_at is null) then 'opens' end)
				order by coalesce(h.after, h.before) ->> 'date', h.id), '{}')
			from history h left join people p on p.id = h.actor_id where h.group_id = $1 and h.id > $2`, f.group, last).Scan(&newest, &out))
		last = max(last, newest)
		return out
	}
	lines()
	change := func(name string, edit func(d *accounts.Details), want ...string) {
		t.Helper()
		edit(&terms)
		f.check(f.svc.SetDetails(f.ctx, f.jordan, sofa, terms))
		if got := lines(); !slices.Equal(got, want) {
			t.Fatalf("%s: history = %q, want %q", name, got, want)
		}
	}
	endOn := func(on string) func(*accounts.Details) {
		return func(d *accounts.Details) { d.PromoEndOn = ptr(day(on)) }
	}
	pay := func(amount money.Cents) func(*accounts.Details) {
		return func(d *accounts.Details) { d.PaymentCents = cents(amount) }
	}
	change("a payoff this month", endOn("2026-12-23"), "bill.created 2026-12-20 >275000 nobody opens")
	change("another rate", func(d *accounts.Details) { d.PostPromoRateBP = ptr(money.RateBP(1999)) })
	change("another payment", pay(20000), "bill.updated 2026-12-15 25000>20000 Jordan opens", "bill.updated 2026-12-20 275000>280000 Jordan opens")
	f.must(f.svc.UpdateDue(f.ctx, f.casey, bill, day("2026-12-20"), accounts.DueInput{
		Split: splits.EntryChange{Portions: []money.Portion{{Person: f.jordan, BP: 7000}, {Person: f.casey, BP: 3000}}}}))
	lines()
	change("the rate again", func(d *accounts.Details) { d.PostPromoRateBP = ptr(money.RateBP(2499)) })
	if got := f.entrySplits(bill); got[1] != "2026-12-20 Jordan Electric 7000 3000" {
		t.Fatalf("entries = %q, want the payoff at 70%% and 30%%", got)
	}
	change("a payoff next year", endOn("2027-05-25"), "bill.deleted 2026-12-20 280000> Jordan opens")
	change("the payment again", pay(25000), "bill.updated 2026-12-15 20000>25000 Jordan opens")
	change("a payoff this month again", endOn("2026-12-24"), "bill.created 2026-12-21 >275000 nobody opens")

	// A payoff from before today that goes and comes back is the same one.
	f.moveTo("2026-12-11")
	f.generate()
	lines()
	change("gone", endOn("2027-05-25"), "bill.deleted 2026-12-21 275000> Jordan opens")
	change("still gone", func(d *accounts.Details) { d.PostPromoRateBP = ptr(money.RateBP(1999)) })
	change("back", endOn("2026-12-24"), "bill.created 2026-12-21 >275000 nobody opens")
}
