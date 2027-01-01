package splits_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// movedGroup is a billGroup with its own service whose clock the test
// moves. The clock starts at noon UTC on the given date.
type movedGroup struct {
	billGroup
	mu    *sync.Mutex
	clock *time.Time
	svc   *splits.Service
}

func newMovedGroup(t *testing.T, now string) movedGroup {
	t.Helper()
	b := newBillGroup(t)
	clock := day(t, now).Add(12 * time.Hour)
	r := movedGroup{billGroup: b, mu: &sync.Mutex{}, clock: &clock}
	r.svc = splits.NewService(b.f.db, time.UTC, func() time.Time {
		r.mu.Lock()
		defer r.mu.Unlock()
		return *r.clock
	}).WithAccessGroups([]string{"family"}, []string{"admins"}).
		WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))
	return r
}

func (r movedGroup) setNow(t *testing.T, date string) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	*r.clock = day(t, date).Add(12 * time.Hour)
}

// rent stores a rent of $900 paid by Jordan on day 12 from start, split 60/40,
// and makes what is due.
func (r movedGroup) rent(t *testing.T, start string) int64 {
	t.Helper()
	id := r.insertRepeating(start, 12)
	r.generate(t)
	return id
}

// insertRepeating adds a monthly bill with SQL, so no entries are made yet.
func (r movedGroup) insertRepeating(start string, day int) int64 {
	return r.f.repeating(r.group.ID, r.electric.ID, "Landlord", r.jordan, fmt.Sprintf("%s-%02d", start, day))
}

func (r movedGroup) generate(t *testing.T) int {
	t.Helper()
	n, err := r.svc.GenerateDue(r.f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// genBill is a generated bill as stored.
type genBill struct {
	id                int64
	period, date, mon string
	expected          int64
	actual            *int64
	payer             int64
	payee, comment    string
	deleted           bool
	portions          []money.Portion
}

// bills returns the entries of a bill by period, deleted ones too.
func (r movedGroup) bills(t *testing.T, billID int64) []genBill {
	t.Helper()
	rows, err := r.f.db.Query(r.f.ctx, `
		select e.id, to_char(d.scheduled_on, 'YYYY-MM'), to_char(e.bill_date, 'YYYY-MM-DD'), to_char(e.month, 'YYYY-MM'),
			e.expected_cents, e.actual_cents, e.payer_id, e.payee, e.comment, e.deleted_at is not null
		from split_entries e join bill_dues d on d.id = e.bill_due_id where d.bill_id = $1 order by d.scheduled_on`, billID)
	if err != nil {
		t.Fatal(err)
	}
	var out []genBill
	for rows.Next() {
		var g genBill
		if err := rows.Scan(&g.id, &g.period, &g.date, &g.mon, &g.expected, &g.actual, &g.payer, &g.payee,
			&g.comment, &g.deleted); err != nil {
			t.Fatal(err)
		}
		out = append(out, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for i := range out {
		prow, err := r.f.db.Query(r.f.ctx, `select person_id, bp from split_entry_portions where entry_id = $1 order by person_id`, out[i].id)
		if err != nil {
			t.Fatal(err)
		}
		for prow.Next() {
			var p int64
			var bp int32
			if err := prow.Scan(&p, &bp); err != nil {
				t.Fatal(err)
			}
			out[i].portions = append(out[i].portions, money.Portion{Person: money.PersonID(p), BP: money.BasisPoints(bp)})
		}
		prow.Close()
	}
	return out
}

func dates(bs []genBill) []string {
	out := make([]string, 0, len(bs))
	for _, b := range bs {
		out = append(out, b.date)
	}
	return out
}

func TestGenerateCreatesEachPeriodThroughCurrentMonth(t *testing.T) {
	t.Parallel()
	r := newMovedGroup(t, "2026-11-05")
	id := r.insertRepeating("2026-09", 12)
	if n := r.generate(t); n != 3 {
		t.Fatalf("created %d, want 3", n)
	}
	got := r.bills(t, id)
	if want := []string{"2026-09-12", "2026-10-12", "2026-11-12"}; !slices.Equal(dates(got), want) {
		t.Fatalf("dates = %v, want %v", dates(got), want)
	}
	wantPortions := []money.Portion{{Person: r.jordan, BP: 6000}, {Person: r.casey, BP: 4000}}
	for i, b := range got {
		if b.period != b.mon || b.period != b.date[:7] || b.expected != 90000 || b.actual != nil ||
			b.payer != int64(r.jordan) || b.payee != "Landlord" || b.comment != "" || b.deleted ||
			!slices.Equal(b.portions, wantPortions) {
			t.Fatalf("bill %d = %+v", i, b)
		}
	}
}

func TestGenerateIsIdempotent(t *testing.T) {
	t.Parallel()
	r := newMovedGroup(t, "2026-11-05")
	id := r.insertRepeating("2026-09", 12)
	if n := r.generate(t); n != 3 {
		t.Fatalf("first run created %d", n)
	}
	if n := r.generate(t); n != 0 {
		t.Fatalf("second run created %d", n)
	}
	if n := len(r.bills(t, id)); n != 3 {
		t.Fatalf("%d bills", n)
	}
}

func TestDeletedExpectedBillNotRecreated(t *testing.T) {
	t.Parallel()
	r := newMovedGroup(t, "2026-11-05")
	id := r.insertRepeating("2026-09", 12)
	r.generate(t)
	oct := r.bills(t, id)[1]
	r.remove(t, oct.id)
	if n := r.generate(t); n != 0 {
		t.Fatalf("created %d after delete", n)
	}
	got := r.bills(t, id)
	if len(got) != 2 || got[0].date != "2026-09-12" || got[1].date != "2026-11-12" {
		t.Fatalf("bills = %+v", got)
	}
}

func TestDay31InFebruary(t *testing.T) {
	t.Parallel()
	r := newMovedGroup(t, "2027-03-05")
	id := r.insertRepeating("2027-01", 31)
	r.generate(t)
	if got, want := dates(r.bills(t, id)), []string{"2027-01-31", "2027-02-28", "2027-03-31"}; !slices.Equal(got, want) {
		t.Fatalf("dates = %v, want %v", got, want)
	}
}

func TestNewAmountReachesOnlyNewPeriods(t *testing.T) {
	t.Parallel()
	r := newMovedGroup(t, "2026-11-05")
	id := r.rent(t, "2026-11")
	r.f.exec(`update bills set expected_cents = 95000 where id = $1`, id)
	r.setNow(t, "2026-12-03")
	if n := r.generate(t); n != 1 {
		t.Fatalf("created %d", n)
	}
	var amounts []int64
	for _, b := range r.bills(t, id) {
		amounts = append(amounts, b.expected)
	}
	if want := []int64{90000, 95000}; !slices.Equal(amounts, want) {
		t.Fatalf("expected amounts = %v, want %v", amounts, want)
	}
}

func TestExpectedWithoutActualIsOverdueAfterDate(t *testing.T) {
	t.Parallel()
	r := newMovedGroup(t, "2026-11-12")
	id := r.rent(t, "2026-11")
	entry := r.bills(t, id)[0].id
	if got := r.entry(t, entry); got.Overdue || got.Expected == nil || *got.Expected != 90000 || got.Actual != nil ||
		got.BillID == nil || *got.BillID != id || got.ScheduledOn == nil || !got.ScheduledOn.Equal(day(t, "2026-11-12")) {
		t.Fatalf("on the due date: %+v", got)
	}
	r.setNow(t, "2026-11-13")
	if got := r.entry(t, entry); !got.Overdue {
		t.Fatalf("the day after: %+v", got)
	}
	// Recording the actual amount ends it.
	r.f.exec(`update bill_dues set actual_cents = 91234 where bill_id = $1`, id)
	if err := r.sync(t, r.dueOf(entry), nil); err != nil {
		t.Fatal(err)
	}
	if got := r.entry(t, entry); got.Overdue || *got.Actual != 91234 || *got.Expected != 90000 {
		t.Fatalf("with the actual: %+v", got)
	}
}

func TestConcurrentGenerateCreatesEachBillOnce(t *testing.T) {
	t.Parallel()
	r := newMovedGroup(t, "2026-11-05")
	id := r.insertRepeating("2026-01", 12)
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		total int
		errs  []error
	)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n, err := r.svc.GenerateDue(r.f.ctx)
			mu.Lock()
			defer mu.Unlock()
			total += n
			errs = append(errs, err)
		}()
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	if n := len(r.bills(t, id)); total != 11 || n != 11 {
		t.Fatalf("created %d, stored %d, want 11", total, n)
	}
}

func TestGeneratedBillInSettledPeriodGoesToNextUnsettled(t *testing.T) {
	t.Parallel()
	r := newMovedGroup(t, "2026-11-05")
	r.f.settle(r.group.ID, "2026-09-01", r.jordan)
	id := r.insertRepeating("2026-09", 12)
	r.generate(t)
	got := r.bills(t, id)
	if len(got) != 3 || got[0].period != "2026-09" || got[0].date != "2026-09-12" || got[0].mon != "2026-10" ||
		got[1].mon != "2026-10" || got[2].mon != "2026-11" {
		t.Fatalf("bills = %+v", got)
	}
}

func TestGeneratedBillHistoryHasNoActor(t *testing.T) {
	t.Parallel()
	r := newMovedGroup(t, "2026-11-05")
	id := r.insertRepeating("2026-10", 12)
	r.generate(t)
	if n := r.f.scalar(`select count(*) from history h join split_entries b on b.id = h.entry_id join bill_dues d on d.id = b.bill_due_id
		where d.bill_id = $1 and h.kind = 'bill.created' and h.actor_id is null and h.before is null
			and (h.after->>'expectedCents')::bigint = 90000 and h.after->'actualCents' = 'null'::jsonb
			and h.month = b.month and (h.after->>'id')::bigint = b.id and (h.after->>'date')::date = b.bill_date`, id); n != 2 {
		t.Fatalf("%d history rows with no actor, want 2", n)
	}
}

func TestRunGeneratorStopsWithContext(t *testing.T) {
	t.Parallel()
	r := newMovedGroup(t, "2026-11-05")
	id := r.insertRepeating("2026-10", 12)
	ctx, cancel := context.WithCancel(r.f.ctx)
	done := make(chan struct{})
	go func() {
		r.svc.RunGenerator(ctx, time.Hour)
		close(done)
	}()
	// It runs once at start.
	deadline := time.Now().Add(10 * time.Second)
	for len(r.bills(t, id)) != 2 {
		if time.Now().After(deadline) {
			t.Fatal("no bills from the first run")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("RunGenerator did not stop")
	}
}

func TestArchiveTypeOfARunningBillIs409(t *testing.T) {
	t.Parallel()
	r := newMovedGroup(t, "2026-11-05")
	id := r.rent(t, "2026-11")
	water := r.billType(t, "Water", halves(r.jordan, r.casey))
	archive := func(id int64) error { return r.svc.ArchiveBillType(r.f.ctx, r.jordan, r.group.ID, id) }
	wantConflict(t, archive(r.electric.ID), "A split bill uses this type. Change or end its split first.")
	if n := r.f.scalar(`select count(*) from bill_types where archived_at is not null`); n != 0 {
		t.Fatal("refused archive changed the type")
	}
	// Moving the bill to another type frees this one.
	in := r.splitInput(t, "2026-11-01")
	in.BillTypeID = water.ID
	if _, err := r.setSplit(t, id, in); err != nil {
		t.Fatal(err)
	}
	if err := archive(r.electric.ID); err != nil {
		t.Fatalf("archive after the change: %v", err)
	}
	// A stopped bill does not block archiving.
	wantConflict(t, archive(water.ID), "A split bill uses this type.")
	r.f.exec(`update bills set stopped_on = '2026-11-05', made_through = '2026-11-30' where id = $1`, id)
	if err := archive(water.ID); err != nil {
		t.Fatalf("archive after the stop: %v", err)
	}
}

func TestGenerateUsesInstallZone(t *testing.T) {
	t.Parallel()
	la, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	b := newBillGroup(t)
	// 03:00 UTC on December 1 is still November 30 in Los Angeles.
	now := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	svc := splits.NewService(b.f.db, la, func() time.Time { return now }).
		WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))
	r := movedGroup{billGroup: b}
	id := r.insertRepeating("2026-11", 1)
	n, err := svc.GenerateDue(b.f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := dates(r.bills(t, id)); n != 1 || !slices.Equal(got, []string{"2026-11-01"}) {
		t.Fatalf("created %d, dates %v: want only November", n, got)
	}
	now = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC) // 01:00 on December 1 there
	if n, err = svc.GenerateDue(b.f.ctx); err != nil || n != 1 {
		t.Fatalf("after local midnight: created %d, %v", n, err)
	}
}
