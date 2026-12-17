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
	if v != 10 {
		t.Fatalf("first Migrate version = %d, want 10", v)
	}
	v, err = db.Migrate(ctx, pool)
	if err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if v != 10 {
		t.Fatalf("second Migrate version = %d, want 10", v)
	}

	for _, version := range []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10} {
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
