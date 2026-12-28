package splits

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/bills"
)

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

// owesEntries returns the SQL test that bill b, with the running split sp, has
// entries to make: makesEntries, or it is stopped and a due date that is left
// still has none, because the split's percentages did not fit the members.
func owesEntries(today time.Time) string {
	return `(` + makesEntries(today) + ` or exists (select 1 from bill_dues d where d.bill_id = b.id and d.deleted_at is null
		and d.scheduled_on >= sp.from_on and not exists (select 1 from split_entries e where e.bill_due_id = d.id)))`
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
		where sp.ended_on is null and `+owesEntries(s.today())+` order by 1`)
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
		where `+owesEntries(s.today())+` and `+where+` order by b.id`, arg)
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
