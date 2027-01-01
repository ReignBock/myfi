package splits_test

import (
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

func (b billGroup) listHistory(t *testing.T, before int64, limit int) []splits.HistoryEntry {
	t.Helper()
	return b.historyPage(t, before, limit).Entries
}

func (b billGroup) historyPage(t *testing.T, before int64, limit int) splits.HistoryPage {
	t.Helper()
	got, err := b.f.svc.ListHistory(b.f.ctx, b.jordan, b.group.ID, before, limit)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// billEntries keeps the bill and month entries, dropping the group, member, and bill type
// records that setting up a group writes.
func billEntries(all []splits.HistoryEntry) []splits.HistoryEntry {
	var out []splits.HistoryEntry
	for _, e := range all {
		if strings.HasPrefix(e.Kind, "bill.") || strings.HasPrefix(e.Kind, "month.") {
			out = append(out, e)
		}
	}
	return out
}

func TestHistoryNewestFirstAndPaged(t *testing.T) {
	t.Parallel()
	b := newBillGroup(t)
	for _, d := range []string{"2026-11-01", "2026-11-02", "2026-11-03", "2026-11-04", "2026-11-05"} {
		b.create(t, b.input(t, d))
	}
	all := b.listHistory(t, 0, 50)
	if got := billEntries(all); len(got) != 5 || len(all) <= 5 {
		t.Fatalf("got %d bill entries of %d, want 5 of more", len(got), len(all))
	}
	for i := 1; i < len(all); i++ {
		if all[i-1].ID <= all[i].ID {
			t.Fatalf("not newest first: %d then %d", all[i-1].ID, all[i].ID)
		}
	}
	first := all[0]
	if first.Kind != splits.KindBillCreated || first.Actor == nil || first.Actor.ID != b.jordan || first.Actor.Name != "Jordan" ||
		first.EntryID == nil || first.Month == nil || first.Month.String() != "2026-11" || first.Before != nil || first.After == nil || first.At.IsZero() {
		t.Fatalf("first entry = %+v", first)
	}
	var got []splits.HistoryEntry
	for before := int64(0); ; {
		page := b.listHistory(t, before, 2)
		if len(page) == 0 {
			break
		}
		if len(page) > 2 {
			t.Fatalf("page of %d entries, limit 2", len(page))
		}
		got = append(got, page...)
		before = page[len(page)-1].ID
	}
	if len(got) != len(all) {
		t.Fatalf("paged %d entries, want %d", len(got), len(all))
	}
	for i := range all {
		if got[i].ID != all[i].ID {
			t.Fatalf("paged entry %d = %d, want %d", i, got[i].ID, all[i].ID)
		}
	}
}

func TestHistoryHidesOtherGroups(t *testing.T) {
	t.Parallel()
	b := newBillGroup(t)
	b.create(t, b.input(t, "2026-11-01"))
	riley := b.f.person("Riley")
	other := b.f.house(riley)
	if _, err := b.f.svc.ListHistory(b.f.ctx, riley, b.group.ID, 0, 50); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("non-member: err = %v, want ErrNotFound", err)
	}
	got, err := b.f.svc.ListHistory(b.f.ctx, riley, other.ID, 0, 50)
	if err != nil || len(got.Entries) != 1 || got.Entries[0].Kind != splits.KindGroupCreated {
		t.Fatalf("other group: %v, %v", got, err)
	}
	// A non-member gets 404 even with an invalid limit.
	if _, err := b.f.svc.ListHistory(b.f.ctx, riley, b.group.ID, 0, 0); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("non-member bad limit: err = %v", err)
	}
}

func TestSystemEntriesHaveNoActor(t *testing.T) {
	t.Parallel()
	r := newMovedGroup(t, "2026-11-15")
	r.insertRepeating("2026-11", 5)
	if n := r.generate(t); n == 0 {
		t.Fatal("no bills generated")
	}
	got := billEntries(r.listHistory(t, 0, 50))
	if len(got) != 1 || got[0].Kind != splits.KindBillCreated || got[0].Actor != nil || got[0].EntryID == nil {
		t.Fatalf("entries = %+v", got)
	}
}

func TestHistoryLimitAndBeforeBounds(t *testing.T) {
	t.Parallel()
	b := newBillGroup(t)
	for _, limit := range []int{0, -1, 101} {
		_, err := b.f.svc.ListHistory(b.f.ctx, b.jordan, b.group.ID, 0, limit)
		wantValidation(t, err, "limit")
	}
	_, err := b.f.svc.ListHistory(b.f.ctx, b.jordan, b.group.ID, -1, 10)
	wantValidation(t, err, "before")
	for _, limit := range []int{1, 100} {
		if _, err := b.f.svc.ListHistory(b.f.ctx, b.jordan, b.group.ID, 0, limit); err != nil {
			t.Fatalf("limit %d: %v", limit, err)
		}
	}
}

func TestHistoryKeepsActorWhoLeft(t *testing.T) {
	t.Parallel()
	b := newBillGroup(t)
	riley := b.f.person("Riley")
	if _, err := b.f.svc.AddMember(b.f.ctx, b.jordan, b.group.ID, riley); err != nil {
		t.Fatal(err)
	}
	// Riley adds a bill that gives Riley no share and no payment.
	if _, err := b.f.enter(riley, b.group.ID, b.input(t, "2026-11-02")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.f.svc.RemoveMember(b.f.ctx, b.jordan, b.group.ID, riley); err != nil {
		t.Fatal(err)
	}
	got := billEntries(b.listHistory(t, 0, 50))
	if len(got) != 1 || got[0].Actor == nil || got[0].Actor.ID != riley || got[0].Actor.Name != "Riley" {
		t.Fatalf("entries = %+v", got)
	}
}

func TestHistoryShowsSettleAndReopen(t *testing.T) {
	t.Parallel()
	b := newBillGroup(t)
	b.create(t, b.input(t, "2026-11-03"))
	b.settle(t, b.jordan, nov)
	if _, err := b.f.svc.ReopenMonth(b.f.ctx, b.casey, b.group.ID, nov); err != nil {
		t.Fatal(err)
	}
	got := billEntries(b.listHistory(t, 0, 50))
	if len(got) != 3 {
		t.Fatalf("got %d entries, want 3", len(got))
	}
	reopened, settled := got[0], got[1]
	if reopened.Kind != splits.KindMonthReopened || reopened.Month == nil || *reopened.Month != nov ||
		reopened.Actor == nil || reopened.Actor.ID != b.casey || reopened.Before == nil || reopened.After != nil || reopened.EntryID != nil {
		t.Fatalf("reopened = %+v", reopened)
	}
	if settled.Kind != splits.KindMonthSettled || settled.Month == nil || *settled.Month != nov ||
		settled.Before != nil || settled.After == nil {
		t.Fatalf("settled = %+v", settled)
	}
	if s := readSettlement(t, settled.After); s.SettledBy != int64(b.jordan) {
		t.Fatalf("settlement = %+v", s)
	}
}

func TestHistoryNamesPeopleInRecords(t *testing.T) {
	t.Parallel()
	b, riley, bill := rileyLeaves(t)
	all := b.historyPage(t, 0, 50)
	want := map[money.PersonID]string{b.jordan: "Jordan", b.casey: "Casey", riley: "Riley"}
	if got := names(all.People); len(all.People) != 3 || !maps.Equal(got, want) {
		t.Fatalf("people = %+v, want %v", all.People, want)
	}
	// The oldest entry is the bill Jordan entered. Riley is named only
	// inside its record, as the payer and in the portions.
	var created splits.HistoryEntry
	for _, e := range billEntries(all.Entries) {
		created = e
	}
	if created.Kind != splits.KindBillCreated || created.EntryID == nil || *created.EntryID != bill.ID {
		t.Fatalf("oldest entry = %+v", created)
	}
	one := b.historyPage(t, created.ID+1, 1)
	if len(one.Entries) != 1 || one.Entries[0].ID != created.ID || one.Entries[0].Actor.ID != b.jordan {
		t.Fatalf("page = %+v", one)
	}
	if got := names(one.People); !maps.Equal(got, want) {
		t.Fatalf("bill page people = %+v, want %v", one.People, want)
	}
	// The settlement names Riley as its settler and in its transfers.
	var settledID int64
	for _, e := range all.Entries {
		if e.Kind == splits.KindMonthSettled {
			settledID = e.ID
		}
	}
	settled := b.historyPage(t, settledID+1, 1)
	if len(settled.Entries) != 1 || settled.Entries[0].Kind != splits.KindMonthSettled {
		t.Fatalf("newest = %+v", settled.Entries)
	}
	if got := names(settled.People); len(got) != 2 || got[riley] != "Riley" || got[b.jordan] != "Jordan" {
		t.Fatalf("settlement page people = %+v", settled.People)
	}
}
