// Package testdb gives each test its own PostgreSQL database.
//
// It connects with the admin URL in MYFI_TEST_DATABASE_URL. New clones a
// migrated template database, so each test starts from the full schema
// without running migrations.
package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReignBock/myfi/internal/db"
)

const (
	envURL = "MYFI_TEST_DATABASE_URL"
	// lockKey is the advisory lock that serializes template creation and
	// cloning across the test binaries that go test runs in parallel.
	lockKey = 0x6d796669_7465_7374
)

// New returns a fresh database cloned from the migrated template. Cleanup
// closes the pool and drops the database.
func New(t testing.TB) *pgxpool.Pool {
	t.Helper()
	pool, _ := create(t, true)
	return pool
}

// NewURL is New for code that opens its own connections: it returns the URL
// of a fresh database cloned from the migrated template. Cleanup drops it.
func NewURL(t testing.TB) string {
	t.Helper()
	_, dbURL := create(t, true)
	return dbURL
}

// Empty returns a fresh database with no tables. Cleanup drops it.
func Empty(t testing.TB) *pgxpool.Pool {
	t.Helper()
	pool, _ := create(t, false)
	return pool
}

func adminURL(t testing.TB) string {
	t.Helper()
	u := os.Getenv(envURL)
	if u == "" {
		if os.Getenv("CI") != "" {
			t.Fatalf("%s is not set", envURL)
		}
		t.Skipf("%s is not set", envURL)
	}
	return u
}

// withDatabase returns raw pointed at database name. raw is a postgres://
// URL or a keyword DSN ("host=/run/pg user=postgres"). Every other setting,
// the host included, stays as it was: pgconn parses both to check that.
func withDatabase(raw, name string) (string, error) {
	before, err := pgconn.ParseConfig(raw)
	if err != nil {
		return "", fmt.Errorf("parse %s: %w", envURL, err)
	}
	var out string
	if strings.HasPrefix(raw, "postgres://") || strings.HasPrefix(raw, "postgresql://") {
		u, err := url.Parse(raw)
		if err != nil {
			return "", fmt.Errorf("parse %s: %w", envURL, err)
		}
		u.Path = "/" + name
		u.RawPath = ""
		out = u.String()
	} else {
		// In a keyword DSN the last dbname wins.
		escaped := strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(name)
		out = raw + " dbname='" + escaped + "'"
	}
	after, err := pgconn.ParseConfig(out)
	if err != nil {
		return "", fmt.Errorf("parse the test database URL: %w", err)
	}
	if after.Database != name || after.Host != before.Host || after.Port != before.Port || after.User != before.User {
		return "", fmt.Errorf("pointing %s at database %q changed more than the database", envURL, name)
	}
	return out, nil
}

// quote quotes a database name as an SQL identifier.
func quote(name string) string { return pgx.Identifier{name}.Sanitize() }

// dropDatabase drops name, waiting at most 2 minutes: the server first writes every open
// file of the other test databases to disk, thousands when many tests run at once. It opens
// a connection of its own, so a test that runs holds none to the admin database.
func dropDatabase(admin, name string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()
	_, err = conn.Exec(ctx, "drop database if exists "+quote(name)+" with (force)")
	return err
}

func create(t testing.TB, fromTemplate bool) (*pgxpool.Pool, string) {
	t.Helper()
	ctx := context.Background()
	admin := adminURL(t)

	adminPool, err := pgxpool.New(ctx, admin)
	if err != nil {
		t.Fatalf("connect admin: %v", err)
	}
	defer adminPool.Close()

	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		t.Fatal(err)
	}
	name := "myfi_test_" + hex.EncodeToString(buf[:])

	if fromTemplate {
		err = cloneTemplate(ctx, adminPool, admin, name)
	} else {
		_, err = adminPool.Exec(ctx, "create database "+quote(name))
	}
	if err != nil {
		t.Fatalf("create test database: %v", err)
	}

	// The database exists from here on, so every way out drops it.
	pool, dbURL, err := open(ctx, admin, name)
	if err != nil {
		if dropErr := dropDatabase(admin, name); dropErr != nil {
			t.Errorf("drop test database %s: %v", name, dropErr)
		}
		t.Fatalf("connect test database: %v", err)
	}
	t.Cleanup(func() {
		pool.Close()
		if err := dropDatabase(admin, name); err != nil {
			t.Errorf("drop test database %s: %v", name, err)
		}
	})
	return pool, dbURL
}

// openPool is pgxpool.New; a test swaps it to make the connection fail.
var openPool = pgxpool.New

// open connects to database name on admin's server.
func open(ctx context.Context, admin, name string) (*pgxpool.Pool, string, error) {
	dbURL, err := withDatabase(admin, name)
	if err != nil {
		return nil, "", err
	}
	pool, err := openPool(ctx, dbURL)
	if err != nil {
		return nil, "", err
	}
	return pool, dbURL, nil
}

// cloneTemplate creates name from the migrated template, building the
// template first when it does not exist. One advisory lock covers both
// steps: PostgreSQL refuses to clone a template that has other sessions.
func cloneTemplate(ctx context.Context, adminPool *pgxpool.Pool, admin, name string) error {
	template, err := templateName()
	if err != nil {
		return err
	}

	conn, err := adminPool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "select pg_advisory_lock($1)", int64(lockKey)); err != nil {
		return fmt.Errorf("take template lock: %w", err)
	}
	defer func() {
		_, _ = conn.Exec(context.WithoutCancel(ctx), "select pg_advisory_unlock($1)", int64(lockKey))
	}()

	var exists bool
	if err := conn.QueryRow(ctx, "select exists (select 1 from pg_database where datname = $1)", template).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		if err := dropStaleTemplates(ctx, conn, template); err != nil {
			return fmt.Errorf("drop stale templates: %w", err)
		}
		if err := buildTemplate(ctx, conn, admin, template); err != nil {
			return fmt.Errorf("build template: %w", err)
		}
	}
	_, err = conn.Exec(ctx, "create database "+quote(name)+" template "+quote(template))
	return err
}

// buildTemplate migrates a scratch database and renames it to template, so a
// crash never leaves a half-built template under the final name.
func buildTemplate(ctx context.Context, conn *pgxpool.Conn, admin, template string) error {
	building := template + "_building"
	if _, err := conn.Exec(ctx, "drop database if exists "+quote(building)+" with (force)"); err != nil {
		return err
	}
	if _, err := conn.Exec(ctx, "create database "+quote(building)); err != nil {
		return err
	}
	buildURL, err := withDatabase(admin, building)
	if err != nil {
		return err
	}
	pool, err := db.Open(ctx, buildURL)
	if err != nil {
		return err
	}
	_, err = db.Migrate(ctx, pool)
	pool.Close()
	if err != nil {
		return err
	}
	_, err = conn.Exec(ctx, "alter database "+quote(building)+" rename to "+quote(template))
	return err
}

// templatePrefix starts the name of every template database, current or not.
const templatePrefix = "myfi_template_"

// templateName names the template for the embedded migrations. A change to
// any migration gives a new name, so an old template is never reused.
func templateName() (string, error) {
	version, err := db.SchemaVersion()
	if err != nil {
		return "", err
	}
	hash, err := db.MigrationsHash()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s%d_%s", templatePrefix, version, hash), nil
}

// dropStaleTemplates drops every template database except keep, including
// half-built ones. Migrations changed since they were built, so nothing
// clones them again. The caller holds the template lock, so no test is
// cloning one. A test run from a checkout with other migrations rebuilds its
// own template on its next run.
func dropStaleTemplates(ctx context.Context, conn *pgxpool.Conn, keep string) error {
	rows, err := conn.Query(ctx, `select datname from pg_database where left(datname, $1) = $2 and datname <> $3`,
		len(templatePrefix), templatePrefix, keep)
	if err != nil {
		return err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, name := range names {
		if _, err := conn.Exec(ctx, "drop database if exists "+quote(name)+" with (force)"); err != nil {
			return err
		}
	}
	return nil
}
