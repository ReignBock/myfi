package testdb_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReignBock/myfi/internal/testdb"
)

func TestNewIsolated(t *testing.T) {
	ctx := context.Background()
	a := testdb.New(t)
	b := testdb.New(t)

	if _, err := a.Exec(ctx, `insert into split_groups (name) values ('only in a')`); err != nil {
		t.Fatal(err)
	}
	var inA, inB int
	if err := a.QueryRow(ctx, `select count(*) from split_groups`).Scan(&inA); err != nil {
		t.Fatal(err)
	}
	if err := b.QueryRow(ctx, `select count(*) from split_groups`).Scan(&inB); err != nil {
		t.Fatal(err)
	}
	if inA != 1 || inB != 0 {
		t.Fatalf("rows in a = %d, in b = %d; want 1 and 0", inA, inB)
	}
	for name, pool := range map[string]*pgxpool.Pool{"a": a, "b": b} {
		var exists bool
		if err := pool.QueryRow(ctx, `select to_regclass('public.split_entries') is not null`).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if !exists {
			t.Fatalf("database %s has no split_entries table", name)
		}
	}
}
