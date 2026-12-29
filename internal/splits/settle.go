package splits

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// Reasons settling or reopening is refused.
const (
	reasonStale      = "the month changed; review it again"
	reasonNotSettled = "month is not settled"
	reasonNotLatest  = "only the latest settled month can be reopened"
)

// settlementRecord is a settlement as the history stores it: in After of
// month.settled and in Before of month.reopened.
type settlementRecord struct {
	SettledAt time.Time        `json:"settledAt"`
	SettledBy int64            `json:"settledBy"`
	Transfers []transferRecord `json:"transfers"`
}

// SettleMonth marks month m of the group settled and returns its new view.
// version is the Version of the view the person reviewed; an empty one is a
// ValidationError. When the month has changed since, nothing happens and the
// error is a ConflictError. A month that cannot be settled is a ConflictError
// with its SettleBlocker. Every bill of m with no actual amount moves to the
// first unsettled month after m. The transfers of the view are recorded with
// the settlement.
func (s *Service) SettleMonth(ctx context.Context, actor money.PersonID, groupID int64, m months.Month, version string) (MonthView, error) {
	var v MonthView
	err := s.write(ctx, actor, groupID, func(tx pgx.Tx) error {
		if err := checkMonth(m); err != nil {
			return err
		}
		if version == "" {
			return &ValidationError{Field: "version", Message: "The version of the reviewed month is required."}
		}
		cur, err := s.monthViewIn(ctx, tx, groupID, m)
		if err != nil {
			return err
		}
		if cur.Version != version {
			return &ConflictError{Reason: reasonStale}
		}
		if cur.SettleBlocker != "" {
			return &ConflictError{Reason: cur.SettleBlocker}
		}
		if err := s.moveUnpaid(ctx, tx, actor, groupID, m, cur.Bills); err != nil {
			return err
		}
		transfers, err := encodeTransfers(cur.Transfers)
		if err != nil {
			return err
		}
		at := s.now().UTC().Truncate(time.Microsecond)
		if _, err := tx.Exec(ctx, `insert into settled_months (group_id, month, settled_at, settled_by, transfers)
			values ($1, $2, $3, $4, $5::jsonb)`, groupID, m.FirstDay(), at, int64(actor), transfers); err != nil {
			return fmt.Errorf("insert settled month: %w", err)
		}
		if err := s.record(ctx, tx, Event{GroupID: groupID, Actor: &actor, Kind: KindMonthSettled, Month: &m,
			After: settlementRecord{SettledAt: at, SettledBy: int64(actor), Transfers: transferRecords(cur.Transfers)}}); err != nil {
			return err
		}
		v, err = s.monthViewIn(ctx, tx, groupID, m)
		return err
	})
	return v, err
}

// moveUnpaid moves the bills of month m that have no actual amount to the
// first unsettled month after m. Each move is recorded as bill.updated.
func (s *Service) moveUnpaid(ctx context.Context, tx pgx.Tx, actor money.PersonID, groupID int64, m months.Month, bills []Entry) error {
	settled, err := settledMonths(ctx, tx, groupID)
	if err != nil {
		return err
	}
	target := nextOpen(m, settled)
	for _, b := range bills {
		if b.Actual != nil {
			continue
		}
		if _, err := tx.Exec(ctx, `update split_entries set month = $2, revision = revision + 1, updated_at = now() where id = $1`,
			b.ID, target.FirstDay()); err != nil {
			return fmt.Errorf("move bill %d: %w", b.ID, err)
		}
		after, err := s.loadEntryIn(ctx, tx, groupID, b.ID)
		if err != nil {
			return err
		}
		if err := s.record(ctx, tx, Event{GroupID: groupID, Actor: &actor, Kind: KindBillUpdated,
			EntryID: &b.ID, Month: &after.Month, Before: recordOf(b), After: recordOf(after)}); err != nil {
			return err
		}
	}
	return nil
}

// nextOpen returns the first month after m that is not settled.
func nextOpen(m months.Month, settled map[months.Month]bool) months.Month {
	return months.Assign(m.Next(), settled)
}

// ReopenMonth removes the settlement of month m of the group and returns
// its new view. Only the latest settled month can be reopened; any other
// month is a ConflictError. Bills keep the months they are in, and follow what the banks
// corrected while the month was settled.
func (s *Service) ReopenMonth(ctx context.Context, actor money.PersonID, groupID int64, m months.Month) (MonthView, error) {
	var v MonthView
	err := s.write(ctx, actor, groupID, func(tx pgx.Tx) error {
		if err := checkMonth(m); err != nil {
			return err
		}
		var (
			old       settlementRecord
			transfers []byte
			later     bool
		)
		err := tx.QueryRow(ctx, `
			select settled_at, settled_by, transfers,
				exists (select 1 from settled_months where group_id = $1 and month > $2)
			from settled_months where group_id = $1 and month = $2`, groupID, m.FirstDay(),
		).Scan(&old.SettledAt, &old.SettledBy, &transfers, &later)
		if errors.Is(err, pgx.ErrNoRows) {
			return &ConflictError{Reason: reasonNotSettled}
		}
		if err != nil {
			return fmt.Errorf("load settled month: %w", err)
		}
		if later {
			return &ConflictError{Reason: reasonNotLatest}
		}
		tr, err := decodeTransfers(transfers)
		if err != nil {
			return err
		}
		old.SettledAt = old.SettledAt.UTC()
		old.Transfers = transferRecords(tr)
		if _, err := tx.Exec(ctx, `delete from settled_months where group_id = $1 and month = $2`, groupID, m.FirstDay()); err != nil {
			return fmt.Errorf("delete settled month: %w", err)
		}
		if err := s.record(ctx, tx, Event{GroupID: groupID, Actor: &actor, Kind: KindMonthReopened, Month: &m,
			Before: old}); err != nil {
			return err
		}
		v, err = s.monthViewIn(ctx, tx, groupID, m)
		return err
	})
	if err != nil || s.accounts == nil {
		return v, err
	}
	// The month is open already, so these run also when the person leaves.
	s.accounts.MonthReopened(context.WithoutCancel(ctx), groupID)
	return s.GetMonth(ctx, actor, groupID, m)
}

// checkMonth returns a ValidationError on "month" for a month that is not
// valid, such as the zero month.
func checkMonth(m months.Month) error {
	if m.Year < 1 || m.Month < time.January || m.Month > time.December {
		return &ValidationError{Field: "month", Message: "The month must be written YYYY-MM."}
	}
	return nil
}
