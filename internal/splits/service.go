// Package splits holds bill splitting: groups, members, bill types, the splits of
// bills and their entries, months, settling, and history. The service is the only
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
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// Service runs bill splitting over the database.
type Service struct {
	db  *pgxpool.Pool
	loc *time.Location
	now func() time.Time
	// userGroups and adminGroups are the configured OIDC groups. Only a
	// person in a user group and in no admin group can join a split group.
	userGroups, adminGroups []string
	// accounts gives the due dates of the payments of accounts, nil for none.
	accounts AccountBills
	// log receives what background work, such as making split entries,
	// cannot return to a caller.
	log *slog.Logger
}

// NewService returns a service. loc is the install time zone; now is the
// clock. Call WithAccessGroups before use: until then no person counts as
// having access, so nobody can be listed or added.
func NewService(db *pgxpool.Pool, loc *time.Location, now func() time.Time) *Service {
	return &Service{db: db, loc: loc, now: now, userGroups: []string{}, adminGroups: []string{}, log: slog.Default()}
}

// AccountBills gives the due dates of the payment of a loan or promotion account
// that a group splits. The accounts service knows them: they are the account's
// amounts due.
type AccountBills interface {
	// SplitDues returns the due dates that the running split sp of the bill b
	// covers, through a day: the stored ones, and with ID 0 those to come.
	SplitDues(ctx context.Context, tx pgx.Tx, b bills.Bill, sp Split, through time.Time) ([]bills.Due, error)
	// MakeSplitDues stores the due dates of this month of every such bill, and
	// makes their entries. It returns how many entries it made.
	MakeSplitDues(ctx context.Context) (int, error)
	// MonthReopened makes the entries of the group follow what the banks corrected
	// while a month was settled. It logs a failure.
	MonthReopened(ctx context.Context, groupID int64)
}

// SetAccountBills sets where the payments of accounts come from. Call it before
// RunGenerator.
func (s *Service) SetAccountBills(a AccountBills) { s.accounts = a }

// WithLogger sets the logger for background work and returns s. Until then
// the service logs to slog.Default().
func (s *Service) WithLogger(l *slog.Logger) *Service {
	s.log = l
	return s
}

// WithAccessGroups sets the configured user and admin groups, the same lists
// sign-in uses, and returns s.
func (s *Service) WithAccessGroups(user, admin []string) *Service {
	s.userGroups = append([]string{}, user...)
	s.adminGroups = append([]string{}, admin...)
	return s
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

// today returns today's date in the install time zone, as 00:00 UTC.
func (s *Service) today() time.Time {
	return months.Today(s.now(), s.loc)
}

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
		if err := lockGroup(ctx, tx, group); err != nil {
			return err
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

// lockGroup locks the group's row until tx ends. A missing group is
// ErrNotFound.
func lockGroup(ctx context.Context, tx pgx.Tx, group int64) error {
	var id int64
	err := tx.QueryRow(ctx, `select id from split_groups where id = $1 for update`, group).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lock group %d: %w", group, err)
	}
	return nil
}

// read runs fn in a read-only REPEATABLE READ transaction, so fn sees one
// snapshot, after checking that the actor is a member of the group. A
// missing group or a non-member gives ErrNotFound.
func (s *Service) read(ctx context.Context, actor money.PersonID, group int64, fn func(tx pgx.Tx) error) error {
	return s.snapshot(ctx, func(tx pgx.Tx) error {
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

// snapshot runs fn in a read-only REPEATABLE READ transaction.
func (s *Service) snapshot(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, s.db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, fn)
}
