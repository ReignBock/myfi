package db_test

import (
	"context"
	"testing"

	"github.com/ReignBock/myfi/internal/db"
	"github.com/ReignBock/myfi/internal/testdb"
)

func TestMigrateFromEmpty(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Empty(t)

	v, err := db.Migrate(ctx, pool)
	if err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	if v != 1 {
		t.Fatalf("first Migrate version = %d, want 1", v)
	}
	v, err = db.Migrate(ctx, pool)
	if err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if v != 1 {
		t.Fatalf("second Migrate version = %d, want 1", v)
	}

	var applied int
	if err := pool.QueryRow(ctx, `select count(*) from goose_db_version where version_id = 1`).Scan(&applied); err != nil {
		t.Fatal(err)
	}
	if applied != 1 {
		t.Fatalf("migration 1 recorded %d times, want 1", applied)
	}
	var exists bool
	if err := pool.QueryRow(ctx, `select to_regclass('public.bills') is not null`).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Fatal("table bills does not exist")
	}
}
