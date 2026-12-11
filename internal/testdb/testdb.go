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
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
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

func withDatabase(t testing.TB, raw, name string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %s: %v", envURL, err)
	}
	u.Path = "/" + name
	return u.String()
}

func quote(name string) string { return `"` + name + `"` }

func create(t testing.TB, fromTemplate bool) (*pgxpool.Pool, string) {
	t.Helper()
	ctx := context.Background()
	admin := adminURL(t)

	adminPool, err := pgxpool.New(ctx, admin)
	if err != nil {
		t.Fatalf("connect admin: %v", err)
	}
	// The cleanup below runs first (LIFO) and needs this pool; close it last.
	t.Cleanup(adminPool.Close)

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

	dbURL := withDatabase(t, admin, name)
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatalf("connect test database: %v", err)
	}
	t.Cleanup(func() {
		pool.Close()
		dropCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := adminPool.Exec(dropCtx, "drop database if exists "+quote(name)+" with (force)"); err != nil {
			t.Errorf("drop test database %s: %v", name, err)
		}
	})
	return pool, dbURL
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
	u, err := url.Parse(admin)
	if err != nil {
		return err
	}
	u.Path = "/" + building
	pool, err := db.Open(ctx, u.String())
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
