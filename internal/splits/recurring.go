package splits

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// RecurringBill is a bill that comes every month, such as rent, with its
// running split; ID is the bill's. For every month from StartMonth through the
// current month it makes one expected bill, due on DayOfMonth. A day past the
// end of a month falls on its last day. A stopped recurring bill makes no more
// bills and cannot change.
type RecurringBill struct {
	ID, GroupID, BillTypeID int64
	Payee                   string
	Payer                   money.PersonID
	Expected                money.Cents
	DayOfMonth              int
	StartMonth              months.Month
	Stopped                 bool
}

// RecurringInput is what a person enters for a recurring bill.
type RecurringInput struct {
	BillTypeID int64
	Payee      string
	Payer      money.PersonID
	Expected   money.Cents
	DayOfMonth int
	StartMonth months.Month
}

// ListRecurring returns the recurring bills of the group. Active ones come
// first, then stopped ones. Each part is ordered by payee.
func (s *Service) ListRecurring(ctx context.Context, actor money.PersonID, groupID int64) ([]RecurringBill, error) {
	var out []RecurringBill
	err := s.read(ctx, actor, groupID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, recurringSelect+` and sp.group_id = $1 order by b.stopped_on is not null, b.name, b.id`, groupID)
		if err != nil {
			return fmt.Errorf("list recurring bills: %w", err)
		}
		if out, err = pgx.CollectRows(rows, scanRecurring); err != nil {
			return fmt.Errorf("list recurring bills: %w", err)
		}
		return nil
	})
	return out, err
}

// CreateRecurring creates a recurring bill in the group, then makes its
// expected bills through the current month. The type must be an active type
// of the group and the payer a member. The start month must be from the
// group's current month to 12 months after this calendar month.
func (s *Service) CreateRecurring(ctx context.Context, actor money.PersonID, groupID int64, in RecurringInput) (RecurringBill, error) {
	var rb RecurringBill
	err := s.write(ctx, actor, groupID, func(tx pgx.Tx) error {
		if _, err := billTypeFor(ctx, tx, groupID, in.BillTypeID); err != nil {
			return err
		}
		payee, err := s.checkRecurringInput(ctx, tx, groupID, in, months.Month{})
		if err != nil {
			return err
		}
		b, err := bills.Insert(ctx, tx, bills.Bill{Owner: in.Payer, Name: payee, Expected: &in.Expected, Schedule: monthlyFrom(in.StartMonth, in.DayOfMonth)})
		if err != nil {
			return err
		}
		if _, err := s.setSplit(ctx, tx, actor, b, splitOfRecurring(groupID, in)); err != nil {
			return err
		}
		if rb, err = loadRecurringIn(ctx, tx, groupID, b.ID); err != nil {
			return err
		}
		return s.record(ctx, tx, Event{GroupID: groupID, Actor: &actor, Kind: KindRecurringCreated, After: recurringRecordOf(rb)})
	})
	if err != nil {
		return RecurringBill{}, err
	}
	s.generateAfterChange(ctx, groupID)
	return rb, nil
}

// UpdateRecurring replaces what was entered for a recurring bill of the
// group, then makes any expected bills now due. Bills already made keep
// their amounts and dates: a change applies to months not made yet. A
// recurring bill missing or in another group is ErrNotFound. A stopped one
// is a ConflictError. A new type must be active; an unchanged type may be
// archived. A new start month must be in the window of CreateRecurring;
// an unchanged one may be older.
func (s *Service) UpdateRecurring(ctx context.Context, actor money.PersonID, groupID, id int64, in RecurringInput) (RecurringBill, error) {
	var rb RecurringBill
	err := s.write(ctx, actor, groupID, func(tx pgx.Tx) error {
		cur, err := loadRecurringIn(ctx, tx, groupID, id)
		if err != nil {
			return err
		}
		if cur.Stopped {
			return &ConflictError{Reason: "This recurring bill is stopped."}
		}
		if in.BillTypeID != cur.BillTypeID {
			if _, err := billTypeFor(ctx, tx, groupID, in.BillTypeID); err != nil {
				return err
			}
		}
		payee, err := s.checkRecurringInput(ctx, tx, groupID, in, cur.StartMonth)
		if err != nil {
			return err
		}
		b, err := bills.Lock(ctx, tx, id)
		if err != nil {
			return err
		}
		if b.Name != payee {
			// A bill already made keeps the name it has.
			if err := keepNames(ctx, tx, id, b.Name, []int64{}); err != nil {
				return err
			}
		}
		if in.StartMonth.Before(cur.StartMonth) {
			// The earlier months get their bills too.
			before := in.StartMonth.FirstDay().AddDate(0, 0, -1)
			b.MadeThrough = &before
		}
		b.Name, b.Expected = payee, &in.Expected
		if b, err = bills.Reschedule(ctx, tx, b, monthlyFrom(in.StartMonth, in.DayOfMonth), s.today(), time.Time{}, nil); err != nil {
			return err
		}
		if _, err := s.setSplit(ctx, tx, actor, b, splitOfRecurring(groupID, in)); err != nil {
			return err
		}
		if rb, err = loadRecurringIn(ctx, tx, groupID, id); err != nil {
			return err
		}
		if before, after := recurringRecordOf(cur), recurringRecordOf(rb); before != after {
			return s.record(ctx, tx, Event{GroupID: groupID, Actor: &actor, Kind: KindRecurringUpdated, Before: before, After: after})
		}
		return nil
	})
	if err != nil {
		return RecurringBill{}, err
	}
	s.generateAfterChange(ctx, groupID)
	return rb, nil
}

// StopRecurring stops a recurring bill of the group. Its bills stay, and those
// due before today that were not made yet are made.
// Stopping a stopped one changes nothing. A recurring bill missing or in
// another group is ErrNotFound.
func (s *Service) StopRecurring(ctx context.Context, actor money.PersonID, groupID, id int64) error {
	return s.write(ctx, actor, groupID, func(tx pgx.Tx) error {
		cur, err := loadRecurringIn(ctx, tx, groupID, id)
		if err != nil {
			return err
		}
		if cur.Stopped {
			return nil
		}
		b, err := bills.Lock(ctx, tx, id)
		if err != nil {
			return err
		}
		next, today := b.Schedule, s.today()
		next.StoppedOn = &today
		if b, err = bills.Reschedule(ctx, tx, b, next, today, time.Time{}, nil); err != nil {
			return err
		}
		// Dates before today that were not made yet are overdue.
		if _, err := bills.MakeDues(ctx, tx, b, today, today.AddDate(0, 0, -1)); err != nil {
			return err
		}
		sp, err := SplitOf(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := s.MakeEntries(ctx, tx, b, *sp); err != nil {
			return err
		}
		after := recurringRecordOf(cur)
		after.Stopped = true
		return s.record(ctx, tx, Event{GroupID: groupID, Actor: &actor, Kind: KindRecurringStopped,
			Before: recurringRecordOf(cur), After: after})
	})
}

// MakesDues is the SQL test that bill b may still have due dates to make: a
// bill a person entered that repeats or has its one date ahead. A stopped one has
// them until the day before its stop.
const MakesDues = `b.account_id is null and (b.stopped_on is null or b.made_through < b.stopped_on - 1) and ` + datesAhead

// datesAhead is the SQL test that bill b has dates no due date was made for.
const datesAhead = `(b.repeat <> 'never' or b.made_through is null or b.made_through < b.first_on)`

// makesEntries returns the SQL test that bill b, with the running split sp, may
// still have entries to make on the day today: it has due dates to make, or one
// with no entry yet. A stopped bill has them until its stop, and only when the
// split starts before that. The payment of an account always may.
func makesEntries(today time.Time) string {
	return `(b.stopped_on is null or b.stopped_on > sp.from_on
			and (b.stopped_on > date '` + today.Format(time.DateOnly) + `' or b.made_through < b.stopped_on - 1))
		and (` + datesAhead + `
			or exists (select 1 from bill_dues d where d.bill_id = b.id and d.deleted_at is null
				and not exists (select 1 from split_entries e where e.bill_due_id = d.id)))`
}

// GenerateDue makes the missing due dates of every bill until its stop (see
// bills.MakeThrough), and the missing expected bills of those a group splits,
// through the current month in the install time zone. It returns how many
// expected bills it made. A due date that ever had an expected bill, even one
// deleted since, gets none. Each group is done in its own transaction under the
// group's lock, so runs at the same time make each bill once. An error in one
// group or bill does not stop the others.
func (s *Service) GenerateDue(ctx context.Context) (int, error) {
	groups, err := s.listIDs(ctx, `select distinct sp.group_id from bill_splits sp join bills b on b.id = sp.bill_id
		where sp.ended_on is null and `+makesEntries(s.today())+` order by 1`)
	if err != nil {
		return 0, fmt.Errorf("list groups with bills to make: %w", err)
	}
	through := bills.MakeThrough(s.today())
	// Those of a split that makes no entries are private.
	private, err := s.listIDs(ctx, `select b.id from bills b where `+MakesDues+`
		and (b.made_through is null or b.made_through < $1)
		and not exists (select 1 from bill_splits sp where sp.bill_id = b.id and sp.ended_on is null and `+makesEntries(s.today())+`)
		order by b.id`, through)
	if err != nil {
		return 0, fmt.Errorf("list bills with due dates to make: %w", err)
	}
	created := 0
	var errs []error
	if s.accounts != nil {
		n, err := s.accounts.MakeSplitDues(ctx)
		created += n
		if err != nil {
			errs = append(errs, fmt.Errorf("payments of accounts: %w", err))
		}
	}
	for _, g := range groups {
		if ctx.Err() != nil {
			return created, errors.Join(append(errs, ctx.Err())...)
		}
		n, err := s.generateFor(ctx, g)
		created += n
		if err != nil {
			errs = append(errs, fmt.Errorf("group %d: %w", g, err))
		}
	}
	for _, id := range private {
		if ctx.Err() != nil {
			return created, errors.Join(append(errs, ctx.Err())...)
		}
		if err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
			b, err := bills.Lock(ctx, tx, id)
			if err != nil {
				return err
			}
			_, err = bills.MakeDues(ctx, tx, b, s.today(), through)
			return err
		}); err != nil {
			errs = append(errs, err)
		}
	}
	return created, errors.Join(errs...)
}

func (s *Service) listIDs(ctx context.Context, sql string, args ...any) ([]int64, error) {
	rows, err := s.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// RunGenerator runs GenerateDue at once and then every interval, until ctx
// is done. It logs errors, and how many bills it made when that is more
// than none.
func (s *Service) RunGenerator(ctx context.Context, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		n, err := s.GenerateDue(ctx)
		switch {
		case err != nil && ctx.Err() == nil:
			s.log.LogAttrs(ctx, slog.LevelError, "make expected bills", slog.Int("created", n), slog.Any("error", err))
		case n > 0:
			s.log.LogAttrs(ctx, slog.LevelInfo, "made expected bills", slog.Int("created", n))
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// generateAfterChange makes a group's due expected bills after a recurring
// bill change has committed. A failure is logged, not returned: the change
// stands, and the hourly run tries again. It runs to the end even when the
// request that made the change goes away.
func (s *Service) generateAfterChange(ctx context.Context, groupID int64) {
	ctx = context.WithoutCancel(ctx)
	n, err := s.generateFor(ctx, groupID)
	if err != nil {
		s.log.LogAttrs(ctx, slog.LevelError, "make expected bills", slog.Int64("group_id", groupID), slog.Any("error", err))
		return
	}
	if n > 0 {
		s.log.LogAttrs(ctx, slog.LevelInfo, "made expected bills", slog.Int64("group_id", groupID), slog.Int("created", n))
	}
}

// generateFor makes the missing expected bills of one group, in one
// transaction under the group's lock. No person acts, so there is no
// membership check. A group that no longer exists has nothing to make.
func (s *Service) generateFor(ctx context.Context, groupID int64) (int, error) {
	created := 0
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		created = 0
		if err := lockGroup(ctx, tx, groupID); errors.Is(err, ErrNotFound) {
			return nil
		} else if err != nil {
			return err
		}
		active, err := s.splitBills(ctx, tx, `sp.group_id = $1`, groupID)
		if err != nil {
			return err
		}
		for _, a := range active {
			b, err := bills.Lock(ctx, tx, a.bill.ID)
			if err != nil {
				return err
			}
			if _, err := bills.MakeDues(ctx, tx, b, s.today(), bills.MakeThrough(s.today())); err != nil {
				return err
			}
			n, err := s.MakeEntries(ctx, tx, b, a.split)
			created += n
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return created, nil
}

// splitBill is a bill with its running split.
type splitBill struct {
	bill  bills.Bill
	split Split
}

// splitBills returns the bills with a running split that may still have
// entries to make and that where selects, with arg as its $1, by bill ID. where
// names the bill b and the split sp.
func (s *Service) splitBills(ctx context.Context, tx pgx.Tx, where string, arg any) ([]splitBill, error) {
	rows, err := tx.Query(ctx, `select b.id from bills b join bill_splits sp on sp.bill_id = b.id and sp.ended_on is null
		where `+makesEntries(s.today())+` and `+where+` order by b.id`, arg)
	if err != nil {
		return nil, fmt.Errorf("list split bills: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("list split bills: %w", err)
	}
	out := make([]splitBill, 0, len(ids))
	for _, id := range ids {
		b, err := bills.Load(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		sp, err := SplitOf(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if sp != nil {
			out = append(out, splitBill{bill: b, split: *sp})
		}
	}
	return out, nil
}

// monthlyFrom returns the schedule of a bill due on day each month from start.
// When start lacks the day, the month before has it: the repeats count from
// there and begin in start.
func monthlyFrom(start months.Month, day int) bills.Schedule {
	first := start.FirstDay()
	if months.DueDate(start, day).Day() == day {
		return bills.Schedule{First: first.AddDate(0, 0, day-1), Repeat: bills.Monthly}
	}
	return bills.Schedule{First: first.AddDate(0, -1, day-1), Repeat: bills.Monthly, From: &first}
}

// splitOfRecurring returns the split a recurring bill's input asks for. It
// takes the bill type's percentages.
func splitOfRecurring(groupID int64, in RecurringInput) SplitInput {
	return SplitInput{GroupID: groupID, BillTypeID: in.BillTypeID, Payer: in.Payer, FromOn: in.StartMonth.FirstDay()}
}

// startMonthsAhead is how many months after the current calendar month a
// start month may be.
const startMonthsAhead = 12

// checkRecurringInput checks the payee, payer, amount, day, and start month,
// and returns the cleaned payee. The caller checks the bill type. The start
// month must be from the group's current month (Group.CurrentMonth) to
// startMonthsAhead months after this calendar month, unless it equals
// keptStart: an update that keeps an old start month stays valid. keptStart
// is the zero month on create. An earlier start month would make expected
// bills for months the group has settled or moved past.
func (s *Service) checkRecurringInput(ctx context.Context, tx pgx.Tx, groupID int64, in RecurringInput,
	keptStart months.Month) (string, error) {
	payee, err := payeeName(in.Payee)
	if err != nil {
		return "", err
	}
	member, err := isMember(ctx, tx, groupID, in.Payer)
	if err != nil {
		return "", err
	}
	if !member {
		return "", &ValidationError{Field: "payerId", Message: "The payer must be a member of the group."}
	}
	if in.Expected < 1 || in.Expected > money.MaxBillCents {
		return "", &ValidationError{Field: "expectedCents", Message: "The amount must be 1 cent to $999,999,999.99."}
	}
	if in.DayOfMonth < 1 || in.DayOfMonth > 31 {
		return "", &ValidationError{Field: "dayOfMonth", Message: "The day must be 1 to 31."}
	}
	if in.StartMonth == (months.Month{}) {
		return "", &ValidationError{Field: "startMonth", Message: "Enter the start month as YYYY-MM."}
	}
	if in.StartMonth != keptStart {
		first, err := s.currentMonth(ctx, tx, groupID)
		if err != nil {
			return "", err
		}
		last := addMonths(s.thisMonth(), startMonthsAhead)
		if in.StartMonth.Before(first) || last.Before(in.StartMonth) {
			return "", &ValidationError{Field: "startMonth",
				Message: fmt.Sprintf("The start month must be from %s to %s.", first, last)}
		}
	}
	return payee, nil
}

// recurringSelect reads a recurring bill; a caller adds its conditions after it.
const recurringSelect = `
	select b.id, sp.group_id, sp.bill_type_id, b.name, sp.payer_id, b.expected_cents, extract(day from b.first_on)::int,
		sp.from_on, b.stopped_on is not null
	from bills b join bill_splits sp on sp.bill_id = b.id and sp.ended_on is null
	where b.account_id is null and b.repeat = 'monthly'`

func scanRecurring(row pgx.CollectableRow) (RecurringBill, error) {
	var (
		r               RecurringBill
		payer, expected int64
		start           time.Time
	)
	err := row.Scan(&r.ID, &r.GroupID, &r.BillTypeID, &r.Payee, &payer, &expected, &r.DayOfMonth, &start, &r.Stopped)
	r.Payer, r.Expected, r.StartMonth = money.PersonID(payer), money.Cents(expected), months.Of(start)
	return r, err
}

// loadRecurringIn loads a recurring bill that must belong to the group, else
// ErrNotFound.
func loadRecurringIn(ctx context.Context, q querier, groupID, id int64) (RecurringBill, error) {
	rows, err := q.Query(ctx, recurringSelect+` and b.id = $1 and sp.group_id = $2`, id, groupID)
	if err != nil {
		return RecurringBill{}, fmt.Errorf("load recurring bill %d: %w", id, err)
	}
	r, err := pgx.CollectOneRow(rows, scanRecurring)
	if errors.Is(err, pgx.ErrNoRows) {
		return RecurringBill{}, ErrNotFound
	}
	if err != nil {
		return RecurringBill{}, fmt.Errorf("load recurring bill %d: %w", id, err)
	}
	return r, nil
}

// addMonths returns the month n months after m; n may be negative.
func addMonths(m months.Month, n int) months.Month {
	i := m.Year*12 + int(m.Month) - 1 + n
	return months.Month{Year: i / 12, Month: time.Month(i%12 + 1)}
}
