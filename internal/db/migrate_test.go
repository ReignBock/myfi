package db_test

import (
	"context"
	"fmt"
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
	if v != 20 {
		t.Fatalf("first Migrate version = %d, want 20", v)
	}
	v, err = db.Migrate(ctx, pool)
	if err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if v != 20 {
		t.Fatalf("second Migrate version = %d, want 20", v)
	}

	for _, version := range []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20} {
		var applied int
		if err := pool.QueryRow(ctx, `select count(*) from goose_db_version where version_id = $1`, version).Scan(&applied); err != nil {
			t.Fatal(err)
		}
		if applied != 1 {
			t.Fatalf("migration %d recorded %d times, want 1", version, applied)
		}
	}
	var exists bool
	for _, table := range []string{
		"split_entries", "split_entry_portions",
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

// TestSplitEntriesMigration: a shared bill row becomes a split entry with the
// same ID and amounts. Its portions, link and history follow it, and a settled
// month is untouched. No name on these tables keeps the old ones.
func TestSplitEntriesMigration(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Empty(t)
	if err := db.MigrateTo(ctx, pool, 19); err != nil {
		t.Fatalf("migrate to 19: %v", err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(sql string) {
		t.Helper()
		_, err := pool.Exec(ctx, sql)
		must(err)
	}
	value := func(sql string) string {
		t.Helper()
		var v string
		must(pool.QueryRow(ctx, sql).Scan(&v))
		return v
	}
	exec(`insert into people (id, sub, display_name) values (1, 's1', 'Jordan'), (2, 's2', 'Casey')`)
	exec(`insert into split_groups (id, name) values (1, 'Home')`)
	exec(`insert into bill_types (id, group_id, name) values (1, 1, 'Rent')`)
	exec(`insert into bills (id, group_id, bill_type_id, payee, payer_id, bill_date, month, expected_cents, actual_cents)
		values (7, 1, 1, 'Landlord', 1, '2026-11-01', '2026-11-01', 120000, 120050)`)
	exec(`insert into bill_portions (bill_id, person_id, bp) values (7, 1, 6000), (7, 2, 4000)`)
	exec(`insert into bill_links (id, bill_id, transaction_id, linked_by, snap_posted_on, snap_amount_cents, snap_description, snap_account_name)
		values (3, 7, null, 1, '2026-11-01', -120050, 'Rent', 'Checking')`)
	exec(`insert into history (id, group_id, actor_id, kind, bill_id, month, after)
		values (5, 1, 1, 'bill.created', 7, '2026-11-01', '{"payee": "Landlord"}')`)
	exec(`insert into settled_months (group_id, month, settled_at, settled_by, transfers)
		values (1, '2026-11-01', '2026-12-02T08:00:00Z', 1, '[{"from": 2, "to": 1, "cents": 48020}]')`)

	// Each query reads one row whole; %s is the column that changes its name.
	rows := map[string]string{
		"link":    `select (id, %s, transaction_id, linked_by, automatic, snap_amount_cents, at)::text from bill_links`,
		"history": `select (id, group_id, actor_id, at, kind, %s, month, before, after)::text from history`,
	}
	settled := `select s::text from settled_months s`
	before := map[string]string{"settled month": value(settled)}
	for name, q := range rows {
		before[name] = value(fmt.Sprintf(q, "bill_id"))
	}

	must(db.MigrateTo(ctx, pool, 20))

	entry := value(`select (id, expected_cents, actual_cents)::text from split_entries`)
	if entry != "(7,120000,120050)" {
		t.Errorf("split entry = %s, want (7,120000,120050)", entry)
	}
	portions := value(`select string_agg(entry_id || ':' || person_id || ':' || bp, ' ' order by person_id) from split_entry_portions`)
	if portions != "7:1:6000 7:2:4000" {
		t.Errorf("portions = %s, want 7:1:6000 7:2:4000", portions)
	}
	for name, q := range rows {
		if got := value(fmt.Sprintf(q, "entry_id")); got != before[name] {
			t.Errorf("%s = %s, want %s", name, got, before[name])
		}
	}
	if got := value(settled); got != before["settled month"] {
		t.Errorf("settled month = %s, want %s", got, before["settled month"])
	}

	// recurring_bill_id and the table bill_links keep their names.
	old := value(`with names as (
			select conname::text name from pg_constraint where connamespace = 'public'::regnamespace
			union select relname::text from pg_class where relnamespace = 'public'::regnamespace
			union select table_name || '.' || column_name from information_schema.columns where table_schema = 'public'
		)
		select coalesce(string_agg(name, ' ' order by name), '') from names
		where name ~ '^bills(_|\.|$)|^bill_portions|^(bill_links|history)([._])bill_id'`)
	if old != "" {
		t.Errorf("old names remain: %s", old)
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
