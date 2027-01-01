package splits_test

import (
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
)

var jan27 = months.Month{Year: 2027, Month: time.January}

// settle settles m as actor with the month's current version.
func (b billGroup) settle(t *testing.T, actor money.PersonID, m months.Month) splits.MonthView {
	t.Helper()
	v, err := b.f.svc.SettleMonth(b.f.ctx, actor, b.group.ID, m, b.month(t, actor, m).Version)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// historyRow is one history record.
type historyRow struct {
	actor         int64
	kind          string
	bill          *int64
	month         *time.Time
	before, after []byte
}

func (b billGroup) history(t *testing.T, kind string) []historyRow {
	t.Helper()
	rows, err := b.f.db.Query(b.f.ctx, `select actor_id, kind, entry_id, month, before, after from history
		where group_id = $1 and kind = $2 order by id`, b.group.ID, kind)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []historyRow
	for rows.Next() {
		var r historyRow
		if err := rows.Scan(&r.actor, &r.kind, &r.bill, &r.month, &r.before, &r.after); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// settlementJSON is a settlement as the history stores it.
type settlementJSON struct {
	SettledAt time.Time `json:"settledAt"`
	SettledBy int64     `json:"settledBy"`
	Transfers []struct {
		FromPersonID int64 `json:"fromPersonId"`
		ToPersonID   int64 `json:"toPersonId"`
		Cents        int64 `json:"cents"`
	} `json:"transfers"`
}

func readSettlement(t *testing.T, b []byte) settlementJSON {
	t.Helper()
	var s settlementJSON
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatalf("%s: %v", b, err)
	}
	return s
}

func TestSettleRecordsTransfers(t *testing.T) {
	t.Parallel()
	b, _ := exampleMonth(t)
	f := b.f
	v := b.settle(t, b.casey, nov)
	want := []money.Transfer{{From: b.jordan, To: b.casey, Amount: 239400}}
	if v.Settled == nil || v.Settled.By.ID != b.casey || !v.Settled.At.Equal(f.svc.Now()) ||
		!slices.Equal(v.Settled.Transfers, want) || !slices.Equal(v.Transfers, want) {
		t.Fatalf("view = %+v", v)
	}
	if v.CanSettle || v.SettleBlocker != "already settled" || !v.CanReopen || len(v.Bills) != 3 {
		t.Fatalf("view = %+v", v)
	}
	var (
		at        time.Time
		by        int64
		transfers []byte
	)
	if err := f.db.QueryRow(f.ctx, `select settled_at, settled_by, transfers from settled_months where group_id = $1 and month = $2`,
		b.group.ID, nov.FirstDay()).Scan(&at, &by, &transfers); err != nil {
		t.Fatal(err)
	}
	if !at.Equal(f.svc.Now()) || by != int64(b.casey) {
		t.Fatalf("row at %v by %d", at, by)
	}
	var recs []map[string]int64
	if err := json.Unmarshal(transfers, &recs); err != nil || len(recs) != 1 ||
		recs[0]["fromPersonId"] != int64(b.jordan) || recs[0]["toPersonId"] != int64(b.casey) || recs[0]["cents"] != 239400 {
		t.Fatalf("transfers = %s (%v)", transfers, err)
	}
	h := b.history(t, "month.settled")
	if len(h) != 1 || h[0].actor != int64(b.casey) || h[0].bill != nil || h[0].month == nil ||
		!h[0].month.Equal(nov.FirstDay()) || h[0].before != nil {
		t.Fatalf("history = %+v", h)
	}
	s := readSettlement(t, h[0].after)
	if s.SettledBy != int64(b.casey) || !s.SettledAt.Equal(f.svc.Now()) || len(s.Transfers) != 1 ||
		s.Transfers[0].FromPersonID != int64(b.jordan) || s.Transfers[0].Cents != 239400 {
		t.Fatalf("after = %s", h[0].after)
	}
	// The view of the settled month matches what settling returned.
	if got := b.month(t, b.jordan, nov); got.Version != v.Version || !slices.Equal(got.Transfers, want) {
		t.Fatalf("read back = %+v", got)
	}
}

func TestSettleRejectsStaleVersion(t *testing.T) {
	t.Parallel()
	b := newBillGroup(t)
	f := b.f
	b.create(t, b.input(t, "2026-11-03"))
	// Jordan opens the settle card.
	stale := b.month(t, b.jordan, nov).Version
	// Casey adds a bill.
	if _, err := f.enter(b.casey, b.group.ID, b.input(t, "2026-11-04")); err != nil {
		t.Fatal(err)
	}
	// Jordan taps "Mark settled".
	_, err := f.svc.SettleMonth(f.ctx, b.jordan, b.group.ID, nov, stale)
	wantConflict(t, err, "the month changed; review it again")
	if n := f.scalar(`select count(*) from settled_months`); n != 0 {
		t.Fatalf("%d settled months", n)
	}
	if n := f.scalar(`select count(*) from history where kind in ('bill.updated', 'bill.deleted', 'month.settled', 'month.reopened')`); n != 0 {
		t.Fatalf("%d history rows", n)
	}
	// The screen reloads the new figures and settles with them.
	fresh := b.month(t, b.jordan, nov)
	if fresh.Version == stale || len(fresh.Bills) != 2 {
		t.Fatalf("fresh = %+v", fresh)
	}
	v, err := f.svc.SettleMonth(f.ctx, b.jordan, b.group.ID, nov, fresh.Version)
	if err != nil {
		t.Fatal(err)
	}
	if v.Settled == nil {
		t.Fatalf("view = %+v", v)
	}
}

func TestSettleBlocked(t *testing.T) {
	t.Parallel()
	b := newBillGroup(t)
	f := b.f
	// December has no bills.
	_, err := f.svc.SettleMonth(f.ctx, b.jordan, b.group.ID, dec, b.month(t, b.jordan, dec).Version)
	wantConflict(t, err, "no bills")
	// November waits for October.
	b.create(t, b.input(t, "2026-10-03"))
	b.create(t, b.input(t, "2026-11-03"))
	_, err = f.svc.SettleMonth(f.ctx, b.jordan, b.group.ID, nov, b.month(t, b.jordan, nov).Version)
	wantConflict(t, err, "an earlier month is not settled")
	// October settles once only.
	b.settle(t, b.jordan, oct)
	_, err = f.svc.SettleMonth(f.ctx, b.jordan, b.group.ID, oct, b.month(t, b.jordan, oct).Version)
	wantConflict(t, err, "already settled")
	if n := f.scalar(`select count(*) from settled_months`); n != 1 {
		t.Fatalf("%d settled months", n)
	}
	if n := len(b.history(t, "month.settled")); n != 1 {
		t.Fatalf("%d month.settled rows", n)
	}
	// A non-member gets ErrNotFound before the month is checked; a member
	// with a bad month gets a validation error.
	riley := f.person("Riley")
	if _, err := f.svc.SettleMonth(f.ctx, riley, b.group.ID, nov, ""); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("non-member err = %v", err)
	}
	if _, err := f.svc.ReopenMonth(f.ctx, riley, b.group.ID, oct); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("non-member reopen err = %v", err)
	}
	_, err = f.svc.SettleMonth(f.ctx, b.jordan, b.group.ID, months.Month{}, "")
	wantValidation(t, err, "month")
	_, err = f.svc.ReopenMonth(f.ctx, b.jordan, b.group.ID, months.Month{})
	wantValidation(t, err, "month")
	_, err = f.svc.SettleMonth(f.ctx, b.jordan, b.group.ID, nov, "")
	wantValidation(t, err, "version")
}

func TestSettleMovesOverdueToNextMonth(t *testing.T) {
	t.Parallel()
	b := newBillGroup(t)
	f := b.f
	bt := b.halfType(t, "Rent")
	// The clock reads 2026-11-15: the 2nd is overdue, the 28th not yet due.
	overdue := b.expectedBill(t, bt, b.jordan, "2026-11-02", 90000, nil)
	notDue := b.expectedBill(t, bt, b.jordan, "2026-11-28", 5000, nil)
	paid := b.expectedBill(t, bt, b.jordan, "2026-11-03", 10000, i64(10000))
	// December is already settled, so the bills go to January.
	b.settleSQL("2026-12-01")
	v := b.settle(t, b.casey, nov)
	if len(v.Bills) != 1 || v.Bills[0].ID != paid {
		t.Fatalf("november bills = %+v", v.Bills)
	}
	for _, id := range []int64{overdue, notDue} {
		var month time.Time
		var rev int64
		if err := f.db.QueryRow(f.ctx, `select month, revision from split_entries where id = $1`, id).Scan(&month, &rev); err != nil {
			t.Fatal(err)
		}
		if !month.Equal(jan27.FirstDay()) || rev != 1 {
			t.Fatalf("bill %d in %v revision %d", id, month, rev)
		}
	}
	if n := f.scalar(`select revision from split_entries where id = $1`, paid); n != 0 {
		t.Fatalf("paid bill revision %d", n)
	}
	h := b.history(t, "bill.updated")
	if len(h) != 2 {
		t.Fatalf("%d bill.updated rows", len(h))
	}
	for _, r := range h {
		var before, after struct {
			ID    int64  `json:"id"`
			Month string `json:"month"`
			Date  string `json:"date"`
		}
		if err := json.Unmarshal(r.before, &before); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(r.after, &after); err != nil {
			t.Fatal(err)
		}
		if r.actor != int64(b.casey) || r.bill == nil || *r.bill != before.ID || before.ID != after.ID ||
			before.Month != "2026-11" || after.Month != "2027-01" || before.Date != after.Date ||
			r.month == nil || !r.month.Equal(jan27.FirstDay()) {
			t.Fatalf("row = %+v before %s after %s", r, r.before, r.after)
		}
	}
	// Without a later settled month, a moved bill lands in the next month.
	b2 := newBillGroup(t)
	id := b2.expectedBill(t, b2.halfType(t, "Rent"), b2.jordan, "2026-10-02", 90000, nil)
	b2.create(t, b2.input(t, "2026-10-05"))
	b2.settle(t, b2.jordan, oct)
	if got := b2.month(t, b2.jordan, nov); len(got.Bills) != 1 || got.Bills[0].ID != id || got.Bills[0].Month != nov {
		t.Fatalf("november = %+v", got.Bills)
	}
}

func TestSettledMonthLocked(t *testing.T) {
	t.Parallel()
	b := newBillGroup(t)
	f := b.f
	bill := b.create(t, b.input(t, "2026-10-05"))
	b.settle(t, b.jordan, oct)
	// A new bill dated in October lands in November.
	if got := b.create(t, b.input(t, "2026-10-20")); got.Month != nov {
		t.Fatalf("new bill in %v", got.Month)
	}
	_, err := f.change(b.casey, b.group.ID, bill.ID, splits.EntryChange{Comment: text("Late")})
	wantConflict(t, err, "month is settled")
	wantConflict(t, f.drop(b.casey, b.group.ID, bill.ID), "month is settled")
	if v := b.month(t, b.jordan, oct); len(v.Bills) != 1 || v.Bills[0].Revision != 0 {
		t.Fatalf("october = %+v", v.Bills)
	}
}

func TestReopenOnlyLatest(t *testing.T) {
	t.Parallel()
	b := newBillGroup(t)
	f := b.f
	b.create(t, b.input(t, "2026-10-05"))
	b.create(t, b.input(t, "2026-11-05"))
	octView := b.settle(t, b.jordan, oct)
	b.settle(t, b.jordan, nov)
	_, err := f.svc.ReopenMonth(f.ctx, b.casey, b.group.ID, oct)
	wantConflict(t, err, "only the latest settled month can be reopened")
	_, err = f.svc.ReopenMonth(f.ctx, b.casey, b.group.ID, dec)
	wantConflict(t, err, "month is not settled")
	if n := f.scalar(`select count(*) from settled_months`); n != 2 {
		t.Fatalf("%d settled months", n)
	}
	if n := len(b.history(t, "month.reopened")); n != 0 {
		t.Fatalf("%d month.reopened rows", n)
	}

	v, err := f.svc.ReopenMonth(f.ctx, b.casey, b.group.ID, nov)
	if err != nil {
		t.Fatal(err)
	}
	if v.Settled != nil || !v.CanSettle || v.CanReopen {
		t.Fatalf("november = %+v", v)
	}
	if !b.month(t, b.jordan, oct).CanReopen {
		t.Fatal("october cannot reopen after november reopened")
	}
	got, err := f.svc.ReopenMonth(f.ctx, b.jordan, b.group.ID, oct)
	if err != nil {
		t.Fatal(err)
	}
	if got.Settled != nil || got.Version == octView.Version {
		t.Fatalf("october = %+v", got)
	}
	h := b.history(t, "month.reopened")
	if len(h) != 2 || h[0].actor != int64(b.casey) || h[1].actor != int64(b.jordan) ||
		!h[0].month.Equal(nov.FirstDay()) || !h[1].month.Equal(oct.FirstDay()) || h[0].after != nil {
		t.Fatalf("history = %+v", h)
	}
	s := readSettlement(t, h[1].before)
	if s.SettledBy != int64(b.jordan) || !s.SettledAt.Equal(f.svc.Now()) || len(s.Transfers) != 1 ||
		s.Transfers[0].FromPersonID != int64(b.casey) || s.Transfers[0].Cents != 4800 {
		t.Fatalf("before = %s", h[1].before)
	}
}

func TestReopenKeepsBillMonths(t *testing.T) {
	t.Parallel()
	b := newBillGroup(t)
	f := b.f
	expected := b.expectedBill(t, b.halfType(t, "Rent"), b.jordan, "2026-10-02", 90000, nil)
	b.create(t, b.input(t, "2026-10-05"))
	b.settle(t, b.jordan, oct)
	late := b.create(t, b.input(t, "2026-10-25"))
	if _, err := f.svc.ReopenMonth(f.ctx, b.jordan, b.group.ID, oct); err != nil {
		t.Fatal(err)
	}
	v := b.month(t, b.jordan, nov)
	var ids []int64
	for _, x := range v.Bills {
		ids = append(ids, x.ID)
	}
	slices.Sort(ids)
	if want := []int64{expected, late.ID}; !slices.Equal(ids, want) {
		t.Fatalf("november bills %v, want %v", ids, want)
	}
	if got := b.month(t, b.jordan, oct); len(got.Bills) != 1 || got.Settled != nil {
		t.Fatalf("october = %+v", got)
	}
	// Reopening records no bill change.
	if n := len(b.history(t, "bill.updated")); n != 1 {
		t.Fatalf("%d bill.updated rows, want the one move", n)
	}
}

func TestEditReopenedBillOfRemovedMember(t *testing.T) {
	t.Parallel()
	b := newBillGroup(t)
	f := b.f
	in := b.input(t, "2026-10-05")
	in.Payer = b.casey
	caseyPaid := b.create(t, in)
	jordanPaid := b.create(t, b.input(t, "2026-10-06"))
	b.settle(t, b.jordan, oct)
	// Casey can leave: their only bills are in a settled month, and the
	// active types give them 0%.
	if err := f.svc.ArchiveBillType(f.ctx, b.jordan, b.group.ID, b.electric.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.RemoveMember(f.ctx, b.jordan, b.group.ID, b.casey); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.ReopenMonth(f.ctx, b.jordan, b.group.ID, oct); err != nil {
		t.Fatal(err)
	}
	// Editing only the comment keeps Casey as payer and keeps the portions.
	got, err := f.change(b.jordan, b.group.ID, caseyPaid.ID, splits.EntryChange{Comment: text("Paid late"), Payer: &b.casey})
	if err != nil {
		t.Fatal(err)
	}
	if got.Payer != b.casey || got.Comment != "Paid late" || !slices.Equal(got.Portions, caseyPaid.Portions) {
		t.Fatalf("bill = %+v", got)
	}
	// Naming Casey as a new payer is refused.
	_, err = f.change(b.jordan, b.group.ID, jordanPaid.ID, splits.EntryChange{Payer: &b.casey})
	wantValidation(t, err, "payerId")
	// Given portions are checked against current members.
	_, err = f.change(b.jordan, b.group.ID, caseyPaid.ID, splits.EntryChange{Portions: caseyPaid.Portions})
	wantValidation(t, err, "portions")
}

// TestConcurrentSettleAndAdd settles November while another person adds a
// bill dated in it. Either the bill lands in December, or the settle fails
// with 409 and the bill stays in November. A settled November never has
// recorded transfers that ignore one of its bills.
//
// The test relies on the two goroutines overlapping. The loop makes that
// likely but not certain.
func TestConcurrentSettleAndAdd(t *testing.T) {
	t.Parallel()
	for i := range 20 {
		b := newBillGroup(t)
		f := b.f
		b.create(t, b.input(t, "2026-11-03"))
		version := b.month(t, b.jordan, nov).Version
		in := b.input(t, "2026-11-04")
		in.Payer = b.casey
		in.Actual = 50000

		var (
			wg        sync.WaitGroup
			settleErr error
			added     splits.Entry
			addErr    error
		)
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, settleErr = f.svc.SettleMonth(f.ctx, b.jordan, b.group.ID, nov, version)
		}()
		go func() {
			defer wg.Done()
			added, addErr = f.enter(b.casey, b.group.ID, in)
		}()
		wg.Wait()
		if addErr != nil {
			t.Fatalf("run %d: add: %v", i, addErr)
		}
		v := b.month(t, b.jordan, nov)
		t.Logf("run %d: settled first %v", i, settleErr == nil)
		if settleErr == nil {
			if added.Month != dec || v.Settled == nil {
				t.Fatalf("run %d: settled, bill in %v, view %+v", i, added.Month, v)
			}
		} else {
			wantConflict(t, settleErr, "the month changed; review it again")
			if added.Month != nov || v.Settled != nil {
				t.Fatalf("run %d: refused, bill in %v, view %+v", i, added.Month, v)
			}
		}
		// The recorded transfers, when settled, are the ones the month's
		// bills give.
		if v.Settled != nil {
			want, err := money.FewestTransfers(v.Balances)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(v.Settled.Transfers, want) {
				t.Fatalf("run %d: recorded %+v, bills give %+v", i, v.Settled.Transfers, want)
			}
		}
	}
}

// TestMonthSaysWhereBillsMove: an open month names the month that its unpaid bills go
// to, past the settled ones, and settling moves them there.
func TestMonthSaysWhereBillsMove(t *testing.T) {
	t.Parallel()
	r := newMovedGroup(t, "2026-11-05")
	r.insertRepeating("2026-10", 12)
	r.generate(t)
	oct := months.Month{Year: 2026, Month: time.October}
	r.f.exec(`insert into settled_months (group_id, month, settled_at, settled_by, transfers) values ($1, '2026-11-01', now(), $2, '[]')`, r.group.ID, int64(r.jordan))
	v, err := r.svc.GetMonth(r.f.ctx, r.jordan, r.group.ID, oct)
	if err != nil {
		t.Fatal(err)
	}
	if v.MoveTo == nil || v.MoveTo.String() != "2026-12" {
		t.Fatalf("October moves to %v", v.MoveTo)
	}
	settled, err := r.svc.SettleMonth(r.f.ctx, r.jordan, r.group.ID, oct, v.Version)
	if err != nil {
		t.Fatal(err)
	}
	if settled.MoveTo != nil {
		t.Fatalf("a settled month moves to %v", settled.MoveTo)
	}
	if n := r.f.scalar(`select count(*) from split_entries where bill_date = '2026-10-12' and month = '2026-12-01'`); n != 1 {
		t.Fatalf("%d of October's bills are in December", n)
	}
}
