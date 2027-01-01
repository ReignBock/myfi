package bills

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/testdb"
)

// store is a fresh database with Jordan, who owns every bill.
type store struct {
	t      *testing.T
	db     *pgxpool.Pool
	jordan money.PersonID
}

func newStore(t *testing.T) store {
	t.Helper()
	s := store{t: t, db: testdb.New(t)}
	var id int64
	s.scan(&id, `insert into people (sub, display_name) values ('jordan', 'Jordan') returning id`)
	s.jordan = money.PersonID(id)
	return s
}

func (s store) scan(dest any, sql string, args ...any) {
	s.t.Helper()
	if err := s.db.QueryRow(context.Background(), sql, args...).Scan(dest); err != nil {
		s.t.Fatalf("%s: %v", sql, err)
	}
}

func (s store) exec(sql string, args ...any) {
	s.t.Helper()
	if _, err := s.db.Exec(context.Background(), sql, args...); err != nil {
		s.t.Fatalf("%s: %v", sql, err)
	}
}

func (s store) tx(fn func(tx pgx.Tx) error) {
	s.t.Helper()
	if err := pgx.BeginFunc(context.Background(), s.db, fn); err != nil {
		s.t.Fatal(err)
	}
}

func cents(c money.Cents) *money.Cents { return &c }

func (s store) insert(b Bill) Bill {
	s.t.Helper()
	b.Owner = s.jordan
	if b.Name == "" {
		b.Name = "Phone"
	}
	s.tx(func(tx pgx.Tx) (err error) {
		b, err = Insert(context.Background(), tx, b)
		return err
	})
	return b
}

// monthly is a $65 bill due monthly from first.
func (s store) monthly(first string) Bill {
	s.t.Helper()
	return s.insert(Bill{Expected: cents(6500), Schedule: Schedule{First: date(first), Repeat: Monthly}})
}

// run makes the bill's due dates on the day today and returns how many.
func (s store) run(id int64, today string) int {
	s.t.Helper()
	var n int
	s.tx(func(tx pgx.Tx) error {
		b, err := Lock(context.Background(), tx, id)
		if err != nil {
			return err
		}
		n, err = MakeDues(context.Background(), tx, b, date(today), MakeThrough(date(today)))
		return err
	})
	return n
}

// reschedule changes the bill on the day today: its amount to expected and
// its dates to next.
func (s store) reschedule(id int64, expected money.Cents, next Schedule, today string) Bill {
	s.t.Helper()
	var b Bill
	s.tx(func(tx pgx.Tx) (err error) {
		if b, err = Lock(context.Background(), tx, id); err != nil {
			return err
		}
		b.Expected = &expected
		b, err = Reschedule(context.Background(), tx, b, next, date(today), time.Time{}, nil)
		return err
	})
	return b
}

// dues returns what Dues gives, each as "date amount", with "new" when the
// due date is not stored.
func (s store) dues(id int64, today, from, to string) []string {
	s.t.Helper()
	b, err := Load(context.Background(), s.db, id)
	if err != nil {
		s.t.Fatal(err)
	}
	got, err := Dues(context.Background(), s.db, b, date(today), date(from), date(to))
	if err != nil {
		s.t.Fatal(err)
	}
	out := []string{}
	for _, d := range got {
		text := fmt.Sprintf("%s %d", d.On.Format(time.DateOnly), *d.Expected)
		if d.ID == 0 {
			text += " new"
		}
		out = append(out, text)
	}
	return out
}

func (s store) want(got []string, want ...string) {
	s.t.Helper()
	if !slices.Equal(got, want) {
		s.t.Fatalf("due dates = %q, want %q", got, want)
	}
}

func (s store) stored(id int64) []string {
	s.t.Helper()
	var out []string
	s.scan(&out, `select coalesce(array_agg(to_char(scheduled_on, 'YYYY-MM-DD') order by scheduled_on), '{}') from bill_dues where bill_id = $1`, id)
	return out
}

func TestInsertLoadAndSave(t *testing.T) {
	s := newStore(t)
	var account int64
	s.scan(&account, `insert into accounts (owner_id, bank_name, name, kind, manual) values ($1, '', 'Checking', 'checking', true) returning id`, int64(s.jordan))
	b := s.insert(Bill{Name: "Rent", Expected: cents(185000), PaidFrom: &account,
		Schedule: Schedule{First: date("2026-08-31"), Repeat: Monthly, From: dayPtr("2026-09-01")}})
	got, err := Load(context.Background(), s.db, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID == 0 || got.Owner != s.jordan || got.Name != "Rent" || *got.Expected != 185000 || *got.PaidFrom != account || got.AccountID != nil ||
		!got.Schedule.First.Equal(date("2026-08-31")) || got.Schedule.Repeat != Monthly || got.Schedule.StoppedOn != nil ||
		got.Schedule.From == nil || !got.Schedule.From.Equal(date("2026-09-01")) || got.Revision != 0 {
		t.Fatalf("bill = %+v", got)
	}
	// Nothing is made yet, so making starts at the first due date.
	if got.MadeThrough == nil || !got.MadeThrough.Equal(date("2026-08-31")) {
		t.Fatalf("made through = %v, want 2026-08-31", got.MadeThrough)
	}
	got.Name, got.PaidFrom, got.Schedule.StoppedOn = "Lease", nil, dayPtr("2026-12-01")
	s.tx(func(tx pgx.Tx) (err error) {
		got, err = Save(context.Background(), tx, got)
		return err
	})
	if got.Name != "Lease" || got.PaidFrom != nil || got.Schedule.StoppedOn == nil || got.Schedule.From == nil || got.Revision != 1 {
		t.Fatalf("saved = %+v", got)
	}
	if _, err := Load(context.Background(), s.db, b.ID+1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing bill: %v", err)
	}
}

func TestMakeDuesOnce(t *testing.T) {
	s := newStore(t)
	b := s.monthly("2026-10-10")
	if n := s.run(b.ID, "2026-12-26"); n != 3 {
		t.Fatalf("made %d, want 3", n)
	}
	if n := s.run(b.ID, "2026-12-26"); n != 0 {
		t.Fatalf("made %d the second time", n)
	}
	s.want(s.stored(b.ID), "2026-10-10", "2026-11-10", "2026-12-10")
	// The next one is read before it is stored.
	s.want(s.dues(b.ID, "2026-12-26", "2026-12-01", "2027-01-31"), "2026-12-10 6500", "2027-01-10 6500 new")
}

func TestMakeThrough(t *testing.T) {
	for today, want := range map[string]string{
		"2026-12-01": "2026-12-31",
		"2026-12-24": "2026-12-31",
		"2026-12-26": "2027-01-02",
		"2027-02-21": "2027-02-28",
		"2027-02-22": "2027-03-01",
	} {
		if got := MakeThrough(date(today)).Format(time.DateOnly); got != want {
			t.Errorf("MakeThrough(%s) = %s, want %s", today, got, want)
		}
	}
}

func TestDeletedDueIsNotMadeAgain(t *testing.T) {
	s := newStore(t)
	b := s.monthly("2026-10-10")
	s.run(b.ID, "2026-11-20")
	s.exec(`update bill_dues set deleted_at = now() where bill_id = $1 and scheduled_on = '2026-11-10'`, b.ID)
	s.exec(`update bills set made_through = '2026-09-30' where id = $1`, b.ID)
	s.want(s.dues(b.ID, "2026-11-20", "2026-10-01", "2026-12-31"), "2026-10-10 6500", "2026-12-10 6500 new")
	if n := s.run(b.ID, "2026-11-20"); n != 0 {
		t.Fatalf("made %d", n)
	}
	s.want(s.dues(b.ID, "2026-11-20", "2026-10-01", "2026-11-30"), "2026-10-10 6500")
	s.tx(func(tx pgx.Tx) error {
		if _, err := StoreDue(context.Background(), tx, b, date("2026-11-10")); !errors.Is(err, ErrNotFound) {
			t.Errorf("store a deleted due date: %v", err)
		}
		return nil
	})
}

// TestConvertedBillKeepsMissedDatesUnmade: made_through null counts as today,
// so the dates between the one a late bill waits on and today stay unmade.
func TestConvertedBillKeepsMissedDatesUnmade(t *testing.T) {
	s := newStore(t)
	b := s.monthly("2026-10-10")
	s.exec(`insert into bill_dues (bill_id, scheduled_on, due_on, expected_cents) values ($1, '2026-10-10', '2026-10-10', 6500)`, b.ID)
	s.exec(`update bills set made_through = null where id = $1`, b.ID)
	s.want(s.dues(b.ID, "2026-12-26", "2026-10-01", "2027-01-31"), "2026-10-10 6500", "2027-01-10 6500 new")
	if n := s.run(b.ID, "2026-12-26"); n != 0 {
		t.Fatalf("made %d", n)
	}
	s.want(s.stored(b.ID), "2026-10-10")
	var made time.Time
	s.scan(&made, `select made_through from bills where id = $1`, b.ID)
	if !made.Equal(date("2027-01-02")) {
		t.Fatalf("made through = %s, want 2027-01-02", made)
	}
	if n := s.run(b.ID, "2027-01-05"); n != 1 {
		t.Fatalf("made %d in January, want 1", n)
	}
	s.want(s.stored(b.ID), "2026-10-10", "2027-01-10")
}

func TestStoreDue(t *testing.T) {
	s := newStore(t)
	b := s.monthly("2026-10-10")
	s.tx(func(tx pgx.Tx) error {
		ctx := context.Background()
		first, err := StoreDue(ctx, tx, b, date("2027-03-10"))
		if err != nil {
			return err
		}
		if first.ID == 0 || first.BillID != b.ID || !first.On.Equal(date("2027-03-10")) || !first.ScheduledOn.Equal(first.On) ||
			*first.Expected != 6500 || first.Actual != nil || first.Closed {
			t.Errorf("due date = %+v", first)
		}
		again, err := StoreDue(ctx, tx, b, date("2027-03-10"))
		if err != nil || again.ID != first.ID {
			t.Errorf("stored twice: %+v, %v", again, err)
		}
		if _, err := StoreDue(ctx, tx, b, date("2027-03-11")); !errors.Is(err, ErrNotFound) {
			t.Errorf("not a due date of the bill: %v", err)
		}
		return nil
	})
}

// TestRescheduleAfterThisMonthWasPaid: moving the day from the 5th to the 20th
// gives a month that was paid no second due date.
func TestRescheduleAfterThisMonthWasPaid(t *testing.T) {
	s := newStore(t)
	b := s.monthly("2026-11-05")
	s.run(b.ID, "2026-12-08")
	s.exec(`update bill_dues set actual_cents = 6500 where bill_id = $1`, b.ID)
	got := s.reschedule(b.ID, 6500, Schedule{First: date("2026-11-20"), Repeat: Monthly}, "2026-12-08")
	if next, ok := got.Schedule.Next(date("2026-12-08")); !ok || !next.Equal(date("2027-01-20")) {
		t.Fatalf("next = %v, want 2027-01-20", next)
	}
	s.run(b.ID, "2026-12-26")
	s.want(s.dues(b.ID, "2026-12-26", "2026-11-01", "2027-02-28"),
		"2026-11-05 6500", "2026-12-05 6500", "2027-01-20 6500 new", "2027-02-20 6500 new")
}

// TestRescheduleKeepsWhatIsTouched: an untouched later due date takes the new
// amount and day. One that is earlier, or holds something, keeps its own.
func TestRescheduleKeepsWhatIsTouched(t *testing.T) {
	for name, touch := range map[string]string{
		"amount":            `update bill_dues set expected_cents = 7000 where bill_id = $1 and scheduled_on = '2027-02-10'`,
		"date":              `update bill_dues set due_on = '2027-02-12' where bill_id = $1 and scheduled_on = '2027-02-10'`,
		"comment":           `update bill_dues set comment = 'New plan' where bill_id = $1 and scheduled_on = '2027-02-10'`,
		"actual amount":     `update bill_dues set actual_cents = 6500 where bill_id = $1 and scheduled_on = '2027-02-10'`,
		"paid another way":  `update bill_dues set closed_at = now() where bill_id = $1 and scheduled_on = '2027-02-10'`,
		"deleted":           `update bill_dues set deleted_at = now() where bill_id = $1 and scheduled_on = '2027-02-10'`,
		"linked":            `insert into bill_links (bill_due_id, linked_by, snap_posted_on, snap_amount_cents, snap_description, snap_account_name) select d.id, b.owner_id, '2027-02-01', -6500, 'Phone', 'Checking' from bill_dues d join bills b on b.id = d.bill_id where b.id = $1 and d.scheduled_on = '2027-02-10'`,
		"made into a split": `with g as (insert into split_groups (name) values ('Home') returning id), t as (insert into bill_types (group_id, name) select id, 'Phone' from g returning id, group_id) insert into split_entries (group_id, bill_type_id, payee, payer_id, bill_date, month, expected_cents, bill_due_id) select t.group_id, t.id, 'Phone', b.owner_id, d.due_on, '2027-02-01', 6500, d.id from t, bill_dues d join bills b on b.id = d.bill_id where b.id = $1 and d.scheduled_on = '2027-02-10'`,
	} {
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			b := s.monthly("2026-12-10")
			s.run(b.ID, "2027-01-05")
			s.tx(func(tx pgx.Tx) error {
				_, err := StoreDue(context.Background(), tx, b, date("2027-02-10"))
				return err
			})
			s.exec(touch, b.ID)
			s.reschedule(b.ID, 8000, Schedule{First: date("2026-12-15"), Repeat: Monthly}, "2027-01-05")
			s.run(b.ID, "2027-01-05")
			// December is past and February is touched. January moves, and
			// March follows February.
			s.want(s.stored(b.ID), "2026-12-10", "2027-01-15", "2027-02-10")
			s.want(s.dues(b.ID, "2027-01-05", "2026-12-01", "2027-01-31"), "2026-12-10 6500", "2027-01-15 8000")
			s.want(s.dues(b.ID, "2027-01-05", "2027-03-01", "2027-03-31"), "2027-03-15 8000 new")
		})
	}
}

// TestRescheduleToAnEarlierDay: a day moved back in a month still unpaid gives
// that month its due date, though it has passed.
func TestRescheduleToAnEarlierDay(t *testing.T) {
	s := newStore(t)
	b := s.monthly("2026-11-20")
	s.run(b.ID, "2026-12-10")
	s.reschedule(b.ID, 6500, Schedule{First: date("2026-11-05"), Repeat: Monthly}, "2026-12-10")
	s.run(b.ID, "2026-12-10")
	s.want(s.stored(b.ID), "2026-11-20", "2026-12-05")
}

// TestRescheduleBeforeAnyDueDate: a bill with nothing stored takes a new
// first date, also one that due dates were made past already.
func TestRescheduleBeforeAnyDueDate(t *testing.T) {
	for _, to := range []string{"2026-12-30", "2026-12-20"} {
		s := newStore(t)
		b := s.insert(Bill{Expected: cents(6500), Schedule: Schedule{First: date("2027-01-20"), Repeat: Never}})
		s.run(b.ID, "2026-12-26")
		s.want(s.stored(b.ID))
		s.reschedule(b.ID, 6500, Schedule{First: date(to), Repeat: Never}, "2026-12-26")
		s.run(b.ID, "2026-12-26")
		s.want(s.stored(b.ID), to)
	}
}

// TestRescheduleToStop: stopping a bill takes its untouched later due dates
// and keeps the overdue one.
func TestRescheduleToStop(t *testing.T) {
	s := newStore(t)
	b := s.monthly("2026-11-28")
	s.run(b.ID, "2026-12-26")
	next := b.Schedule
	next.StoppedOn = dayPtr("2026-12-26")
	s.reschedule(b.ID, 6500, next, "2026-12-26")
	s.run(b.ID, "2027-03-01")
	s.want(s.dues(b.ID, "2027-03-01", "2026-11-01", "2027-06-30"), "2026-11-28 6500")
}

// TestRescheduleOneTimeBill: a bill that does not repeat has one due date. A
// new date moves it while it is unpaid, and is refused once it is paid.
func TestRescheduleOneTimeBill(t *testing.T) {
	const entry = `with g as (insert into split_groups (name) values ('Home') returning id), t as (insert into bill_types (group_id, name) select id, 'Repairs' from g returning id, group_id) insert into split_entries (group_id, bill_type_id, payee, payer_id, bill_date, month, expected_cents, bill_due_id) select t.group_id, t.id, 'Plumber', b.owner_id, d.due_on, '2026-12-01', 6500, d.id from t, bill_dues d join bills b on b.id = d.bill_id where b.id = $1`
	const link = `insert into bill_links (bill_due_id, linked_by, snap_posted_on, snap_amount_cents, snap_description, snap_account_name) select d.id, b.owner_id, '2026-12-20', -6500, 'Plumber', 'Checking' from bill_dues d join bills b on b.id = d.bill_id where b.id = $1`
	for name, c := range map[string]struct {
		first, touch string
		paid         bool
	}{
		"untouched":        {"2026-12-30", `select $1::bigint`, false},
		"with an entry":    {"2026-12-30", entry, false},
		"with a comment":   {"2026-12-30", `update bill_dues set comment = 'Sink' where bill_id = $1`, false},
		"with its name":    {"2026-12-30", `update bill_dues set name = 'Drain' where bill_id = $1`, false},
		"overdue":          {"2026-12-20", entry, false},
		"paid":             {"2026-12-30", `update bill_dues set actual_cents = 6500 where bill_id = $1`, true},
		"linked":           {"2026-12-30", link, true},
		"paid another way": {"2026-12-20", `update bill_dues set closed_at = now() where bill_id = $1`, true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			for _, to := range []string{"2026-12-28", "2027-01-02", "2027-02-10"} {
				s := newStore(t)
				b := s.insert(Bill{Name: "Plumber", Expected: cents(6500), Schedule: Schedule{First: date(c.first), Repeat: Never}})
				s.run(b.ID, "2026-12-26")
				s.exec(c.touch, b.ID)
				kept := func() string {
					var out string
					s.scan(&out, `select concat_ws(' ', id, name, comment) from bill_dues where bill_id = $1 and deleted_at is null`, b.ID)
					return out
				}
				before := kept()
				err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
					b, err := Lock(ctx, tx, b.ID)
					if err != nil {
						return err
					}
					b.Expected = cents(7000)
					_, err = Reschedule(ctx, tx, b, Schedule{First: date(to), Repeat: Never}, date("2026-12-26"), time.Time{}, nil)
					return err
				})
				want := to
				if c.paid {
					want = c.first
				}
				if c.paid != errors.Is(err, ErrPaid) || !c.paid && err != nil {
					t.Fatalf("move to %s: %v", to, err)
				}
				s.run(b.ID, "2026-12-26")
				s.run(b.ID, "2027-02-20")
				s.want(s.stored(b.ID), want)
				var on time.Time
				var amount int64
				s.scan(&on, `select due_on from bill_dues where bill_id = $1`, b.ID)
				s.scan(&amount, `select expected_cents from bill_dues where bill_id = $1`, b.ID)
				if after := kept(); after != before || !on.Equal(date(want)) || (amount == 7000) == c.paid {
					t.Fatalf("due date = %q on %s of %d, want %q on %s", after, on, amount, before, want)
				}
			}
		})
	}
}

// TestRescheduleToStopOneTimeBill: stopping a bill that does not repeat takes
// its due date when that comes on or after the stop and holds nothing. One it
// keeps has the same ID, and one it takes is never made again.
func TestRescheduleToStopOneTimeBill(t *testing.T) {
	for name, c := range map[string]struct {
		first, stop, touch string
		kept               bool
	}{
		"due after the stop":      {"2026-12-30", "2026-12-26", "", false},
		"due before a later stop": {"2026-12-30", "2027-01-10", "", true},
		"overdue":                 {"2026-12-20", "2026-12-26", "", true},
		"with a comment":          {"2026-12-30", "2026-12-26", `comment = 'Sink'`, true},
		"paid":                    {"2026-12-30", "2026-12-26", `actual_cents = 6500`, true},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			b := s.insert(Bill{Expected: cents(6500), Schedule: Schedule{First: date(c.first), Repeat: Never}})
			s.run(b.ID, "2026-12-26")
			if c.touch != "" {
				s.exec(`update bill_dues set `+c.touch+` where bill_id = $1`, b.ID)
			}
			ids := func() (out []int64) {
				s.scan(&out, `select coalesce(array_agg(id), '{}') from bill_dues where bill_id = $1`, b.ID)
				return out
			}
			want := ids()
			if !c.kept {
				want = []int64{}
			}
			next := b.Schedule
			next.StoppedOn = dayPtr(c.stop)
			if got := s.reschedule(b.ID, 6500, next, "2026-12-26"); got.Schedule.StoppedOn == nil {
				t.Fatalf("bill = %+v, want it stopped", got)
			}
			s.run(b.ID, "2026-12-26")
			s.run(b.ID, "2027-02-20")
			if got := ids(); !slices.Equal(got, want) {
				t.Fatalf("due dates = %v, want %v", got, want)
			}
		})
	}
}

// TestRescheduleOneTimeBillSameDate: a paid bill still takes a change that
// leaves its date.
func TestRescheduleOneTimeBillSameDate(t *testing.T) {
	s := newStore(t)
	b := s.insert(Bill{Expected: cents(6500), Schedule: Schedule{First: date("2026-12-20"), Repeat: Never}})
	s.run(b.ID, "2026-12-26")
	s.exec(`update bill_dues set actual_cents = 6500 where bill_id = $1`, b.ID)
	if got := s.reschedule(b.ID, 7000, b.Schedule, "2026-12-26"); *got.Expected != 7000 {
		t.Fatalf("bill = %+v", got)
	}
	s.run(b.ID, "2026-12-26")
	s.want(s.dues(b.ID, "2026-12-26", "2026-01-01", "2027-12-31"), "2026-12-20 6500")
}

// TestRescheduleToAndFromNever: a change of repeat keeps the due date that
// holds something and goes on after it.
func TestRescheduleToAndFromNever(t *testing.T) {
	s := newStore(t)
	b := s.insert(Bill{Expected: cents(6500), Schedule: Schedule{First: date("2026-12-30"), Repeat: Never}})
	s.run(b.ID, "2026-12-26")
	s.exec(`update bill_dues set comment = 'First' where bill_id = $1`, b.ID)
	s.reschedule(b.ID, 6500, Schedule{First: date("2026-12-31"), Repeat: Monthly}, "2026-12-26")
	s.run(b.ID, "2027-01-05")
	s.want(s.stored(b.ID), "2026-12-30", "2027-01-31")
	s.reschedule(b.ID, 6500, Schedule{First: date("2027-02-15"), Repeat: Never}, "2027-01-05")
	s.run(b.ID, "2027-02-20")
	s.want(s.stored(b.ID), "2026-12-30", "2027-02-15")
	// Its one due date still to come moves. The kept one of December stays.
	s.reschedule(b.ID, 6500, Schedule{First: date("2027-02-18"), Repeat: Never}, "2027-02-20")
	s.want(s.stored(b.ID), "2026-12-30", "2027-02-18")
	s.tx(func(tx pgx.Tx) error {
		b, err := Lock(context.Background(), tx, b.ID)
		if err != nil {
			return err
		}
		if _, err := Reschedule(context.Background(), tx, b, Schedule{First: date("2026-12-30"), Repeat: Never}, date("2027-02-20"), time.Time{}, nil); !errors.Is(err, ErrDateTaken) {
			t.Errorf("move onto another due date: %v", err)
		}
		return nil
	})
}

// TestAlignDues: an upcoming due date takes the new day in its own month or
// year, when that day is today or later and not before the new first date. It
// takes the new amount either way.
func TestAlignDues(t *testing.T) {
	for name, c := range map[string]struct {
		repeat Repeat // of the bill, due on December 28
		next   Schedule
		want   []string // the due dates up to a year later
	}{
		"monthly":                {Monthly, Schedule{First: date("2026-11-30"), Repeat: Monthly}, []string{"2026-12-30 7000", "2027-01-30 7000 new"}},
		"monthly, passed day":    {Monthly, Schedule{First: date("2026-12-02"), Repeat: Monthly}, []string{"2026-12-28 7000", "2027-01-02 7000 new"}},
		"monthly, later first":   {Monthly, Schedule{First: date("2027-01-02"), Repeat: Monthly}, []string{"2026-12-28 7000", "2027-01-02 7000 new"}},
		"monthly, months later":  {Monthly, Schedule{First: date("2027-02-05"), Repeat: Monthly}, []string{"2026-12-28 7000"}},
		"yearly":                 {Yearly, Schedule{First: date("2026-12-30"), Repeat: Yearly}, []string{"2026-12-30 7000"}},
		"yearly, passed day":     {Yearly, Schedule{First: date("2026-11-30"), Repeat: Yearly}, []string{"2026-12-28 7000"}},
		"to yearly":              {Monthly, Schedule{First: date("2026-12-31"), Repeat: Yearly}, []string{"2026-12-31 7000"}},
		"from never":             {Never, Schedule{First: date("2026-12-29"), Repeat: Monthly}, []string{"2026-12-29 7000", "2027-01-29 7000 new"}},
		"from never, passed day": {Never, Schedule{First: date("2026-12-05"), Repeat: Monthly}, []string{"2026-12-28 7000", "2027-01-05 7000 new"}},
	} {
		for _, touch := range []string{"", `update bill_dues set comment = 'Call them' where bill_id = $1`} {
			t.Run(name+" "+touch, func(t *testing.T) {
				s := newStore(t)
				b := s.insert(Bill{Expected: cents(6500), Schedule: Schedule{First: date("2026-12-28"), Repeat: c.repeat}})
				s.run(b.ID, "2026-12-26")
				if touch != "" {
					s.exec(touch, b.ID)
				}
				s.tx(func(tx pgx.Tx) error {
					ctx, today := context.Background(), date("2026-12-26")
					b, err := Lock(ctx, tx, b.ID)
					if err != nil {
						return err
					}
					ids, err := AlignDues(ctx, tx, b, cents(7000), c.next, today, time.Time{}, nil)
					if err != nil {
						return err
					}
					b.Expected = cents(7000)
					_, err = Reschedule(ctx, tx, b, c.next, today, time.Time{}, ids)
					return err
				})
				s.want(s.dues(b.ID, "2026-12-26", "2026-12-01", "2027-01-31"), c.want...)
			})
		}
	}
}

// TestAlignDuesKeepsOne: a bill that becomes yearly keeps one upcoming due date
// that holds nothing, also when one of the year is paid.
func TestAlignDuesKeepsOne(t *testing.T) {
	s := newStore(t)
	b := s.monthly("2026-11-28")
	s.run(b.ID, "2026-12-26")
	s.exec(`update bill_dues set actual_cents = 6500 where bill_id = $1 and scheduled_on = '2026-11-28'`, b.ID)
	// January is stored ahead and holds nothing, so it goes.
	s.tx(func(tx pgx.Tx) error {
		_, err := StoreDue(context.Background(), tx, b, date("2027-01-28"))
		return err
	})
	s.tx(func(tx pgx.Tx) error {
		ctx, today := context.Background(), date("2026-12-26")
		b, err := Lock(ctx, tx, b.ID)
		if err != nil {
			return err
		}
		next := Schedule{First: date("2026-12-30"), Repeat: Yearly}
		ids, err := AlignDues(ctx, tx, b, cents(6500), next, today, time.Time{}, nil)
		if err != nil {
			return err
		}
		_, err = Reschedule(ctx, tx, b, next, today, time.Time{}, ids)
		return err
	})
	s.run(b.ID, "2026-12-26")
	s.want(s.dues(b.ID, "2026-12-26", "2026-01-01", "2027-12-31"), "2026-11-28 6500", "2026-12-30 6500", "2027-12-30 6500 new")
}

// TestAllDues: a bill has every due date up to today, stored or not, and the
// next one, unless a stored one waits before it. A deleted date is passed over.
func TestAllDues(t *testing.T) {
	s := newStore(t)
	b := s.monthly("2026-10-20")
	s.run(b.ID, "2026-10-10")
	all := func(today string, want ...string) {
		t.Helper()
		b, err := Load(context.Background(), s.db, b.ID)
		if err != nil {
			t.Fatal(err)
		}
		dues, err := AllDues(context.Background(), s.db, b, date(today), time.Time{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for _, d := range dues {
			got = append(got, d.On.Format(time.DateOnly))
		}
		s.want(got, want...)
	}
	all("2026-10-10", "2026-10-20")
	all("2026-12-26", "2026-10-20", "2026-11-20", "2026-12-20", "2027-01-20")
	s.exec(`insert into bill_dues (bill_id, scheduled_on, due_on, deleted_at) values ($1, '2027-01-20', '2027-01-20', now())`, b.ID)
	all("2026-12-26", "2026-10-20", "2026-11-20", "2026-12-20", "2027-02-20")
	s.exec(`insert into bill_dues (bill_id, scheduled_on, due_on, expected_cents) values ($1, '2027-04-20', '2027-04-20', 100)`, b.ID)
	all("2026-12-26", "2026-10-20", "2026-11-20", "2026-12-20", "2027-02-20", "2027-04-20")
	s.exec(`update bill_dues set scheduled_on = '2027-02-20', due_on = '2027-02-20' where bill_id = $1 and scheduled_on = '2027-04-20'`, b.ID)
	all("2026-12-26", "2026-10-20", "2026-11-20", "2026-12-20", "2027-02-20")
}
