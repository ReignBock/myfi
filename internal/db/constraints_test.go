package db_test

import (
	"context"
	"testing"

	"github.com/ReignBock/myfi/internal/testdb"
)

func TestConstraintsRejectBadRows(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)

	setup := []string{
		`insert into people (id, sub, display_name) values (1, 's1', 'Jordan')`,
		`insert into split_groups (id, name) values (1, 'One'), (2, 'Two')`,
		`insert into bill_types (id, group_id, name) values (1, 1, 'Rent'), (2, 2, 'Food')`,
		`insert into recurring_bills (id, group_id, bill_type_id, payee, payer_id, expected_cents, day_of_month, start_month)
		 values (1, 1, 1, 'Landlord', 1, 100, 1, '2026-01-01')`,
	}
	for _, q := range setup {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("setup %q: %v", q, err)
		}
	}
	tests := []struct{ name, sql string }{
		{"recurring bill without period", `insert into bills (group_id, bill_type_id, payee, payer_id, bill_date, month, expected_cents, recurring_bill_id)
			values (1, 1, 'x', 1, '2026-01-01', '2026-01-01', 100, 1)`},
		{"period without recurring bill", `insert into bills (group_id, bill_type_id, payee, payer_id, bill_date, month, expected_cents, period)
			values (1, 1, 'x', 1, '2026-01-01', '2026-01-01', 100, '2026-01-01')`},
		{"bill type of another group", `insert into bills (group_id, bill_type_id, payee, payer_id, bill_date, month, expected_cents)
			values (1, 2, 'x', 1, '2026-01-01', '2026-01-01', 100)`},
		{"recurring bill of another group", `insert into bills (group_id, bill_type_id, payee, payer_id, bill_date, month, expected_cents, recurring_bill_id, period)
			values (2, 2, 'x', 1, '2026-01-01', '2026-01-01', 100, 1, '2026-01-01')`},
		{"recurring bill with bill type of another group", `insert into recurring_bills (group_id, bill_type_id, payee, payer_id, expected_cents, day_of_month, start_month)
			values (1, 2, 'x', 1, 100, 1, '2026-01-01')`},
		{"history for a missing bill", `insert into history (group_id, kind, bill_id) values (1, 'edit', 999)`},
	}
	for _, tt := range tests {
		if _, err := pool.Exec(ctx, tt.sql); err == nil {
			t.Errorf("%s: insert succeeded, want a constraint error", tt.name)
		}
	}
	good := `insert into bills (group_id, bill_type_id, payee, payer_id, bill_date, month, expected_cents, recurring_bill_id, period)
		values (1, 1, 'x', 1, '2026-01-01', '2026-01-01', 100, 1, '2026-01-01')`
	if _, err := pool.Exec(ctx, good); err != nil {
		t.Errorf("valid bill rejected: %v", err)
	}
}
