package splits_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

func halves(a, b money.PersonID) []money.Portion {
	return []money.Portion{{Person: a, BP: 5000}, {Person: b, BP: 5000}}
}

func TestBillTypePortionsMustTotal10000(t *testing.T) {
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	g := f.house(jordan, casey)
	for _, p := range map[string][]money.Portion{
		"9999":  {{Person: jordan, BP: 5000}, {Person: casey, BP: 4999}},
		"10001": {{Person: jordan, BP: 5000}, {Person: casey, BP: 5001}},
		"empty": nil,
	} {
		_, err := f.svc.CreateBillType(f.ctx, jordan, g.ID, "Electric", p)
		wantValidation(t, err, "portions")
	}
	bt, err := f.svc.CreateBillType(f.ctx, jordan, g.ID, "Electric", halves(jordan, casey))
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.UpdateBillType(f.ctx, jordan, g.ID, bt.ID, "Electric", []money.Portion{{Person: jordan, BP: 9000}, {Person: casey, BP: 0}})
	wantValidation(t, err, "portions")
}

func TestBillTypePortionsMustMatchMembers(t *testing.T) {
	f := newFixture(t)
	jordan, casey, riley := f.person("Jordan"), f.person("Casey"), f.person("Riley")
	g := f.house(jordan, casey)
	for name, p := range map[string][]money.Portion{
		"missing member": {{Person: jordan, BP: 10000}},
		"non-member":     {{Person: jordan, BP: 5000}, {Person: riley, BP: 5000}},
		"extra person":   {{Person: jordan, BP: 5000}, {Person: casey, BP: 2500}, {Person: riley, BP: 2500}},
	} {
		_, err := f.svc.CreateBillType(f.ctx, jordan, g.ID, "Electric", p)
		if err == nil {
			t.Fatalf("%s: no error", name)
		}
		wantValidation(t, err, "portions")
	}
	// Nothing was created.
	if n := f.scalar(`select count(*) from bill_types where group_id = $1`, g.ID); n != 0 {
		t.Fatalf("%d bill types after rejected creates", n)
	}
	bt, err := f.svc.CreateBillType(f.ctx, jordan, g.ID, "  Electric ", []money.Portion{{Person: casey, BP: 2500}, {Person: jordan, BP: 7500}})
	if err != nil {
		t.Fatal(err)
	}
	want := []money.Portion{{Person: jordan, BP: 7500}, {Person: casey, BP: 2500}}
	if bt.Name != "Electric" || bt.GroupID != g.ID || bt.Archived || bt.UseCount != 0 || !slices.Equal(bt.Portions, want) {
		t.Fatalf("bill type = %+v", bt)
	}
}

func TestBillTypeNameLength(t *testing.T) {
	f := newFixture(t)
	jordan := f.person("Jordan")
	g := f.house(jordan)
	one := []money.Portion{{Person: jordan, BP: 10000}}
	for _, name := range []string{"", "   ", strings.Repeat("a", 61)} {
		_, err := f.svc.CreateBillType(f.ctx, jordan, g.ID, name, one)
		wantValidation(t, err, "name")
	}
}

func TestUpdateDoesNotChangeExistingBills(t *testing.T) {
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	g := f.house(jordan, casey)
	bt, err := f.svc.CreateBillType(f.ctx, jordan, g.ID, "Electric", halves(jordan, casey))
	if err != nil {
		t.Fatal(err)
	}
	bill := f.bill(g.ID, bt.ID, jordan, "2026-11-01", map[money.PersonID]int{jordan: 5000, casey: 5000})
	got, err := f.svc.UpdateBillType(f.ctx, casey, g.ID, bt.ID, "Power", []money.Portion{{Person: jordan, BP: 2000}, {Person: casey, BP: 8000}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Power" || got.UseCount != 1 || got.Portions[0].BP != 2000 || got.Portions[1].BP != 8000 {
		t.Fatalf("updated = %+v", got)
	}
	if bp := f.scalar(`select bp from split_entry_portions where entry_id = $1 and person_id = $2`, bill, int64(jordan)); bp != 5000 {
		t.Fatalf("bill portion = %d, want 5000", bp)
	}
	if bp := f.scalar(`select bp from split_entry_portions where entry_id = $1 and person_id = $2`, bill, int64(casey)); bp != 5000 {
		t.Fatalf("bill portion = %d, want 5000", bp)
	}
}

func TestArchivedHiddenFromActiveOrder(t *testing.T) {
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	g := f.house(jordan, casey)
	mk := func(name string) splits.BillType {
		bt, err := f.svc.CreateBillType(f.ctx, jordan, g.ID, name, halves(jordan, casey))
		if err != nil {
			t.Fatal(err)
		}
		return bt
	}
	water, power, rent, old := mk("Water"), mk("Power"), mk("Rent"), mk("Cable")
	f.bill(g.ID, water.ID, jordan, "2026-11-01", map[money.PersonID]int{jordan: 5000, casey: 5000})
	f.bill(g.ID, water.ID, jordan, "2026-11-01", map[money.PersonID]int{jordan: 5000, casey: 5000})
	f.bill(g.ID, old.ID, jordan, "2026-11-01", map[money.PersonID]int{jordan: 5000, casey: 5000})
	f.bill(g.ID, old.ID, jordan, "2026-11-01", map[money.PersonID]int{jordan: 5000, casey: 5000})
	f.bill(g.ID, old.ID, jordan, "2026-11-01", map[money.PersonID]int{jordan: 5000, casey: 5000})
	deleted := f.bill(g.ID, rent.ID, jordan, "2026-11-01", map[money.PersonID]int{jordan: 5000, casey: 5000})
	f.exec(`update split_entries set deleted_at = now() where id = $1`, deleted)
	f.bill(g.ID, power.ID, jordan, "2026-11-01", map[money.PersonID]int{jordan: 5000, casey: 5000})
	// Bills a recurring bill made do not count: Rent would lead with them.
	rentPlan := f.scalar(`insert into recurring_bills (group_id, bill_type_id, payee, payer_id, expected_cents, day_of_month, start_month)
		values ($1, $2, 'Landlord', $3, 90000, 1, '2026-09-01') returning id`, g.ID, rent.ID, int64(jordan))
	for _, period := range []string{"2026-09-01", "2026-10-01", "2026-11-01"} {
		f.exec(`insert into split_entries (group_id, bill_type_id, payee, payer_id, bill_date, month, expected_cents, recurring_bill_id, period)
			values ($1, $2, 'Landlord', $3, $4::date, $4::date, 90000, $5, $4::date)`, g.ID, rent.ID, int64(jordan), period, rentPlan)
	}

	if err := f.svc.ArchiveBillType(f.ctx, casey, g.ID, old.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.ArchiveBillType(f.ctx, casey, g.ID, old.ID); err != nil {
		t.Fatalf("archiving twice: %v", err)
	}
	list, err := f.svc.ListBillTypes(f.ctx, jordan, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, bt := range list {
		got = append(got, bt.Name)
	}
	// Water has 2 uses, Power 1, Rent 0 (its own bill is deleted and its
	// recurring bills do not count), then archived Cable.
	if want := []string{"Water", "Power", "Rent", "Cable"}; !slices.Equal(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	if !list[3].Archived || list[3].UseCount != 3 || list[0].Archived || list[2].UseCount != 0 {
		t.Fatalf("list = %+v", list)
	}
	_, err = f.svc.UpdateBillType(f.ctx, jordan, g.ID, old.ID, "Cable TV", halves(jordan, casey))
	wantConflict(t, err, "archived")
}

func TestDuplicateNameIs409(t *testing.T) {
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	g := f.house(jordan, casey)
	other := f.house(jordan)
	a, err := f.svc.CreateBillType(f.ctx, jordan, g.ID, "Electric", halves(jordan, casey))
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.CreateBillType(f.ctx, jordan, g.ID, " Electric", halves(jordan, casey))
	wantConflict(t, err, "already exists")
	// Names that differ only in case are the same name.
	for _, name := range []string{"electric", "ELECTRIC"} {
		_, err = f.svc.CreateBillType(f.ctx, jordan, g.ID, name, halves(jordan, casey))
		wantConflict(t, err, "already exists")
	}
	b, err := f.svc.CreateBillType(f.ctx, jordan, g.ID, "Water", halves(jordan, casey))
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.UpdateBillType(f.ctx, jordan, g.ID, b.ID, "eLECTRIC", halves(jordan, casey))
	wantConflict(t, err, "already exists")
	// Renaming to its own name, in any case, is fine.
	if _, err = f.svc.UpdateBillType(f.ctx, jordan, g.ID, b.ID, "WATER", halves(jordan, casey)); err != nil {
		t.Fatal(err)
	}
	// An archived type still holds its name.
	if err := f.svc.ArchiveBillType(f.ctx, jordan, g.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.CreateBillType(f.ctx, jordan, g.ID, "Electric", halves(jordan, casey))
	wantConflict(t, err, "already exists")
	// Another group may reuse it.
	if _, err = f.svc.CreateBillType(f.ctx, jordan, other.ID, "Electric", []money.Portion{{Person: jordan, BP: 10000}}); err != nil {
		t.Fatal(err)
	}
}

func TestBillTypesNeedMembership(t *testing.T) {
	f := newFixture(t)
	jordan, casey, riley := f.person("Jordan"), f.person("Casey"), f.person("Riley")
	g := f.house(jordan, casey)
	bt, err := f.svc.CreateBillType(f.ctx, jordan, g.ID, "Electric", halves(jordan, casey))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.ListBillTypes(f.ctx, riley, g.ID); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("list: %v", err)
	}
	if _, err := f.svc.CreateBillType(f.ctx, riley, g.ID, "X", halves(jordan, casey)); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("create: %v", err)
	}
	if _, err := f.svc.UpdateBillType(f.ctx, riley, g.ID, bt.ID, "X", halves(jordan, casey)); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("update: %v", err)
	}
	if err := f.svc.ArchiveBillType(f.ctx, riley, g.ID, bt.ID); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("archive: %v", err)
	}
	if err := f.svc.ArchiveBillType(f.ctx, jordan, g.ID, bt.ID+99); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("archive missing: %v", err)
	}
}

func TestBillTypeOfAnotherGroupIsNotFound(t *testing.T) {
	f := newFixture(t)
	jordan, casey, riley := f.person("Jordan"), f.person("Casey"), f.person("Riley")
	house := f.house(jordan, casey)
	cabin, err := f.svc.CreateGroup(f.ctx, riley, "Cabin")
	if err != nil {
		t.Fatal(err)
	}
	bt, err := f.svc.CreateBillType(f.ctx, jordan, house.ID, "Electric", halves(jordan, casey))
	if err != nil {
		t.Fatal(err)
	}
	solo := []money.Portion{{Person: riley, BP: 10000}}
	// Riley is in Cabin only. Own group ID with a foreign type, and the foreign group ID.
	for _, gid := range []int64{cabin.ID, house.ID} {
		if _, err := f.svc.UpdateBillType(f.ctx, riley, gid, bt.ID, "Mine", solo); !errors.Is(err, splits.ErrNotFound) {
			t.Fatalf("update in group %d: %v", gid, err)
		}
		if err := f.svc.ArchiveBillType(f.ctx, riley, gid, bt.ID); !errors.Is(err, splits.ErrNotFound) {
			t.Fatalf("archive in group %d: %v", gid, err)
		}
	}
	// A member of the type's group naming the wrong group is refused too.
	if _, err := f.svc.UpdateBillType(f.ctx, jordan, house.ID+100, bt.ID, "X", halves(jordan, casey)); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("wrong group: %v", err)
	}
	list, err := f.svc.ListBillTypes(f.ctx, jordan, house.ID)
	if err != nil || len(list) != 1 || list[0].Name != "Electric" || list[0].Archived {
		t.Fatalf("type changed: %+v, %v", list, err)
	}
}

func TestBillTypeOrderTieBreaksByName(t *testing.T) {
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	g := f.house(jordan, casey)
	for _, name := range []string{"Zeta", "Alpha", "Mid"} {
		if _, err := f.svc.CreateBillType(f.ctx, jordan, g.ID, name, halves(jordan, casey)); err != nil {
			t.Fatal(err)
		}
	}
	list, err := f.svc.ListBillTypes(f.ctx, jordan, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, bt := range list {
		got = append(got, bt.Name)
	}
	if want := []string{"Alpha", "Mid", "Zeta"}; !slices.Equal(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

func TestBillTypePortionsMustBeWellFormed(t *testing.T) {
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	g := f.house(jordan, casey)
	for name, p := range map[string][]money.Portion{
		"duplicate person": {{Person: jordan, BP: 5000}, {Person: jordan, BP: 5000}},
		"negative bp":      {{Person: jordan, BP: -5}, {Person: casey, BP: 10005}},
		"bp above 10000":   {{Person: jordan, BP: 20000}, {Person: casey, BP: -10000}},
	} {
		_, err := f.svc.CreateBillType(f.ctx, jordan, g.ID, "Electric", p)
		if err == nil {
			t.Fatalf("%s: no error", name)
		}
		wantValidation(t, err, "portions")
	}
}

func TestBillTypeCannotNameRemovedMember(t *testing.T) {
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	g := f.house(jordan, casey)
	if _, err := f.svc.RemoveMember(f.ctx, jordan, g.ID, casey); err != nil {
		t.Fatal(err)
	}
	_, err := f.svc.CreateBillType(f.ctx, jordan, g.ID, "Electric", halves(jordan, casey))
	wantValidation(t, err, "portions")
	if _, err := f.svc.CreateBillType(f.ctx, jordan, g.ID, "Electric", []money.Portion{{Person: jordan, BP: 10000}}); err != nil {
		t.Fatal(err)
	}
}

func TestRejectedUpdateChangesNothing(t *testing.T) {
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	g := f.house(jordan, casey)
	bt, err := f.svc.CreateBillType(f.ctx, jordan, g.ID, "Electric", halves(jordan, casey))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CreateBillType(f.ctx, jordan, g.ID, "Water", halves(jordan, casey)); err != nil {
		t.Fatal(err)
	}
	lopsided := []money.Portion{{Person: jordan, BP: 9000}, {Person: casey, BP: 1000}}
	_, err = f.svc.UpdateBillType(f.ctx, jordan, g.ID, bt.ID, "Water", lopsided)
	wantConflict(t, err, "already exists")
	_, err = f.svc.UpdateBillType(f.ctx, jordan, g.ID, bt.ID, "Power", []money.Portion{{Person: jordan, BP: 9000}, {Person: casey, BP: 999}})
	wantValidation(t, err, "portions")
	_, err = f.svc.UpdateBillType(f.ctx, jordan, g.ID, bt.ID, "", lopsided)
	wantValidation(t, err, "name")
	list, err := f.svc.ListBillTypes(f.ctx, jordan, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range list {
		if x.ID == bt.ID && (x.Name != "Electric" || !slices.Equal(x.Portions, halves(jordan, casey))) {
			t.Fatalf("changed: %+v", x)
		}
	}
}

func TestArchivedUpdateIs409BeforeValidation(t *testing.T) {
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	g := f.house(jordan, casey)
	bt, err := f.svc.CreateBillType(f.ctx, jordan, g.ID, "Electric", halves(jordan, casey))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.ArchiveBillType(f.ctx, jordan, g.ID, bt.ID); err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.UpdateBillType(f.ctx, jordan, g.ID, bt.ID, "", nil)
	wantConflict(t, err, "archived")
}
