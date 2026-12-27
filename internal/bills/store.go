package bills

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
)

// ErrNotFound means there is no such bill, or no such due date of it.
var ErrNotFound = errors.New("not found")

// ErrPaid means a one-time bill is paid, so its due date cannot move.
var ErrPaid = errors.New("the bill is paid")

// ErrDateTaken means the bill has another due date on that day.
var ErrDateTaken = errors.New("the bill has another due date on that day")

// Querier is what both a pool and a transaction offer for reads.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Bill is why money moves. AccountID is set for the payment of a loan, card or
// promotion. Expected is nil for a bill with no amount of its own.
//
// MadeThrough is the last date up to which due dates were made. Nil counts as
// today: due dates missed before it are never made.
type Bill struct {
	ID          int64
	Owner       money.PersonID
	AccountID   *int64
	Name        string
	Expected    *money.Cents
	Schedule    Schedule
	MadeThrough *time.Time
	PaidFrom    *int64
	Revision    int64
}

// Due is one date a bill has to be paid by. ScheduledOn is the date the
// bill's schedule gives, and names the due date within its bill. It changes
// only with the bill's schedule: MoveDue and AlignDues set it. On is when it is
// due, the same unless a person changed it for this due date alone.
type Due struct {
	ID, BillID       int64 // ID is 0 for a due date not stored yet
	ScheduledOn, On  time.Time
	Expected, Actual *money.Cents
	Comment          string
	Closed           bool // Paid another way
}

const billColumns = `id, owner_id, account_id, name, expected_cents, repeat, first_on, from_on, stopped_on, made_through,
	paid_from_account_id, revision`

func scanBill(row pgx.Row) (Bill, error) {
	var b Bill
	var owner int64
	err := row.Scan(&b.ID, &owner, &b.AccountID, &b.Name, &b.Expected, &b.Schedule.Repeat, &b.Schedule.First, &b.Schedule.From,
		&b.Schedule.StoppedOn, &b.MadeThrough, &b.PaidFrom, &b.Revision)
	b.Owner = money.PersonID(owner)
	if errors.Is(err, pgx.ErrNoRows) {
		return Bill{}, ErrNotFound
	}
	return b, err
}

// Load reads a bill. A missing one is ErrNotFound.
func Load(ctx context.Context, q Querier, id int64) (Bill, error) {
	b, err := scanBill(q.QueryRow(ctx, `select `+billColumns+` from bills where id = $1`, id))
	if err != nil {
		return Bill{}, fmt.Errorf("load bill %d: %w", id, err)
	}
	return b, nil
}

// Lock reads a bill and locks its row until tx ends. The lock comes after a
// group's and before an account's.
func Lock(ctx context.Context, tx pgx.Tx, id int64) (Bill, error) {
	b, err := scanBill(tx.QueryRow(ctx, `select `+billColumns+` from bills where id = $1 for update`, id))
	if err != nil {
		return Bill{}, fmt.Errorf("lock bill %d: %w", id, err)
	}
	return b, nil
}

// Insert stores a new bill. With MadeThrough nil its due dates are made from
// the first one on.
func Insert(ctx context.Context, tx pgx.Tx, b Bill) (Bill, error) {
	if b.MadeThrough == nil {
		before := b.Schedule.start().AddDate(0, 0, -1)
		b.MadeThrough = &before
	}
	b, err := scanBill(tx.QueryRow(ctx, `
		insert into bills (owner_id, account_id, name, expected_cents, repeat, first_on, from_on, stopped_on, made_through, paid_from_account_id)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) returning `+billColumns,
		int64(b.Owner), b.AccountID, b.Name, b.Expected, b.Schedule.Repeat, b.Schedule.First, b.Schedule.From, b.Schedule.StoppedOn,
		b.MadeThrough, b.PaidFrom))
	if err != nil {
		return Bill{}, fmt.Errorf("insert bill: %w", err)
	}
	return b, nil
}

// Save stores the name, amount, schedule and account of a locked bill and
// raises its revision. It leaves the due dates and MadeThrough: use Reschedule
// for a change that later due dates take.
func Save(ctx context.Context, tx pgx.Tx, b Bill) (Bill, error) {
	saved, err := scanBill(tx.QueryRow(ctx, `
		update bills set name = $2, expected_cents = $3, repeat = $4, first_on = $5, from_on = $6, stopped_on = $7,
			paid_from_account_id = $8, revision = revision + 1
		where id = $1 returning `+billColumns,
		b.ID, b.Name, b.Expected, b.Schedule.Repeat, b.Schedule.First, b.Schedule.From, b.Schedule.StoppedOn, b.PaidFrom))
	if err != nil {
		return Bill{}, fmt.Errorf("save bill %d: %w", b.ID, err)
	}
	return saved, nil
}

const dueColumns = `id, bill_id, scheduled_on, due_on, expected_cents, actual_cents, comment, closed_at is not null`

func scanDue(row pgx.CollectableRow) (Due, error) {
	var d Due
	err := row.Scan(&d.ID, &d.BillID, &d.ScheduledOn, &d.On, &d.Expected, &d.Actual, &d.Comment, &d.Closed)
	return d, err
}

// madeThrough returns b.MadeThrough, or today for a bill without one.
func (b Bill) madeThrough(today time.Time) time.Time {
	if b.MadeThrough == nil {
		return today
	}
	return *b.MadeThrough
}

// Dues returns the bill's due dates that are due from from to to, both
// included, in order: the stored ones, and those its schedule gives after the
// last date they were made through. Deleted ones are left out.
func Dues(ctx context.Context, q Querier, b Bill, today, from, to time.Time) ([]Due, error) {
	rows, err := q.Query(ctx, `select `+dueColumns+` from bill_dues
		where bill_id = $1 and deleted_at is null and due_on between $2 and $3`, b.ID, from, to)
	if err != nil {
		return nil, fmt.Errorf("list due dates of bill %d: %w", b.ID, err)
	}
	out, err := pgx.CollectRows(rows, scanDue)
	if err != nil {
		return nil, fmt.Errorf("list due dates of bill %d: %w", b.ID, err)
	}
	if after := b.madeThrough(today).AddDate(0, 0, 1); after.After(from) {
		from = after
	}
	if later := b.Schedule.Dates(from, to); len(later) > 0 {
		taken, err := scheduled(ctx, q, b.ID)
		if err != nil {
			return nil, err
		}
		for _, on := range later {
			if !slices.ContainsFunc(taken, on.Equal) {
				out = append(out, Due{BillID: b.ID, ScheduledOn: on, On: on, Expected: b.Expected})
			}
		}
	}
	slices.SortFunc(out, func(a, b Due) int {
		return cmp.Or(a.On.Compare(b.On), a.ScheduledOn.Compare(b.ScheduledOn))
	})
	return out, nil
}

// AllDues returns every due date the bill has up to today, those stored for
// later, and the next one its schedule gives, unless a stored one of today or
// later waits to be paid before it. They are in order, and deleted ones are
// left out.
func AllDues(ctx context.Context, q Querier, b Bill, today time.Time) ([]Due, error) {
	var from, to time.Time
	var open *time.Time // the first stored one of today or later not paid
	if err := q.QueryRow(ctx, `select least(min(d.due_on), $2::date), greatest(max(d.due_on), $2::date),
			min(d.due_on) filter (where d.due_on >= $2 and `+unpaid+`)
		from bill_dues d where d.bill_id = $1 and d.deleted_at is null`, b.ID, today).Scan(&from, &to, &open); err != nil {
		return nil, fmt.Errorf("read the range of due dates of bill %d: %w", b.ID, err)
	}
	if start := b.Schedule.start(); start.Before(from) {
		from = start
	}
	taken, err := scheduled(ctx, q, b.ID)
	if err != nil {
		return nil, err
	}
	var next time.Time
	after := today.AddDate(0, 0, -1)
	if made := b.madeThrough(today); made.After(after) {
		after = made
	}
	for on, ok := b.Schedule.Next(after); ok && (open == nil || on.Before(*open)); on, ok = b.Schedule.Next(on) {
		if !slices.ContainsFunc(taken, on.Equal) {
			next = on
			break
		}
	}
	if next.After(to) {
		to = next
	}
	dues, err := Dues(ctx, q, b, today, from, to)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(dues, func(d Due) bool { return d.ID == 0 && d.On.After(today) && !d.On.Equal(next) }), nil
}

// scheduled returns the scheduled dates of the bill's stored due dates, in
// order, deleted ones too.
func scheduled(ctx context.Context, q Querier, billID int64) ([]time.Time, error) {
	rows, err := q.Query(ctx, `select scheduled_on from bill_dues where bill_id = $1 order by scheduled_on`, billID)
	if err != nil {
		return nil, fmt.Errorf("list scheduled dates of bill %d: %w", billID, err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[time.Time])
	if err != nil {
		return nil, fmt.Errorf("list scheduled dates of bill %d: %w", billID, err)
	}
	return out, nil
}

// MakeThrough returns the date through which due dates are made on the day
// today: the end of the month or 7 days ahead, whichever is later, so a charge
// that comes early finds its due date.
func MakeThrough(today time.Time) time.Time {
	end := time.Date(today.Year(), today.Month()+1, 0, 0, 0, 0, 0, time.UTC)
	if week := today.AddDate(0, 0, 7); week.After(end) {
		return week
	}
	return end
}

// MakeDues stores the due dates of a locked bill after the last date they were
// made through, up to through, and moves that date on. It returns how many it
// stored. One stored already, or deleted since, is not made again.
func MakeDues(ctx context.Context, tx pgx.Tx, b Bill, today, through time.Time) (int, error) {
	n := 0
	made := b.madeThrough(today)
	for _, on := range b.Schedule.Dates(made.AddDate(0, 0, 1), through) {
		stored, err := insertDue(ctx, tx, b, on)
		if err != nil {
			return n, err
		}
		if stored {
			n++
		}
	}
	if through.After(made) {
		made = through
	}
	if b.MadeThrough == nil || !made.Equal(*b.MadeThrough) {
		return n, setMadeThrough(ctx, tx, b.ID, made)
	}
	return n, nil
}

func setMadeThrough(ctx context.Context, tx pgx.Tx, billID int64, made time.Time) error {
	if _, err := tx.Exec(ctx, `update bills set made_through = $2 where id = $1`, billID, made); err != nil {
		return fmt.Errorf("move on the due dates of bill %d: %w", billID, err)
	}
	return nil
}

// insertDue stores the due date scheduled on on with the bill's amount. It
// reports false when there is one already.
func insertDue(ctx context.Context, tx pgx.Tx, b Bill, on time.Time) (bool, error) {
	tag, err := tx.Exec(ctx, `insert into bill_dues (bill_id, scheduled_on, due_on, expected_cents) values ($1, $2, $2, $3)
		on conflict (bill_id, scheduled_on) do nothing`, b.ID, on, b.Expected)
	if err != nil {
		return false, fmt.Errorf("make a due date of bill %d: %w", b.ID, err)
	}
	return tag.RowsAffected() == 1, nil
}

// StoreDue returns the due date of a locked bill scheduled on scheduledOn, and
// stores it first when only the schedule gives it. A date the bill is not due
// on, or a deleted due date, is ErrNotFound.
func StoreDue(ctx context.Context, tx pgx.Tx, b Bill, scheduledOn time.Time) (Due, error) {
	if len(b.Schedule.Dates(scheduledOn, scheduledOn)) == 1 {
		if _, err := insertDue(ctx, tx, b, scheduledOn); err != nil {
			return Due{}, err
		}
	}
	rows, err := tx.Query(ctx, `select `+dueColumns+` from bill_dues where bill_id = $1 and scheduled_on = $2 and deleted_at is null`,
		b.ID, scheduledOn)
	if err != nil {
		return Due{}, fmt.Errorf("read a due date of bill %d: %w", b.ID, err)
	}
	d, err := pgx.CollectOneRow(rows, scanDue)
	if errors.Is(err, pgx.ErrNoRows) {
		return Due{}, ErrNotFound
	}
	if err != nil {
		return Due{}, fmt.Errorf("read a due date of bill %d: %w", b.ID, err)
	}
	return d, nil
}

// SaveDue stores the date, amounts, comment and Paid another way of a stored
// due date of a locked bill. by and at say who closed it and when, and stay as
// they are on one closed already.
func SaveDue(ctx context.Context, tx pgx.Tx, d Due, by money.PersonID, at time.Time) error {
	if _, err := tx.Exec(ctx, `update bill_dues set due_on = $2, expected_cents = $3, actual_cents = $4, comment = $5,
			closed_at = case when $6 then coalesce(closed_at, $7) end, closed_by = case when $6 then coalesce(closed_by, $8) end
		where id = $1`, d.ID, d.On, d.Expected, d.Actual, d.Comment, d.Closed, at, int64(by)); err != nil {
		return fmt.Errorf("save due date %d: %w", d.ID, err)
	}
	return nil
}

// unpaid is the SQL test that due date d is not paid: no link, no actual amount
// and not Paid another way.
const unpaid = `d.actual_cents is null and d.closed_at is null and not exists (select 1 from bill_links l where l.bill_due_id = d.id)`

// empty is the SQL test that due date d of bill b, with the amount the bill has
// in the database, holds nothing: it is unpaid, with no comment, split entry,
// or amount or date of its own.
const empty = unpaid + ` and d.comment = '' and d.deleted_at is null
	and d.due_on = d.scheduled_on and d.expected_cents is not distinct from b.expected_cents
	and not exists (select 1 from split_entries e where e.bill_due_id = d.id)`

// AlignDues brings the unpaid due dates of a locked bill that Reschedule keeps,
// because they hold something, in line with a change to the amount expected and
// the schedule next. b is the bill as it was, and Reschedule comes after. Each
// of today or later takes the new amount, unless it has its own, and the day of
// the new first date within its own month, unless it has a date of its own. A
// bill that no longer repeats gives its day only in the month of its date. It
// returns the IDs of those due dates, changed or not. A day that another due
// date has is ErrDateTaken.
func AlignDues(ctx context.Context, tx pgx.Tx, b Bill, expected *money.Cents, next Schedule, today time.Time) ([]int64, error) {
	if b.Schedule.Repeat == Never && next.Repeat == Never {
		return nil, nil // Reschedule moves the one due date.
	}
	rows, err := tx.Query(ctx, `select `+dueColumns+` from bill_dues d
		where d.bill_id = $1 and d.due_on >= $2 and d.deleted_at is null and `+unpaid+`
		  and not exists (select 1 from bills b where b.id = d.bill_id and `+empty+`)
		order by d.scheduled_on`, b.ID, today)
	if err != nil {
		return nil, fmt.Errorf("list due dates to bring in line: %w", err)
	}
	dues, err := pgx.CollectRows(rows, scanDue)
	if err != nil {
		return nil, fmt.Errorf("list due dates to bring in line: %w", err)
	}
	moved := !next.First.Equal(b.Schedule.First) || next.Repeat != b.Schedule.Repeat
	ids := make([]int64, 0, len(dues))
	for _, d := range dues {
		ids = append(ids, d.ID)
		amount := d.Expected
		if sameCents(d.Expected, b.Expected) {
			amount = expected
		}
		on := next.dayIn(d.ScheduledOn)
		if !moved || !d.On.Equal(d.ScheduledOn) || next.Repeat == Never && !on.Equal(next.First) {
			on = d.ScheduledOn
		}
		if !on.Equal(d.ScheduledOn) {
			if err := checkFree(ctx, tx, b.ID, d.ID, on); err != nil {
				return nil, err
			}
		}
		if _, err := tx.Exec(ctx, `update bill_dues set scheduled_on = $2, due_on = due_on + ($2 - scheduled_on), expected_cents = $3
			where id = $1`, d.ID, on, amount); err != nil {
			return nil, fmt.Errorf("bring due date %d in line: %w", d.ID, err)
		}
	}
	return ids, nil
}

func sameCents(a, b *money.Cents) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

// Stop stops a locked bill today. Its unpaid due dates of today or later go,
// whatever else they hold, except one with a split entry: the caller removes
// the entries first. Overdue and paid ones stay.
func Stop(ctx context.Context, tx pgx.Tx, b Bill, today time.Time) (Bill, error) {
	if _, err := tx.Exec(ctx, `delete from bill_dues d where d.bill_id = $1 and d.due_on >= $2 and d.deleted_at is null and `+unpaid+`
		and not exists (select 1 from split_entries e where e.bill_due_id = d.id)`, b.ID, today); err != nil {
		return Bill{}, fmt.Errorf("remove the later due dates of bill %d: %w", b.ID, err)
	}
	b.Schedule.StoppedOn = &today
	return Save(ctx, tx, b)
}

// Delete removes a locked bill with its due dates and its history. The caller
// has checked that none is paid and none has a split entry, and removed its
// splits.
func Delete(ctx context.Context, tx pgx.Tx, id int64) error {
	for _, sql := range []string{
		`delete from bill_history where bill_id = $1`,
		`delete from bill_dues where bill_id = $1`,
		`delete from bills where id = $1`,
	} {
		if _, err := tx.Exec(ctx, sql, id); err != nil {
			return fmt.Errorf("delete bill %d: %w", id, err)
		}
	}
	return nil
}

// HasDue reports whether the bill has a due date scheduled from from to to,
// both included, stored or given by its schedule.
func HasDue(ctx context.Context, q Querier, b Bill, from, to time.Time) (bool, error) {
	if len(b.Schedule.Dates(from, to)) > 0 {
		return true, nil
	}
	var ok bool
	if err := q.QueryRow(ctx, `select exists (select 1 from bill_dues where bill_id = $1 and deleted_at is null
		and scheduled_on between $2 and $3)`, b.ID, from, to).Scan(&ok); err != nil {
		return false, fmt.Errorf("check the due dates of bill %d: %w", b.ID, err)
	}
	return ok, nil
}

// Reschedule changes a locked bill's dates to next and stores the rest of b as
// Save does. The new dates and amount apply to due dates of today or later
// that hold nothing: no link, actual amount, comment, split entry, or amount or
// date of their own, and not Paid another way. Those go, and the schedule gives
// them again. Every other due date stays, and its month or year gets no second
// one. MakeDues then stores what is due.
//
// A bill that does not repeat, before and after, has one due date instead. It
// keeps its ID and what it holds: unpaid, it moves to the new date and takes
// the new amount unless it has its own. The caller brings its split entry in
// line. A stop takes it when it comes on or after the stop and holds nothing.
// A new date is ErrPaid once it has a link or an actual amount or is Paid
// another way, ErrDateTaken on the day of another due date from when the bill
// repeated, and any change is ErrNotFound when the due date is deleted.
func Reschedule(ctx context.Context, tx pgx.Tx, b Bill, next Schedule, today time.Time) (Bill, error) {
	if next.Repeat == Never {
		moved, only, err := rescheduleOnly(ctx, tx, b, next, today)
		if err != nil {
			return Bill{}, err
		}
		if only {
			if next.StoppedOn != nil {
				if _, err := tx.Exec(ctx, `delete from bill_dues d using bills b
					where d.bill_id = $1 and b.id = d.bill_id and d.scheduled_on = $2 and d.due_on >= $3 and d.due_on >= $4 and `+empty,
					b.ID, next.First, *next.StoppedOn, today); err != nil {
					return Bill{}, fmt.Errorf("clear the due date of bill %d: %w", b.ID, err)
				}
			}
			made := *moved.MadeThrough
			if b, err = Save(ctx, tx, moved); err != nil {
				return Bill{}, err
			}
			b.MadeThrough = &made
			return b, nil
		}
		b = moved
	}
	var firstGone *time.Time
	if err := tx.QueryRow(ctx, `
		with gone as (
			delete from bill_dues d using bills b
			where d.bill_id = $1 and b.id = d.bill_id and d.due_on >= $2 and `+empty+`
			returning d.scheduled_on)
		select min(scheduled_on) from gone`, b.ID, today).Scan(&firstGone); err != nil {
		return Bill{}, fmt.Errorf("clear due dates of bill %d: %w", b.ID, err)
	}
	kept, err := scheduled(ctx, tx, b.ID)
	if err != nil {
		return Bill{}, err
	}

	// made is how far the due dates are made for the new schedule: before
	// today, before the first period that lost its due date, and before the
	// first date of a bill that keeps none.
	made := b.madeThrough(today)
	before := func(d time.Time) {
		if d = d.AddDate(0, 0, -1); d.Before(made) {
			made = d
		}
	}
	before(today)
	if firstGone != nil {
		before(next.Repeat.period(*firstGone))
	}
	var lastKept *time.Time
	if len(kept) == 0 {
		before(next.start())
	} else {
		lastKept = &kept[len(kept)-1]
		// The moved schedule starts after the last kept due date. The periods
		// before it with none get theirs now.
		held := func(on time.Time) bool {
			return slices.ContainsFunc(kept, func(k time.Time) bool { return next.Repeat.period(k).Equal(next.Repeat.period(on)) })
		}
		for _, on := range next.Dates(made.AddDate(0, 0, 1), *lastKept) {
			if held(on) {
				continue
			}
			if _, err := insertDue(ctx, tx, b, on); err != nil {
				return Bill{}, err
			}
		}
	}
	b.Schedule = next.Moved(next.First, next.Repeat, lastKept)
	if next.From != nil && (b.Schedule.From == nil || b.Schedule.From.Before(*next.From)) {
		b.Schedule.From = next.From
	}
	if b, err = Save(ctx, tx, b); err != nil {
		return Bill{}, err
	}
	b.MadeThrough = &made
	return b, setMadeThrough(ctx, tx, b.ID, made)
}

// rescheduleOnly gives the one due date of a bill that does not repeat its new
// date and amount, and returns b with the schedule next. It reports false, with
// b as it was, for a bill that repeats now or has no such due date yet.
func rescheduleOnly(ctx context.Context, tx pgx.Tx, b Bill, next Schedule, today time.Time) (Bill, bool, error) {
	var id int64
	var on time.Time
	var deleted, paid bool
	err := tx.QueryRow(ctx, `select d.id, d.scheduled_on, d.deleted_at is not null,
			d.actual_cents is not null or d.closed_at is not null or exists (select 1 from bill_links l where l.bill_due_id = d.id)
		from bill_dues d join bills b on b.id = d.bill_id and b.repeat = 'never' and b.first_on = d.scheduled_on
		where b.id = $1`, b.ID).Scan(&id, &on, &deleted, &paid)
	if errors.Is(err, pgx.ErrNoRows) {
		return b, false, nil
	}
	if err != nil {
		return Bill{}, false, fmt.Errorf("read the due date of bill %d: %w", b.ID, err)
	}
	if deleted {
		return Bill{}, false, ErrNotFound
	}
	if !paid {
		if _, err := tx.Exec(ctx, `update bill_dues d set expected_cents = $2 from bills b
			where d.id = $1 and b.id = d.bill_id and d.expected_cents is not distinct from b.expected_cents`, id, b.Expected); err != nil {
			return Bill{}, false, fmt.Errorf("change the amount of due date %d: %w", id, err)
		}
	}
	if paid && !next.First.Equal(on) {
		return Bill{}, false, ErrPaid
	}
	if b, err = MoveDue(ctx, tx, b, id, next.First, today); err != nil {
		return Bill{}, false, err
	}
	b.Schedule.StoppedOn = next.StoppedOn
	return b, true, nil
}

// MoveDue moves the one due date of a locked bill that does not repeat, due
// date dueID, to the day on. It returns b with that date as its first, for the
// caller to Save. A day that another due date of the bill has is ErrDateTaken.
func MoveDue(ctx context.Context, tx pgx.Tx, b Bill, dueID int64, on, today time.Time) (Bill, error) {
	if err := checkFree(ctx, tx, b.ID, dueID, on); err != nil {
		return Bill{}, err
	}
	if _, err := tx.Exec(ctx, `update bill_dues set scheduled_on = $2, due_on = $2 where id = $1`, dueID, on); err != nil {
		return Bill{}, fmt.Errorf("move due date %d: %w", dueID, err)
	}
	made := b.madeThrough(today)
	if on.After(made) {
		made = on
	}
	b.Schedule.First, b.Schedule.From, b.MadeThrough = on, nil, &made
	return b, setMadeThrough(ctx, tx, b.ID, made)
}

// checkFree is ErrDateTaken when a due date of the bill other than dueID is
// scheduled on on.
func checkFree(ctx context.Context, tx pgx.Tx, billID, dueID int64, on time.Time) error {
	var taken bool
	if err := tx.QueryRow(ctx, `select exists (select 1 from bill_dues where bill_id = $1 and scheduled_on = $2 and id <> $3)`,
		billID, on, dueID).Scan(&taken); err != nil {
		return fmt.Errorf("check the due dates of bill %d: %w", billID, err)
	}
	if taken {
		return ErrDateTaken
	}
	return nil
}
