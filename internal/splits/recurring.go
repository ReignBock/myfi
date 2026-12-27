package splits

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// RecurringBill is a bill that comes every month, such as rent. For every
// month from StartMonth through the current month it makes one expected
// bill, due on DayOfMonth. A day past the end of a month falls on its last
// day. A stopped recurring bill makes no more bills and cannot change.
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
		rows, err := tx.Query(ctx, recurringSelect+` where group_id = $1 order by stopped_at is not null, payee, id`, groupID)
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
		var id int64
		if err := tx.QueryRow(ctx, `
			insert into recurring_bills (group_id, bill_type_id, payee, payer_id, expected_cents, day_of_month, start_month)
			values ($1, $2, $3, $4, $5, $6, $7) returning id`,
			groupID, in.BillTypeID, payee, int64(in.Payer), int64(in.Expected), in.DayOfMonth, in.StartMonth.FirstDay(),
		).Scan(&id); err != nil {
			return fmt.Errorf("insert recurring bill: %w", err)
		}
		rb, err = loadRecurringIn(ctx, tx, groupID, id)
		if err != nil {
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
		if _, err := tx.Exec(ctx, `
			update recurring_bills set bill_type_id = $2, payee = $3, payer_id = $4, expected_cents = $5,
				day_of_month = $6, start_month = $7
			where id = $1`,
			id, in.BillTypeID, payee, int64(in.Payer), int64(in.Expected), in.DayOfMonth, in.StartMonth.FirstDay()); err != nil {
			return fmt.Errorf("update recurring bill: %w", err)
		}
		rb, err = loadRecurringIn(ctx, tx, groupID, id)
		if err != nil {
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

// StopRecurring stops a recurring bill of the group. Its bills stay.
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
		if _, err := tx.Exec(ctx, `update recurring_bills set stopped_at = now() where id = $1 and stopped_at is null`, id); err != nil {
			return fmt.Errorf("stop recurring bill: %w", err)
		}
		after := recurringRecordOf(cur)
		after.Stopped = true
		return s.record(ctx, tx, Event{GroupID: groupID, Actor: &actor, Kind: KindRecurringStopped,
			Before: recurringRecordOf(cur), After: after})
	})
}

// GenerateDue makes the missing expected bills of every active recurring bill
// in every group, through the current month in the install time zone. It
// returns how many bills it made. A month that ever had a bill, even one
// deleted since, gets none. Each group is done in its own transaction under the
// group's lock, so runs at the same time make each bill once. An error in one
// group does not stop the others.
func (s *Service) GenerateDue(ctx context.Context) (int, error) {
	rows, err := s.db.Query(ctx, `select distinct group_id from recurring_bills where stopped_at is null order by group_id`)
	if err != nil {
		return 0, fmt.Errorf("list groups with recurring bills: %w", err)
	}
	groups, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return 0, fmt.Errorf("list groups with recurring bills: %w", err)
	}
	created := 0
	var errs []error
	for _, g := range groups {
		if ctx.Err() != nil {
			errs = append(errs, ctx.Err())
			break
		}
		n, err := s.generateFor(ctx, g)
		created += n
		if err != nil {
			errs = append(errs, fmt.Errorf("group %d: %w", g, err))
		}
	}
	return created, errors.Join(errs...)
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
		rows, err := tx.Query(ctx, recurringSelect+` where group_id = $1 and stopped_at is null order by id`, groupID)
		if err != nil {
			return fmt.Errorf("load recurring bills: %w", err)
		}
		active, err := pgx.CollectRows(rows, scanRecurring)
		if err != nil {
			return fmt.Errorf("load recurring bills: %w", err)
		}
		if len(active) == 0 {
			return nil
		}
		settled, err := settledMonths(ctx, tx, groupID)
		if err != nil {
			return err
		}
		current := s.thisMonth()
		for _, r := range active {
			n, err := s.generateRecurring(ctx, tx, r, current, settled)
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

// generateRecurring makes the missing expected bills of one recurring bill
// from its start month through current. When the type's percentages no
// longer fit the members, it makes none and logs each month it skipped.
func (s *Service) generateRecurring(ctx context.Context, tx pgx.Tx, r RecurringBill, current months.Month,
	settled map[months.Month]bool) (int, error) {
	// The unique key (recurring_bill_id, period) covers deleted rows, so with
	// "on conflict do nothing" below it guarantees a deleted expected bill is
	// never made again. This lookup only avoids wasted inserts, each of which
	// would use up a bill ID.
	missing, err := unmadeMonths(ctx, tx, r, current)
	if err != nil || len(missing) == 0 {
		return 0, err
	}
	_, portions, ok, err := recurringPortions(ctx, tx, r)
	if err != nil {
		return 0, err
	}
	if !ok {
		for _, m := range missing {
			s.log.LogAttrs(ctx, slog.LevelWarn, "expected bill skipped: the bill type's percentages do not fit the members",
				slog.Int64("recurring_bill_id", r.ID), slog.String("period", m.String()))
		}
		return 0, nil
	}

	created := 0
	for _, m := range missing {
		due, month := recurringDates(r, m, settled)
		var id int64
		err := tx.QueryRow(ctx, `
			insert into split_entries (group_id, bill_type_id, payee, payer_id, bill_date, month, expected_cents, comment,
				recurring_bill_id, period)
			values ($1, $2, $3, $4, $5, $6, $7, '', $8, $9)
			on conflict (recurring_bill_id, period) do nothing returning id`,
			r.GroupID, r.BillTypeID, r.Payee, int64(r.Payer), due, month.FirstDay(), int64(r.Expected), r.ID, m.FirstDay(),
		).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return created, fmt.Errorf("insert expected bill: %w", err)
		}
		if err := setBillPortions(ctx, tx, id, portions); err != nil {
			return created, err
		}
		b, err := s.loadBillIn(ctx, tx, r.GroupID, id)
		if err != nil {
			return created, err
		}
		if err := s.record(ctx, tx, Event{GroupID: r.GroupID, Kind: KindBillCreated, BillID: &id, Month: &b.Month,
			After: recordOf(b)}); err != nil {
			return created, err
		}
		created++
	}
	return created, nil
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

const recurringSelect = `
	select id, group_id, bill_type_id, payee, payer_id, expected_cents, day_of_month, start_month,
		stopped_at is not null
	from recurring_bills`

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
	rows, err := q.Query(ctx, recurringSelect+` where id = $1 and group_id = $2`, id, groupID)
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

// unmadeMonths returns the months from the recurring bill's start month
// through through that never had a bill of it, even one deleted since.
func unmadeMonths(ctx context.Context, q querier, r RecurringBill, through months.Month) ([]months.Month, error) {
	rows, err := q.Query(ctx, `select period from split_entries where recurring_bill_id = $1`, r.ID)
	if err != nil {
		return nil, fmt.Errorf("load periods: %w", err)
	}
	periods, err := pgx.CollectRows(rows, pgx.RowTo[time.Time])
	if err != nil {
		return nil, fmt.Errorf("load periods: %w", err)
	}
	have := make(map[months.Month]bool, len(periods))
	for _, p := range periods {
		have[months.Of(p)] = true
	}
	var missing []months.Month
	for m := r.StartMonth; !through.Before(m); m = m.Next() {
		if !have[m] {
			missing = append(missing, m)
		}
	}
	return missing, nil
}

// recurringPortions returns the bill type of a recurring bill and the
// percentages its bills get: the type's, over the current members. ok is
// false when they do not fit the members; no bill is made then.
func recurringPortions(ctx context.Context, tx pgx.Tx, r RecurringBill) (BillType, []money.Portion, bool, error) {
	bt, err := loadBillTypeIn(ctx, tx, r.GroupID, r.BillTypeID)
	if err != nil {
		return BillType{}, nil, false, err
	}
	portions, err := memberPortions(ctx, tx, r.GroupID, bt.Portions)
	if err != nil {
		return BillType{}, nil, false, err
	}
	if err := checkPortions(ctx, tx, r.GroupID, portions); err != nil {
		var ve *ValidationError
		if errors.As(err, &ve) {
			return bt, nil, false, nil
		}
		return BillType{}, nil, false, err
	}
	return bt, portions, true, nil
}

// recurringDates returns the due date of a recurring bill's bill for period
// m, and the month it counts in.
func recurringDates(r RecurringBill, m months.Month, settled map[months.Month]bool) (time.Time, months.Month) {
	due := months.DueDate(m, r.DayOfMonth)
	return due, months.Assign(months.Of(due), settled)
}
