package splits

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// History kinds.
const (
	KindBillCreated   = "bill.created"
	KindBillUpdated   = "bill.updated"
	KindBillDeleted   = "bill.deleted"
	KindMonthSettled  = "month.settled"
	KindMonthReopened = "month.reopened"
)

// Event is one change record. Actor is nil for a change no person made, such
// as a scheduled job. Before and After are stored as JSON; nil, including a
// nil pointer, slice, or map, stores null.
type Event struct {
	GroupID       int64
	Actor         *money.PersonID
	Kind          string
	BillID        *int64
	Month         *months.Month
	Before, After any
}

// record writes e to the history in tx, so the change and its record commit
// together.
func (s *Service) record(ctx context.Context, tx pgx.Tx, e Event) error {
	before, err := jsonOrNull(e.Before)
	if err != nil {
		return err
	}
	after, err := jsonOrNull(e.After)
	if err != nil {
		return err
	}
	var actor *int64
	if e.Actor != nil {
		a := int64(*e.Actor)
		actor = &a
	}
	var month any
	if e.Month != nil {
		month = e.Month.FirstDay()
	}
	if _, err := tx.Exec(ctx, `insert into history (group_id, actor_id, kind, bill_id, month, before, after)
		values ($1, $2, $3, $4, $5, $6::jsonb, $7::jsonb)`,
		e.GroupID, actor, e.Kind, e.BillID, month, before, after); err != nil {
		return fmt.Errorf("record %s: %w", e.Kind, err)
	}
	return nil
}

// jsonOrNull returns v as JSON text, or nil (SQL null) when v is nil or is
// a nil pointer, slice, or map. An empty, non-nil slice gives "[]".
func jsonOrNull(v any) (*string, error) {
	if v == nil {
		return nil, nil
	}
	switch r := reflect.ValueOf(v); r.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map:
		if r.IsNil() {
			return nil, nil
		}
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("history value: %w", err)
	}
	s := string(b)
	return &s, nil
}

// MaxHistoryLimit is the most entries ListHistory returns in one call.
const MaxHistoryLimit = 100

// HistoryEntry is one recorded change as ListHistory returns it. Actor is nil
// for a change no person made, such as a bill the recurring schedule created.
// Actor is set even when that person later left the group. BillID and Month
// are nil when the change has none. Before and After are the stored JSON, nil
// when the record has none: a bill as billRecord shows it, or a settlement as
// settlementRecord shows it.
type HistoryEntry struct {
	ID            int64
	At            time.Time
	Actor         *Member
	Kind          string
	BillID        *int64
	Month         *months.Month
	Before, After json.RawMessage
}

// ListHistory returns the group's recorded changes, newest first. before is
// the ID of the last entry already seen: 0 starts at the newest, any other
// value returns only entries with a smaller ID. limit must be 1 to
// MaxHistoryLimit. A value outside these bounds is a ValidationError.
func (s *Service) ListHistory(ctx context.Context, actor money.PersonID, groupID int64, before int64, limit int) ([]HistoryEntry, error) {
	out := []HistoryEntry{}
	err := s.read(ctx, actor, groupID, func(tx pgx.Tx) error {
		if before < 0 {
			return &ValidationError{Field: "before", Message: "The before value cannot be negative."}
		}
		if limit < 1 || limit > MaxHistoryLimit {
			return &ValidationError{Field: "limit", Message: "The limit must be from 1 to 100."}
		}
		rows, err := tx.Query(ctx, `
			select h.id, h.at, h.kind, h.bill_id, h.month, h.before, h.after,
				p.id, p.display_name, coalesce(p.picture_url, '')
			from history h left join people p on p.id = h.actor_id
			where h.group_id = $1 and ($2 = 0 or h.id < $2)
			order by h.id desc limit $3`, groupID, before, limit)
		if err != nil {
			return fmt.Errorf("list history: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var (
				e         HistoryEntry
				month     *time.Time
				pid       *int64
				name, pic *string
			)
			if err := rows.Scan(&e.ID, &e.At, &e.Kind, &e.BillID, &month, &e.Before, &e.After, &pid, &name, &pic); err != nil {
				return fmt.Errorf("list history: %w", err)
			}
			if month != nil {
				m := months.Of(*month)
				e.Month = &m
			}
			if pid != nil {
				e.Actor = &Member{ID: money.PersonID(*pid), Name: *name, PictureURL: *pic}
			}
			out = append(out, e)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("list history: %w", err)
		}
		return nil
	})
	return out, err
}
