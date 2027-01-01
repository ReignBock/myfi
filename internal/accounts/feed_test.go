package accounts_test

import (
	"slices"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

func (f *linkFixture) feed(who money.PersonID) accounts.FeedPage {
	f.t.Helper()
	p, err := f.svc.Feed(f.ctx, who, nil, 100, true)
	f.check(err)
	return p
}

func (f *linkFixture) rename(account int64, name string) {
	f.t.Helper()
	_, err := f.svc.UpdateAccount(f.ctx, f.jordan, account, accounts.AccountUpdate{DisplayName: &name})
	f.check(err)
}

func feedActions(p accounts.FeedPage, src accounts.FeedSource) []string {
	var out []string
	for _, e := range p.Entries {
		if e.Source == src {
			out = append(out, e.Action)
		}
	}
	return out
}

// TestFeedHoldsEveryPlace: the feed has the changes to a person's groups,
// accounts, panels and profile, newest first, each with its place.
func TestFeedHoldsEveryPlace(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	joint := f.syncedAccount(f.jordan, accounts.KindChecking, "Joint")
	f.share(joint, f.casey, accounts.RightsEdit)
	f.bill(f.jordan, "2026-11-10", 10000)
	f.check(f.svc.SetFinanceDays(f.ctx, f.jordan, []int{1}))
	f.check(f.svc.SetBudget(f.ctx, f.jordan, []money.PersonID{f.jordan}, cents(50000), nil))
	f.check(f.svc.SetBudget(f.ctx, f.jordan, []money.PersonID{f.jordan, f.casey}, cents(90000), nil))

	p := f.feed(f.jordan)
	if !slices.IsSortedFunc(p.Entries, func(a, b accounts.FeedEntry) int { return b.At.Compare(a.At) }) {
		t.Fatal("not newest first")
	}
	if got := feedActions(p, accounts.FeedProfile); !slices.Equal(got, []string{accounts.ActionFinanceDaysSet}) {
		t.Errorf("profile = %v", got)
	}
	if got := feedActions(p, accounts.FeedBudget); len(got) != 2 {
		t.Errorf("panels = %v", got)
	}
	if got := feedActions(p, accounts.FeedGroup); !slices.Contains(got, "bill.paid") {
		t.Errorf("group = %v", got)
	}
	i := slices.IndexFunc(p.Entries, func(e accounts.FeedEntry) bool { return e.Action == accounts.ActionShareSet })
	if i < 0 || p.Entries[i].AccountID != joint || p.Entries[i].AccountName != "Joint" || p.Entries[i].AccountKind != accounts.KindChecking {
		t.Errorf("share entry = %d %+v", i, p.Entries)
	}
	if p.People[f.jordan] != "Jordan" || p.People[f.casey] != "Casey" {
		t.Errorf("people = %v", p.People)
	}
}

// TestFeedIsPrivate: a person reads nothing from another's Personal panel,
// profile, private or hidden accounts, or a group they are not in.
func TestFeedIsPrivate(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	joint := f.syncedAccount(f.jordan, accounts.KindChecking, "Joint")
	f.share(joint, f.casey, accounts.RightsView)
	private := f.syncedAccount(f.jordan, accounts.KindChecking, "Private")
	f.rename(private, "Mine")
	f.check(f.svc.SetFinanceDays(f.ctx, f.jordan, []int{1}))
	f.check(f.svc.SetBudget(f.ctx, f.jordan, []money.PersonID{f.jordan}, cents(50000), nil))
	f.check(f.svc.SetBudget(f.ctx, f.jordan, []money.PersonID{f.jordan, f.casey}, cents(90000), nil))
	f.bill(f.jordan, "2026-11-10", 10000)

	p := f.feed(f.casey)
	if got := feedActions(p, accounts.FeedProfile); len(got) != 0 {
		t.Errorf("Casey reads Jordan's profile: %v", got)
	}
	if got := feedActions(p, accounts.FeedBudget); !slices.Equal(got, []string{accounts.ActionBudgetAmount}) {
		t.Errorf("Casey's panels = %v", got)
	}
	for _, e := range p.Entries {
		if e.Source == accounts.FeedAccount && e.AccountID != joint {
			t.Errorf("Casey reads account %d: %+v", e.AccountID, e)
		}
	}
	if len(feedActions(p, accounts.FeedAccount)) == 0 {
		t.Error("Casey reads nothing of the shared account")
	}
	if p := f.feed(f.riley); len(p.Entries) != 0 {
		t.Errorf("Riley reads %+v", p.Entries)
	}
	f.exec(`update accounts set hidden = true where id = $1`, joint)
	if got := feedActions(f.feed(f.casey), accounts.FeedAccount); len(got) != 0 {
		t.Errorf("Casey reads a hidden account: %v", got)
	}
}

// TestFeedPages: pages of one meet end to end, also between changes of one
// instant.
func TestFeedPages(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.bill(f.jordan, "2026-11-10", 10000)
	f.check(f.svc.SetFinanceDays(f.ctx, f.jordan, []int{1}))
	f.check(f.svc.SetFinanceDays(f.ctx, f.jordan, []int{2}))
	f.exec(`update person_history set at = '2026-11-12T00:00:00Z'`)
	f.exec(`update history set at = '2026-11-12T00:00:00Z'`)
	all := f.feed(f.jordan)
	type key struct {
		s  accounts.FeedSource
		id int64
	}
	var got []key
	var after *accounts.FeedCursor
	for range len(all.Entries) + 1 {
		p, err := f.svc.Feed(f.ctx, f.jordan, after, 1, true)
		f.check(err)
		for _, e := range p.Entries {
			got = append(got, key{e.Source, e.ID})
		}
		if after = p.Next; after == nil {
			break
		}
	}
	var want []key
	for _, e := range all.Entries {
		want = append(want, key{e.Source, e.ID})
	}
	if len(want) < 3 || !slices.Equal(got, want) {
		t.Fatalf("pages = %v, want %v", got, want)
	}
	if _, err := f.svc.Feed(f.ctx, f.jordan, nil, 0, true); validationField(err) != "limit" {
		t.Fatalf("limit 0 = %v", err)
	}
	p, err := f.svc.Feed(f.ctx, f.jordan, nil, 100, false)
	f.check(err)
	if slices.Contains(feedActions(p, accounts.FeedProfile), accounts.ActionAIAccessSet) {
		t.Fatal("AI access shows unasked")
	}
}
