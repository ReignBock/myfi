package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReignBock/myfi/internal/money"
)

// SessionCookie holds 32 random bytes, base64url. The sessions table stores
// their SHA-256, so a database copy cannot be replayed as a cookie.
const SessionCookie = "__Host-myfi_session"

const (
	idleTimeout      = 30 * 24 * time.Hour
	absoluteLifetime = 90 * 24 * time.Hour
	refreshInterval  = time.Hour
	tokenBytes       = 32

	kindPerson = "person"
	kindAdmin  = "admin"
)

type newSession struct {
	kind      string
	personID  int64
	adminSub  string
	adminName string
}

func setSessionCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookie,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
}

// cookieHash decodes a session cookie value and returns its SHA-256. It
// reports false for anything but 32 base64url bytes.
func cookieHash(value string) ([]byte, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || len(raw) != tokenBytes {
		return nil, false
	}
	sum := sha256.Sum256(raw)
	return sum[:], true
}

// Sessions owns the SQL for the sessions table. It needs only the database,
// so code that ends sessions, such as package admin, can use it without
// loading the sign-in provider.
type Sessions struct {
	pool *pgxpool.Pool
}

// NewSessions returns the session store over pool.
func NewSessions(pool *pgxpool.Pool) *Sessions { return &Sessions{pool: pool} }

const deletePersonSessionsSQL = `delete from sessions where person_id = $1`

// DeleteSessionsFor ends every session of the person.
func (s *Sessions) DeleteSessionsFor(ctx context.Context, person money.PersonID) error {
	if _, err := s.pool.Exec(ctx, deletePersonSessionsSQL, int64(person)); err != nil {
		return fmt.Errorf("delete sessions for person %d: %w", person, err)
	}
	return nil
}

// DeleteSessionsForTx ends every session of the person inside tx, so the
// deletion commits or rolls back with the caller's other changes.
func (s *Sessions) DeleteSessionsForTx(ctx context.Context, tx pgx.Tx, person money.PersonID) error {
	if _, err := tx.Exec(ctx, deletePersonSessionsSQL, int64(person)); err != nil {
		return fmt.Errorf("delete sessions for person %d: %w", person, err)
	}
	return nil
}

func (s *Sessions) insert(ctx context.Context, hash []byte, n newSession, now time.Time) error {
	var personID *int64
	var adminSub, adminName *string
	if n.kind == kindPerson {
		personID = &n.personID
	} else {
		adminSub, adminName = &n.adminSub, &n.adminName
	}
	_, err := s.pool.Exec(ctx, `
		insert into sessions (id_hash, kind, person_id, admin_sub, admin_name, created_at, last_seen_at, expires_at)
		values ($1, $2, $3, $4, $5, $6, $6, $7)`,
		hash, n.kind, personID, adminSub, adminName, now, now.Add(absoluteLifetime))
	if err != nil {
		return fmt.Errorf("insert session: %w", err)
	}
	return nil
}

func (s *Sessions) deleteHash(ctx context.Context, hash []byte) error {
	_, err := s.pool.Exec(ctx, `delete from sessions where id_hash = $1`, hash)
	return err
}

// sweep deletes sessions past either limit. The table stays small without a
// job.
func (s *Sessions) sweep(ctx context.Context, now time.Time) error {
	_, err := s.pool.Exec(ctx, `delete from sessions where expires_at <= $1 or last_seen_at <= $2`,
		now, now.Add(-idleTimeout))
	return err
}

func (s *Sessions) touch(ctx context.Context, hash []byte, now time.Time) error {
	_, err := s.pool.Exec(ctx, `update sessions set last_seen_at = $2 where id_hash = $1`, hash, now)
	return err
}

// deleteAdmin ends every administrator session of the login sub.
func (s *Sessions) deleteAdmin(ctx context.Context, sub string) error {
	_, err := s.pool.Exec(ctx, `delete from sessions where kind = $1 and admin_sub = $2`, kindAdmin, sub)
	return err
}

// endPersonAccess stores groups on the person row for sub, if there is one,
// and ends that person's sessions.
func (s *Sessions) endPersonAccess(ctx context.Context, sub string, groups []string) error {
	_, err := s.pool.Exec(ctx, `
		with p as (update people set groups = $2 where sub = $1 returning id)
		delete from sessions where person_id in (select id from p)`,
		sub, orEmpty(groups))
	return err
}

// sessionRow is a stored session joined with its person, if it has one.
type sessionRow struct {
	kind                  string
	personID              *int64
	adminSub, adminName   *string
	lastSeen, expires     time.Time
	personSub, personName *string
	personOK              bool
}

// load reads the session with hash. It reports false when there is none.
// personOK is the personAccess condition for the given groups.
func (s *Sessions) load(ctx context.Context, hash []byte, userGroups, adminGroups []string) (sessionRow, bool, error) {
	var r sessionRow
	err := s.pool.QueryRow(ctx, `
		select s.kind, s.person_id, s.admin_sub, s.admin_name, s.last_seen_at, s.expires_at,
		       p.sub, p.display_name, coalesce(`+personAccess+`, false)
		from sessions s left join people p on p.id = s.person_id
		where s.id_hash = $1`, hash, orEmpty(userGroups), orEmpty(adminGroups)).
		Scan(&r.kind, &r.personID, &r.adminSub, &r.adminName, &r.lastSeen, &r.expires, &r.personSub, &r.personName, &r.personOK)
	if errors.Is(err, pgx.ErrNoRows) {
		return sessionRow{}, false, nil
	}
	if err != nil {
		return sessionRow{}, false, fmt.Errorf("load session: %w", err)
	}
	return r, true, nil
}

// startSession stores a new session and sets its cookie. A session the
// browser already held is ended, so sign-in always gives a fresh ID.
func (a *Auth) startSession(ctx context.Context, w http.ResponseWriter, r *http.Request, s newSession) error {
	raw := make([]byte, tokenBytes)
	_, _ = rand.Read(raw) // crypto/rand.Read never fails; it aborts the program instead.
	sum := sha256.Sum256(raw)
	now := a.now()
	if err := a.sessions.insert(ctx, sum[:], s, now); err != nil {
		return err
	}
	if old, err := r.Cookie(SessionCookie); err == nil {
		if hash, ok := cookieHash(old.Value); ok {
			if err := a.sessions.deleteHash(ctx, hash); err != nil {
				a.log().LogAttrs(ctx, slog.LevelError, "end previous session", slog.Any("error", err))
			}
		}
	}
	if err := a.sessions.sweep(ctx, now); err != nil {
		a.log().LogAttrs(ctx, slog.LevelError, "sweep expired sessions", slog.Any("error", err))
	}
	setSessionCookie(w, base64.RawURLEncoding.EncodeToString(raw), int(absoluteLifetime.Seconds()))
	return nil
}

// sessionPrincipal loads the session for a cookie value. It reports false
// for an unknown, expired, or idle session, and for a person who no longer
// has person access (see personAccess). It refreshes last_seen_at at most
// once per refreshInterval.
func (a *Auth) sessionPrincipal(ctx context.Context, value string) (Principal, bool, error) {
	hash, ok := cookieHash(value)
	if !ok {
		return Principal{}, false, nil
	}
	row, found, err := a.sessions.load(ctx, hash, a.cfg.UserGroups, a.cfg.AdminGroups)
	if err != nil || !found {
		return Principal{}, false, err
	}

	now := a.now()
	var p Principal
	valid := now.Before(row.expires) && now.Sub(row.lastSeen) < idleTimeout
	switch {
	case !valid:
	case row.kind == kindPerson && row.personID != nil && row.personSub != nil && row.personOK:
		p = Principal{Kind: KindPerson, Via: ViaSession, PersonID: money.PersonID(*row.personID), Sub: *row.personSub, Name: *row.personName}
	case row.kind == kindAdmin && row.adminSub != nil && row.adminName != nil:
		p = Principal{Kind: KindAdmin, Via: ViaSession, Sub: *row.adminSub, Name: *row.adminName}
	default:
		valid = false
	}
	if !valid {
		if err := a.sessions.deleteHash(ctx, hash); err != nil {
			return Principal{}, false, fmt.Errorf("delete ended session: %w", err)
		}
		return Principal{}, false, nil
	}
	if now.Sub(row.lastSeen) >= refreshInterval {
		if err := a.sessions.touch(ctx, hash, now); err != nil {
			a.log().LogAttrs(ctx, slog.LevelError, "refresh session", slog.Any("error", err))
		}
	}
	return p, true, nil
}

// DeleteSessionsFor ends every session of the person.
func (a *Auth) DeleteSessionsFor(ctx context.Context, person money.PersonID) error {
	return a.sessions.DeleteSessionsFor(ctx, person)
}

// logout ends the request's session and expires its cookie. A request with a
// session cookie must pass the Origin check first.
func (a *Auth) logout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if ck, err := r.Cookie(SessionCookie); err == nil {
		if !sameOrigin(a.publicURL, r.Header.Get("Origin")) {
			problem(w, http.StatusForbidden, "The request did not come from this site.")
			return
		}
		if hash, ok := cookieHash(ck.Value); ok {
			if err := a.sessions.deleteHash(r.Context(), hash); err != nil {
				a.log().LogAttrs(r.Context(), slog.LevelError, "end session", slog.Any("error", err))
				problem(w, http.StatusInternalServerError, "")
				return
			}
		}
	}
	setSessionCookie(w, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

// PersonAccessSQL returns the SQL condition, on the people row p, for a
// person who may act as a person: access not removed, and stored groups (from
// the last sign-in) in a user group and in no admin group. userParam and
// adminParam are the numbers of the query parameters that hold the
// configured user groups and admin groups. A sign-in that makes a login an
// administrator, or takes it out of every user group, stores those groups,
// so the person's sessions and bearer tokens stop working. Package splits
// uses the same condition to decide who can join a split group.
func PersonAccessSQL(userParam, adminParam int) string {
	return fmt.Sprintf(`p.access_removed_at is null and p.groups && $%d::text[] and not (p.groups && $%d::text[])`,
		userParam, adminParam)
}

// personAccess is PersonAccessSQL with the user groups as $2 and the admin
// groups as $3.
var personAccess = PersonAccessSQL(2, 3)
