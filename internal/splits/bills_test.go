package splits_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
)

func cents(c money.Cents) *money.Cents { return &c }

func day(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

var (
	oct = months.Month{Year: 2026, Month: time.October}
	nov = months.Month{Year: 2026, Month: time.November}
	dec = months.Month{Year: 2026, Month: time.December}
)

// billGroup is a group of Jordan and Casey with an Electric type at 60/40.
type billGroup struct {
	f             *fixture
	jordan, casey money.PersonID
	group         splits.Group
	electric      splits.BillType
}

func newBillGroup(t *testing.T) billGroup {
	t.Helper()
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	g := f.house(jordan, casey)
	bt, err := f.svc.CreateBillType(f.ctx, jordan, g.ID, "Electric",
		[]money.Portion{{Person: jordan, BP: 6000}, {Person: casey, BP: 4000}})
	if err != nil {
		t.Fatal(err)
	}
	return billGroup{f: f, jordan: jordan, casey: casey, group: g, electric: bt}
}

// input is a valid bill of the Electric type paid by Jordan on date.
func (b billGroup) input(t *testing.T, date string) splits.BillInput {
	t.Helper()
	return splits.BillInput{BillTypeID: b.electric.ID, Payee: "Utility Co", Payer: b.jordan,
		Date: day(t, date), Actual: cents(12000)}
}

func (b billGroup) create(t *testing.T, in splits.BillInput) splits.Bill {
	t.Helper()
	bill, err := b.f.svc.CreateBill(b.f.ctx, b.jordan, b.group.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	return bill
}

func (b billGroup) billType(t *testing.T, name string, p []money.Portion) splits.BillType {
	t.Helper()
	bt, err := b.f.svc.CreateBillType(b.f.ctx, b.jordan, b.group.ID, name, p)
	if err != nil {
		t.Fatal(err)
	}
	return bt
}

func TestCreateBillCopiesTypePortions(t *testing.T) {
	b := newBillGroup(t)
	f := b.f
	// A 0% row of someone who is not a member is skipped.
	riley := f.person("Riley")
	f.exec(`insert into bill_type_portions (bill_type_id, person_id, bp) values ($1, $2, 0)`, b.electric.ID, int64(riley))

	in := b.input(t, "2026-11-03")
	in.Payee = "  Utility Co "
	in.Comment = "Cold month"
	bill, err := f.svc.CreateBill(f.ctx, b.casey, b.group.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	want := []money.Portion{{Person: b.jordan, BP: 6000}, {Person: b.casey, BP: 4000}}
	if !slices.Equal(bill.Portions, want) {
		t.Fatalf("portions = %v, want %v", bill.Portions, want)
	}
	if bill.ID == 0 || bill.GroupID != b.group.ID || bill.BillTypeID != b.electric.ID || bill.BillTypeName != "Electric" ||
		bill.Payee != "Utility Co" || bill.Comment != "Cold month" || bill.Payer != b.jordan ||
		!bill.Date.Equal(day(t, "2026-11-03")) || bill.Month != nov || bill.Expected != nil ||
		bill.Actual == nil || *bill.Actual != 12000 || bill.RecurringBillID != nil || bill.Overdue || bill.Revision != 0 {
		t.Fatalf("bill = %+v", bill)
	}
	if n := f.scalar(`select count(*) from split_entry_portions where entry_id = $1`, bill.ID); n != 2 {
		t.Fatalf("%d bill portion rows", n)
	}
}

func TestCreateBillOverridePortions(t *testing.T) {
	b := newBillGroup(t)
	f := b.f
	riley := f.person("Riley")
	for name, p := range map[string][]money.Portion{
		"9999":       {{Person: b.jordan, BP: 5000}, {Person: b.casey, BP: 4999}},
		"missing":    {{Person: b.jordan, BP: 10000}},
		"non-member": {{Person: b.jordan, BP: 5000}, {Person: riley, BP: 5000}},
		"empty":      {},
	} {
		in := b.input(t, "2026-11-03")
		in.Portions = p
		_, err := f.svc.CreateBill(f.ctx, b.jordan, b.group.ID, in)
		if err == nil {
			t.Fatalf("%s: no error", name)
		}
		wantValidation(t, err, "portions")
	}
	if n := f.scalar(`select count(*) from split_entries`); n != 0 {
		t.Fatalf("%d bills after rejected creates", n)
	}
	in := b.input(t, "2026-11-03")
	in.Portions = []money.Portion{{Person: b.casey, BP: 10000}, {Person: b.jordan, BP: 0}}
	bill := b.create(t, in)
	want := []money.Portion{{Person: b.jordan, BP: 0}, {Person: b.casey, BP: 10000}}
	if !slices.Equal(bill.Portions, want) {
		t.Fatalf("portions = %v, want %v", bill.Portions, want)
	}
	// The type keeps its own percentages.
	if bp := f.scalar(`select bp from bill_type_portions where bill_type_id = $1 and person_id = $2`, b.electric.ID, int64(b.jordan)); bp != 6000 {
		t.Fatalf("type portion = %d", bp)
	}
}

func TestCreateBillInSettledMonthGoesToNextUnsettled(t *testing.T) {
	b := newBillGroup(t)
	b.f.settle(b.group.ID, "2026-10-01", b.jordan)
	bill := b.create(t, b.input(t, "2026-10-20"))
	if bill.Month != nov || !bill.Date.Equal(day(t, "2026-10-20")) {
		t.Fatalf("month %v date %v, want 2026-11 and 2026-10-20", bill.Month, bill.Date)
	}
	// An unsettled month keeps its own bills.
	if bill := b.create(t, b.input(t, "2026-09-30")); bill.Month != (months.Month{Year: 2026, Month: time.September}) {
		t.Fatalf("September bill in %v", bill.Month)
	}
}

func TestEditDateIntoSettledMonth(t *testing.T) {
	b := newBillGroup(t)
	f := b.f
	f.settle(b.group.ID, "2026-10-01", b.jordan)
	bill := b.create(t, b.input(t, "2026-11-05"))
	in := b.input(t, "2026-10-03")
	got, err := f.svc.UpdateBill(f.ctx, b.casey, b.group.ID, bill.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	if got.Month != nov || !got.Date.Equal(day(t, "2026-10-03")) {
		t.Fatalf("month %v date %v, want 2026-11 and 2026-10-03", got.Month, got.Date)
	}
	got, err = f.svc.UpdateBill(f.ctx, b.casey, b.group.ID, bill.ID, b.input(t, "2026-12-02"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Month != dec {
		t.Fatalf("month %v, want 2026-12", got.Month)
	}
}

func TestEditInSettledMonthIs409(t *testing.T) {
	b := newBillGroup(t)
	f := b.f
	bill := b.create(t, b.input(t, "2026-10-05"))
	f.settle(b.group.ID, "2026-10-01", b.jordan)
	_, err := f.svc.UpdateBill(f.ctx, b.jordan, b.group.ID, bill.ID, b.input(t, "2026-11-05"))
	wantConflict(t, err, "month is settled")
	// The settled month is checked before the input.
	bad := b.input(t, "2026-11-05")
	bad.Payee = ""
	_, err = f.svc.UpdateBill(f.ctx, b.jordan, b.group.ID, bill.ID, bad)
	wantConflict(t, err, "month is settled")
	wantConflict(t, f.svc.DeleteBill(f.ctx, b.jordan, b.group.ID, bill.ID), "month is settled")
	if n := f.scalar(`select revision from split_entries where id = $1 and deleted_at is null`, bill.ID); n != 0 {
		t.Fatalf("revision %d after refused writes", n)
	}
	if n := f.scalar(`select count(*) from history where kind in ('bill.updated', 'bill.deleted', 'month.settled', 'month.reopened')`); n != 0 {
		t.Fatalf("%d history rows after refused writes", n)
	}
}

func TestChangeTypeWithoutPortionsCopiesNewType(t *testing.T) {
	b := newBillGroup(t)
	f := b.f
	water := b.billType(t, "Water", []money.Portion{{Person: b.jordan, BP: 2500}, {Person: b.casey, BP: 7500}})
	in := b.input(t, "2026-11-05")
	in.Portions = []money.Portion{{Person: b.jordan, BP: 10000}, {Person: b.casey, BP: 0}}
	bill := b.create(t, in)

	in = b.input(t, "2026-11-05")
	in.BillTypeID = water.ID
	got, err := f.svc.UpdateBill(f.ctx, b.jordan, b.group.ID, bill.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	want := []money.Portion{{Person: b.jordan, BP: 2500}, {Person: b.casey, BP: 7500}}
	if got.BillTypeID != water.ID || got.BillTypeName != "Water" || !slices.Equal(got.Portions, want) {
		t.Fatalf("bill = %+v", got)
	}
	// Portions given with a type change win.
	in.BillTypeID = b.electric.ID
	in.Portions = []money.Portion{{Person: b.jordan, BP: 5000}, {Person: b.casey, BP: 5000}}
	if got, err = f.svc.UpdateBill(f.ctx, b.jordan, b.group.ID, bill.ID, in); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Portions, in.Portions) {
		t.Fatalf("portions = %v", got.Portions)
	}
}

func TestUnchangedTypeKeepsOverride(t *testing.T) {
	b := newBillGroup(t)
	f := b.f
	in := b.input(t, "2026-11-05")
	in.Portions = []money.Portion{{Person: b.jordan, BP: 0}, {Person: b.casey, BP: 10000}}
	bill := b.create(t, in)
	// A 0% row of someone no longer a member is dropped on the next edit.
	riley := f.person("Riley")
	f.exec(`insert into split_entry_portions (entry_id, person_id, bp) values ($1, $2, 0)`, bill.ID, int64(riley))

	in = b.input(t, "2026-11-06")
	in.Payee = "City Power"
	got, err := f.svc.UpdateBill(f.ctx, b.jordan, b.group.ID, bill.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	want := []money.Portion{{Person: b.jordan, BP: 0}, {Person: b.casey, BP: 10000}}
	if got.Payee != "City Power" || !slices.Equal(got.Portions, want) {
		t.Fatalf("bill = %+v", got)
	}
}

func TestEveryChangeRecorded(t *testing.T) {
	b := newBillGroup(t)
	f := b.f
	bill, err := f.svc.CreateBill(f.ctx, b.casey, b.group.ID, b.input(t, "2026-11-05"))
	if err != nil {
		t.Fatal(err)
	}
	in := b.input(t, "2026-11-07")
	in.Payee = "City Power"
	in.Actual = cents(13000)
	in.Portions = []money.Portion{{Person: b.jordan, BP: 5000}, {Person: b.casey, BP: 5000}}
	if _, err := f.svc.UpdateBill(f.ctx, b.jordan, b.group.ID, bill.ID, in); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.DeleteBill(f.ctx, b.casey, b.group.ID, bill.ID); err != nil {
		t.Fatal(err)
	}

	type row struct {
		group, actor, bill int64
		kind               string
		month              time.Time
		before, after      []byte
	}
	rows, err := f.db.Query(f.ctx, `select group_id, actor_id, entry_id, kind, month, before, after from history where entry_id is not null order by id`)
	if err != nil {
		t.Fatal(err)
	}
	var got []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.group, &r.actor, &r.bill, &r.kind, &r.month, &r.before, &r.after); err != nil {
			t.Fatal(err)
		}
		got = append(got, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("%d history rows, want 3", len(got))
	}
	wantKinds := []string{"bill.created", "bill.updated", "bill.deleted"}
	wantActors := []money.PersonID{b.casey, b.jordan, b.casey}
	for i, r := range got {
		if r.kind != wantKinds[i] || r.actor != int64(wantActors[i]) || r.group != b.group.ID || r.bill != bill.ID ||
			!r.month.Equal(nov.FirstDay()) {
			t.Fatalf("row %d = %+v", i, r)
		}
	}
	if got[0].before != nil || got[2].after != nil {
		t.Fatalf("create before %s, delete after %s, want null", got[0].before, got[2].after)
	}

	type snap struct {
		ID         int64  `json:"id"`
		BillTypeID int64  `json:"billTypeId"`
		Payee      string `json:"payee"`
		PayerID    int64  `json:"payerId"`
		Date       string `json:"date"`
		Month      string `json:"month"`
		Actual     *int64 `json:"actualCents"`
		Comment    string `json:"comment"`
		Portions   []struct {
			PersonID int64 `json:"personId"`
			BP       int   `json:"bp"`
		} `json:"portions"`
	}
	read := func(b []byte) snap {
		var s snap
		if err := json.Unmarshal(b, &s); err != nil {
			t.Fatalf("%s: %v", b, err)
		}
		return s
	}
	created, after, deleted := read(got[0].after), read(got[1].after), read(got[2].before)
	if created.ID != bill.ID || created.Payee != "Utility Co" || created.Date != "2026-11-05" || created.Month != "2026-11" ||
		created.Actual == nil || *created.Actual != 12000 || created.PayerID != int64(b.jordan) ||
		created.BillTypeID != b.electric.ID || len(created.Portions) != 2 || created.Portions[0].BP != 6000 {
		t.Fatalf("created = %s", got[0].after)
	}
	if string(got[1].before) != string(got[0].after) {
		t.Fatalf("update before %s, want %s", got[1].before, got[0].after)
	}
	if after.Payee != "City Power" || after.Date != "2026-11-07" || *after.Actual != 13000 || after.Portions[0].BP != 5000 {
		t.Fatalf("updated = %s", got[1].after)
	}
	if string(got[2].before) != string(got[1].after) || deleted.Payee != "City Power" {
		t.Fatalf("delete before %s, want %s", got[2].before, got[1].after)
	}
}

func TestRevisionIncrements(t *testing.T) {
	b := newBillGroup(t)
	f := b.f
	bill := b.create(t, b.input(t, "2026-11-05"))
	for want := int64(1); want <= 2; want++ {
		in := b.input(t, "2026-11-05")
		in.Comment = strings.Repeat("x", int(want))
		got, err := f.svc.UpdateBill(f.ctx, b.jordan, b.group.ID, bill.ID, in)
		if err != nil {
			t.Fatal(err)
		}
		if got.Revision != want {
			t.Fatalf("revision %d, want %d", got.Revision, want)
		}
	}
	if err := f.svc.DeleteBill(f.ctx, b.jordan, b.group.ID, bill.ID); err != nil {
		t.Fatal(err)
	}
	if n := f.scalar(`select revision from split_entries where id = $1 and deleted_at is not null`, bill.ID); n != 3 {
		t.Fatalf("revision after delete %d, want 3", n)
	}
	// A deleted bill is gone.
	if _, err := f.svc.UpdateBill(f.ctx, b.jordan, b.group.ID, bill.ID, b.input(t, "2026-11-05")); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("update deleted: %v", err)
	}
	if err := f.svc.DeleteBill(f.ctx, b.jordan, b.group.ID, bill.ID); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("delete deleted: %v", err)
	}
}

func TestBillInOtherGroupIs404(t *testing.T) {
	b := newBillGroup(t)
	f := b.f
	bill := b.create(t, b.input(t, "2026-11-05"))
	mine := f.house(b.jordan)
	riley := f.person("Riley")
	if _, err := f.svc.UpdateBill(f.ctx, b.jordan, mine.ID, bill.ID, b.input(t, "2026-11-05")); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("update in other group: %v", err)
	}
	if err := f.svc.DeleteBill(f.ctx, b.jordan, mine.ID, bill.ID); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("delete in other group: %v", err)
	}
	if _, err := f.svc.CreateBill(f.ctx, riley, b.group.ID, b.input(t, "2026-11-05")); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("create by non-member: %v", err)
	}
	if _, err := f.svc.UpdateBill(f.ctx, riley, b.group.ID, bill.ID, b.input(t, "2026-11-05")); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("update by non-member: %v", err)
	}
	if err := f.svc.DeleteBill(f.ctx, riley, b.group.ID, bill.ID); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("delete by non-member: %v", err)
	}
	if n := f.scalar(`select revision from split_entries where id = $1 and deleted_at is null`, bill.ID); n != 0 {
		t.Fatalf("revision %d", n)
	}
	// A bill type of another group is not valid.
	other := f.house(b.jordan)
	ot, err := f.svc.CreateBillType(f.ctx, b.jordan, other.ID, "Water", []money.Portion{{Person: b.jordan, BP: 10000}})
	if err != nil {
		t.Fatal(err)
	}
	in := b.input(t, "2026-11-05")
	in.BillTypeID = ot.ID
	_, err = f.svc.CreateBill(f.ctx, b.jordan, b.group.ID, in)
	wantValidation(t, err, "billTypeId")
}

func TestAmountBounds(t *testing.T) {
	b := newBillGroup(t)
	f := b.f
	for _, a := range []*money.Cents{cents(0), cents(-1), cents(money.MaxBillCents + 1), nil} {
		in := b.input(t, "2026-11-05")
		in.Actual = a
		_, err := f.svc.CreateBill(f.ctx, b.jordan, b.group.ID, in)
		wantValidation(t, err, "actualCents")
	}
	for _, a := range []money.Cents{1, money.MaxBillCents} {
		in := b.input(t, "2026-11-05")
		in.Actual = cents(a)
		if bill := b.create(t, in); *bill.Actual != a {
			t.Fatalf("actual %d, want %d", *bill.Actual, a)
		}
	}
	bill := b.create(t, b.input(t, "2026-11-05"))
	for _, a := range []*money.Cents{cents(0), cents(money.MaxBillCents + 1), nil} {
		in := b.input(t, "2026-11-05")
		in.Actual = a
		_, err := f.svc.UpdateBill(f.ctx, b.jordan, b.group.ID, bill.ID, in)
		wantValidation(t, err, "actualCents")
	}
}

func TestExpectedBillWithoutActual(t *testing.T) {
	b := newBillGroup(t)
	f := b.f
	id := f.scalar(`insert into split_entries (group_id, bill_type_id, payee, payer_id, bill_date, month, expected_cents)
		values ($1, $2, 'Utility Co', $3, '2026-11-01', '2026-11-01', 9000) returning id`, b.group.ID, b.electric.ID, int64(b.jordan))
	f.exec(`insert into split_entry_portions (entry_id, person_id, bp) values ($1, $2, 6000), ($1, $3, 4000)`, id, int64(b.jordan), int64(b.casey))
	in := b.input(t, "2026-11-01")
	in.Actual = nil
	in.Comment = "Not billed yet"
	got, err := f.svc.UpdateBill(f.ctx, b.jordan, b.group.ID, id, in)
	if err != nil {
		t.Fatal(err)
	}
	if got.Actual != nil || got.Expected == nil || *got.Expected != 9000 || !got.Overdue || got.Comment != "Not billed yet" {
		t.Fatalf("bill = %+v", got)
	}
	in.Actual = cents(9500)
	if got, err = f.svc.UpdateBill(f.ctx, b.jordan, b.group.ID, id, in); err != nil {
		t.Fatal(err)
	}
	if *got.Actual != 9500 || *got.Expected != 9000 || got.Overdue {
		t.Fatalf("bill = %+v", got)
	}
}

func TestPayerMustBeMember(t *testing.T) {
	b := newBillGroup(t)
	f := b.f
	riley := f.person("Riley")
	in := b.input(t, "2026-11-05")
	in.Payer = riley
	_, err := f.svc.CreateBill(f.ctx, b.jordan, b.group.ID, in)
	wantValidation(t, err, "payerId")
	bill := b.create(t, b.input(t, "2026-11-05"))
	_, err = f.svc.UpdateBill(f.ctx, b.jordan, b.group.ID, bill.ID, in)
	wantValidation(t, err, "payerId")
	in.Payer = b.casey
	if got, err := f.svc.UpdateBill(f.ctx, b.jordan, b.group.ID, bill.ID, in); err != nil || got.Payer != b.casey {
		t.Fatalf("update payer: %+v %v", got, err)
	}
}

func TestArchivedTypeOnCreate(t *testing.T) {
	b := newBillGroup(t)
	f := b.f
	water := b.billType(t, "Water", []money.Portion{{Person: b.jordan, BP: 5000}, {Person: b.casey, BP: 5000}})
	bill := b.create(t, b.input(t, "2026-11-05"))
	if err := f.svc.ArchiveBillType(f.ctx, b.jordan, b.group.ID, water.ID); err != nil {
		t.Fatal(err)
	}
	in := b.input(t, "2026-11-05")
	in.BillTypeID = water.ID
	_, err := f.svc.CreateBill(f.ctx, b.jordan, b.group.ID, in)
	wantValidation(t, err, "billTypeId")
	_, err = f.svc.UpdateBill(f.ctx, b.jordan, b.group.ID, bill.ID, in)
	wantValidation(t, err, "billTypeId")

	// A bill keeps its type after the type is archived, and can still be edited.
	if err := f.svc.ArchiveBillType(f.ctx, b.jordan, b.group.ID, b.electric.ID); err != nil {
		t.Fatal(err)
	}
	in = b.input(t, "2026-11-05")
	in.Payee = "City Power"
	if got, err := f.svc.UpdateBill(f.ctx, b.jordan, b.group.ID, bill.ID, in); err != nil || got.Payee != "City Power" {
		t.Fatalf("edit bill of archived type: %+v %v", got, err)
	}
}

func TestBillTextLimits(t *testing.T) {
	b := newBillGroup(t)
	f := b.f
	for _, p := range []string{"", "   ", strings.Repeat("a", 81)} {
		in := b.input(t, "2026-11-05")
		in.Payee = p
		_, err := f.svc.CreateBill(f.ctx, b.jordan, b.group.ID, in)
		wantValidation(t, err, "payee")
	}
	in := b.input(t, "2026-11-05")
	in.Comment = strings.Repeat("é", 501)
	_, err := f.svc.CreateBill(f.ctx, b.jordan, b.group.ID, in)
	wantValidation(t, err, "comment")
	in.Payee = strings.Repeat("é", 80)
	in.Comment = strings.Repeat("é", 500)
	b.create(t, in)
	in.Date = time.Time{}
	_, err = f.svc.CreateBill(f.ctx, b.jordan, b.group.ID, in)
	wantValidation(t, err, "date")
}

func TestNoOpSaveWritesNothing(t *testing.T) {
	b := newBillGroup(t)
	f := b.f
	in := b.input(t, "2026-11-05")
	in.Comment = "Cold month"
	bill := b.create(t, in)
	version := b.month(t, b.jordan, nov).Version
	histories := f.scalar(`select count(*) from history`)

	// The same values, with spaces to trim and the portions in another
	// order, change nothing.
	in.Payee = "  Utility Co "
	in.Comment = " Cold month"
	in.Portions = []money.Portion{{Person: b.casey, BP: 4000}, {Person: b.jordan, BP: 6000}}
	got, err := f.svc.UpdateBill(f.ctx, b.casey, b.group.ID, bill.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	if got.Revision != 0 || !got.UpdatedAt.Equal(bill.UpdatedAt) || got.Payee != "Utility Co" {
		t.Fatalf("bill after no-op save = %+v", got)
	}
	if n := f.scalar(`select count(*) from history`); n != histories {
		t.Fatalf("%d history rows after no-op save, want %d", n, histories)
	}
	// The version reviewed before the save still settles the month.
	if _, err := f.svc.SettleMonth(f.ctx, b.jordan, b.group.ID, nov, version); err != nil {
		t.Fatalf("settle with the earlier version: %v", err)
	}
}

func TestBillDateWindow(t *testing.T) {
	b := newBillGroup(t)
	f := b.f
	// The clock reads 2026-11-15: a date may be 2024-11-15 to 2027-11-15.
	for _, d := range []string{"2024-11-15", "2027-11-15"} {
		b.create(t, b.input(t, d))
	}
	for _, d := range []string{"2024-11-14", "2027-11-16"} {
		_, err := f.svc.CreateBill(f.ctx, b.jordan, b.group.ID, b.input(t, d))
		wantValidation(t, err, "date")
		var ve *splits.ValidationError
		if errors.As(err, &ve) && ve.Message != "The date must be from 2024-11-15 to 2027-11-15." {
			t.Fatalf("%s: message = %q", d, ve.Message)
		}
	}

	// An old date stays valid on an update that keeps it.
	bill := b.create(t, b.input(t, "2026-11-05"))
	f.exec(`update split_entries set bill_date = '2023-01-05', month = '2023-01-01' where id = $1`, bill.ID)
	in := b.input(t, "2023-01-05")
	in.Comment = "Found the receipt"
	got, err := f.svc.UpdateBill(f.ctx, b.jordan, b.group.ID, bill.ID, in)
	if err != nil || got.Comment != "Found the receipt" {
		t.Fatalf("update keeping an old date: %+v, %v", got, err)
	}
	// A changed date must be in the window.
	in.Date = day(t, "2024-11-14")
	_, err = f.svc.UpdateBill(f.ctx, b.jordan, b.group.ID, bill.ID, in)
	wantValidation(t, err, "date")
	in.Date = day(t, "2024-11-15")
	if _, err := f.svc.UpdateBill(f.ctx, b.jordan, b.group.ID, bill.ID, in); err != nil {
		t.Fatalf("update to the earliest date: %v", err)
	}
}

// linkSQL stores a synced transaction of Jordan's account "Everyday" and
// links it to the bill, as the accounts service does. amount keeps the
// bank's sign.
func (b billGroup) linkSQL(t *testing.T, billID int64, on string, amount money.Cents, desc string) int64 {
	t.Helper()
	f := b.f
	acct := f.scalar(`select id from accounts where name = 'Everyday'`)
	if acct == 0 {
		t.Fatal("no account")
	}
	tx := f.scalar(`insert into transactions (account_id, simplefin_id, posted_on, amount_cents, description, source)
		values ($1, 'sf' || nextval('transactions_id_seq'), $2, $3, $4, 'synced') returning id`, acct, day(t, on), int64(amount), desc)
	f.exec(`insert into bill_links (bill_due_id, entry_id, transaction_id, linked_by, snap_posted_on, snap_amount_cents, snap_description, snap_account_name)
		select bill_due_id, case when bill_due_id is null then id end, $2, $3, $4, $5, $6, 'Everyday' from split_entries where id = $1`, billID, tx, int64(b.jordan), day(t, on), int64(amount), desc)
	return tx
}

// everyday makes Jordan's manual account "Everyday".
func (b billGroup) everyday() {
	b.f.exec(`insert into accounts (owner_id, connection_id, simplefin_id, bank_name, name, kind, manual)
		values ($1, null, null, 'Manual', 'Everyday', 'checking', true)`, int64(b.jordan))
}

func TestBillLinksForMembersOnly(t *testing.T) {
	b := newBillGroup(t)
	f := b.f
	b.everyday()
	bill := b.create(t, b.input(t, "2026-11-03"))
	later := b.linkSQL(t, bill.ID, "2026-11-04", -7000, "B")
	earlier := b.linkSQL(t, bill.ID, "2026-11-02", -5000, "A")
	got, err := f.svc.BillLinks(f.ctx, b.casey, b.group.ID, bill.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || *got[0].TransactionID != earlier || *got[1].TransactionID != later || got[0].Amount != -5000 ||
		got[0].Description != "A" || got[0].AccountName != "Everyday" || !got[0].PostedOn.Equal(day(t, "2026-11-02")) {
		t.Fatalf("links = %+v", got)
	}
	if _, err := f.svc.BillLinks(f.ctx, f.person("Riley"), b.group.ID, bill.ID); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("non-member: %v", err)
	}
	if _, err := f.svc.BillLinks(f.ctx, b.jordan, b.group.ID, bill.ID+1000); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("missing bill: %v", err)
	}
	none, err := f.svc.BillLinks(f.ctx, b.jordan, b.group.ID, b.create(t, b.input(t, "2026-11-03")).ID)
	if err != nil || none == nil || len(none) != 0 {
		t.Fatalf("unlinked bill: %v, %v", none, err)
	}
}

func TestSetLinkedActual(t *testing.T) {
	b := newBillGroup(t)
	f := b.f
	b.everyday()
	bill := b.create(t, b.input(t, "2026-11-03"))
	b.linkSQL(t, bill.ID, "2026-11-02", -5000, "A")
	b.linkSQL(t, bill.ID, "2026-11-04", -2001, "B")
	riley := f.person("Riley")
	tx, err := f.db.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(f.ctx) }()
	if _, err := f.svc.LockBillForLink(f.ctx, tx, b.jordan, b.group.ID, bill.ID); err != nil {
		t.Fatal(err)
	}
	casey := b.casey
	got, err := f.svc.SetLinkedActual(f.ctx, tx, b.jordan, b.group.ID, bill.ID, &casey)
	if err != nil {
		t.Fatal(err)
	}
	if got.Actual == nil || *got.Actual != 7001 || got.Payer != casey || got.Revision != bill.Revision+1 {
		t.Fatalf("bill = %+v", got)
	}
	var c *splits.ConflictError
	if _, err := f.svc.SetLinkedActual(f.ctx, tx, b.jordan, b.group.ID, bill.ID, &riley); !errors.As(err, &c) {
		t.Fatalf("payer outside the group: %v", err)
	}
}

func TestLockBillForLinkRules(t *testing.T) {
	b := newBillGroup(t)
	f := b.f
	bill := b.create(t, b.input(t, "2026-10-03"))
	riley := f.person("Riley")
	f.settle(b.group.ID, "2026-10-01", b.jordan)
	tx, err := f.db.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(f.ctx) }()
	if _, err := f.svc.LockBillForLink(f.ctx, tx, riley, b.group.ID, bill.ID); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("non-member: %v", err)
	}
	var c *splits.ConflictError
	if _, err := f.svc.LockBillForLink(f.ctx, tx, b.jordan, b.group.ID, bill.ID); !errors.As(err, &c) {
		t.Fatalf("settled month: %v", err)
	}
}

func TestLinkedActualLocked(t *testing.T) {
	b := newBillGroup(t)
	f := b.f
	b.everyday()
	in := b.input(t, "2026-11-03")
	bill := b.create(t, in)
	b.linkSQL(t, bill.ID, "2026-11-02", -12000, "A")
	in.Actual = cents(12001)
	_, err := f.svc.UpdateBill(f.ctx, b.jordan, b.group.ID, bill.ID, in)
	var c *splits.ConflictError
	if !errors.As(err, &c) || c.Reason != "This bill's amount comes from its linked transactions." {
		t.Fatalf("typed over linked actual: %v", err)
	}
	in.Actual = cents(12000)
	in.Comment = "Linked"
	if _, err := f.svc.UpdateBill(f.ctx, b.jordan, b.group.ID, bill.ID, in); err != nil {
		t.Fatal(err)
	}
}

// TestLastUnlinkRecorded: losing its last link changes a bill, even when its
// amount and payer stay, so the group's history records it.
func TestLastUnlinkRecorded(t *testing.T) {
	b := newBillGroup(t)
	f := b.f
	b.everyday()
	bill := b.create(t, b.input(t, "2026-11-03"))
	tx := b.linkSQL(t, bill.ID, "2026-11-02", -12000, "A")
	setLinked := func() {
		t.Helper()
		tx, err := f.db.Begin(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(f.ctx) }()
		if _, err := f.svc.LockBillForLink(f.ctx, tx, b.jordan, b.group.ID, bill.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := f.svc.SetLinkedActual(f.ctx, tx, b.jordan, b.group.ID, bill.ID, nil); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	updates := func() int64 {
		return f.scalar(`select count(*) from history where entry_id = $1 and kind = 'bill.updated'`, bill.ID)
	}
	// The first link gives the amount the bill already had: nothing changed.
	setLinked()
	if n := updates(); n != 0 {
		t.Fatalf("%d bill.updated rows after a link that changed nothing", n)
	}
	f.exec(`delete from bill_links where transaction_id = $1`, tx)
	setLinked()
	if n := updates(); n != 1 {
		t.Fatalf("%d bill.updated rows after the last unlink, want 1", n)
	}
}

func TestGetBill(t *testing.T) {
	b := newBillGroup(t)
	f := b.f
	bill, err := f.svc.CreateBill(f.ctx, b.jordan, b.group.ID, b.input(t, "2026-11-02"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.svc.GetBill(f.ctx, b.casey, b.group.ID, bill.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != bill.ID || got.Payee != "Utility Co" || got.Actual == nil || *got.Actual != 12000 || len(got.Portions) != 2 {
		t.Fatalf("bill = %+v", got)
	}
	riley := f.person("Riley")
	if _, err := f.svc.GetBill(f.ctx, riley, b.group.ID, bill.ID); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("non-member: %v", err)
	}
	other := f.house(b.jordan)
	if _, err := f.svc.GetBill(f.ctx, b.jordan, other.ID, bill.ID); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("wrong group: %v", err)
	}
	if err := f.svc.DeleteBill(f.ctx, b.jordan, b.group.ID, bill.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.GetBill(f.ctx, b.jordan, b.group.ID, bill.ID); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("deleted: %v", err)
	}
}
