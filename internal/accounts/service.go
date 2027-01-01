// Package accounts holds bank accounts: SimpleFIN connections, synced and
// manual accounts, sharing, and comments. The service is the only code that
// reads or writes these tables. HTTP handlers only translate.
//
// Privacy rules live here. Every account is private to its owner until the
// owner shares it. Every method takes the acting person and finds their
// rights on the account first. Someone with no rights, a removed account, and
// a hidden account the actor does not own all answer ErrNotFound, so an
// account's existence is not revealed. An actor ID that is not a person, such
// as 0 for an administrator, has no rights anywhere.
//
// Writes to one account run in one transaction that starts by locking the
// account's row.
package accounts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/secret"
	"github.com/ReignBock/myfi/internal/simplefin"
	"github.com/ReignBock/myfi/internal/splits"
)

// Service runs accounts over the database.
type Service struct {
	db  *pgxpool.Pool
	box *secret.Box // nil when no encryption key is configured
	sf  *simplefin.Client
	// splits runs bill rules for bill links. Set by WithSplits.
	splits *splits.Service
	loc    *time.Location
	now    func() time.Time
	// log receives what background work, such as the sync scheduler, cannot
	// return to a caller. It never gets an access URL or a setup token.
	log *slog.Logger
}

// NewService returns a service. box seals the SimpleFIN access URLs and may
// be nil: then Connect answers a ConflictError and manual accounts still
// work. loc is the install time zone; now is the clock.
func NewService(db *pgxpool.Pool, box *secret.Box, sf *simplefin.Client, loc *time.Location, now func() time.Time) *Service {
	return &Service{db: db, box: box, sf: sf, loc: loc, now: now, log: slog.Default()}
}

// ErrNotFound means the thing does not exist, or the actor has no rights on
// it. Both answer the same, so private data is not revealed.
var ErrNotFound = errors.New("not found")

// ErrForbidden means the actor can see the account but their rights do not
// allow this action: view rights asked for edit, or edit rights asked for an
// owner-only action.
var ErrForbidden = errors.New("forbidden")

// ErrBillForbidden is the ErrForbidden of a bill: the actor sees the bill, but it
// is not theirs to change this way.
var ErrBillForbidden = fmt.Errorf("bill: %w", ErrForbidden)

// ErrNotSplit is a change to the split of a bill that no group splits.
var ErrNotSplit error = &ConflictError{Reason: "No group splits this bill."}

// ValidationError means a request value is not valid. Field names it as the
// API does, for example "setupToken".
type ValidationError struct {
	Field, Message string
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Message }

// ConflictError means the request is valid but the current data or the
// actor's rights do not allow it. Reason says what blocks it, in a short
// plain sentence.
type ConflictError struct {
	Reason string
}

func (e *ConflictError) Error() string { return e.Reason }

// Rights is what a person may do with an account.
type Rights string

// The rights, from most to least.
const (
	RightsOwner Rights = "owner"
	RightsEdit  Rights = "edit"
	RightsView  Rights = "view"
)

// atLeast reports whether r allows everything need allows.
func (r Rights) atLeast(need Rights) bool { return rank(r) >= rank(need) }

func rank(r Rights) int {
	switch r {
	case RightsOwner:
		return 3
	case RightsEdit:
		return 2
	case RightsView:
		return 1
	}
	return 0
}

// View picks which accounts ListAccounts returns.
type View string

// The views.
const (
	// ViewOurs is the actor's accounts plus those shared with them.
	ViewOurs View = "ours"
	// ViewMine is only the actor's accounts.
	ViewMine View = "mine"
)

// querier is what both the pool and a transaction offer for reads.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// requirePerson returns ErrNotFound unless actor is a person. An
// administrator has no person ID, so no method works for one.
func requirePerson(ctx context.Context, q querier, actor money.PersonID) error {
	if actor <= 0 {
		return ErrNotFound
	}
	var ok bool
	if err := q.QueryRow(ctx, `select exists (select 1 from people where id = $1)`, int64(actor)).Scan(&ok); err != nil {
		return fmt.Errorf("check person: %w", err)
	}
	if !ok {
		return ErrNotFound
	}
	return nil
}

// rightsOn returns the actor's rights on an account. It returns ErrNotFound
// when the actor has none, when the account does not exist or was removed,
// and when the account is hidden and the actor is not its owner.
func rightsOn(ctx context.Context, q querier, actor money.PersonID, accountID int64) (Rights, error) {
	if actor <= 0 {
		return "", ErrNotFound
	}
	var owner int64
	var hidden bool
	var share *string
	err := q.QueryRow(ctx, `select a.owner_id, a.hidden, s.rights
		from accounts a
		left join account_shares s on s.account_id = a.id and s.person_id = $2
		where a.id = $1 and a.removed_at is null`, accountID, int64(actor)).Scan(&owner, &hidden, &share)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("find rights on account %d: %w", accountID, err)
	}
	if owner == int64(actor) {
		return RightsOwner, nil
	}
	if hidden || share == nil {
		return "", ErrNotFound
	}
	return Rights(*share), nil
}

// need returns ErrForbidden when have is below want. The actor can already
// see the account, so nothing is revealed.
func need(have, want Rights) error {
	if have.atLeast(want) {
		return nil
	}
	return ErrForbidden
}

// writeAccount runs fn in a transaction that first locks the account's row
// and checks that the actor has at least the rights need. No rights at all
// gives ErrNotFound. Visible but too few rights gives ErrForbidden. fn gets the actor's rights.
// Then the split of the account's payment follows the change, such as a new balance.
func (s *Service) writeAccount(ctx context.Context, actor money.PersonID, id int64, want Rights, fn func(tx pgx.Tx, have Rights) error) error {
	if actor <= 0 {
		return ErrNotFound
	}
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		return inAccount(ctx, tx, actor, id, want, fn)
	})
	if err == nil {
		s.followSplitsQuietly(ctx, ofAccounts, []int64{id})
	}
	return err
}

// writeOwed is writeAccount for a change by a person to what the account owes or
// what its payment holds. fn reports whether it changed anything: change then says
// what that does to the amounts a group shares.
func (s *Service) writeOwed(ctx context.Context, actor money.PersonID, id int64, want Rights, change shareChange, fn func(tx pgx.Tx) (bool, error)) error {
	return s.writePaying(ctx, actor, id, want, func(tx pgx.Tx, _ Rights) error {
		changed, err := fn(tx)
		if err != nil || !changed {
			return err
		}
		return s.followAccount(ctx, tx, actor, id, change)
	})
}

// writePaying is writeAccount for a change that can reach the bill of the
// account's own payment, take the account from the bills paid from it, or end the
// savings deposits from it. It locks their groups and the bills before the account, and
// the savings accounts of the deposits with it.
func (s *Service) writePaying(ctx context.Context, actor money.PersonID, id int64, want Rights, fn func(tx pgx.Tx, have Rights) error) error {
	if actor <= 0 {
		return ErrNotFound
	}
	return fromBills(pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		for _, sql := range []string{
			`select 1 from split_groups where id in (select sp.group_id from bill_splits sp join bills b on b.id = sp.bill_id
				where sp.paid_from_account_id = $1 or b.account_id = $1) order by id for update`,
			`select 1 from bills where paid_from_account_id = $1 or account_id = $1
				or id in (select bill_id from bill_splits where paid_from_account_id = $1) order by id for update`,
		} {
			if _, err := tx.Exec(ctx, sql, id); err != nil {
				return fmt.Errorf("lock the bills of account %d: %w", id, err)
			}
		}
		if err := lockAccountBills(ctx, tx, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `select 1 from accounts where id = $1
			or id in (select account_id from savings_deposits where from_account_id = $1) order by id for update`, id); err != nil {
			return fmt.Errorf("lock the savings deposits of account %d: %w", id, err)
		}
		return inAccount(ctx, tx, actor, id, want, fn)
	}))
}

// inAccount is writeAccount in tx.
func inAccount(ctx context.Context, tx pgx.Tx, actor money.PersonID, id int64, want Rights, fn func(tx pgx.Tx, have Rights) error) error {
	var locked int64
	err := tx.QueryRow(ctx, `select id from accounts where id = $1 for update`, id).Scan(&locked)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lock account %d: %w", id, err)
	}
	have, err := rightsOn(ctx, tx, actor, id)
	if err != nil {
		return err
	}
	if err := need(have, want); err != nil {
		return err
	}
	return fn(tx, have)
}

// readAccount runs fn in a read-only REPEATABLE READ transaction after
// checking that the actor has at least the rights want.
func (s *Service) readAccount(ctx context.Context, actor money.PersonID, id int64, want Rights, fn func(tx pgx.Tx, have Rights) error) error {
	if actor <= 0 {
		return ErrNotFound
	}
	return s.snapshot(ctx, func(tx pgx.Tx) error {
		have, err := rightsOn(ctx, tx, actor, id)
		if err != nil {
			return err
		}
		if err := need(have, want); err != nil {
			return err
		}
		return fn(tx, have)
	})
}

// snapshot runs fn in a read-only REPEATABLE READ transaction.
func (s *Service) snapshot(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, s.db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, fn)
}

// today returns today's date in the install time zone, as 00:00 UTC.
func (s *Service) today() time.Time {
	n := s.now().In(s.loc)
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}
