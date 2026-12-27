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
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
)

// recurGroup is a billGroup with its own service whose clock the test
// moves. The clock starts at noon UTC on the given date.
type recurGroup struct {
	billGroup
	mu    *sync.Mutex
	clock *time.Time
	svc   *splits.Service
}

func newRecurGroup(t *testing.T, now string) recurGroup {
	t.Helper()
	b := newBillGroup(t)
	clock := day(t, now).Add(12 * time.Hour)
	r := recurGroup{billGroup: b, mu: &sync.Mutex{}, clock: &clock}
	r.svc = splits.NewService(b.f.db, time.UTC, func() time.Time {
		r.mu.Lock()
		defer r.mu.Unlock()
		return *r.clock
	}).WithAccessGroups([]string{"family"}, []string{"admins"}).
		WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))
	return r
}

func (r recurGroup) setNow(t *testing.T, date string) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	*r.clock = day(t, date).Add(12 * time.Hour)
}

func month(t *testing.T, s string) months.Month {
	t.Helper()
	m, err := months.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// recurInput is a rent of $900 paid by Jordan on day 12 from start.
func (r recurGroup) recurInput(t *testing.T, start string) splits.RecurringInput {
	t.Helper()
	return splits.RecurringInput{BillTypeID: r.electric.ID, Payee: "Landlord", Payer: r.jordan,
		Expected: 90000, DayOfMonth: 12, StartMonth: month(t, start)}
}

func (r recurGroup) createRecurring(t *testing.T, in splits.RecurringInput) splits.RecurringBill {
	t.Helper()
	rb, err := r.svc.CreateRecurring(r.f.ctx, r.jordan, r.group.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	return rb
}

// insertRecurring adds a recurring bill with SQL, so no bills are made yet.
func (r recurGroup) insertRecurring(start string, day int) int64 {
	return r.f.recurring(r.group.ID, r.electric.ID, "Landlord", r.jordan, fmt.Sprintf("%s-%02d", start, day))
}

func (r recurGroup) generate(t *testing.T) int {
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

// bills returns the bills of a recurring bill by period, deleted ones too.
func (r recurGroup) bills(t *testing.T, recurringID int64) []genBill {
	t.Helper()
	rows, err := r.f.db.Query(r.f.ctx, `
		select e.id, to_char(d.scheduled_on, 'YYYY-MM'), to_char(e.bill_date, 'YYYY-MM-DD'), to_char(e.month, 'YYYY-MM'),
			e.expected_cents, e.actual_cents, e.payer_id, e.payee, e.comment, e.deleted_at is not null
		from split_entries e join bill_dues d on d.id = e.bill_due_id where d.bill_id = $1 order by d.scheduled_on`, recurringID)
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
	r := newRecurGroup(t, "2026-11-05")
	id := r.insertRecurring("2026-09", 12)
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
	// Creating through the service makes the bills at once.
	rb := r.createRecurring(t, r.recurInput(t, "2026-10"))
	if n := len(r.bills(t, rb.ID)); n != 2 {
		t.Fatalf("%d bills after create, want 2", n)
	}
	if rb.ID == 0 || rb.GroupID != r.group.ID || rb.BillTypeID != r.electric.ID || rb.Payee != "Landlord" ||
		rb.Payer != r.jordan || rb.Expected != 90000 || rb.DayOfMonth != 12 || rb.StartMonth != oct || rb.Stopped {
		t.Fatalf("recurring bill = %+v", rb)
	}
}

func TestGenerateIsIdempotent(t *testing.T) {
	r := newRecurGroup(t, "2026-11-05")
	id := r.insertRecurring("2026-09", 12)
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
	r := newRecurGroup(t, "2026-11-05")
	id := r.insertRecurring("2026-09", 12)
	r.generate(t)
	oct := r.bills(t, id)[1]
	if err := r.svc.DeleteBill(r.f.ctx, r.casey, r.group.ID, oct.id); err != nil {
		t.Fatal(err)
	}
	if n := r.generate(t); n != 0 {
		t.Fatalf("created %d after delete", n)
	}
	got := r.bills(t, id)
	if len(got) != 3 || !got[1].deleted || got[0].deleted || got[2].deleted {
		t.Fatalf("bills = %+v", got)
	}
}

func TestDay31InFebruary(t *testing.T) {
	r := newRecurGroup(t, "2027-03-05")
	id := r.insertRecurring("2027-01", 31)
	r.generate(t)
	if got, want := dates(r.bills(t, id)), []string{"2027-01-31", "2027-02-28", "2027-03-31"}; !slices.Equal(got, want) {
		t.Fatalf("dates = %v, want %v", got, want)
	}
}

func TestUpdateExpectedAffectsOnlyNewPeriods(t *testing.T) {
	r := newRecurGroup(t, "2026-11-05")
	rb := r.createRecurring(t, r.recurInput(t, "2026-11"))
	in := r.recurInput(t, "2026-11")
	in.Expected = 95000
	got, err := r.svc.UpdateRecurring(r.f.ctx, r.casey, r.group.ID, rb.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	if got.Expected != 95000 {
		t.Fatalf("recurring bill = %+v", got)
	}
	r.setNow(t, "2026-12-03")
	if n := r.generate(t); n != 1 {
		t.Fatalf("created %d", n)
	}
	var amounts []int64
	for _, b := range r.bills(t, rb.ID) {
		amounts = append(amounts, b.expected)
	}
	if want := []int64{90000, 95000}; !slices.Equal(amounts, want) {
		t.Fatalf("expected amounts = %v, want %v", amounts, want)
	}
}

func TestStoppedGeneratesNothing(t *testing.T) {
	r := newRecurGroup(t, "2026-11-05")
	rb := r.createRecurring(t, r.recurInput(t, "2026-11"))
	if err := r.svc.StopRecurring(r.f.ctx, r.casey, r.group.ID, rb.ID); err != nil {
		t.Fatal(err)
	}
	// Stopping again changes nothing.
	if err := r.svc.StopRecurring(r.f.ctx, r.casey, r.group.ID, rb.ID); err != nil {
		t.Fatal(err)
	}
	r.setNow(t, "2027-01-20")
	if n := r.generate(t); n != 0 {
		t.Fatalf("created %d for a stopped recurring bill", n)
	}
	if n := len(r.bills(t, rb.ID)); n != 1 {
		t.Fatalf("%d bills", n)
	}
	_, err := r.svc.UpdateRecurring(r.f.ctx, r.jordan, r.group.ID, rb.ID, r.recurInput(t, "2026-11"))
	wantConflict(t, err, "recurring bill is stopped")
	list, err := r.svc.ListRecurring(r.f.ctx, r.casey, r.group.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || !list[0].Stopped {
		t.Fatalf("list = %+v", list)
	}
}

// TestStopRecurringMakesMissedBills: a month the generator missed gets its bill
// at the stop, and nothing is made after it.
func TestStopRecurringMakesMissedBills(t *testing.T) {
	r := newRecurGroup(t, "2026-11-05")
	rb := r.createRecurring(t, r.recurInput(t, "2026-11"))
	r.setNow(t, "2027-01-20")
	if err := r.svc.StopRecurring(r.f.ctx, r.casey, r.group.ID, rb.ID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		var dates []string
		for _, b := range r.bills(t, rb.ID) {
			dates = append(dates, b.date)
		}
		if want := []string{"2026-11-12", "2026-12-12", "2027-01-12"}; !slices.Equal(dates, want) {
			t.Fatalf("bills on %v, want %v", dates, want)
		}
		r.setNow(t, "2027-03-20")
		if n := r.generate(t); n != 0 {
			t.Fatalf("created %d after the stop", n)
		}
	}
}

func TestExpectedWithoutActualIsOverdueAfterDate(t *testing.T) {
	r := newRecurGroup(t, "2026-11-12")
	rb := r.createRecurring(t, r.recurInput(t, "2026-11"))
	bill := r.bills(t, rb.ID)[0]
	in := splits.BillInput{BillTypeID: r.electric.ID, Payee: "Landlord", Payer: r.jordan, Date: day(t, bill.date)}
	got, err := r.svc.UpdateBill(r.f.ctx, r.jordan, r.group.ID, bill.id, in)
	if err != nil {
		t.Fatal(err)
	}
	if got.Overdue || got.Expected == nil || *got.Expected != 90000 || got.Actual != nil ||
		got.RecurringBillID == nil || *got.RecurringBillID != rb.ID {
		t.Fatalf("on the due date: %+v", got)
	}
	r.setNow(t, "2026-11-13")
	if got, err = r.svc.UpdateBill(r.f.ctx, r.jordan, r.group.ID, bill.id, in); err != nil {
		t.Fatal(err)
	}
	if !got.Overdue {
		t.Fatalf("the day after: %+v", got)
	}
	// Recording the actual amount ends it.
	in.Actual = cents(91234)
	if got, err = r.svc.UpdateBill(r.f.ctx, r.jordan, r.group.ID, bill.id, in); err != nil {
		t.Fatal(err)
	}
	if got.Overdue || *got.Actual != 91234 || *got.Expected != 90000 {
		t.Fatalf("with the actual: %+v", got)
	}
}

func TestConcurrentGenerateCreatesEachBillOnce(t *testing.T) {
	r := newRecurGroup(t, "2026-11-05")
	id := r.insertRecurring("2026-01", 12)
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

func TestRecurringInOtherGroupIs404(t *testing.T) {
	r := newRecurGroup(t, "2026-11-05")
	rb := r.createRecurring(t, r.recurInput(t, "2026-11"))
	mine := r.f.house(r.jordan)
	_, err := r.svc.UpdateRecurring(r.f.ctx, r.jordan, mine.ID, rb.ID, r.recurInput(t, "2026-11"))
	if !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("update through another group: %v", err)
	}
	if err := r.svc.StopRecurring(r.f.ctx, r.jordan, mine.ID, rb.ID); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("stop through another group: %v", err)
	}
	if err := r.svc.StopRecurring(r.f.ctx, r.jordan, r.group.ID, rb.ID+50); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("stop missing: %v", err)
	}
	riley := r.f.person("Riley")
	if _, err := r.svc.ListRecurring(r.f.ctx, riley, r.group.ID); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("list by non-member: %v", err)
	}
	if _, err := r.svc.CreateRecurring(r.f.ctx, riley, r.group.ID, r.recurInput(t, "2026-11")); !errors.Is(err, splits.ErrNotFound) {
		t.Fatalf("create by non-member: %v", err)
	}
	if n := r.f.scalar(`select count(*) from bills where stopped_on is not null`); n != 0 {
		t.Fatalf("%d stopped", n)
	}
}

func TestGeneratedBillInSettledPeriodGoesToNextUnsettled(t *testing.T) {
	r := newRecurGroup(t, "2026-11-05")
	r.f.settle(r.group.ID, "2026-09-01", r.jordan)
	id := r.insertRecurring("2026-09", 12)
	r.generate(t)
	got := r.bills(t, id)
	if len(got) != 3 || got[0].period != "2026-09" || got[0].date != "2026-09-12" || got[0].mon != "2026-10" ||
		got[1].mon != "2026-10" || got[2].mon != "2026-11" {
		t.Fatalf("bills = %+v", got)
	}
}

func TestGeneratedBillHistoryHasNoActor(t *testing.T) {
	r := newRecurGroup(t, "2026-11-05")
	id := r.insertRecurring("2026-10", 12)
	r.generate(t)
	if n := r.f.scalar(`select count(*) from history h join split_entries b on b.id = h.entry_id join bill_dues d on d.id = b.bill_due_id
		where d.bill_id = $1 and h.kind = 'bill.created' and h.actor_id is null and h.before is null
			and (h.after->>'expectedCents')::bigint = 90000 and h.after->'actualCents' = 'null'::jsonb
			and (h.after->>'recurringBillId')::bigint = $1 and h.month = b.month`, id); n != 2 {
		t.Fatalf("%d history rows with no actor, want 2", n)
	}
}

func TestRunGeneratorStopsWithContext(t *testing.T) {
	r := newRecurGroup(t, "2026-11-05")
	id := r.insertRecurring("2026-10", 12)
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

func TestRecurringValidation(t *testing.T) {
	r := newRecurGroup(t, "2026-11-05")
	riley := r.f.person("Riley")
	archived := r.billType(t, "Water", []money.Portion{{Person: r.jordan, BP: 5000}, {Person: r.casey, BP: 5000}})
	if err := r.f.svc.ArchiveBillType(r.f.ctx, r.jordan, r.group.ID, archived.ID); err != nil {
		t.Fatal(err)
	}
	other := r.f.house(r.jordan)
	otherType, err := r.f.svc.CreateBillType(r.f.ctx, r.jordan, other.ID, "Gas", []money.Portion{{Person: r.jordan, BP: 10000}})
	if err != nil {
		t.Fatal(err)
	}
	long := ""
	for range 81 {
		long += "x"
	}
	cases := []struct {
		field  string
		change func(*splits.RecurringInput)
	}{
		{"billTypeId", func(in *splits.RecurringInput) { in.BillTypeID = archived.ID }},
		{"billTypeId", func(in *splits.RecurringInput) { in.BillTypeID = otherType.ID }},
		{"billTypeId", func(in *splits.RecurringInput) { in.BillTypeID = 0 }},
		{"payee", func(in *splits.RecurringInput) { in.Payee = "   " }},
		{"payee", func(in *splits.RecurringInput) { in.Payee = long }},
		{"payerId", func(in *splits.RecurringInput) { in.Payer = riley }},
		{"expectedCents", func(in *splits.RecurringInput) { in.Expected = 0 }},
		{"expectedCents", func(in *splits.RecurringInput) { in.Expected = money.MaxBillCents + 1 }},
		{"dayOfMonth", func(in *splits.RecurringInput) { in.DayOfMonth = 0 }},
		{"dayOfMonth", func(in *splits.RecurringInput) { in.DayOfMonth = 32 }},
		{"startMonth", func(in *splits.RecurringInput) { in.StartMonth = months.Month{} }},
		{"startMonth", func(in *splits.RecurringInput) { in.StartMonth = month(t, "2026-10") }},
		{"startMonth", func(in *splits.RecurringInput) { in.StartMonth = month(t, "2027-12") }},
	}
	for _, c := range cases {
		in := r.recurInput(t, "2026-11")
		c.change(&in)
		_, err := r.svc.CreateRecurring(r.f.ctx, r.jordan, r.group.ID, in)
		wantValidation(t, err, c.field)
	}
	if n := r.f.scalar(`select count(*) from bills`); n != 0 {
		t.Fatalf("%d recurring bills after rejected creates", n)
	}

	in := r.recurInput(t, "2026-11")
	in.Payee = "  Landlord  "
	in.Expected = money.MaxBillCents
	rb := r.createRecurring(t, in)
	if rb.Payee != "Landlord" || rb.Expected != money.MaxBillCents {
		t.Fatalf("recurring bill = %+v", rb)
	}
	for _, c := range cases {
		in := r.recurInput(t, "2026-11")
		c.change(&in)
		_, err := r.svc.UpdateRecurring(r.f.ctx, r.jordan, r.group.ID, rb.ID, in)
		wantValidation(t, err, c.field)
	}
	// An old start month stays valid on an update that keeps it, but cannot
	// be moved to another month outside the window. The kept start makes
	// expected bills from 2024-06, which becomes the current month, so
	// 2024-05 is outside.
	start := func(first, made string) {
		r.f.exec(`update bills set first_on = $2, made_through = $3 where id = $1`, rb.ID, first, made)
		r.f.exec(`update bill_splits set from_on = date_trunc('month', $2::date) where bill_id = $1`, rb.ID, first)
	}
	start("2024-06-12", "2024-05-31")
	in = r.recurInput(t, "2024-06")
	in.Expected = money.MaxBillCents
	if _, err := r.svc.UpdateRecurring(r.f.ctx, r.jordan, r.group.ID, rb.ID, in); err != nil {
		t.Fatalf("update keeping an old start month: %v", err)
	}
	in.StartMonth = month(t, "2024-05")
	_, err = r.svc.UpdateRecurring(r.f.ctx, r.jordan, r.group.ID, rb.ID, in)
	wantValidation(t, err, "startMonth")
	start("2026-11-12", "2026-11-30")

	// An archived type stays when the update keeps it.
	r.f.exec(`update bill_splits set bill_type_id = $1 where bill_id = $2`, archived.ID, rb.ID)
	in = r.recurInput(t, "2026-11")
	in.BillTypeID = archived.ID
	in.DayOfMonth = 20
	got, err := r.svc.UpdateRecurring(r.f.ctx, r.jordan, r.group.ID, rb.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	if got.BillTypeID != archived.ID || got.DayOfMonth != 20 {
		t.Fatalf("recurring bill = %+v", got)
	}
}

func TestListRecurring(t *testing.T) {
	r := newRecurGroup(t, "2026-11-05")
	in := r.recurInput(t, "2026-11")
	in.Payee = "Water Co"
	water := r.createRecurring(t, in)
	rent := r.createRecurring(t, r.recurInput(t, "2026-11"))
	if err := r.svc.StopRecurring(r.f.ctx, r.jordan, r.group.ID, water.ID); err != nil {
		t.Fatal(err)
	}
	list, err := r.svc.ListRecurring(r.f.ctx, r.casey, r.group.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != rent.ID || list[0].Stopped || list[1].ID != water.ID || !list[1].Stopped {
		t.Fatalf("list = %+v", list)
	}
}

// wantStartWindow checks that a create starting in m is refused on
// startMonth with a message naming the range from first to last.
func (r recurGroup) wantStartWindow(t *testing.T, m, first, last string) {
	t.Helper()
	_, err := r.svc.CreateRecurring(r.f.ctx, r.jordan, r.group.ID, r.recurInput(t, m))
	wantValidation(t, err, "startMonth")
	var ve *splits.ValidationError
	if want := "The start month must be from " + first + " to " + last + "."; errors.As(err, &ve) && ve.Message != want {
		t.Fatalf("start %s: message = %q, want %q", m, ve.Message, want)
	}
}

func TestStartMonthWindowEdges(t *testing.T) {
	r := newRecurGroup(t, "2026-11-05")
	// With no bills the group's current month is November 2026, so the
	// start month may be 2026-11 to 2027-11.
	r.wantStartWindow(t, "2026-10", "2026-11", "2027-11")
	r.wantStartWindow(t, "2027-12", "2026-11", "2027-11")
	first := r.createRecurring(t, r.recurInput(t, "2026-11"))
	if n := len(r.bills(t, first.ID)); n != 1 {
		t.Fatalf("%d bills from 2026-11, want 1", n)
	}
	latest := r.createRecurring(t, r.recurInput(t, "2027-11"))
	if n := len(r.bills(t, latest.ID)); n != 0 {
		t.Fatalf("%d bills from 2027-11, want 0", n)
	}

	// An unsettled September bill makes September the current month.
	r.create(t, r.input(t, "2026-09-10"))
	r.wantStartWindow(t, "2026-08", "2026-09", "2027-11")
	sep := r.createRecurring(t, r.recurInput(t, "2026-09"))
	if n := len(r.bills(t, sep.ID)); n != 3 {
		t.Fatalf("%d bills from 2026-09, want 3", n)
	}

	// Settling September through November moves the current month to
	// December: a start in November is now too early.
	for _, m := range []months.Month{month(t, "2026-09"), oct, nov} {
		r.settle(t, r.jordan, m)
	}
	r.wantStartWindow(t, "2026-11", "2026-12", "2027-11")

	// An update that keeps an old start month is exempt; one that moves it
	// must land in the window.
	in := r.recurInput(t, "2026-09")
	in.Expected = 95000
	if _, err := r.svc.UpdateRecurring(r.f.ctx, r.jordan, r.group.ID, sep.ID, in); err != nil {
		t.Fatalf("update keeping the start month: %v", err)
	}
	in.StartMonth = month(t, "2026-10")
	_, err := r.svc.UpdateRecurring(r.f.ctx, r.jordan, r.group.ID, sep.ID, in)
	wantValidation(t, err, "startMonth")
	in.StartMonth = month(t, "2026-12")
	if _, err := r.svc.UpdateRecurring(r.f.ctx, r.jordan, r.group.ID, sep.ID, in); err != nil {
		t.Fatalf("update to the current month: %v", err)
	}
}

func TestArchiveTypeOfActiveRecurringIs409(t *testing.T) {
	r := newRecurGroup(t, "2026-11-05")
	water := r.billType(t, "Water", []money.Portion{{Person: r.jordan, BP: 5000}, {Person: r.casey, BP: 5000}})
	in := r.recurInput(t, "2026-11")
	in.BillTypeID = water.ID
	rb := r.createRecurring(t, in)
	err := r.svc.ArchiveBillType(r.f.ctx, r.jordan, r.group.ID, water.ID)
	wantConflict(t, err, "A recurring bill uses this type. Change or stop it first.")
	if n := r.f.scalar(`select count(*) from bill_types where id = $1 and archived_at is not null`, water.ID); n != 0 {
		t.Fatal("refused archive changed the type")
	}
	// Moving the recurring bill to another type frees this one.
	in.BillTypeID = r.electric.ID
	if _, err := r.svc.UpdateRecurring(r.f.ctx, r.jordan, r.group.ID, rb.ID, in); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.ArchiveBillType(r.f.ctx, r.jordan, r.group.ID, water.ID); err != nil {
		t.Fatalf("archive after change: %v", err)
	}
	// A stopped recurring bill does not block archiving.
	if err := r.svc.ArchiveBillType(r.f.ctx, r.jordan, r.group.ID, r.electric.ID); err == nil {
		t.Fatal("archived a type an active recurring bill uses")
	}
	if err := r.svc.StopRecurring(r.f.ctx, r.jordan, r.group.ID, rb.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.ArchiveBillType(r.f.ctx, r.jordan, r.group.ID, r.electric.ID); err != nil {
		t.Fatalf("archive after stop: %v", err)
	}
}

func TestGenerateUsesInstallZone(t *testing.T) {
	la, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	b := newBillGroup(t)
	// 03:00 UTC on December 1 is still November 30 in Los Angeles.
	now := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	svc := splits.NewService(b.f.db, la, func() time.Time { return now }).
		WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))
	r := recurGroup{billGroup: b}
	id := r.insertRecurring("2026-11", 1)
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

// TestRecurringKeepsItsStartMonth: a change keeps the start month given, also
// when the first month's bill is deleted.
func TestRecurringKeepsItsStartMonth(t *testing.T) {
	r := newRecurGroup(t, "2026-11-05")
	in := r.recurInput(t, "2026-11")
	rb := r.createRecurring(t, in)
	if rb.StartMonth != in.StartMonth {
		t.Fatalf("created from %s", rb.StartMonth)
	}
	if err := r.svc.DeleteBill(r.f.ctx, r.jordan, r.group.ID, r.bills(t, rb.ID)[0].id); err != nil {
		t.Fatal(err)
	}
	in.Expected = 95000
	got, err := r.svc.UpdateRecurring(r.f.ctx, r.jordan, r.group.ID, rb.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	if got.StartMonth != in.StartMonth || got.Expected != 95000 {
		t.Fatalf("changed = %+v, want the start month 2026-11", got)
	}
	if n := r.f.scalar(`select count(*) from history where kind = 'recurring.updated' and after::text like '%2026-12%'`); n != 0 {
		t.Fatal("the history says 2026-12")
	}
}
