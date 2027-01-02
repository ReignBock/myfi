// Package admin holds what administrators do: list people, relink a person
// to a new sign-in ID, remove and restore access, read instance health, and
// read the admin log. It reads only people, sessions, the admin log, and
// whether a person is referenced by split data. It never reads amounts,
// bills, or split group contents, so administrators cannot see finances.
package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/version"
)

// Actions recorded in the admin log.
const (
	ActionRelinked       = "person.relinked"
	ActionAccessRemoved  = "person.access_removed"
	ActionAccessRestored = "person.access_restored"
)

// MaxLogLimit is the largest page Log returns.
const MaxLogLimit = 100

// uniqueViolation is the PostgreSQL error code for a unique constraint.
const uniqueViolation = "23505"

// maxSubLen is the longest sign-in ID Relink accepts.
const maxSubLen = 255

// Actor is the administrator acting, from their session.
type Actor struct{ Sub, Name string }

// PersonRow is a person as administrators see them. Groups are the identity
// provider groups stored at the last sign-in, not split groups.
type PersonRow struct {
	ID            money.PersonID
	Name, Sub     string
	LastSignIn    *time.Time
	Groups        []string
	AccessRemoved bool
}

// Health is the state of the instance.
type Health struct {
	Version       string
	DatabaseOK    bool
	SchemaVersion int64
}

// LogEntry is one admin log row. Target is nil once the person is deleted.
type LogEntry struct {
	ID     int64
	At     time.Time
	Admin  Actor
	Action string
	Target *money.PersonID
	Detail json.RawMessage
}

// SessionDeleter ends a person's sessions inside a transaction.
// *auth.Sessions implements it.
type SessionDeleter interface {
	DeleteSessionsForTx(ctx context.Context, tx pgx.Tx, person money.PersonID) error
}

// ErrNotFound means there is no person with the ID.
var ErrNotFound = errors.New("not found")

// ValidationError means a request value is not valid. Field names it as the
// API does, for example "sub".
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

// Service runs administrator actions over the database.
type Service struct {
	db       *pgxpool.Pool
	sessions SessionDeleter
	// beforeRelinkUpdate, when set by a test, runs just before Relink
	// changes the sub.
	beforeRelinkUpdate func()
}

// New returns a service. sessions ends a person's sessions when access is
// removed or the person is relinked.
func New(pool *pgxpool.Pool, sessions SessionDeleter) *Service {
	return &Service{db: pool, sessions: sessions}
}

// ListPeople returns every person, by name, then ID.
func (s *Service) ListPeople(ctx context.Context) ([]PersonRow, error) {
	rows, err := s.db.Query(ctx, `
		select id, display_name, sub, last_sign_in_at, groups, access_removed_at is not null
		from people order by display_name, id`)
	if err != nil {
		return nil, fmt.Errorf("list people: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (PersonRow, error) {
		var (
			p  PersonRow
			id int64
		)
		err := r.Scan(&id, &p.Name, &p.Sub, &p.LastSignIn, &p.Groups, &p.AccessRemoved)
		p.ID = money.PersonID(id)
		return p, err
	})
	if err != nil {
		return nil, fmt.Errorf("list people: %w", err)
	}
	return out, nil
}

// hasDataSQL is true when the person $1 is a split group member or is named
// by any split or account data. Such a person cannot be deleted. It looks
// at every column whose reference to people restricts a delete, and reads only
// whether a row exists, never what it holds.
const hasDataSQL = `
	select exists (select 1 from group_members where person_id = $1)
	    or exists (select 1 from bill_type_portions where person_id = $1)
	    or exists (select 1 from bills where owner_id = $1)
	    or exists (select 1 from bill_dues where closed_by = $1)
	    or exists (select 1 from bill_splits where payer_id = $1)
	    or exists (select 1 from bill_split_portions where person_id = $1)
	    or exists (select 1 from bill_history where actor_id = $1)
	    or exists (select 1 from split_entries where payer_id = $1)
	    or exists (select 1 from split_entry_portions where person_id = $1)
	    or exists (select 1 from settled_months where settled_by = $1)
	    or exists (select 1 from history where actor_id = $1)
	    or exists (select 1 from simplefin_connections where person_id = $1)
	    or exists (select 1 from accounts where owner_id = $1)
	    or exists (select 1 from transactions where created_by = $1)
	    or exists (select 1 from transaction_comments where person_id = $1)
	    or exists (select 1 from account_shares where person_id = $1)
	    or exists (select 1 from finance_days where person_id = $1)
	    or exists (select 1 from confirmed_balances where confirmed_by = $1)
	    or exists (select 1 from due_handled where by_person = $1)
	    or exists (select 1 from bill_links where linked_by = $1 or acknowledged_by = $1 or payer_id = $1)
	    or exists (select 1 from payment_links where linked_by = $1 or payer_id = $1)
	    or exists (select 1 from transfer_pairs where linked_by = $1)
	    or exists (select 1 from suggestions where person_id = $1)
	    or exists (select 1 from auto_confirm where person_id = $1)
	    or exists (select 1 from account_history where actor_id = $1)
	    or exists (select 1 from person_history where person_id = $1 or actor_id = $1)
	    or exists (select 1 from budget_history where actor_id = $1)
	    or exists (select 1 from pay_missed where person_id = $1)
	    or exists (select 1 from expected_matches where matched_by = $1 or acknowledged_by = $1)
	    or exists (select 1 from promotion_dismissals where person_id = $1)
	    or exists (select 1 from savings_interest where picked_by = $1)
	    or exists (select 1 from interest_marks where marked_by = $1)
	    or exists (select 1 from rate_warning_dismissals where person_id = $1)
	    or exists (select 1 from shortfall_dismissals where person_id = $1)
	    or exists (select 1 from savings_deposits where person_id = $1)
	    or exists (select 1 from savings_deposit_ticks where person_id = $1)
	    or exists (select 1 from deposit_dismissals where person_id = $1)`

// Relink gives the person a new sign-in ID, for a provider switch. The
// person keeps their data. Another person who already has newSub is deleted
// first when they have no data; with data, Relink gives a ConflictError. The
// person's sessions end, so they sign in again under the new login. The same
// sign-in ID as now changes nothing and is not logged.
func (s *Service) Relink(ctx context.Context, by Actor, id money.PersonID, newSub string) error {
	newSub = strings.TrimSpace(newSub)
	if n := utf8.RuneCountInString(newSub); n < 1 || n > maxSubLen {
		return &ValidationError{Field: "sub", Message: "The sign-in ID must be 1 to 255 characters."}
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var oldSub string
		err := tx.QueryRow(ctx, `select sub from people where id = $1 for update`, int64(id)).Scan(&oldSub)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("load person: %w", err)
		}
		if oldSub == newSub {
			return nil
		}
		detail := map[string]any{"oldSub": oldSub, "newSub": newSub}
		// The row lock blocks new references to the other person (a foreign
		// key check takes a key share lock), so the data check holds until
		// the delete.
		var other int64
		err = tx.QueryRow(ctx, `select id from people where sub = $1 for update`, newSub).Scan(&other)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return fmt.Errorf("load person with the new sign-in ID: %w", err)
		default:
			var hasData bool
			if err := tx.QueryRow(ctx, hasDataSQL, other).Scan(&hasData); err != nil {
				return fmt.Errorf("check person data: %w", err)
			}
			if hasData {
				return &ConflictError{Reason: "That sign-in ID already belongs to a person with data."}
			}
			// Their sessions go with them (on delete cascade), and admin log
			// rows that named them keep a null target.
			if _, err := tx.Exec(ctx, `delete from people where id = $1`, other); err != nil {
				return fmt.Errorf("delete empty person: %w", err)
			}
			detail["removedPersonId"] = other
		}
		if s.beforeRelinkUpdate != nil {
			s.beforeRelinkUpdate()
		}
		// A sign-in or another relink can take newSub after the check above.
		// The unique constraint on people.sub then refuses the update.
		_, err = tx.Exec(ctx, `update people set sub = $2 where id = $1`, int64(id), newSub)
		if pe := (*pgconn.PgError)(nil); errors.As(err, &pe) && pe.Code == uniqueViolation {
			return &ConflictError{Reason: "That sign-in ID already belongs to another person."}
		}
		if err != nil {
			return fmt.Errorf("relink person: %w", err)
		}
		if err := s.sessions.DeleteSessionsForTx(ctx, tx, id); err != nil {
			return err
		}
		return writeLog(ctx, tx, by, ActionRelinked, id, detail)
	})
}

// RemoveAccess removes the person's access and ends their sessions. Their
// bills, history, and memberships stay. A person whose access is already
// removed is left as is, with no second log row.
func (s *Service) RemoveAccess(ctx context.Context, by Actor, id money.PersonID) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		changed, err := setRemoved(ctx, tx, id, `update people set access_removed_at = now()
			where id = $1 and access_removed_at is null returning id`)
		if err != nil || !changed {
			return err
		}
		if err := s.sessions.DeleteSessionsForTx(ctx, tx, id); err != nil {
			return err
		}
		return writeLog(ctx, tx, by, ActionAccessRemoved, id, nil)
	})
}

// RestoreAccess restores the person's access. Sign-in still requires a user
// group. A person whose access was not removed is left as is, with no log
// row.
func (s *Service) RestoreAccess(ctx context.Context, by Actor, id money.PersonID) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		changed, err := setRemoved(ctx, tx, id, `update people set access_removed_at = null
			where id = $1 and access_removed_at is not null returning id`)
		if err != nil || !changed {
			return err
		}
		return writeLog(ctx, tx, by, ActionAccessRestored, id, nil)
	})
}

// setRemoved runs update, which returns the row only when it changed it. It
// reports whether it did, and gives ErrNotFound when there is no person.
func setRemoved(ctx context.Context, tx pgx.Tx, id money.PersonID, update string) (bool, error) {
	var got int64
	err := tx.QueryRow(ctx, update, int64(id)).Scan(&got)
	if err == nil {
		return true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return false, fmt.Errorf("change access: %w", err)
	}
	var exists bool
	if err := tx.QueryRow(ctx, `select exists (select 1 from people where id = $1)`, int64(id)).Scan(&exists); err != nil {
		return false, fmt.Errorf("find person: %w", err)
	}
	if !exists {
		return false, ErrNotFound
	}
	return false, nil
}

func writeLog(ctx context.Context, tx pgx.Tx, by Actor, action string, target money.PersonID, detail map[string]any) error {
	var raw []byte
	if detail != nil {
		var err error
		if raw, err = json.Marshal(detail); err != nil {
			return fmt.Errorf("encode admin log detail: %w", err)
		}
	}
	_, err := tx.Exec(ctx, `
		insert into admin_log (admin_sub, admin_name, action, target_person_id, detail)
		values ($1, $2, $3, $4, $5)`, by.Sub, by.Name, action, int64(target), raw)
	if err != nil {
		return fmt.Errorf("write admin log: %w", err)
	}
	return nil
}

// healthTimeout bounds the database check, so a stuck database still gives
// a health answer.
const healthTimeout = 2 * time.Second

// Health reports the version, whether the database answers, and the schema
// version. A database that does not answer gives DatabaseOK false and
// SchemaVersion 0, never an error.
func (s *Service) Health(ctx context.Context) Health {
	h := Health{Version: version.Version}
	pctx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()
	// goose_db_version is goose's default table, which db.Migrate uses.
	var v *int64
	err := s.db.QueryRow(pctx, `select max(version_id) from goose_db_version where is_applied`).Scan(&v)
	if err != nil || v == nil {
		return h
	}
	h.DatabaseOK, h.SchemaVersion = true, *v
	return h
}

// Log returns admin log entries older than before (0 for the newest), newest
// first, at most limit (1 to MaxLogLimit).
func (s *Service) Log(ctx context.Context, before int64, limit int) ([]LogEntry, error) {
	if before < 0 {
		return nil, &ValidationError{Field: "before", Message: "The before value cannot be negative."}
	}
	if limit < 1 || limit > MaxLogLimit {
		return nil, &ValidationError{Field: "limit", Message: "The limit must be from 1 to 100."}
	}
	rows, err := s.db.Query(ctx, `
		select id, at, admin_sub, admin_name, action, target_person_id, detail
		from admin_log where ($1 = 0 or id < $1)
		order by id desc limit $2`, before, limit)
	if err != nil {
		return nil, fmt.Errorf("list admin log: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (LogEntry, error) {
		var (
			e      LogEntry
			target *int64
		)
		if err := r.Scan(&e.ID, &e.At, &e.Admin.Sub, &e.Admin.Name, &e.Action, &target, &e.Detail); err != nil {
			return LogEntry{}, err
		}
		if target != nil {
			t := money.PersonID(*target)
			e.Target = &t
		}
		return e, nil
	})
	if err != nil {
		return nil, fmt.Errorf("list admin log: %w", err)
	}
	return out, nil
}
