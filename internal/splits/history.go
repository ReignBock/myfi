package splits

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"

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
