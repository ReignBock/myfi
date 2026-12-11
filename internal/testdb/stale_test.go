package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestDropStaleTemplates(t *testing.T) {
	ctx := context.Background()
	New(t) // makes sure the current template exists
	current, err := templateName()
	if err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, adminURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var buf [4]byte
	_, _ = rand.Read(buf[:])
	stale := "myfi_template_0_stale" + hex.EncodeToString(buf[:])
	other := "myfi_test_keep" + hex.EncodeToString(buf[:])
	for _, name := range []string{stale, other} {
		if _, err := pool.Exec(ctx, "create database "+quote(name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, name := range []string{stale, other} {
			_, _ = pool.Exec(context.Background(), "drop database if exists "+quote(name)+" with (force)")
		}
	})

	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "select pg_advisory_lock($1)", int64(lockKey)); err != nil {
		t.Fatal(err)
	}
	err = dropStaleTemplates(ctx, conn, current)
	_, _ = conn.Exec(ctx, "select pg_advisory_unlock($1)", int64(lockKey))
	if err != nil {
		t.Fatal(err)
	}
	exists := func(name string) bool {
		var ok bool
		if err := pool.QueryRow(ctx, "select exists (select 1 from pg_database where datname = $1)", name).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if exists(stale) {
		t.Error("stale template not dropped")
	}
	if !exists(current) {
		t.Error("current template dropped")
	}
	if !exists(other) {
		t.Error("a database that is not a template was dropped")
	}
}
