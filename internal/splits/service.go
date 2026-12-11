// Package splits holds bill splitting: groups, members, bill types, bills,
// recurring bills, months, settling, and history. The service is the only
// code that reads or writes these tables. HTTP handlers only translate.
//
// Every method takes the acting person and first checks that they are a
// member of the group involved. Writes run in one transaction that starts by
// locking the group's split_groups row, so writes to one group are serialized.
package splits

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// Service runs bill splitting over the database.
type Service struct {
	db  *pgxpool.Pool
	loc *time.Location
	now func() time.Time
}

// NewService returns a service. loc is the install time zone; now is the clock.
func NewService(db *pgxpool.Pool, loc *time.Location, now func() time.Time) *Service {
	return &Service{db: db, loc: loc, now: now}
}

// ErrNotFound means the thing does not exist, or belongs to a group the
// actor is not a member of. Both answer the same, so a group's existence is
// not revealed.
var ErrNotFound = errors.New("not found")

// ValidationError means a request value is not valid. Field names it as the
// API does, for example "name".
type ValidationError struct {
	Field, Message string
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Message }

// ConflictError means the request is valid but the current data does not
// allow it. Reason says what blocks it, in a short plain sentence.
type ConflictError struct {
	Reason string
}

func (e *ConflictError) Error() string { return e.Reason }

// Location returns the install time zone.
func (s *Service) Location() *time.Location { return s.loc }

// Now returns the current time from the service's clock.
func (s *Service) Now() time.Time { return s.now() }

// thisMonth returns the current month in the install time zone.
func (s *Service) thisMonth() months.Month {
	return months.Of(months.Today(s.now(), s.loc))
}

// querier is what both the pool and a transaction offer for reads.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// isMember reports whether person is a member of group.
func isMember(ctx context.Context, q querier, group int64, person money.PersonID) (bool, error) {
	var ok bool
	err := q.QueryRow(ctx, `select exists (select 1 from group_members where group_id = $1 and person_id = $2)`,
		group, int64(person)).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("check membership: %w", err)
	}
	return ok, nil
}

// write runs fn in a transaction that first locks the group's row and checks
// that the actor is a member. A missing group or a non-member gives
// ErrNotFound and changes nothing.
func (s *Service) write(ctx context.Context, actor money.PersonID, group int64, fn func(tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var id int64
		err := tx.QueryRow(ctx, `select id from split_groups where id = $1 for update`, group).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock group %d: %w", group, err)
		}
		ok, err := isMember(ctx, tx, group, actor)
		if err != nil {
			return err
		}
		if !ok {
			return ErrNotFound
		}
		return fn(tx)
	})
}
