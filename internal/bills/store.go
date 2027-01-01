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

// ErrDateRemoved means a person removed the bill's due date on that day.
var ErrDateRemoved = errors.New("the due date on that day was removed")

// ErrKept means a change would reach a due date it has to keep.
var ErrKept = errors.New("the due date may not change")

// ErrPrivate means a change would share a due date from before the bill's split
// that holds something.
var ErrPrivate = errors.New("the due date is not split")

// Querier is what both a pool and a transaction offer for reads.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Bill is why money moves. AccountID is set for the payment of a loan, card or
// promotion. Such a bill has the name and Paid from of its account, and its
// schedule only says its day: the account's amounts due are its due dates, and
// this package gives only those that are stored. Expected is nil for a bill with
// no amount of its own.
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
	// Currency is what its amount is in without an account, empty for US
	// dollars. With an account, or a split, CurrencySQL says it.
	Currency string
	Revision int64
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
	// Currency is what its amounts are in, empty for the bill's. A paid one keeps
	// its own when the bill gets another.
	Currency string
	// Unshared says it stays out of the splits of its bill. For a member who took its
	// split entry out, it is the owner's alone until they start another split that
	// covers it. A month of an account's payment that another bill has stays out for
	// good.
	Unshared bool
}

// NameSQL is the name of bill b: the account's for the payment of an account,
// as it is now, else its own.
const NameSQL = `coalesce((select left(coalesce(a.display_name, a.name), 80) from accounts a where a.id = b.account_id), b.name)`

const billColumns = `b.id, b.owner_id, b.account_id, ` + NameSQL + `, b.expected_cents, b.repeat, b.first_on, b.due_day, b.from_on, b.stopped_on, b.made_through,
	case when b.account_id is null then b.paid_from_account_id
		else (select x.paid_from_account_id from account_details x where x.account_id = b.account_id) end, coalesce(b.currency, ''), b.revision`

func scanBill(row pgx.Row) (Bill, error) {
	var b Bill
	var owner int64
	err := row.Scan(&b.ID, &owner, &b.AccountID, &b.Name, &b.Expected, &b.Schedule.Repeat, &b.Schedule.First, &b.Schedule.Day, &b.Schedule.From,
		&b.Schedule.StoppedOn, &b.MadeThrough, &b.PaidFrom, &b.Currency, &b.Revision)
	b.Owner = money.PersonID(owner)
	if errors.Is(err, pgx.ErrNoRows) {
		return Bill{}, ErrNotFound
	}
	return b, err
}

// Load reads a bill. A missing one is ErrNotFound.
func Load(ctx context.Context, q Querier, id int64) (Bill, error) {
	b, err := scanBill(q.QueryRow(ctx, `select `+billColumns+` from bills b where b.id = $1`, id))
	if err != nil {
		return Bill{}, fmt.Errorf("load bill %d: %w", id, err)
	}
	return b, nil
}

// Lock reads a bill and locks its row until tx ends. The lock comes after a
// group's and before an account's.
func Lock(ctx context.Context, tx pgx.Tx, id int64) (Bill, error) {
	b, err := scanBill(tx.QueryRow(ctx, `select `+billColumns+` from bills b where b.id = $1 for update of b`, id))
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
		insert into bills as b (owner_id, account_id, name, expected_cents, repeat, first_on, due_day, from_on, stopped_on, made_through, paid_from_account_id)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) returning `+billColumns,
		int64(b.Owner), b.AccountID, b.Name, b.Expected, b.Schedule.Repeat, b.Schedule.First, b.Schedule.DueDay(), b.Schedule.From, b.Schedule.StoppedOn,
		b.MadeThrough, b.PaidFrom))
	if err != nil {
		return Bill{}, fmt.Errorf("insert bill: %w", err)
	}
	return b, nil
}

// Save stores the name, amount, schedule and account of a locked bill and
// raises its revision. It leaves MadeThrough and the due dates: use Reschedule
// for a change that later due dates take. The amount is in the currency of the
// account it is saved with, or without one in b.Currency. When that is another
// than before, the unpaid due dates take the amount.
func Save(ctx context.Context, tx pgx.Tx, b Bill) (Bill, error) {
	var saved Bill
	err := revalue(ctx, tx, []int64{b.ID}, true, func() (err error) {
		saved, err = scanBill(tx.QueryRow(ctx, `
		update bills b set name = $2, expected_cents = $3, repeat = $4, first_on = $5, from_on = $6, stopped_on = $7,
			paid_from_account_id = case when account_id is null then $8::bigint end,
			currency = case when $8::bigint is null then nullif(nullif($9, ''), 'USD') end, due_day = $10, revision = revision + 1
		where id = $1 returning `+billColumns,
			b.ID, b.Name, b.Expected, b.Schedule.Repeat, b.Schedule.First, b.Schedule.From, b.Schedule.StoppedOn, b.PaidFrom, b.Currency, b.Schedule.DueDay()))
		return err
	})
	if err != nil {
		return Bill{}, fmt.Errorf("save bill %d: %w", b.ID, err)
	}
	return saved, nil
}

const dueColumns = `id, bill_id, scheduled_on, due_on, expected_cents, actual_cents, comment, closed_at is not null, coalesce(currency, ''), unshared`

func scanDue(row pgx.CollectableRow) (Due, error) {
	var d Due
	err := row.Scan(&d.ID, &d.BillID, &d.ScheduledOn, &d.On, &d.Expected, &d.Actual, &d.Comment, &d.Closed, &d.Currency, &d.Unshared)
	return d, err
}

// dates is the schedule that gives the bill's due dates. That of an account's
// payment gives none.
func (b Bill) dates() Schedule {
	if b.AccountID != nil {
		return Schedule{First: b.Schedule.First, Repeat: b.Schedule.Repeat, StoppedOn: &b.Schedule.First}
	}
	return b.Schedule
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
	if later := b.dates().Dates(from, to); len(later) > 0 {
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

// AllDues returns the bill's due dates scheduled on or after since: every one up
// to today, those stored for later, and the next one its schedule gives, unless
// a stored one of today or later waits to be paid before it. They are in order,
// and deleted ones are left out, as are those in except. A zero since leaves
// none out.
func AllDues(ctx context.Context, q Querier, b Bill, today, since time.Time, except []int64) ([]Due, error) {
	var from, to time.Time
	if err := q.QueryRow(ctx, `select least(min(d.due_on), $2::date), greatest(max(d.due_on), $2::date)
		from bill_dues d where d.bill_id = $1 and d.deleted_at is null`, b.ID, today).Scan(&from, &to); err != nil {
		return nil, fmt.Errorf("read the range of due dates of bill %d: %w", b.ID, err)
	}
	if start := b.Schedule.start(); start.Before(from) {
		from = start
	}
	next, ok, err := Upcoming(ctx, q, b, today, since, except)
	if err != nil {
		return nil, err
	}
	if ok && next.ID == 0 && next.On.After(to) {
		to = next.On
	}
	dues, err := Dues(ctx, q, b, today, from, to)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(dues, func(d Due) bool {
		return d.ScheduledOn.Before(since) || d.ID != 0 && slices.Contains(except, d.ID) || d.ID == 0 && d.On.After(today) && (!ok || !d.On.Equal(next.On))
	}), nil
}

// Upcoming returns the bill's first due date of today or later, scheduled on or
// after since, that is not paid: a stored one, or with ID 0 the one its schedule
// gives before that. It passes over the due dates in except.
func Upcoming(ctx context.Context, q Querier, b Bill, today, since time.Time, except []int64) (Due, bool, error) {
	stored, err := unpaidDues(ctx, q, b.ID, today, since, except)
	if err != nil {
		return Due{}, false, err
	}
	after := latest(today.AddDate(0, 0, -1), since.AddDate(0, 0, -1), b.madeThrough(today))
	on, ok, err := nextFree(ctx, q, b, after)
	if err != nil {
		return Due{}, false, err
	}
	if len(stored) > 0 && (!ok || !on.Before(stored[0].On)) {
		return stored[0].Due, true, nil
	}
	return Due{BillID: b.ID, ScheduledOn: on, On: on, Expected: b.Expected}, ok, nil
}

// ToMove returns the due date that a change of the bill b to the schedule next
// moves first: the one of Upcoming. shared is the start of the bill's split,
// zero for none. A due date scheduled before it never moves into the split: one
// that holds nothing gives its place to the first that is shared, and any other
// is ErrPrivate.
func ToMove(ctx context.Context, q Querier, b Bill, next Schedule, today, shared time.Time, except []int64) (Due, bool, error) {
	d, ok, err := Upcoming(ctx, q, b, today, time.Time{}, except)
	if err != nil || !ok || !d.ScheduledOn.Before(shared) {
		return d, ok, err
	}
	if next.Repeat != Never && !d.On.Equal(d.ScheduledOn) || next.Moves(d.ScheduledOn, today).Before(shared) {
		return d, true, nil
	}
	if d.ID != 0 {
		if holdsNothing, err := isEmpty(ctx, q, d.ID); err != nil {
			return Due{}, false, err
		} else if !holdsNothing {
			return Due{}, false, ErrPrivate
		}
	}
	return Upcoming(ctx, q, b, today, shared, except)
}

// isEmpty reports whether a due date holds nothing.
func isEmpty(ctx context.Context, q Querier, dueID int64) (bool, error) {
	var ok bool
	if err := q.QueryRow(ctx, `select exists (select 1 from bill_dues d join bills b on b.id = d.bill_id where d.id = $1 and `+empty+`)`,
		dueID).Scan(&ok); err != nil {
		return false, fmt.Errorf("check what due date %d holds: %w", dueID, err)
	}
	return ok, nil
}

// PrivateFrom reports whether, after a change of the bill b to the schedule next,
// a due date scheduled before shared, the start of the bill's split, is on on or
// later. A bill that stops repeating keeps only paid and overdue ones, and those
// in except.
func PrivateFrom(ctx context.Context, q Querier, b Bill, next Schedule, on, today, shared time.Time, except []int64) (bool, error) {
	last := shared.AddDate(0, 0, -1)
	if next.Repeat == Never && b.Schedule.Repeat != Never {
		var stays bool
		if err := q.QueryRow(ctx, `select exists (select 1 from bill_dues d where d.bill_id = $1 and d.deleted_at is null
			and d.scheduled_on between $2 and $3
			and (d.due_on < $4 or not (`+unpaid+`) or d.id = any(coalesce($5::bigint[], '{}'))))`, b.ID, on, last, today, except).Scan(&stays); err != nil {
			return false, fmt.Errorf("check the due dates of bill %d: %w", b.ID, err)
		}
		return stays, nil
	}
	if has, err := HasDue(ctx, q, b, on, last); err != nil || has || next.Repeat == Never {
		return has, err
	}
	open, err := unpaidDues(ctx, q, b.ID, today, time.Time{}, except)
	if err != nil {
		return false, err
	}
	first, ok, err := Upcoming(ctx, q, b, today, time.Time{}, except)
	if err != nil {
		return false, err
	}
	if ok && first.ID == 0 {
		open = append(open, openDue{Due: first})
	}
	return slices.ContainsFunc(open, func(d openDue) bool {
		return d.ScheduledOn.Before(shared) && d.On.Equal(d.ScheduledOn) && !next.Moves(d.ScheduledOn, today).Before(on)
	}), nil
}

// FirstFrom returns the first date from since on that the bill has or had a due
// date scheduled on, if there is one. Deleted ones do not count.
func FirstFrom(ctx context.Context, q Querier, b Bill, today, since time.Time) (time.Time, bool, error) {
	var stored *time.Time
	if err := q.QueryRow(ctx, `select min(scheduled_on) from bill_dues where bill_id = $1 and deleted_at is null and scheduled_on >= $2`,
		b.ID, since).Scan(&stored); err != nil {
		return time.Time{}, false, fmt.Errorf("read the first due date of bill %d: %w", b.ID, err)
	}
	on, ok, err := nextFree(ctx, q, b, latest(since.AddDate(0, 0, -1), b.madeThrough(today)))
	if err != nil {
		return time.Time{}, false, err
	}
	if stored != nil && (!ok || stored.Before(on)) {
		return *stored, true, nil
	}
	return on, ok, nil
}

// nextFree returns the first date after after that the schedule gives and no
// due date, deleted or not, is stored for.
func nextFree(ctx context.Context, q Querier, b Bill, after time.Time) (time.Time, bool, error) {
	taken, err := scheduled(ctx, q, b.ID)
	if err != nil {
		return time.Time{}, false, err
	}
	on, ok := b.dates().Next(after)
	for ok && slices.ContainsFunc(taken, on.Equal) {
		on, ok = b.dates().Next(on)
	}
	return on, ok, nil
}

func latest(d time.Time, more ...time.Time) time.Time {
	for _, x := range more {
		if x.After(d) {
			d = x
		}
	}
	return d
}

// openDue is a stored due date that is not paid. empty says it holds nothing.
type openDue struct {
	Due
	empty bool
}

// unpaidDues returns the stored unpaid due dates of today or later, scheduled
// on or after since, but those in except. They are in order.
func unpaidDues(ctx context.Context, q Querier, billID int64, today, since time.Time, except []int64) ([]openDue, error) {
	rows, err := q.Query(ctx, `select `+dueColumns+`,
			exists (select 1 from bills b where b.id = d.bill_id and `+empty+`)
		from bill_dues d
		where d.bill_id = $1 and d.due_on >= $2 and d.scheduled_on >= $3 and d.deleted_at is null and `+unpaid+`
		  and d.id <> all(coalesce($4::bigint[], '{}'))
		order by d.due_on, d.scheduled_on`, billID, today, since, except)
	if err != nil {
		return nil, fmt.Errorf("list unpaid due dates of bill %d: %w", billID, err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (openDue, error) {
		var o openDue
		d := &o.Due
		err := r.Scan(&d.ID, &d.BillID, &d.ScheduledOn, &d.On, &d.Expected, &d.Actual, &d.Comment, &d.Closed, &d.Currency, &d.Unshared, &o.empty)
		return o, err
	})
	if err != nil {
		return nil, fmt.Errorf("list unpaid due dates of bill %d: %w", billID, err)
	}
	return out, nil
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
	for _, on := range b.dates().Dates(made.AddDate(0, 0, 1), through) {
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
	if len(b.dates().Dates(scheduledOn, scheduledOn)) == 1 {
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

// LoadDue reads a stored due date with the name it shows: its own, or the
// bill's. A deleted one is ErrNotFound.
func LoadDue(ctx context.Context, q Querier, id int64) (Due, string, error) {
	var d Due
	var name string
	err := q.QueryRow(ctx, `select d.id, d.bill_id, d.scheduled_on, d.due_on, d.expected_cents, d.actual_cents, d.comment,
			d.closed_at is not null, coalesce(d.currency, ''), d.unshared, coalesce(d.name, `+NameSQL+`)
		from bill_dues d join bills b on b.id = d.bill_id where d.id = $1 and d.deleted_at is null`, id).
		Scan(&d.ID, &d.BillID, &d.ScheduledOn, &d.On, &d.Expected, &d.Actual, &d.Comment, &d.Closed, &d.Currency, &d.Unshared, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return Due{}, "", ErrNotFound
	}
	if err != nil {
		return Due{}, "", fmt.Errorf("read due date %d: %w", id, err)
	}
	return d, name, nil
}

// SaveDue stores the date, amounts, comment and Paid another way of a stored
// due date of a locked bill. by and at say who closed it and when, and stay as
// they are on one closed already. One that is not paid now is in the bill's
// currency, and if that is another than its own, it takes the bill's expected
// amount. It returns the due date as it is then.
func SaveDue(ctx context.Context, tx pgx.Tx, d Due, by money.PersonID, at time.Time) (Due, error) {
	if err := revalue(ctx, tx, []int64{d.BillID}, false, func() error {
		_, err := tx.Exec(ctx, `update bill_dues set due_on = $2, expected_cents = $3, actual_cents = $4, comment = $5,
				closed_at = case when $6 then coalesce(closed_at, $7) end, closed_by = case when $6 then coalesce(closed_by, $8) end
			where id = $1`, d.ID, d.On, d.Expected, d.Actual, d.Comment, d.Closed, at, int64(by))
		return err
	}); err != nil {
		return d, fmt.Errorf("save due date %d: %w", d.ID, err)
	}
	d, _, err := LoadDue(ctx, tx, d.ID)
	return d, err
}

// NameDue gives a stored due date of a locked bill a name of its own.
func NameDue(ctx context.Context, tx pgx.Tx, id int64, name string) error {
	if _, err := tx.Exec(ctx, `update bill_dues set name = $2 where id = $1`, id, name); err != nil {
		return fmt.Errorf("name due date %d: %w", id, err)
	}
	return nil
}

// Unshare marks a stored due date of a locked bill, whose split entry a member
// took out, as the owner's alone.
func Unshare(ctx context.Context, tx pgx.Tx, id int64) error {
	if _, err := tx.Exec(ctx, `update bill_dues set unshared = true where id = $1`, id); err != nil {
		return fmt.Errorf("unshare due date %d: %w", id, err)
	}
	return nil
}

// ShareFrom takes the mark of Unshare off the due dates of a locked bill scheduled
// on or after from, for a split that its owner starts.
func ShareFrom(ctx context.Context, tx pgx.Tx, billID int64, from time.Time) error {
	if _, err := tx.Exec(ctx, `update bill_dues set unshared = false where bill_id = $1 and scheduled_on >= $2 and unshared`, billID, from); err != nil {
		return fmt.Errorf("share the due dates of bill %d: %w", billID, err)
	}
	return nil
}

// unpaid is the SQL test that due date d is not paid: no link, no actual amount
// and not Paid another way.
const unpaid = `d.actual_cents is null and d.closed_at is null and not exists (select 1 from bill_links l where l.bill_due_id = d.id)`

// empty is the SQL test that due date d of bill b, with the amount the bill has
// in the database, holds nothing: it is unpaid, with no comment, split entry,
// or amount or date of its own, and no member took its entry out.
const empty = unpaid + ` and d.comment = '' and d.deleted_at is null and not d.unshared
	and d.due_on = d.scheduled_on and d.expected_cents is not distinct from b.expected_cents
	and not exists (select 1 from split_entries e where e.bill_due_id = d.id)`

// AlignDues brings the unpaid due dates of today or later of a locked bill in
// line with a change to the amount expected and the schedule next, except those
// in except. The bill has started, or some of its due dates may not change: use
// MoveWhole for any other. b is the bill as it was, and Reschedule, with the
// returned IDs, comes after.
//
// The next due date stays, and so does each later one that holds something. They
// take the new amount and the day of Schedule.Moves, unless a person gave them
// an amount or a date of their own. The other later ones go, and the schedule
// gives them again from the new first date on. It returns the IDs of those that
// stay, changed or not. A day that a paid or an earlier due date has is
// ErrDateTaken. shared is the start of the bill's split, zero for none: ToMove
// says what becomes of a next due date from before it, and a later one stays
// before it. Reschedule alone handles a change to Never.
func AlignDues(ctx context.Context, tx pgx.Tx, b Bill, expected *money.Cents, next Schedule, today, shared time.Time, except []int64) ([]int64, error) {
	if next.Repeat == Never {
		return nil, nil
	}
	open, err := unpaidDues(ctx, tx, b.ID, today, time.Time{}, except)
	if err != nil {
		return nil, err
	}
	moved := !next.First.Equal(b.Schedule.First) || next.Repeat != b.Schedule.Repeat
	var first Due
	var ok bool
	if moved {
		if first, ok, err = ToMove(ctx, tx, b, next, today, shared, except); err != nil {
			return nil, err
		}
	}
	var stay []Due
	for _, d := range open {
		if !moved || !d.empty || d.ID == first.ID {
			stay = append(stay, d.Due)
		} else if err := dropDue(ctx, tx, d.ID); err != nil {
			return nil, err
		}
	}
	ids := make([]int64, 0, len(stay)+1)
	used := []time.Time{} // the days of those that stay
	if moved && ok && first.ID == 0 {
		id, on, err := storeNext(ctx, tx, b, expected, next, first.ScheduledOn, today)
		if err != nil {
			return nil, err
		}
		if id != 0 {
			ids = append(ids, id)
		}
		used = append(used, on)
	}
	for i, d := range stay {
		on := d.ScheduledOn
		if moved && d.On.Equal(on) {
			on = next.Moves(on, today)
		}
		if d.ScheduledOn.Before(shared) && !on.Before(shared) {
			on = d.ScheduledOn
		}
		if slices.ContainsFunc(used, on.Equal) || slices.ContainsFunc(stay[i+1:], func(o Due) bool { return o.ScheduledOn.Equal(on) }) {
			on = d.ScheduledOn // another that stays has that day
		}
		used = append(used, on)
		ids = append(ids, d.ID)
		if !on.Equal(d.ScheduledOn) {
			if err := checkFree(ctx, tx, b.ID, d.ID, on); err != nil {
				return nil, err
			}
		}
		if _, err := tx.Exec(ctx, `update bill_dues set scheduled_on = $2, due_on = due_on + ($2 - scheduled_on), expected_cents = $3
			where id = $1`, d.ID, on, newAmount(d, b, expected)); err != nil {
			return nil, fmt.Errorf("bring due date %d in line: %w", d.ID, err)
		}
	}
	return ids, nil
}

// storeNext gives the next due date of b, scheduled on on and not stored, its
// day under the schedule next. It stores it, and returns its ID, when next does
// not give it: it keeps its date, or another due date has its month or year.
func storeNext(ctx context.Context, tx pgx.Tx, b Bill, expected *money.Cents, next Schedule, on, today time.Time) (int64, time.Time, error) {
	taken, err := scheduled(ctx, tx, b.ID)
	if err != nil {
		return 0, on, err
	}
	to := next.Moves(on, today)
	period := next.Repeat.period(to)
	if len(next.Dates(to, to)) == 1 && !slices.ContainsFunc(taken, func(d time.Time) bool { return next.Repeat.period(d).Equal(period) }) {
		return 0, to, nil
	}
	if slices.ContainsFunc(taken, to.Equal) {
		return 0, to, ErrDateTaken
	}
	b.Expected = expected
	id, err := addDue(ctx, tx, b, to)
	return id, to, err
}

// newAmount returns the amount a due date expects after that of the bill b
// changes to expected: its own, if it has one.
func newAmount(d Due, b Bill, expected *money.Cents) *money.Cents {
	if sameCents(d.Expected, b.Expected) {
		return expected
	}
	return d.Expected
}

func dropDue(ctx context.Context, tx pgx.Tx, id int64) error {
	if _, err := tx.Exec(ctx, `delete from bill_dues where id = $1`, id); err != nil {
		return fmt.Errorf("remove due date %d: %w", id, err)
	}
	return nil
}

// Started reports whether the bill has a due date before today, one that is paid
// or Paid another way, or one that a person removed, whose day stays empty.
func Started(ctx context.Context, q Querier, b Bill, today time.Time) (bool, error) {
	var ok bool
	if err := q.QueryRow(ctx, `select exists (select 1 from bill_dues d where d.bill_id = $1
		and (d.deleted_at is not null or d.due_on < $2 or not (`+unpaid+`)))`, b.ID, today).Scan(&ok); err != nil {
		return false, fmt.Errorf("check whether bill %d has started: %w", b.ID, err)
	}
	if ok {
		return true, nil
	}
	taken, err := scheduled(ctx, q, b.ID)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(b.Schedule.Dates(b.Schedule.start(), today.AddDate(0, 0, -1)), func(on time.Time) bool {
		return !slices.ContainsFunc(taken, on.Equal)
	}), nil
}

// InPlace returns the date the schedule next gives in place of on, a date of a
// bill that has not started: the first for its first due date, the second for
// its second, and so on. A date between two due dates counts as the later one.
func InPlace(ctx context.Context, q Querier, b Bill, next Schedule, on time.Time) (time.Time, error) {
	var stored []time.Time
	if err := q.QueryRow(ctx, `select coalesce(array_agg(scheduled_on), '{}') from bill_dues where bill_id = $1 and scheduled_on < $2`,
		b.ID, on).Scan(&stored); err != nil {
		return time.Time{}, fmt.Errorf("read the due dates of bill %d: %w", b.ID, err)
	}
	place := len(stored)
	for _, d := range b.Schedule.Dates(b.Schedule.start(), on.AddDate(0, 0, -1)) {
		if !slices.ContainsFunc(stored, d.Equal) {
			place++
		}
	}
	to := next.First
	for range place {
		later, ok := next.Next(to)
		if !ok {
			break
		}
		to = later
	}
	return to, nil
}

// MoveWhole moves a locked bill that has not started to the schedule next, which
// repeats, with a new amount expected. Its first due date goes to the new first
// date, whatever the day. Each later one that holds something goes to the date
// of InPlace, and keeps a date of its own. The others go, and the schedule gives
// them again. b is the bill as it was. Reschedule comes after, with the returned
// IDs of the due dates that stay and the returned MadeThrough, from which even
// dates before today are made.
func MoveWhole(ctx context.Context, tx pgx.Tx, b Bill, expected *money.Cents, next Schedule, today time.Time) ([]int64, time.Time, error) {
	made := b.madeThrough(today)
	if before := next.First.AddDate(0, 0, -1); before.Before(made) {
		made = before
	}
	open, err := unpaidDues(ctx, tx, b.ID, today, time.Time{}, nil)
	if err != nil {
		return nil, made, err
	}
	ids := []int64{}
	to := map[int64]time.Time{}
	for _, d := range open {
		on, err := InPlace(ctx, tx, b, next, d.ScheduledOn)
		if err != nil {
			return nil, made, err
		}
		if !d.empty || on.Equal(next.First) {
			ids = append(ids, d.ID)
			to[d.ID] = on
		}
	}
	for _, d := range open {
		if _, stays := to[d.ID]; !stays {
			if err := dropDue(ctx, tx, d.ID); err != nil {
				return nil, made, err
			}
		}
	}
	// They first leave their days, which another of them may take.
	if _, err := tx.Exec(ctx, `update bill_dues set scheduled_on = scheduled_on + interval '1000 years' where id = any($1)`, ids); err != nil {
		return nil, made, fmt.Errorf("move the due dates of bill %d: %w", b.ID, err)
	}
	for _, d := range open {
		on, stays := to[d.ID]
		if !stays {
			continue
		}
		if err := checkFree(ctx, tx, b.ID, d.ID, on); err != nil {
			return nil, made, err
		}
		due := on
		if !d.On.Equal(d.ScheduledOn) && !on.Equal(next.First) {
			due = d.On
		}
		if _, err := tx.Exec(ctx, `update bill_dues set scheduled_on = $2, due_on = $3, expected_cents = $4 where id = $1`,
			d.ID, on, due, newAmount(d.Due, b, expected)); err != nil {
			return nil, made, fmt.Errorf("move due date %d: %w", d.ID, err)
		}
	}
	return ids, made, nil
}

// addDue stores a due date on a day that has none and returns its ID.
func addDue(ctx context.Context, tx pgx.Tx, b Bill, on time.Time) (int64, error) {
	var id int64
	if err := tx.QueryRow(ctx, `insert into bill_dues (bill_id, scheduled_on, due_on, expected_cents) values ($1, $2, $2, $3) returning id`,
		b.ID, on, b.Expected).Scan(&id); err != nil {
		return 0, fmt.Errorf("add a due date of bill %d: %w", b.ID, err)
	}
	return id, nil
}

func sameCents(a, b *money.Cents) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

// Stop stops a locked bill on the day on, today or later. Its unpaid due dates
// of today or later go, whatever else they hold, except those in keep and one
// with a split entry: the caller removes the entries first. Overdue and paid
// ones stay.
func Stop(ctx context.Context, tx pgx.Tx, b Bill, on, today time.Time, keep []int64) (Bill, error) {
	if err := dropUnpaid(ctx, tx, b.ID, today, keep); err != nil {
		return Bill{}, err
	}
	b.Schedule.StoppedOn = &on
	return Save(ctx, tx, b)
}

// dropUnpaid removes the unpaid due dates of today or later that have no split
// entry, except those in keep.
func dropUnpaid(ctx context.Context, tx pgx.Tx, billID int64, today time.Time, keep []int64) error {
	if _, err := tx.Exec(ctx, `delete from bill_dues d where d.bill_id = $1 and d.due_on >= $2 and d.deleted_at is null and `+unpaid+`
		and d.id <> all(coalesce($3::bigint[], '{}'))
		and not exists (select 1 from split_entries e where e.bill_due_id = d.id)`, billID, today, keep); err != nil {
		return fmt.Errorf("remove the later due dates of bill %d: %w", billID, err)
	}
	return nil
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

// RemoveDue takes a stored due date of a locked bill out of it. Its row stays, so
// nothing makes it again. The caller has checked that it is not paid and has no
// split entry.
func RemoveDue(ctx context.Context, tx pgx.Tx, id int64) error {
	if _, err := tx.Exec(ctx, `update bill_dues set deleted_at = now() where id = $1`, id); err != nil {
		return fmt.Errorf("remove due date %d: %w", id, err)
	}
	return nil
}

// IsOnly reports whether d is the one due date of a bill that does not repeat.
func (b Bill) IsOnly(d Due) bool {
	return b.Schedule.Repeat == Never && b.Schedule.First.Equal(d.ScheduledOn)
}

// HasDue reports whether the bill has a due date scheduled from from to to,
// both included, stored or given by its schedule.
func HasDue(ctx context.Context, q Querier, b Bill, from, to time.Time) (bool, error) {
	if len(b.dates().Dates(from, to)) > 0 {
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
// that hold nothing: no link, actual amount, comment, split entry, entry taken
// out, or amount or date of their own, and not Paid another way. Those go, and
// the schedule gives them again. Every other due date stays, and its month or year gets no second
// one. MakeDues then stores what is due. Due dates in keep stay as they are.
//
// A bill that stops repeating keeps its overdue and paid due dates. Its upcoming
// unpaid one moves to the new first date, in any month, and is its one date from
// then on. Other unpaid ones of today or later go, except one with a split
// entry: the caller removes the entries first. ErrDateTaken when a due date that
// stays has that day. shared is the start of the bill's split, zero for none, and
// ToMove says what becomes of a due date from before it.
//
// A bill that does not repeat, before and after, has one due date instead. It
// keeps its ID and what it holds: unpaid, it moves to the new date and takes
// the new amount unless it has its own. The caller brings its split entry in
// line. A stop takes it when it comes on or after the stop and holds nothing.
// A new date is ErrPaid once it has a link or an actual amount or is Paid
// another way, ErrDateTaken on the day of another due date from when the bill
// repeated, and any change is ErrNotFound when the due date is deleted. With it
// in keep, a new date or amount is ErrKept while it is unpaid.
func Reschedule(ctx context.Context, tx pgx.Tx, b Bill, next Schedule, today, shared time.Time, keep []int64) (Bill, error) {
	if next.Repeat == Never && b.Schedule.Repeat != Never && next.StoppedOn == nil {
		return becomeOnly(ctx, tx, b, next, today, shared, keep)
	}
	if next.Repeat == Never {
		moved, only, err := rescheduleOnly(ctx, tx, b, next, today, shared, keep)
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
			  and d.id <> all(coalesce($3::bigint[], '{}'))
			returning d.scheduled_on)
		select min(scheduled_on) from gone`, b.ID, today, keep).Scan(&firstGone); err != nil {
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

// becomeOnly makes a locked bill that repeats a bill due once, on the first date
// of next. The due date of ToMove, if not in keep, becomes that one.
func becomeOnly(ctx context.Context, tx pgx.Tx, b Bill, next Schedule, today, shared time.Time, keep []int64) (Bill, error) {
	on := next.First
	d, ok, err := ToMove(ctx, tx, b, next, today, shared, keep)
	if err != nil {
		return Bill{}, err
	}
	if err := dropUnpaid(ctx, tx, b.ID, today, append([]int64{d.ID}, keep...)); err != nil {
		return Bill{}, err
	}
	if !ok || d.ID == 0 {
		if err := checkFree(ctx, tx, b.ID, 0, on); err != nil {
			return Bill{}, err
		}
		if d.ID, err = addDue(ctx, tx, b, on); err != nil {
			return Bill{}, err
		}
	} else if err := takeAmount(ctx, tx, d.ID, b.Expected); err != nil {
		return Bill{}, err
	}
	if b, err = MoveDue(ctx, tx, b, d.ID, on, today); err != nil {
		return Bill{}, err
	}
	made := b.MadeThrough
	b.Schedule.Repeat, b.Schedule.Day = Never, next.DueDay()
	if b, err = Save(ctx, tx, b); err != nil {
		return Bill{}, err
	}
	b.MadeThrough = made
	return b, nil
}

// takeAmount gives a due date the amount expected, unless it has its own. The
// bill's row still has the amount it had.
func takeAmount(ctx context.Context, tx pgx.Tx, dueID int64, expected *money.Cents) error {
	if _, err := tx.Exec(ctx, `update bill_dues d set expected_cents = $2 from bills b
		where d.id = $1 and b.id = d.bill_id and d.expected_cents is not distinct from b.expected_cents`, dueID, expected); err != nil {
		return fmt.Errorf("change the amount of due date %d: %w", dueID, err)
	}
	return nil
}

// rescheduleOnly gives the one due date of a bill that does not repeat its new
// date and amount, and returns b with the schedule next. It reports false, with
// b as it was, for a bill that repeats now or has no such due date yet. When the
// date moves to shared, the start of its split, or later from before it, a new due
// date takes the place of one that holds nothing. Any other is ErrPrivate.
func rescheduleOnly(ctx context.Context, tx pgx.Tx, b Bill, next Schedule, today, shared time.Time, keep []int64) (Bill, bool, error) {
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
		if slices.Contains(keep, id) {
			return Bill{}, false, ErrKept
		}
	}
	if paid && !next.First.Equal(on) {
		return Bill{}, false, ErrPaid
	}
	if on.Before(shared) && !next.First.Before(shared) {
		if holdsNothing, err := isEmpty(ctx, tx, id); err != nil {
			return Bill{}, false, err
		} else if !holdsNothing {
			return Bill{}, false, ErrPrivate
		}
		if err := checkFree(ctx, tx, b.ID, id, next.First); err != nil {
			return Bill{}, false, err
		}
		if err := dropDue(ctx, tx, id); err != nil {
			return Bill{}, false, err
		}
		if id, err = addDue(ctx, tx, b, next.First); err != nil {
			return Bill{}, false, err
		}
	} else if !paid {
		if err := takeAmount(ctx, tx, id, b.Expected); err != nil {
			return Bill{}, false, err
		}
	}
	if b, err = MoveDue(ctx, tx, b, id, next.First, today); err != nil {
		return Bill{}, false, err
	}
	b.Schedule.StoppedOn, b.Schedule.Day = next.StoppedOn, next.DueDay()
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
	if !on.Equal(b.Schedule.First) {
		b.Schedule.Day = 0
	}
	b.Schedule.First, b.Schedule.From, b.MadeThrough = on, nil, &made
	return b, setMadeThrough(ctx, tx, b.ID, made)
}

// checkFree is ErrDateTaken when a due date of the bill other than dueID is
// scheduled on on, and ErrDateRemoved when that one is deleted.
func checkFree(ctx context.Context, tx pgx.Tx, billID, dueID int64, on time.Time) error {
	var removed bool
	err := tx.QueryRow(ctx, `select deleted_at is not null from bill_dues where bill_id = $1 and scheduled_on = $2 and id <> $3`,
		billID, on, dueID).Scan(&removed)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil
	case err != nil:
		return fmt.Errorf("check the due dates of bill %d: %w", billID, err)
	case removed:
		return ErrDateRemoved
	}
	return ErrDateTaken
}
