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
	if v != 19 {
		t.Fatalf("first Migrate version = %d, want 19", v)
	}
	v, err = db.Migrate(ctx, pool)
	if err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if v != 19 {
		t.Fatalf("second Migrate version = %d, want 19", v)
	}

	for _, version := range []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19} {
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
		"budgets", "budget_amounts", "pay_sources", "pay_missed", "recurring_paid_from", "budget_history", "expected_matches", "loan_escrow", "promotion_dismissals",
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

// TestMatchNoteMigration: a match's note becomes a comment on its
// transaction, by whoever last wrote it and when, as history records it.
// With no such record it is by whoever matched it, or else the account's
// owner, at the match's time.
// The note column is gone.
func TestMatchNoteMigration(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Empty(t)
	if err := db.MigrateTo(ctx, pool, 11); err != nil {
		t.Fatalf("migrate to 11: %v", err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var jordan, casey, acct int64
	must(pool.QueryRow(ctx, `insert into people (sub, display_name) values ('s1', 'Jordan') returning id`).Scan(&jordan))
	must(pool.QueryRow(ctx, `insert into people (sub, display_name) values ('s2', 'Casey') returning id`).Scan(&casey))
	must(pool.QueryRow(ctx, `insert into accounts (owner_id, bank_name, name, kind, currency, manual)
		values ($1, '', 'Checking', 'checking', 'USD', true) returning id`, jordan).Scan(&acct))
	tx := make([]int64, 3)
	for i := range tx {
		must(pool.QueryRow(ctx, `insert into transactions (account_id, posted_on, amount_cents, description, source)
			values ($1, '2026-12-01', -12043, 'Power', 'manual') returning id`, acct).Scan(&tx[i]))
	}
	notes := []any{"The rate went up.", "Old note", nil}
	for i, id := range tx {
		_, err := pool.Exec(ctx, `insert into expected_matches
			(transaction_id, account_id, description, expected_on, expected_cents, repeat, automatic, note, at)
			values ($1, $2, 'Power', '2026-12-01', -12000, 'none', true, $3, '2026-12-02T08:00:00Z')`, id, acct, notes[i])
		must(err)
	}
	// Casey wrote a first note, then the one that stands.
	for _, h := range []struct{ at, note string }{
		{"2026-12-03T09:00:00Z", "First try"},
		{"2026-12-04T10:00:00Z", "The rate went up."},
	} {
		_, err := pool.Exec(ctx, `insert into account_history (account_id, actor_id, at, action, after)
			values ($1, $2, $3, 'match.note', jsonb_build_object('transactionId', $4::bigint, 'note', $5::text))`,
			acct, casey, h.at, tx[0], h.note)
		must(err)
	}

	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate to 12: %v", err)
	}
	type comment struct {
		person int64
		body   string
		at     string
	}
	got := map[int64][]comment{}
	rows, err := pool.Query(ctx, `select transaction_id, person_id, body, to_char(at at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI')
		from transaction_comments order by id`)
	must(err)
	for rows.Next() {
		var id int64
		var c comment
		must(rows.Scan(&id, &c.person, &c.body, &c.at))
		got[id] = append(got[id], c)
	}
	must(rows.Err())
	want := map[int64][]comment{
		tx[0]: {{casey, "The rate went up.", "2026-12-04T10:00"}},
		tx[1]: {{jordan, "Old note", "2026-12-02T08:00"}},
	}
	if len(got) != len(want) {
		t.Fatalf("comments = %v, want %v", got, want)
	}
	for id, w := range want {
		if len(got[id]) != 1 || got[id][0] != w[0] {
			t.Errorf("transaction %d comments = %v, want %v", id, got[id], w)
		}
	}
	var gone bool
	must(pool.QueryRow(ctx, `select not exists (select 1 from information_schema.columns
		where table_name = 'expected_matches' and column_name = 'note')`).Scan(&gone))
	if !gone {
		t.Error("expected_matches.note still exists")
	}
}

func ptr[T any](v T) *T { return &v }
