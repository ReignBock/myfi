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
	if v != 11 {
		t.Fatalf("first Migrate version = %d, want 11", v)
	}
	v, err = db.Migrate(ctx, pool)
	if err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if v != 11 {
		t.Fatalf("second Migrate version = %d, want 11", v)
	}

	for _, version := range []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11} {
		var applied int
		if err := pool.QueryRow(ctx, `select count(*) from goose_db_version where version_id = $1`, version).Scan(&applied); err != nil {
			t.Fatal(err)
		}
		if applied != 1 {
			t.Fatalf("migration %d recorded %d times, want 1", version, applied)
		}
	}
	var exists bool
	if err := pool.QueryRow(ctx, `select to_regclass('public.bills') is not null`).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Fatal("table bills does not exist")
	}
	for _, table := range []string{
		"simplefin_connections", "simplefin_requests", "connection_errors", "accounts",
		"account_balances", "transactions", "transaction_comments", "account_shares",
		"finance_days", "account_details", "promotions", "planned_payments",
		"confirmed_balances", "due_handled", "bill_links", "payment_links",
		"transfer_pairs", "suggestions", "auto_confirm", "account_history",
		"budgets", "budget_amounts", "pay_sources", "recurring_paid_from", "budget_history", "expected_matches", "loan_escrow", "promotion_dismissals",
		"savings_rates", "savings_interest", "interest_marks", "rate_warning_dismissals", "shortfall_dismissals",
	} {
		if err := pool.QueryRow(ctx, `select to_regclass('public.' || $1) is not null`, table).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if !exists {
			t.Errorf("table %s does not exist", table)
		}
	}
}

// TestLoanTypeMigration: a loan that already has escrow is a mortgage; any
// other loan has no type until someone chooses one.
func TestLoanTypeMigration(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Empty(t)
	if err := db.MigrateTo(ctx, pool, 10); err != nil {
		t.Fatalf("migrate to 10: %v", err)
	}
	var person, home, car int64
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(pool.QueryRow(ctx, `insert into people (sub, display_name) values ('s1', 'Jordan') returning id`).Scan(&person))
	for _, a := range []struct {
		id   *int64
		name string
	}{{&home, "Home"}, {&car, "Car"}} {
		must(pool.QueryRow(ctx, `insert into accounts (owner_id, bank_name, name, kind, currency, manual)
			values ($1, '', $2, 'loan', 'USD', true) returning id`, person, a.name).Scan(a.id))
		_, err := pool.Exec(ctx, `insert into account_details (account_id, due_day, rate_bp, payment_cents, term_months)
			values ($1, 1, 600, 10000, 360)`, *a.id)
		must(err)
	}
	_, err := pool.Exec(ctx, `insert into loan_escrow (account_id, from_on, amount_cents) values ($1, '2026-01-01', 500)`, home)
	must(err)

	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate to 11: %v", err)
	}
	for id, want := range map[int64]*string{home: ptr("mortgage"), car: nil} {
		var got *string
		must(pool.QueryRow(ctx, `select loan_type from account_details where account_id = $1`, id).Scan(&got))
		if (got == nil) != (want == nil) || (got != nil && *got != *want) {
			t.Errorf("account %d loan_type = %v, want %v", id, got, want)
		}
	}
}

func ptr[T any](v T) *T { return &v }
