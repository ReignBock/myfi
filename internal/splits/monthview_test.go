package splits_test

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"testing"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
)

// halfType is a bill type of the group that splits 50/50.
func (b billGroup) halfType(t *testing.T, name string) splits.BillType {
	t.Helper()
	return b.billType(t, name, []money.Portion{{Person: b.jordan, BP: 5000}, {Person: b.casey, BP: 5000}})
}

// expectedBill inserts a bill of the type with an expected amount and an
// optional actual amount, split 50/50. date is also the month's first day
// unless the date is later in the month.
func (b billGroup) expectedBill(t *testing.T, bt splits.BillType, payer money.PersonID, date string, expected int64, actual *int64) int64 {
	t.Helper()
	f := b.f
	id := f.scalar(`insert into split_entries (group_id, bill_type_id, payee, payer_id, bill_date, month, expected_cents, actual_cents)
		values ($1, $2, 'Utility Co', $3, $4::date, date_trunc('month', $4::date), $5, $6) returning id`,
		b.group.ID, bt.ID, int64(payer), date, expected, actual)
	f.exec(`insert into split_entry_portions (entry_id, person_id, bp) values ($1, $2, 5000), ($1, $3, 5000)`, id, int64(b.jordan), int64(b.casey))
	return id
}

func i64(v int64) *int64 { return &v }

func (b billGroup) month(t *testing.T, actor money.PersonID, m months.Month) splits.MonthView {
	t.Helper()
	v, err := b.f.svc.GetMonth(b.f.ctx, actor, b.group.ID, m)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func (b billGroup) settleSQL(month string) { b.f.settle(b.group.ID, month, b.jordan) }

// exampleMonth enters three bills in November 2026.
func exampleMonth(t *testing.T) (billGroup, int64) {
	t.Helper()
	b := newBillGroup(t)
	mortgage := b.halfType(t, "Mortgage")
	b.expectedBill(t, mortgage, b.jordan, "2026-11-01", 500000, i64(500000))
	electric := b.expectedBill(t, b.halfType(t, "Power"), b.jordan, "2026-11-05", 18000, i64(21200))
	b.expectedBill(t, b.halfType(t, "Contractor"), b.casey, "2026-11-08", 1000000, i64(1000000))
	return b, electric
}

func TestMonthViewHouseholdMonth(t *testing.T) {
	t.Parallel()
	b, electric := exampleMonth(t)
	v := b.month(t, b.casey, nov)
	if len(v.Bills) != 3 {
		t.Fatalf("%d bills", len(v.Bills))
	}
	for _, bill := range v.Bills {
		if bill.ID == electric && (bill.Expected == nil || *bill.Expected != 18000 || bill.Actual == nil || *bill.Actual != 21200) {
			t.Fatalf("electric = %+v", bill)
		}
	}
	want := []money.Balance{
		{Person: b.jordan, Paid: 521200, Share: 760600, Net: -239400},
		{Person: b.casey, Paid: 1000000, Share: 760600, Net: 239400},
	}
	if !slices.Equal(v.Balances, want) {
		t.Fatalf("balances = %+v, want %+v", v.Balances, want)
	}
	wantT := []money.Transfer{{From: b.jordan, To: b.casey, Amount: 239400}}
	if !slices.Equal(v.Transfers, wantT) {
		t.Fatalf("transfers = %+v", v.Transfers)
	}
	if v.Settled != nil || !v.CanSettle || v.SettleBlocker != "" || v.CanReopen || v.Version == "" {
		t.Fatalf("view = %+v", v)
	}
}

func TestExpectedWithoutActualExcludedFromBalances(t *testing.T) {
	t.Parallel()
	b := newBillGroup(t)
	bt := b.halfType(t, "Rent")
	b.expectedBill(t, bt, b.jordan, "2026-11-01", 90000, nil)
	b.expectedBill(t, bt, b.jordan, "2026-11-02", 10000, i64(10000))
	v := b.month(t, b.jordan, nov)
	if len(v.Bills) != 2 {
		t.Fatalf("%d bills", len(v.Bills))
	}
	if v.Balances[0].Paid != 10000 || v.Balances[0].Net != 5000 || v.Transfers[0].Amount != 5000 {
		t.Fatalf("balances = %+v transfers = %+v", v.Balances, v.Transfers)
	}
	// An expected-only month still counts as having bills.
	b2 := newBillGroup(t)
	b2.expectedBill(t, b2.halfType(t, "Rent"), b2.jordan, "2026-11-01", 90000, nil)
	if v := b2.month(t, b2.jordan, nov); !v.CanSettle || len(v.Transfers) != 0 || len(v.Balances) != 2 {
		t.Fatalf("view = %+v", v)
	}
}

func TestVersionChangesOnEdit(t *testing.T) {
	t.Parallel()
	b := newBillGroup(t)
	bill := b.create(t, b.input(t, "2026-11-03"))
	v1 := b.month(t, b.jordan, nov).Version
	if v := b.month(t, b.casey, nov).Version; v != v1 {
		t.Fatal("a read changed the version")
	}
	if _, err := b.f.change(b.jordan, b.group.ID, bill.ID, splits.EntryChange{Payer: &b.casey}); err != nil {
		t.Fatal(err)
	}
	v2 := b.month(t, b.jordan, nov).Version
	if v2 == v1 {
		t.Fatal("an edit kept the version")
	}
	b.create(t, b.input(t, "2026-11-04"))
	v3 := b.month(t, b.jordan, nov).Version
	if v3 == v2 {
		t.Fatal("a new bill kept the version")
	}
	b.settleSQL("2026-11-01")
	v4 := b.month(t, b.jordan, nov).Version
	if v4 == v3 {
		t.Fatal("settling kept the version")
	}
	b.f.exec(`delete from settled_months`)
	if v := b.month(t, b.jordan, nov).Version; v != v3 {
		t.Fatal("reopening did not restore the version")
	}
	if err := b.f.drop(b.jordan, b.group.ID, bill.ID); err != nil {
		t.Fatal(err)
	}
	if v := b.month(t, b.jordan, nov).Version; v == v3 {
		t.Fatal("a delete kept the version")
	}
}

func TestSettleBlockedByEarlierMonth(t *testing.T) {
	t.Parallel()
	b := newBillGroup(t)
	b.create(t, b.input(t, "2026-10-03"))
	b.create(t, b.input(t, "2026-11-03"))
	if v := b.month(t, b.jordan, nov); v.CanSettle || v.SettleBlocker != "an earlier month is not settled" {
		t.Fatalf("nov = %+v", v)
	}
	if v := b.month(t, b.jordan, oct); !v.CanSettle || v.SettleBlocker != "" {
		t.Fatalf("oct = %+v", v)
	}
	b.settleSQL("2026-10-01")
	if v := b.month(t, b.jordan, nov); !v.CanSettle {
		t.Fatalf("nov after oct settled = %+v", v)
	}
	v := b.month(t, b.jordan, oct)
	if v.CanSettle || v.SettleBlocker != "already settled" || v.Settled == nil || v.Settled.By.Name != "Jordan" {
		t.Fatalf("oct settled = %+v", v)
	}
	// A month with no bills and not settled, after every earlier month is settled.
	b.settleSQL("2026-11-01")
	if v := b.month(t, b.jordan, dec); v.CanSettle || v.SettleBlocker != "no bills" || len(v.Bills) != 0 || v.Version == "" {
		t.Fatalf("dec = %+v", v)
	}
	// A deleted bill does not count as a bill or block later months.
	b2 := newBillGroup(t)
	gone := b2.create(t, b2.input(t, "2026-10-03"))
	b2.create(t, b2.input(t, "2026-11-03"))
	if err := b2.f.drop(b2.jordan, b2.group.ID, gone.ID); err != nil {
		t.Fatal(err)
	}
	if v := b2.month(t, b2.jordan, nov); !v.CanSettle {
		t.Fatalf("nov = %+v", v)
	}
	if v := b2.month(t, b2.jordan, oct); v.SettleBlocker != "no bills" {
		t.Fatalf("oct = %+v", v)
	}
}

func TestSettledMonthUsesRecordedTransfers(t *testing.T) {
	t.Parallel()
	b, _ := exampleMonth(t)
	// The record differs from what the bills give, so the view must read it.
	b.f.exec(`insert into settled_months (group_id, month, settled_at, settled_by, transfers)
		values ($1, '2026-11-01', now(), $2, $3::jsonb)`, b.group.ID, int64(b.casey),
		`[{"fromPersonId": `+itoa(b.jordan)+`, "toPersonId": `+itoa(b.casey)+`, "cents": 100}]`)
	v := b.month(t, b.jordan, nov)
	want := []money.Transfer{{From: b.jordan, To: b.casey, Amount: 100}}
	if !slices.Equal(v.Transfers, want) || v.Settled == nil || !slices.Equal(v.Settled.Transfers, want) || v.Settled.By.ID != b.casey {
		t.Fatalf("view = %+v", v)
	}
	if v.Balances[0].Net != -239400 {
		t.Fatalf("balances = %+v", v.Balances)
	}
}

func itoa(p money.PersonID) string { return strconv.FormatInt(int64(p), 10) }

func TestRemovedMemberStaysInBalances(t *testing.T) {
	t.Parallel()
	b := newBillGroup(t)
	riley := b.f.person("Riley")
	g, err := b.f.svc.AddMember(b.f.ctx, b.jordan, b.group.ID, riley)
	if err != nil {
		t.Fatal(err)
	}
	_ = g
	id := b.f.scalar(`insert into split_entries (group_id, bill_type_id, payee, payer_id, bill_date, month, actual_cents)
		values ($1, $2, 'Utility Co', $3, '2026-11-02', '2026-11-01', 3000) returning id`, b.group.ID, b.electric.ID, int64(riley))
	b.f.exec(`insert into split_entry_portions (entry_id, person_id, bp) values ($1, $2, 5000), ($1, $3, 5000)`, id, int64(riley), int64(b.jordan))
	b.f.exec(`delete from group_members where group_id = $1 and person_id = $2`, b.group.ID, int64(riley))
	v := b.month(t, b.jordan, nov)
	if len(v.Balances) != 3 || v.Balances[2].Person != riley || v.Balances[2].Net != 1500 || v.Balances[0].Net != -1500 {
		t.Fatalf("balances = %+v", v.Balances)
	}
}

func TestCanReopenOnlyLatestSettled(t *testing.T) {
	t.Parallel()
	b := newBillGroup(t)
	b.create(t, b.input(t, "2026-10-03"))
	b.create(t, b.input(t, "2026-11-03"))
	b.settleSQL("2026-10-01")
	if !b.month(t, b.jordan, oct).CanReopen {
		t.Fatal("oct cannot reopen while it is the latest")
	}
	if b.month(t, b.jordan, nov).CanReopen {
		t.Fatal("an unsettled month can reopen")
	}
	b.settleSQL("2026-11-01")
	if b.month(t, b.jordan, oct).CanReopen || !b.month(t, b.jordan, nov).CanReopen {
		t.Fatal("only november can reopen")
	}
}

func TestMonthViewOrdering(t *testing.T) {
	t.Parallel()
	b := newBillGroup(t)
	bt := b.halfType(t, "Rent")
	// The clock reads 2026-11-15, so the unpaid bill dated the 2nd is overdue.
	old := b.expectedBill(t, bt, b.jordan, "2026-11-02", 5000, nil)
	later := b.create(t, b.input(t, "2026-11-20")).ID
	mid := b.create(t, b.input(t, "2026-11-10")).ID
	same := b.create(t, b.input(t, "2026-11-10")).ID
	v := b.month(t, b.jordan, nov)
	var got []int64
	for _, x := range v.Bills {
		got = append(got, x.ID)
	}
	if want := []int64{old, later, mid, same}; !slices.Equal(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	if !v.Bills[0].Overdue {
		t.Fatal("first bill is not overdue")
	}
}

func TestListMonthsNewestFirst(t *testing.T) {
	t.Parallel()
	b := newBillGroup(t)
	bt := b.halfType(t, "Rent")
	b.create(t, b.input(t, "2026-09-03"))
	b.create(t, b.input(t, "2026-11-03"))
	b.expectedBill(t, bt, b.jordan, "2026-11-02", 5000, nil)
	b.expectedBill(t, bt, b.jordan, "2026-12-20", 5000, nil)
	gone := b.create(t, b.input(t, "2026-11-04"))
	if err := b.f.drop(b.jordan, b.group.ID, gone.ID); err != nil {
		t.Fatal(err)
	}
	b.settleSQL("2026-09-01")
	b.settleSQL("2026-10-01") // settled with no bills
	got, err := b.f.svc.ListMonths(b.f.ctx, b.casey, b.group.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := []splits.MonthSummary{
		{Month: dec, BillCount: 1},
		{Month: nov, BillCount: 2, OverdueCount: 1},
		{Month: oct, Settled: true},
		{Month: months.Month{Year: 2026, Month: 9}, Settled: true, BillCount: 1},
	}
	if !slices.EqualFunc(got, want, func(a, b splits.MonthSummary) bool {
		return a.Month == b.Month && a.Settled == b.Settled && a.BillCount == b.BillCount && a.OverdueCount == b.OverdueCount
	}) {
		t.Fatalf("months = %+v, want %+v", got, want)
	}
}

func TestMonthViewNonMemberGets404(t *testing.T) {
	t.Parallel()
	b := newBillGroup(t)
	riley := b.f.person("Riley")
	if _, err := b.f.svc.GetMonth(b.f.ctx, riley, b.group.ID, nov); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("GetMonth err = %v", err)
	}
	if _, err := b.f.svc.ListMonths(b.f.ctx, riley, b.group.ID); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("ListMonths err = %v", err)
	}
	// A bad month from a non-member is still 404, from a member 422.
	if _, err := b.f.svc.GetMonth(b.f.ctx, riley, b.group.ID, months.Month{}); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("bad month err = %v", err)
	}
	_, err := b.f.svc.GetMonth(b.f.ctx, b.jordan, b.group.ID, months.Month{})
	wantValidation(t, err, "month")
}

// rileyLeaves adds Riley to the group, enters a November bill Riley paid
// and shares with Jordan, has Riley settle November, and then removes
// Riley. It returns Riley and the bill.
func rileyLeaves(t *testing.T) (billGroup, money.PersonID, splits.Entry) {
	t.Helper()
	b := newBillGroup(t)
	riley := b.f.person("Riley")
	if _, err := b.f.svc.AddMember(b.f.ctx, b.jordan, b.group.ID, riley); err != nil {
		t.Fatal(err)
	}
	in := b.input(t, "2026-11-04")
	in.Payer = riley
	in.Portions = []money.Portion{{Person: b.jordan, BP: 5000}, {Person: b.casey, BP: 0}, {Person: riley, BP: 5000}}
	bill := b.create(t, in)
	b.settle(t, riley, nov)
	if _, err := b.f.svc.RemoveMember(b.f.ctx, b.jordan, b.group.ID, riley); err != nil {
		t.Fatal(err)
	}
	return b, riley, bill
}

// names returns the people of a view or page by ID.
func names(people []splits.Member) map[money.PersonID]string {
	out := make(map[money.PersonID]string, len(people))
	for _, p := range people {
		out[p.ID] = p.Name
	}
	return out
}

func TestMonthViewNamesRemovedMember(t *testing.T) {
	t.Parallel()
	b, riley, _ := rileyLeaves(t)
	v := b.month(t, b.casey, nov)
	if v.Settled == nil || v.Settled.By.ID != riley || len(v.Transfers) != 1 || v.Transfers[0].To != riley {
		t.Fatalf("view = %+v", v)
	}
	want := map[money.PersonID]string{b.jordan: "Jordan", b.casey: "Casey", riley: "Riley"}
	if got := names(v.People); len(v.People) != 3 || !maps.Equal(got, want) {
		t.Fatalf("people = %+v, want %v", v.People, want)
	}
	if !slices.IsSortedFunc(v.People, func(a, b splits.Member) int { return int(a.ID - b.ID) }) {
		t.Fatalf("people not by ID: %+v", v.People)
	}
	// A month that refers to nobody else names only the current members.
	empty := b.month(t, b.casey, dec)
	if got := names(empty.People); len(got) != 2 || got[b.jordan] != "Jordan" || got[b.casey] != "Casey" {
		t.Fatalf("empty month people = %+v", empty.People)
	}
}

func TestListMonthsSettledDetails(t *testing.T) {
	t.Parallel()
	b, riley, _ := rileyLeaves(t)
	// An unsettled December bill.
	b.create(t, b.input(t, "2026-12-03"))
	got, err := b.f.svc.ListMonths(b.f.ctx, b.casey, b.group.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Month != dec || got[1].Month != nov {
		t.Fatalf("months = %+v", got)
	}
	open, settled := got[0], got[1]
	if open.Settled || open.Settlement != nil || open.People != nil {
		t.Fatalf("unsettled month carries settled details: %+v", open)
	}
	view := b.month(t, b.casey, nov)
	s := settled.Settlement
	if !settled.Settled || s == nil || s.By != riley || !s.At.Equal(view.Settled.At) ||
		!slices.Equal(s.Transfers, view.Settled.Transfers) || len(s.Transfers) != 1 {
		t.Fatalf("settled month = %+v, view settlement %+v", settled, view.Settled)
	}
	// Riley left the group and is still named, with Jordan who paid Riley.
	want := map[money.PersonID]string{b.jordan: "Jordan", riley: "Riley"}
	if got := names(settled.People); !maps.Equal(got, want) || len(settled.People) != 2 {
		t.Fatalf("people = %+v, want %v", settled.People, want)
	}
}
