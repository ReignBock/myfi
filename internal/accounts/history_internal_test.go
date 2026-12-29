package accounts

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/testdb"
)

func TestRecordWithNoActor(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := testdb.New(t)
	var person, acct int64
	if err := db.QueryRow(ctx, `insert into people (sub, display_name) values ('Jordan', 'Jordan') returning id`).Scan(&person); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `insert into accounts (owner_id, bank_name, name, kind, manual) values ($1, 'Manual', 'x', 'checking', true) returning id`, person).Scan(&acct); err != nil {
		t.Fatal(err)
	}
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		return record(ctx, tx, acct, nil, "sync.test", nil, nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(ctx, `select count(*) from account_history where account_id = $1 and actor_id is null`, acct).Scan(&n); err != nil || n != 1 {
		t.Fatalf("rows = %d, %v", n, err)
	}
}
