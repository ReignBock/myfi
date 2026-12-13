package accounts

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/simplefin"
)

// Connection is a person's SimpleFIN connection. It never carries the access
// URL.
type Connection struct {
	ID             int64
	PersonID       money.PersonID
	SyncMinute     int // minute of the day the daily sync runs, 0 to 1439
	LastSyncedAt   *time.Time
	DisconnectedAt *time.Time
	CreatedAt      time.Time
}

// ConnectionAAD is the additional data that binds a sealed access URL to its
// connection row.
func ConnectionAAD(id int64) string { return "simplefin:" + strconv.FormatInt(id, 10) }

// Connect claims a SimpleFIN setup token and stores the access URL, sealed.
// A person has one connection. When they already have one, open or closed, Connect
// replaces its access URL, reopens it if closed, and keeps its accounts. Connect runs no sync.
func (s *Service) Connect(ctx context.Context, actor money.PersonID, setupToken string) (Connection, error) {
	if err := requirePerson(ctx, s.db, actor); err != nil {
		return Connection{}, err
	}
	if s.box == nil {
		return Connection{}, &ConflictError{Reason: "Bank sync is not set up on this server."}
	}
	accessURL, err := s.sf.Claim(ctx, setupToken)
	switch {
	case errors.Is(err, simplefin.ErrBadSetupToken):
		return Connection{}, &ValidationError{Field: "setupToken", Message: "This is not a SimpleFIN setup token. Copy the whole token from SimpleFIN Bridge."}
	case errors.Is(err, simplefin.ErrTokenUsed):
		return Connection{}, &ValidationError{Field: "setupToken", Message: "SimpleFIN does not accept this token. It may be used already. Create a new token."}
	case err != nil:
		// The client scrubs URLs from its errors; the token is never in them.
		return Connection{}, fmt.Errorf("claim setup token: %w", err)
	}

	var conn Connection
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// Serialize one person's connects.
		var lock int64
		if err := tx.QueryRow(ctx, `select id from people where id = $1 for no key update`, int64(actor)).Scan(&lock); err != nil {
			return fmt.Errorf("lock person: %w", err)
		}
		err := tx.QueryRow(ctx, `select id from simplefin_connections
			where person_id = $1 and disconnected_at is null for update`, int64(actor)).Scan(&conn.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			// Reopen the most recent closed connection, so its accounts stay attached.
			err = tx.QueryRow(ctx, `select id from simplefin_connections
				where person_id = $1 order by id desc limit 1 for update`, int64(actor)).Scan(&conn.ID)
			if err == nil {
				_, err = tx.Exec(ctx, `update simplefin_connections set disconnected_at = null where id = $1`, conn.ID)
			}
		}
		if errors.Is(err, pgx.ErrNoRows) {
			minute, rerr := rand.Int(rand.Reader, big.NewInt(1440))
			if rerr != nil {
				return fmt.Errorf("pick sync minute: %w", rerr)
			}
			// The ID is the sealing context, so insert first with empty credentials.
			err = tx.QueryRow(ctx, `insert into simplefin_connections (person_id, access_url_enc, sync_minute)
				values ($1, ''::bytea, $2) returning id`, int64(actor), minute.Int64()).Scan(&conn.ID)
		}
		if err != nil {
			return fmt.Errorf("find or create connection: %w", err)
		}
		sealed := s.box.Seal([]byte(accessURL), ConnectionAAD(conn.ID))
		if _, err := tx.Exec(ctx, `update simplefin_connections set access_url_enc = $2 where id = $1`, conn.ID, sealed); err != nil {
			return fmt.Errorf("store access url: %w", err)
		}
		return readConnection(ctx, tx, conn.ID, &conn)
	})
	if err != nil {
		return Connection{}, err
	}
	return conn, nil
}

func readConnection(ctx context.Context, q querier, id int64, c *Connection) error {
	var person int64
	err := q.QueryRow(ctx, `select id, person_id, sync_minute, last_synced_at, disconnected_at, created_at
		from simplefin_connections where id = $1`, id).
		Scan(&c.ID, &person, &c.SyncMinute, &c.LastSyncedAt, &c.DisconnectedAt, &c.CreatedAt)
	if err != nil {
		return fmt.Errorf("read connection %d: %w", id, err)
	}
	c.PersonID = money.PersonID(person)
	return nil
}

// Disconnect drops the credentials of the actor's own open connection and
// marks it disconnected. The accounts stay. Anything else gives ErrNotFound.
func (s *Service) Disconnect(ctx context.Context, actor money.PersonID, connID int64) error {
	if err := requirePerson(ctx, s.db, actor); err != nil {
		return err
	}
	tag, err := s.db.Exec(ctx, `update simplefin_connections
		set disconnected_at = $3, access_url_enc = ''::bytea
		where id = $1 and person_id = $2 and disconnected_at is null`, connID, int64(actor), s.now())
	if err != nil {
		return fmt.Errorf("disconnect %d: %w", connID, err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
