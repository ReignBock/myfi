package splits_test

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/origin"
	"github.com/ReignBock/myfi/internal/splits"
)

// last returns the newest history entry of the group, failing unless it has
// the kind and the actor.
func (f *fixture) last(group int64, who money.PersonID, kind string) splits.HistoryEntry {
	f.t.Helper()
	page, err := f.svc.ListHistory(f.ctx, who, group, 0, 10)
	if err != nil {
		f.t.Fatal(err)
	}
	if len(page.Entries) == 0 {
		f.t.Fatalf("no history, want %s", kind)
	}
	e := page.Entries[0]
	if e.Kind != kind {
		f.t.Fatalf("newest kind = %s, want %s", e.Kind, kind)
	}
	if e.Actor == nil || e.Actor.ID != who {
		f.t.Fatalf("%s actor = %+v, want %d", kind, e.Actor, who)
	}
	return e
}

func (f *fixture) count(group int64) int64 {
	return f.scalar(`select count(*) from history where group_id = $1`, group)
}

// field reads one top-level key of a stored record.
func field(t *testing.T, raw json.RawMessage, key string) any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("record %s: %v", raw, err)
	}
	return m[key]
}

func TestCreateGroupRecordsHistory(t *testing.T) {
	f := newFixture(t)
	jordan := f.person("Jordan")
	g := f.house(jordan)
	e := f.last(g.ID, jordan, "group.created")
	if e.Before != nil || field(t, e.After, "name") != "House" {
		t.Fatalf("before %s after %s", e.Before, e.After)
	}
}

func TestRenameGroupRecordsHistory(t *testing.T) {
	f := newFixture(t)
	jordan := f.person("Jordan")
	g := f.house(jordan)
	if _, err := f.svc.RenameGroup(origin.WithAI(f.ctx), jordan, g.ID, "Home"); err != nil {
		t.Fatal(err)
	}
	e := f.last(g.ID, jordan, "group.renamed")
	if field(t, e.Before, "name") != "House" || field(t, e.After, "name") != "Home" || !e.ViaAI {
		t.Fatalf("before %s after %s viaAI %v", e.Before, e.After, e.ViaAI)
	}
	n := f.count(g.ID)
	if _, err := f.svc.RenameGroup(f.ctx, jordan, g.ID, "Home"); err != nil {
		t.Fatal(err)
	}
	if f.count(g.ID) != n {
		t.Fatal("renaming to the same name wrote a record")
	}
}

func TestMemberChangesRecordHistory(t *testing.T) {
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	g := f.house(jordan)
	if _, err := f.svc.AddMember(f.ctx, jordan, g.ID, casey); err != nil {
		t.Fatal(err)
	}
	e := f.last(g.ID, jordan, "member.added")
	if e.Before != nil || field(t, e.After, "personId") != float64(casey) || field(t, e.After, "name") != "Casey" {
		t.Fatalf("added: before %s after %s", e.Before, e.After)
	}
	n := f.count(g.ID)
	if _, err := f.svc.AddMember(f.ctx, jordan, g.ID, casey); err != nil {
		t.Fatal(err)
	}
	if f.count(g.ID) != n {
		t.Fatal("adding a current member wrote a record")
	}
	if _, err := f.svc.RemoveMember(f.ctx, jordan, g.ID, casey); err != nil {
		t.Fatal(err)
	}
	e = f.last(g.ID, jordan, "member.removed")
	if e.After != nil || field(t, e.Before, "personId") != float64(casey) || field(t, e.Before, "name") != "Casey" {
		t.Fatalf("removed: before %s after %s", e.Before, e.After)
	}
}

func TestBillTypeChangesRecordHistory(t *testing.T) {
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	g := f.house(jordan, casey)
	p := []money.Portion{{Person: jordan, BP: 5000}, {Person: casey, BP: 5000}}
	bt, err := f.svc.CreateBillType(f.ctx, jordan, g.ID, "Electric", p)
	if err != nil {
		t.Fatal(err)
	}
	e := f.last(g.ID, jordan, "billtype.created")
	if e.Before != nil || field(t, e.After, "name") != "Electric" || len(field(t, e.After, "portions").([]any)) != 2 {
		t.Fatalf("created: before %s after %s", e.Before, e.After)
	}
	p = []money.Portion{{Person: jordan, BP: 6000}, {Person: casey, BP: 4000}}
	if _, err := f.svc.UpdateBillType(f.ctx, jordan, g.ID, bt.ID, "Power", p); err != nil {
		t.Fatal(err)
	}
	e = f.last(g.ID, jordan, "billtype.updated")
	if field(t, e.Before, "name") != "Electric" || field(t, e.After, "name") != "Power" {
		t.Fatalf("updated: before %s after %s", e.Before, e.After)
	}
	if err := f.svc.ArchiveBillType(f.ctx, jordan, g.ID, bt.ID); err != nil {
		t.Fatal(err)
	}
	e = f.last(g.ID, jordan, "billtype.archived")
	if field(t, e.Before, "archived") != false || field(t, e.After, "archived") != true {
		t.Fatalf("archived: before %s after %s", e.Before, e.After)
	}
	n := f.count(g.ID)
	if err := f.svc.ArchiveBillType(f.ctx, jordan, g.ID, bt.ID); err != nil {
		t.Fatal(err)
	}
	if f.count(g.ID) != n {
		t.Fatal("archiving an archived type wrote a record")
	}
}

func TestRecurringChangesRecordHistory(t *testing.T) {
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	g := f.house(jordan, casey)
	bt := f.billType(g.ID, "Rent", map[money.PersonID]int{jordan: 5000, casey: 5000})
	in := splits.RecurringInput{BillTypeID: bt, Payee: "Landlord", Payer: jordan, Expected: 100000, DayOfMonth: 1,
		StartMonth: months.Month{Year: 2026, Month: time.December}}
	r, err := f.svc.CreateRecurring(f.ctx, jordan, g.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	e := f.last(g.ID, jordan, "recurring.created")
	if e.Before != nil || field(t, e.After, "payee") != "Landlord" || field(t, e.After, "payerId") != float64(jordan) {
		t.Fatalf("created: before %s after %s", e.Before, e.After)
	}
	in.Expected = 110000
	if _, err := f.svc.UpdateRecurring(f.ctx, jordan, g.ID, r.ID, in); err != nil {
		t.Fatal(err)
	}
	e = f.last(g.ID, jordan, "recurring.updated")
	if field(t, e.Before, "expectedCents") != float64(100000) || field(t, e.After, "expectedCents") != float64(110000) {
		t.Fatalf("updated: before %s after %s", e.Before, e.After)
	}
	if err := f.svc.StopRecurring(f.ctx, jordan, g.ID, r.ID); err != nil {
		t.Fatal(err)
	}
	e = f.last(g.ID, jordan, "recurring.stopped")
	if field(t, e.Before, "stopped") != false || field(t, e.After, "stopped") != true {
		t.Fatalf("stopped: before %s after %s", e.Before, e.After)
	}
	n := f.count(g.ID)
	if err := f.svc.StopRecurring(f.ctx, jordan, g.ID, r.ID); err != nil {
		t.Fatal(err)
	}
	if f.count(g.ID) != n {
		t.Fatal("stopping a stopped bill wrote a record")
	}
}

func TestGroupHistoryOrder(t *testing.T) {
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	g := f.house(jordan, casey)
	page, err := f.svc.ListHistory(f.ctx, jordan, g.ID, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	kinds := []string{}
	for i := len(page.Entries) - 1; i >= 0; i-- {
		kinds = append(kinds, page.Entries[i].Kind)
	}
	if want := []string{"group.created", "member.added"}; !reflect.DeepEqual(kinds, want) {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}
}
