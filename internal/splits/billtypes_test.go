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
	_, err = f.svc.UpdateBillType(f.ctx, jordan, bt.ID, "Electric", []money.Portion{{Person: jordan, BP: 9000}, {Person: casey, BP: 0}})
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
	got, err := f.svc.UpdateBillType(f.ctx, casey, bt.ID, "Power", []money.Portion{{Person: jordan, BP: 2000}, {Person: casey, BP: 8000}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Power" || got.UseCount != 1 || got.Portions[0].BP != 2000 || got.Portions[1].BP != 8000 {
		t.Fatalf("updated = %+v", got)
	}
	if bp := f.scalar(`select bp from bill_portions where bill_id = $1 and person_id = $2`, bill, int64(jordan)); bp != 5000 {
		t.Fatalf("bill portion = %d, want 5000", bp)
	}
	if bp := f.scalar(`select bp from bill_portions where bill_id = $1 and person_id = $2`, bill, int64(casey)); bp != 5000 {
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
	f.exec(`update bills set deleted_at = now() where id = $1`, deleted)
	f.bill(g.ID, power.ID, jordan, "2026-11-01", map[money.PersonID]int{jordan: 5000, casey: 5000})

	if err := f.svc.ArchiveBillType(f.ctx, casey, old.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.ArchiveBillType(f.ctx, casey, old.ID); err != nil {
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
	// Water has 2 uses, Power 1, Rent 0 (its bill is deleted), then archived Cable.
	if want := []string{"Water", "Power", "Rent", "Cable"}; !slices.Equal(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	if !list[3].Archived || list[3].UseCount != 3 || list[0].Archived || list[2].UseCount != 0 {
		t.Fatalf("list = %+v", list)
	}
	_, err = f.svc.UpdateBillType(f.ctx, jordan, old.ID, "Cable TV", halves(jordan, casey))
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
	b, err := f.svc.CreateBillType(f.ctx, jordan, g.ID, "Water", halves(jordan, casey))
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.UpdateBillType(f.ctx, jordan, b.ID, "Electric", halves(jordan, casey))
	wantConflict(t, err, "already exists")
	// Renaming to its own name is fine.
	if _, err = f.svc.UpdateBillType(f.ctx, jordan, b.ID, "Water", halves(jordan, casey)); err != nil {
		t.Fatal(err)
	}
	// An archived type still holds its name.
	if err := f.svc.ArchiveBillType(f.ctx, jordan, a.ID); err != nil {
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
	if _, err := f.svc.UpdateBillType(f.ctx, riley, bt.ID, "X", halves(jordan, casey)); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("update: %v", err)
	}
	if err := f.svc.ArchiveBillType(f.ctx, riley, bt.ID); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("archive: %v", err)
	}
	if err := f.svc.ArchiveBillType(f.ctx, jordan, bt.ID+99); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("archive missing: %v", err)
	}
}
