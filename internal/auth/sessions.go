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

// startSession stores a new session and sets its cookie. A session the
// browser already held is ended, so sign-in always gives a fresh ID.
func (a *Auth) startSession(ctx context.Context, w http.ResponseWriter, r *http.Request, s newSession) error {
	raw := make([]byte, tokenBytes)
	_, _ = rand.Read(raw) // crypto/rand.Read never fails; it aborts the program instead.
	sum := sha256.Sum256(raw)
	now := a.now()

	var personID *int64
	var adminSub, adminName *string
	if s.kind == kindPerson {
		personID = &s.personID
	} else {
		adminSub, adminName = &s.adminSub, &s.adminName
	}
	_, err := a.pool.Exec(ctx, `
		insert into sessions (id_hash, kind, person_id, admin_sub, admin_name, created_at, last_seen_at, expires_at)
		values ($1, $2, $3, $4, $5, $6, $6, $7)`,
		sum[:], s.kind, personID, adminSub, adminName, now, now.Add(absoluteLifetime))
	if err != nil {
		return fmt.Errorf("insert session: %w", err)
	}
	if old, err := r.Cookie(SessionCookie); err == nil {
		if hash, ok := cookieHash(old.Value); ok {
			if _, err := a.pool.Exec(ctx, `delete from sessions where id_hash = $1`, hash); err != nil {
				a.log().LogAttrs(ctx, slog.LevelError, "end previous session", slog.Any("error", err))
			}
		}
	}
	// Sweep sessions past either limit. The table stays small without a job.
	if _, err := a.pool.Exec(ctx, `delete from sessions where expires_at <= $1 or last_seen_at <= $2`,
		now, now.Add(-idleTimeout)); err != nil {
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
	var (
		kind                  string
		personID              *int64
		adminSub, adminName   *string
		lastSeen, expires     time.Time
		personSub, personName *string
		personOK              bool
	)
	err := a.pool.QueryRow(ctx, `
		select s.kind, s.person_id, s.admin_sub, s.admin_name, s.last_seen_at, s.expires_at,
		       p.sub, p.display_name, coalesce(`+personAccess+`, false)
		from sessions s left join people p on p.id = s.person_id
		where s.id_hash = $1`, hash, orEmpty(a.cfg.UserGroups), orEmpty(a.cfg.AdminGroups)).
		Scan(&kind, &personID, &adminSub, &adminName, &lastSeen, &expires, &personSub, &personName, &personOK)
	if errors.Is(err, pgx.ErrNoRows) {
		return Principal{}, false, nil
	}
	if err != nil {
		return Principal{}, false, fmt.Errorf("load session: %w", err)
	}

	now := a.now()
	var p Principal
	valid := now.Before(expires) && now.Sub(lastSeen) < idleTimeout
	switch {
	case !valid:
	case kind == kindPerson && personID != nil && personSub != nil && personOK:
		p = Principal{Kind: KindPerson, Via: ViaSession, PersonID: money.PersonID(*personID), Sub: *personSub, Name: *personName}
	case kind == kindAdmin && adminSub != nil && adminName != nil:
		p = Principal{Kind: KindAdmin, Via: ViaSession, Sub: *adminSub, Name: *adminName}
	default:
		valid = false
	}
	if !valid {
		if _, err := a.pool.Exec(ctx, `delete from sessions where id_hash = $1`, hash); err != nil {
			return Principal{}, false, fmt.Errorf("delete ended session: %w", err)
		}
		return Principal{}, false, nil
	}
	if now.Sub(lastSeen) >= refreshInterval {
		if _, err := a.pool.Exec(ctx, `update sessions set last_seen_at = $2 where id_hash = $1`, hash, now); err != nil {
			a.log().LogAttrs(ctx, slog.LevelError, "refresh session", slog.Any("error", err))
		}
	}
	return p, true, nil
}

// DeleteSessionsFor ends every session of the person.
func (a *Auth) DeleteSessionsFor(ctx context.Context, person money.PersonID) error {
	if _, err := a.pool.Exec(ctx, `delete from sessions where person_id = $1`, int64(person)); err != nil {
		return fmt.Errorf("delete sessions for person %d: %w", person, err)
	}
	return nil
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
			if _, err := a.pool.Exec(r.Context(), `delete from sessions where id_hash = $1`, hash); err != nil {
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
