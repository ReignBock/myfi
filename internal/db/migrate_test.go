package db_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/budget"
	"github.com/ReignBock/myfi/internal/db"
	"github.com/ReignBock/myfi/internal/splits"
	"github.com/ReignBock/myfi/internal/testdb"
)

func TestMigrateFromEmpty(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Empty(t)

	v, err := db.Migrate(ctx, pool)
	if err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	if v != 45 {
		t.Fatalf("first Migrate version = %d, want 45", v)
	}
	v, err = db.Migrate(ctx, pool)
	if err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if v != 45 {
		t.Fatalf("second Migrate version = %d, want 45", v)
	}

	for _, version := range []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36, 37, 38, 39, 40, 41, 42, 43, 44, 45} {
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
		"split_entries", "split_entry_portions", "bills", "bill_dues", "bill_splits", "bill_split_portions", "bill_history",
		"simplefin_connections", "simplefin_requests", "connection_errors", "accounts",
		"account_balances", "transactions", "transaction_comments", "account_shares",
		"finance_days", "account_details", "promotions", "planned_payments",
		"confirmed_balances", "due_handled", "undone_marks", "due_terms", "past_payoffs", "changed_details", "bill_links", "payment_links",
		"transfer_pairs", "suggestions", "auto_confirm", "account_history",
		"budgets", "budget_amounts", "pay_sources", "pay_missed", "budget_history", "expected_matches", "loan_escrow", "promotion_dismissals",
		"savings_rates", "savings_interest", "interest_marks", "rate_warning_dismissals", "shortfall_dismissals",
		"savings_deposits", "savings_deposit_ticks", "deposit_dismissals",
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

// beforeBills returns a database at version 20 with a row for each kind of
// shared bill that version 21 converts.
func beforeBills(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	pool := testdb.Empty(t)
	if err := db.MigrateTo(ctx, pool, 20); err != nil {
		t.Fatalf("migrate to 20: %v", err)
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	exec(`insert into people (id, sub, display_name) values (1, 's1', 'Jordan'), (2, 's2', 'Casey')`)
	exec(`insert into split_groups (id, name) values (1, 'Home')`)
	exec(`insert into group_members (group_id, person_id) values (1, 1), (1, 2)`)
	exec(`insert into bill_types (id, group_id, name) values (1, 1, 'Rent'), (2, 1, 'Water')`)
	exec(`insert into bill_type_portions (bill_type_id, person_id, bp) values (1, 1, 6000), (1, 2, 4000), (2, 1, 5000), (2, 2, 5000)`)
	exec(`insert into accounts (id, owner_id, bank_name, name, kind, manual)
		values (1, 1, '', 'Checking', 'checking', true), (2, 2, '', 'Savings', 'savings', true)`)
	exec(`insert into transactions (id, account_id, posted_on, amount_cents, description, source)
		select id, 1, '2026-10-01', -5000, 'Charge ' || id, 'manual' from generate_series(100, 107) id`)

	exec(`insert into recurring_bills (id, group_id, bill_type_id, payee, payer_id, expected_cents, day_of_month, start_month, stopped_at) values
		(5, 1, 1, 'Landlord', 1, 120000, 31, '2026-09-01', null),
		(6, 1, 2, 'Water Co', 2, 4000, 5, '2026-10-01', '2026-11-20T12:00:00Z'),
		(7, 1, 1, 'Insurance Co', 1, 30000, 12, '2027-01-01', null),
		(8, 1, 1, 'Trash Co', 1, 2000, 3, '2026-09-01', null)`)
	exec(`insert into recurring_paid_from (recurring_bill_id, person_id, account_id) values (5, 1, 1), (5, 2, 2)`)
	exec(`insert into split_entries (id, group_id, bill_type_id, payee, payer_id, bill_date, month, expected_cents, actual_cents, comment,
			recurring_bill_id, period, revision, deleted_at) values
		(10, 1, 1, 'Landlord', 1, '2026-09-30', '2026-09-01', 120000, 120050, '', 5, '2026-09-01', 2, null),
		(11, 1, 1, 'Landlord', 1, '2026-10-31', '2026-10-01', 120000, null, '', 5, '2026-10-01', 1, '2026-10-15T08:00:00Z'),
		(12, 1, 2, 'Old landlord', 2, '2026-11-28', '2026-12-01', 119000, null, 'Check pending', 5, '2026-11-01', 3, null),
		(13, 1, 2, 'Water Co', 2, '2026-10-05', '2026-10-01', 4000, 4100, '', 6, '2026-10-01', 1, null),
		(14, 1, 2, 'Water Co', 2, '2026-11-05', '2026-11-01', 4000, null, '', 6, '2026-11-01', 0, null),
		(15, 1, 1, 'Trash Co', 1, '2026-09-03', '2026-09-01', 2000, 2000, '', 8, '2026-09-01', 1, null),
		(16, 1, 1, 'Trash Co', 1, '2026-11-03', '2026-11-01', 2000, 2000, '', 8, '2026-11-01', 1, null)`)
	exec(`insert into split_entries (id, group_id, bill_type_id, payee, payer_id, bill_date, month, actual_cents, comment, deleted_at) values
		(20, 1, 1, 'Dinner', 1, '2026-10-01', '2026-10-01', 5000, 'Birthday', null),
		(21, 1, 1, 'Plumber', 1, '2026-10-02', '2026-11-01', 5000, 'Kitchen sink', null),
		(22, 1, 2, 'Locksmith', 2, '2026-10-03', '2026-10-01', 7001, '', null),
		(23, 1, 1, 'Mistake', 1, '2026-10-04', '2026-10-01', 9900, '', '2026-10-05T08:00:00Z'),
		(24, 1, 1, 'Painter', 1, '2026-10-06', '2026-10-01', 10000, '', null),
		(25, 1, 1, 'Movie night', 1, '2026-10-07', '2026-10-01', 5000, '', null)`)
	exec(`insert into split_entry_portions (entry_id, person_id, bp) select id, 1, 6000 from split_entries`)
	exec(`insert into split_entry_portions (entry_id, person_id, bp) select id, 2, 4000 from split_entries`)
	exec(`update split_entry_portions set bp = case person_id when 1 then 2500 else 7500 end where entry_id = 22`)

	exec(`insert into bill_links (id, entry_id, transaction_id, linked_by, snap_posted_on, snap_amount_cents, snap_description, snap_account_name)
		select v.id, v.entry, v.tx, 1, '2026-10-01', -5000, 'Charge', 'Checking'
		from (values (1, 10, 100), (2, 20, 101), (3, 21, 102), (4, 24, 103), (5, 24, 104), (6, 25, 107)) v(id, entry, tx)`)
	exec(`insert into history (group_id, actor_id, kind, entry_id, month, at)
		select 1, 1, 'bill.created', e.id, e.month, '2026-10-01T10:00:00Z'::timestamptz + e.id * interval '1 minute' from split_entries e`)
	exec(`insert into account_history (account_id, actor_id, action, at, after)
		select 1, 1, 'link', '2026-10-01T10:00:00Z'::timestamptz + v.minute * interval '1 minute',
			jsonb_build_object('kind', 'bill', 'transactionId', v.tx, 'groupId', 1, 'billId', v.entry, 'automatic', false)
		from (values (10, 100, 300), (20, 101, 20), (21, 102, 301), (24, 103, 24), (24, 104, 302), (25, 107, 25), (25, 107, 303)) v(entry, tx, minute)`)
	exec(`insert into settled_months (group_id, month, settled_at, settled_by, transfers)
		values (1, '2026-09-01', '2026-10-02T08:00:00Z', 1, '[{"from": 2, "to": 1, "cents": 48820}]')`)
	exec(`insert into auto_confirm (person_id, target_kind, target_id, "on", streak) values (1, 'recurring', 5, true, 4), (1, 'account', 5, false, 1)`)
	exec(`insert into suggestions (id, transaction_id, person_id, target_kind, target_id, score, state) values
		(1, 105, 1, 'bill', 12, 90, 'open'), (2, 105, 1, 'bill', 14, 80, 'open'), (3, 106, 1, 'bill', 12, 70, 'rejected'),
		(4, 105, 1, 'payment', 12, 60, 'open'), (5, 105, 1, 'bill', 20, 60, 'open')`)
	// Entry 20 has no due date to suggest. These name no bill. The IDs are those the due
	// dates of bills 10 to 16 get, so each would meet a converted suggestion.
	exec(`insert into suggestions (id, transaction_id, person_id, target_kind, target_id, score, state)
		select 10 + id, 105, 1, 'bill', id, 50, 'open' from generate_series(1, 7) id`)
	return pool
}

// TestBillsMigration: shared bills become bills with due dates and splits, or
// splits of a transaction, and every split entry keeps its values. The rows it
// starts from:
//
//	recurring 5   Rent on the 31st from September, day 30 that month: running,
//	              December not made yet
//	  entry 10    September, paid and linked
//	  entry 11    October, deleted
//	  entry 12    November, unpaid, moved to December by settling, with an
//	              older name and a comment
//	recurring 6   Water, stopped, with entries 13 and 14
//	recurring 7   Insurance from January, nothing made
//	recurring 8   Trash with a gap in October
//	entry 20      made from transaction 101
//	entry 21      typed, linked to transaction 102 later
//	entry 22      typed, never linked
//	entry 23      typed and deleted
//	entry 24      made from transaction 103, then linked to 104 too
//	entry 25      made from transaction 107, unlinked and linked to it again
func TestBillsMigration(t *testing.T) {
	ctx := context.Background()
	pool := beforeBills(t)
	value := func(sql string) string {
		t.Helper()
		var v string
		if err := pool.QueryRow(ctx, sql).Scan(&v); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return v
	}
	kept := map[string]string{
		"entries": `select string_agg((id, group_id, bill_type_id, payee, payer_id, bill_date, month, expected_cents, actual_cents, comment,
			revision, created_at, updated_at, deleted_at)::text, E'\n' order by id) from split_entries`,
		"portions":       `select string_agg(p::text, E'\n' order by entry_id, person_id) from split_entry_portions p`,
		"settled months": `select string_agg(s::text, E'\n') from settled_months s`,
		"history":        `select string_agg(h::text, E'\n' order by id) from history h`,
		"links":          `select string_agg((id, transaction_id, linked_by, automatic, snap_posted_on, snap_amount_cents, at)::text, E'\n' order by id) from bill_links`,
	}
	before := map[string]string{}
	for name, q := range kept {
		before[name] = value(q)
	}

	if err := db.MigrateTo(ctx, pool, 21); err != nil {
		t.Fatalf("migrate to 21: %v", err)
	}
	for name, q := range kept {
		if got := value(q); got != before[name] {
			t.Errorf("%s changed:\n%s\nwant\n%s", name, got, before[name])
		}
	}

	bill := func(id string) string {
		return `select concat_ws(' ', owner_id, name, expected_cents, repeat, first_on, 'from', from_on, 'stopped', stopped_on,
			'made', made_through, 'account', account_id, 'paid', paid_from_account_id) from bills where id = ` + id
	}
	split := func(id string) string {
		return `select concat_ws(' ', group_id, bill_type_id, payer_id, from_on, 'ended', ended_on, 'paid', paid_from_account_id,
				(select string_agg(person_id || ':' || bp, ',' order by person_id) from bill_split_portions where split_id = s.id))
			from bill_splits s where bill_id = ` + id
	}
	due := func(entry int) string {
		return fmt.Sprintf(`select concat_ws(' ', d.scheduled_on, d.due_on, 'name', d.name, 'expected', d.expected_cents, 'actual', d.actual_cents,
				'comment', nullif(d.comment, ''), 'closed', d.closed_at, 'deleted', (d.deleted_at at time zone 'UTC')::date)
			from split_entries e join bill_dues d on d.id = e.bill_due_id where e.id = %d`, entry)
	}
	billOf := func(entry int) string {
		return fmt.Sprintf(`(select d.bill_id from split_entries e join bill_dues d on d.id = e.bill_due_id where e.id = %d)`, entry)
	}
	link := func(id int) string {
		return fmt.Sprintf(`select concat_ws(' ', 'entry', l.entry_id, 'due of', e.id) from bill_links l
			left join split_entries e on e.bill_due_id = l.bill_due_id where l.id = %d`, id)
	}
	for _, c := range []struct{ name, sql, want string }{
		{"running recurring bill", bill("5"), "1 Landlord 120000 monthly 2026-08-31 from 2026-09-01 stopped made 2026-11-30 account paid"},
		{"its split and paid-from pick", split("5"), "1 1 1 2026-09-01 ended paid 1 1:6000,2:4000"},
		{"stopped recurring bill", bill("6"), "2 Water Co 4000 monthly 2026-10-05 from stopped 2026-11-20 made 2026-11-30 account paid"},
		{"its split", split("6"), "1 2 2 2026-10-01 ended paid 1:5000,2:5000"},
		{"recurring bill not started", bill("7"), "1 Insurance Co 30000 monthly 2027-01-12 from stopped made 2026-12-31 account paid"},
		{"recurring bill with a gap", bill("8"), "1 Trash Co 2000 monthly 2026-09-03 from stopped made 2026-09-30 account paid"},
		{"made and linked", due(10), "2026-09-30 2026-09-30 name expected 120000 actual 120050 comment closed deleted"},
		{"made and deleted", due(11), "2026-10-31 2026-10-31 name expected 120000 actual comment closed deleted 2026-10-15"},
		{"made and moved to a later month", due(12),
			"2026-11-30 2026-11-28 name Old landlord expected 119000 actual comment Check pending closed deleted"},
		{"made by the stopped one", due(14), "2026-11-05 2026-11-05 name expected 4000 actual comment closed deleted"},
		{"bill of a made entry", `select ` + billOf(12) + `::text`, "5"},
		{"made from a transaction", `select concat_ws(' ', 'due', bill_due_id) from split_entries where id = 20`, "due"},
		{"made from a transaction, linked again", `select concat_ws(' ', 'due', bill_due_id) from split_entries where id = 25`, "due"},
		{"typed and linked later", bill(billOf(21)), "1 Plumber never 2026-10-02 from stopped made 2026-10-02 account paid"},
		{"its due date", due(21), "2026-10-02 2026-10-02 name expected actual 5000 comment Kitchen sink closed deleted"},
		{"its split", split(billOf(21)), "1 1 1 2026-10-02 ended paid 1:6000,2:4000"},
		{"typed", bill(billOf(22)), "2 Locksmith never 2026-10-03 from stopped made 2026-10-03 account paid"},
		{"its own percentages", split(billOf(22)), "1 2 2 2026-10-03 ended paid 1:2500,2:7500"},
		{"typed and deleted", due(23), "2026-10-04 2026-10-04 name expected actual 9900 comment closed deleted 2026-10-05"},
		{"made from a transaction, linked to two", bill(billOf(24)), "1 Painter never 2026-10-06 from stopped made 2026-10-06 account paid"},
		{"number of bills", `select count(*)::text from bills`, "8"},
		{"link of a made entry", link(1), "entry due of 10"},
		{"link of a split transaction", link(2), "entry 20 due of"},
		{"link of a typed bill", link(3), "entry due of 21"},
		{"first of two links", link(4), "entry due of 24"},
		{"second of two links", link(5), "entry due of 24"},
		{"suggestions", `select string_agg(concat_ws(' ', s.id, s.target_kind, coalesce(e.id, s.target_id), s.state), ', ' order by s.id)
			from suggestions s left join split_entries e on s.target_kind = 'bill' and e.bill_due_id = s.target_id`,
			"1 bill 12 open, 2 bill 14 open, 3 bill 12 rejected, 4 payment 12 open"},
		{"auto-confirm", `select string_agg(concat_ws(' ', target_kind, target_id, "on", streak), ', ' order by target_kind) from auto_confirm`,
			"account 5 f 1, bill 5 t 4"},
		{"next bill ID", `select (nextval('bills_id_seq') > (select max(id) from bills))::text`, "true"},
	} {
		if got := value(c.sql); got != c.want {
			t.Errorf("%s = %q, want %q", c.name, got, c.want)
		}
	}
}

// TestStoppedConvertedBillMakesNothing: a stopped recurring bill had no months
// left to make, so its bill has none either, also when a month has no entry.
func TestStoppedConvertedBillMakesNothing(t *testing.T) {
	ctx := context.Background()
	pool := beforeBills(t)
	if _, err := pool.Exec(ctx, `update recurring_bills set stopped_at = '2026-12-05T08:00:00Z' where id = 8`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	now := time.Date(2026, time.December, 26, 12, 0, 0, 0, time.UTC)
	if _, err := splits.NewService(pool, time.UTC, func() time.Time { return now }).GenerateDue(ctx); err != nil {
		t.Fatal(err)
	}
	var made string
	var dues int
	if err := pool.QueryRow(ctx, `select made_through::text, (select count(*) from bill_dues where bill_id = b.id) from bills b where id = 8`).
		Scan(&made, &dues); err != nil {
		t.Fatal(err)
	}
	if made != "2026-12-04" || dues != 2 {
		t.Fatalf("made through %s with %d due dates, want 2026-12-04 and 2", made, dues)
	}
}

// TestGenerateOnConvertedBills: the generator goes on from converted bills. It
// makes each missing month once, and nothing for a stopped or one-time bill or
// for the month whose entry was deleted.
func TestGenerateOnConvertedBills(t *testing.T) {
	ctx := context.Background()
	pool := beforeBills(t)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	rows := func(where string) string {
		t.Helper()
		var v string
		if err := pool.QueryRow(ctx, `select coalesce(string_agg(e::text || ' ' || (select string_agg(person_id || ':' || bp, ',' order by person_id)
			from split_entry_portions where entry_id = e.id), E'\n' order by id), '') from split_entries e where `+where).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	made := func(bill int) string {
		t.Helper()
		var v string
		if err := pool.QueryRow(ctx, `select coalesce(string_agg(e.bill_date || case when e.deleted_at is null then '' else ' deleted' end, ', ' order by d.scheduled_on), '')
			from split_entries e join bill_dues d on d.id = e.bill_due_id where d.bill_id = $1`, bill).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	before := rows(`id <= 25`)
	// New entries start after the converted ones.
	if _, err := pool.Exec(ctx, `select setval('split_entries_id_seq', 100)`); err != nil {
		t.Fatal(err)
	}
	for _, run := range []struct {
		today string
		made  int
	}{
		// Rent's December, and Trash's October and December.
		{"2026-12-26", 3}, {"2026-12-26", 0}, {"2027-01-01", 3}, {"2027-02-10", 3},
	} {
		now, err := time.Parse(time.DateOnly, run.today)
		if err != nil {
			t.Fatal(err)
		}
		n, err := splits.NewService(pool, time.UTC, func() time.Time { return now.Add(12 * time.Hour) }).GenerateDue(ctx)
		if err != nil {
			t.Fatalf("generate on %s: %v", run.today, err)
		}
		if n != run.made {
			t.Errorf("made %d on %s, want %d", n, run.today, run.made)
		}
	}
	for bill, want := range map[int]string{
		5: "2026-09-30, 2026-10-31 deleted, 2026-11-28, 2026-12-31, 2027-01-31, 2027-02-28",
		6: "2026-10-05, 2026-11-05",
		7: "2027-01-12, 2027-02-12",
		8: "2026-09-03, 2026-10-03, 2026-11-03, 2026-12-03, 2027-01-03, 2027-02-03",
	} {
		if got := made(bill); got != want {
			t.Errorf("bill %d has entries on %s, want %s", bill, got, want)
		}
	}
	if got := rows(`id <= 25`); got != before {
		t.Errorf("converted entries changed:\n%s\nwant\n%s", got, before)
	}
	var oneTime int
	if err := pool.QueryRow(ctx, `select count(*) from bill_dues d join bills b on b.id = d.bill_id where b.repeat = 'never'`).Scan(&oneTime); err != nil {
		t.Fatal(err)
	}
	if oneTime != 4 {
		t.Errorf("%d due dates of one-time bills, want 4", oneTime)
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

// TestPrivateBillsMigration: an expected withdrawal becomes a private bill of
// its account's owner, and its matches become paid due dates. The expected
// transactions it starts from:
//
//	10  Dentist, one time, with a comment
//	11  Phone on the 31st, matched for October and November
//	12  Gym, monthly, waiting since October 10
//	13  a deposit
//	14  the other side of a payment typed on the card
//	15  Tires, one time, with a name of 200 characters
//	16  Streaming, moved back to a date it was already matched for
//
// Two matched ones are gone: Plumber, one time, and Magazine, deleted after
// two matches.
func TestPrivateBillsMigration(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Empty(t)
	if err := db.MigrateTo(ctx, pool, 21); err != nil {
		t.Fatalf("migrate to 21: %v", err)
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	value := func(sql string) string {
		t.Helper()
		var v string
		if err := pool.QueryRow(ctx, sql).Scan(&v); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return v
	}
	exec(`insert into people (id, sub, display_name) values (1, 's1', 'Jordan'), (2, 's2', 'Casey')`)
	exec(`insert into accounts (id, owner_id, bank_name, name, display_name, kind, manual)
		values (1, 1, '', 'CHK 01', 'Checking', 'checking', true), (2, 1, '', 'Visa', null, 'card', true), (3, 2, '', 'Savings', null, 'savings', true)`)
	exec(`insert into transactions (id, account_id, posted_on, amount_cents, description, source, budget_bill)
		select v.id, 1, v.on_day::date, v.cents, 'Charge ' || v.id, 'manual', v.id <> 107
		from (values (100, '2026-10-30', -6200), (101, '2026-11-30', -6500), (102, '2026-12-28', 40000), (103, '2026-10-05', -20100),
			(104, '2026-08-01', -900), (105, '2026-09-02', -950), (106, '2026-11-02', 1050), (107, '2026-12-20', -5000),
			(108, '2026-11-10', -1500), (109, '2026-11-11', -1500), (110, '2026-10-01', -2500), (111, '2026-10-15', 0),
			(112, '2026-11-15', 700)) v(id, on_day, cents)`)
	exec(`insert into transactions (id, account_id, posted_on, amount_cents, description, source, repeat, repeat_anchor, other_side_id, created_by, created_at) values
		(10, 1, '2026-12-20', -5000, 'Dentist', 'expected', 'none', null, null, 2, '2026-09-01T08:00:00Z'),
		(11, 1, '2026-12-31', -6500, 'Phone', 'expected', 'monthly', '2026-08-31', null, 1, '2026-08-01T08:00:00Z'),
		(12, 1, '2026-10-10', -4000, 'Gym', 'expected', 'monthly', '2026-10-10', null, 1, '2026-10-01T08:00:00Z'),
		(13, 1, '2026-12-15', 30000, 'Refund', 'expected', 'none', null, null, 1, now()),
		(14, 1, '2026-12-28', -40000, 'Card payment', 'expected', 'none', null, 102, 1, now()),
		(15, 3, '2027-01-05', -80000, repeat('Tires', 40), 'expected', 'none', null, null, 2, now()),
		(16, 1, '2026-11-10', -1500, 'Streaming', 'expected', 'yearly', '2026-11-10', null, 1, now()),
		(17, 1, '2026-10-01', -90000, 'Rent', 'expected', 'monthly', '2026-11-05', null, 1, now()),
		(18, 1, '2026-12-15', -3000, 'Water', 'expected', 'monthly', '2026-10-15', null, 1, now())`)
	exec(`insert into transaction_comments (transaction_id, person_id, body, at) values
		(10, 2, 'Ask for a receipt', '2026-09-03'), (10, 1, 'Bring the card', '2026-09-02')`)
	exec(`insert into expected_matches (transaction_id, account_id, expected_id, description, expected_on, expected_cents, repeat, repeat_anchor,
			automatic, matched_by, at, acknowledged_by, acknowledged_at, amount_answer) values
		(100, 1, 11, 'Phone', '2026-10-31', -6000, 'monthly', '2026-08-31', false, 1, '2026-10-31T09:00:00Z', 2, '2026-11-01T09:00:00Z', 'changed'),
		(101, 1, 11, 'Old phone', '2026-11-30', -6500, 'monthly', '2026-08-31', true, null, '2026-12-01T09:00:00Z', null, null, null),
		(103, 1, null, 'Plumber', '2026-10-03', -20000, 'none', null, false, 2, '2026-10-06T09:00:00Z', null, null, null),
		(104, 1, null, 'Magazine', '2026-08-01', -900, 'monthly', '2026-07-01', true, null, '2026-08-02T09:00:00Z', null, null, null),
		(105, 1, null, 'Magazine', '2026-09-01', -940, 'monthly', '2026-07-01', true, null, '2026-09-03T09:00:00Z', 1, '2026-09-04T09:00:00Z', 'kept'),
		(106, 1, null, 'Interest', '2026-11-01', 1000, 'none', null, false, 1, '2026-11-02T09:00:00Z', null, null, null),
		(108, 1, 16, 'Streaming', '2026-11-10', -1500, 'yearly', '2026-11-10', true, null, '2026-11-10T09:00:00Z', null, null, null),
		(109, 1, 16, 'Streaming', '2026-11-10', -1500, 'yearly', '2026-11-10', true, null, '2026-11-11T09:00:00Z', null, null, null),
		(110, 1, null, 'Club', '2026-10-01', -2500, 'monthly', '2026-11-05', false, 1, '2026-10-01T09:00:00Z', null, null, null),
		(111, 1, 18, 'Water', '2026-10-15', -3000, 'monthly', '2026-10-15', true, null, '2026-10-16T09:00:00Z', null, null, null),
		(112, 1, 18, 'Water', '2026-11-15', -3000, 'monthly', '2026-10-15', false, 2, '2026-11-16T09:00:00Z', 1, '2026-11-17T09:00:00Z', 'kept')`)
	exec(`insert into suggestions (id, transaction_id, person_id, target_kind, target_id, score, state) values
		(1, 107, 1, 'expected', 10, 90, 'open'), (2, 107, 1, 'expected', 11, 70, 'rejected'), (3, 107, 1, 'expected', 14, 60, 'open'),
		(4, 107, 1, 'payment', 10, 60, 'open')`)
	kept := map[string]string{
		"deposit and other side": `select string_agg(t::text, E'\n' order by id) from transactions t where id in (13, 14)`,
		"deposit's match":        `select string_agg(m::text, E'\n') from expected_matches m where expected_cents > 0`,
		"charges":                `select string_agg((to_jsonb(t) - 'budget_bill')::text, E'\n' order by id) from transactions t where source <> 'expected'`,
	}
	before := map[string]string{}
	for name, q := range kept {
		before[name] = value(q)
	}

	if err := db.MigrateTo(ctx, pool, 22); err != nil {
		t.Fatalf("migrate to 22: %v", err)
	}
	for name, q := range kept {
		if got := value(q); got != before[name] {
			t.Errorf("%s changed:\n%s\nwant\n%s", name, got, before[name])
		}
	}
	if got := value(`select string_agg(id::text, ' ' order by id) from transactions where budget_bill`); got != "102 106" {
		t.Errorf("budget bills = %s, want those that pay no bill", got)
	}
	bill := func(name string) string {
		return `select concat_ws(' ', owner_id, expected_cents, repeat, first_on, 'from', from_on, 'stopped', stopped_on, 'made', made_through,
			'account', account_id, 'paid', paid_from_account_id) from bills where name = '` + name + `'`
	}
	dues := func(name string) string {
		return `select string_agg(concat_ws(' ', d.scheduled_on, d.due_on, d.name, d.expected_cents, d.actual_cents), ', ' order by d.scheduled_on)
			from bill_dues d join bills b on b.id = d.bill_id where b.name = '` + name + `'`
	}
	link := func(tx int) string {
		return fmt.Sprintf(`select concat_ws(' ', b.name, d.due_on, 'by', l.linked_by, l.automatic, l.snap_posted_on, l.snap_amount_cents,
				l.snap_description, l.snap_account_name, l.at at time zone 'UTC', 'answer', l.acknowledged_by,
				l.acknowledged_at at time zone 'UTC', l.amount_answer)
			from bill_links l join bill_dues d on d.id = l.bill_due_id join bills b on b.id = d.bill_id where l.transaction_id = %d`, tx)
	}
	for _, c := range []struct{ name, sql, want string }{
		{"one-time", bill("Dentist"), "1 5000 never 2026-12-20 from stopped made account paid 1"},
		{"its due date", dues("Dentist"), "2026-12-20 2026-12-20 5000"},
		{"its comments", `select comment from bill_dues d join bills b on b.id = d.bill_id where b.name = 'Dentist'`, "Bring the card\nAsk for a receipt"},
		{"monthly", bill("Phone"), "1 6500 monthly 2026-08-31 from 2026-12-31 stopped made account paid 1"},
		{"its due dates", dues("Phone"), "2026-10-31 2026-10-31 6000 6200, 2026-11-30 2026-11-30 Old phone 6500 6500, 2026-12-31 2026-12-31 6500"},
		{"late monthly", bill("Gym"), "1 4000 monthly 2026-10-10 from stopped made account paid 1"},
		{"its one due date", dues("Gym"), "2026-10-10 2026-10-10 4000"},
		{"another owner, long name", bill(strings.Repeat("Tires", 16)), "2 80000 never 2027-01-05 from stopped made account paid 3"},
		{"matched one-time", bill("Plumber"), "1 20000 never 2026-10-03 from stopped made account paid 1"},
		{"its paid due date", dues("Plumber"), "2026-10-03 2026-10-03 20000 20100"},
		{"deleted after matches", bill("Magazine"), "1 940 monthly 2026-07-01 from stopped 2026-09-02 made account paid 1"},
		{"its paid due dates", dues("Magazine"), "2026-08-01 2026-08-01 900 900, 2026-09-01 2026-09-01 940 950"},
		{"same date matched twice", dues("Streaming"),
			"2026-11-08 2026-11-10 1500 1500, 2026-11-09 2026-11-10 1500 1500, 2026-11-10 2026-11-10 1500"},
		{"waiting before its day", bill("Rent"), "1 90000 monthly 2026-11-05 from stopped made account paid 1"},
		{"its waiting due date", dues("Rent"), "2026-10-01 2026-10-01 90000"},
		{"deleted, matched before its day", bill("Club"), "1 2500 monthly 2026-11-05 from stopped 2026-10-02 made account paid 1"},
		{"matched to no charge", dues("Water"), "2026-10-15 2026-10-15 3000, 2026-11-15 2026-11-15 3000, 2026-12-15 2026-12-15 3000"},
		{"its due dates paid another way", `select string_agg(concat_ws(' ', d.due_on, d.closed_at at time zone 'UTC', 'by', d.closed_by), ', ' order by d.due_on)
			from bill_dues d where d.closed_at is not null`, "2026-10-15 2026-10-16 09:00:00 by, 2026-11-15 2026-11-16 09:00:00 by 2"},
		{"number of bills", `select count(*)::text from bills`, "10"},
		{"answered match", link(100),
			"Phone 2026-10-31 by 1 f 2026-10-30 -6200 Charge 100 Checking 2026-10-31 09:00:00 answer 2 2026-11-01 09:00:00 changed"},
		{"match made by myFi", link(101), "Phone 2026-11-30 by t 2026-11-30 -6500 Charge 101 Checking 2026-12-01 09:00:00 answer"},
		{"kept amount", link(105), "Magazine 2026-09-01 by t 2026-09-02 -950 Charge 105 Checking 2026-09-03 09:00:00 answer 1 2026-09-04 09:00:00 kept"},
		{"number of links", `select count(*)::text from bill_links`, "8"},
		{"matches left", `select string_agg(transaction_id::text, ',') from expected_matches`, "106"},
		{"expected transactions left", `select string_agg(id::text, ',' order by id) from transactions where source = 'expected'`, "13,14"},
		{"suggestions", `select string_agg(concat_ws(' ', s.id, s.target_kind, coalesce(b.name, s.target_id::text), d.due_on, s.state), ', ' order by s.id)
			from suggestions s left join bill_dues d on s.target_kind = 'bill' and d.id = s.target_id left join bills b on b.id = d.bill_id`,
			"1 bill Dentist 2026-12-20 open, 2 bill Phone 2026-12-31 rejected, 3 expected 14 open, 4 payment 10 open"},
	} {
		if got := value(c.sql); got != c.want {
			t.Errorf("%s = %q, want %q", c.name, got, c.want)
		}
	}
}

// TestMigrationAccountBills: every account with a payment gets its bill, under
// the name it shows and with its due day, and its payments stay as they are.
func TestMigrationAccountBills(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Empty(t)
	if err := db.MigrateTo(ctx, pool, 22); err != nil {
		t.Fatalf("migrate to 22: %v", err)
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`insert into people (id, sub, display_name) values (1, 's1', 'Jordan'), (2, 's2', 'Casey')`)
	exec(`insert into accounts (id, owner_id, bank_name, manual, kind, name, display_name, currency, created_at, removed_at) values
		(1, 1, '', true, 'checking', 'Checking', null, 'USD', '2026-08-01', null),
		(2, 1, '', true, 'loan', 'LN 100', 'Mortgage', 'USD', '2025-08-01', null),
		(3, 2, '', true, 'card', repeat('Card ', 20), null, 'USD', '2026-08-01', null),
		(4, 2, '', true, 'promotion', 'Sofa', null, 'USD', '2026-08-01', null),
		(5, 1, '', true, 'loan', 'No details', null, 'USD', '2026-08-01', null),
		(6, 1, '', true, 'loan', 'Paid off', null, 'USD', '2026-08-01', '2026-09-01')`)
	exec(`insert into account_details (account_id, due_day, rate_bp) values (2, 31, 600), (3, 5, 2000), (4, 15, 0), (6, 9, 500)`)
	exec(`insert into transactions (id, account_id, posted_on, amount_cents, description, source) values (10, 1, '2026-09-01', -185000, 'Lender', 'manual')`)
	exec(`insert into payment_links (transaction_id, target_account_id, linked_by, automatic, snap_posted_on, snap_amount_cents, snap_description, snap_account_name)
		values (10, 2, 1, false, '2026-09-01', -185000, 'Lender', 'Checking')`)
	if err := db.MigrateTo(ctx, pool, 23); err != nil {
		t.Fatalf("migrate to 23: %v", err)
	}
	for sql, want := range map[string]string{
		`select string_agg(concat_ws(' ', account_id, 'of', owner_id, name, repeat, first_on, expected_cents, paid_from_account_id, stopped_on), '; ' order by account_id)
			from bills`: "2 of 1 Mortgage monthly 2025-01-31; 3 of 2 " + strings.Repeat("Card ", 16) + " monthly 2026-01-05; 4 of 2 Sofa monthly 2026-01-15",
		`select count(*)::text from bill_dues`: "0",
		`select concat_ws(' ', target_account_id, snap_amount_cents, 'due', bill_due_id) from payment_links`: "2 -185000 due",
	} {
		var got string
		if err := pool.QueryRow(ctx, sql).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s\n= %q, want %q", sql, got, want)
		}
	}
}

// TestPaymentsCountWhatArrived: a payment within one currency counts for its own
// amount, also once its account is gone. Between two, the money in of its transfer pair
// on the account paid says what arrived. Without one, or when the bank made it money out,
// nobody knows.
func TestPaymentsCountWhatArrived(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Empty(t)
	if err := db.MigrateTo(ctx, pool, 26); err != nil {
		t.Fatalf("migrate to 26: %v", err)
	}
	for _, sql := range []string{
		`insert into people (id, sub, display_name) values (1, 's1', 'Jordan')`,
		`insert into accounts (id, owner_id, bank_name, manual, kind, name, currency) values
			(1, 1, '', true, 'checking', 'Checking', 'USD'), (2, 1, '', true, 'checking', 'Lisbon', 'EUR'),
			(3, 1, '', true, 'card', 'Visa', 'USD'), (4, 1, '', true, 'savings', 'Savings', 'USD')`,
		`insert into transactions (id, account_id, posted_on, amount_cents, description, source) values
			(10, 1, '2026-09-01', -5000, 'Visa', 'manual'), (11, 2, '2026-09-02', -5000, 'Visa', 'manual'), (12, 2, '2026-09-03', -5000, 'Visa', 'manual'),
			(13, 2, '2026-09-04', -5000, 'Visa', 'manual'), (21, 3, '2026-09-02', 5400, 'Payment', 'manual'), (23, 4, '2026-09-04', 5300, 'Transfer', 'manual'),
			(14, 2, '2026-09-06', -5000, 'Visa', 'manual'), (24, 3, '2026-09-06', -5400, 'Payment', 'manual')`,
		`insert into transfer_pairs (out_transaction_id, in_transaction_id, linked_by, automatic) values (11, 21, 1, false), (13, 23, 1, false), (14, 24, 1, false)`,
		`insert into payment_links (transaction_id, target_account_id, linked_by, automatic, snap_posted_on, snap_amount_cents, snap_description, snap_account_name)
			select x.id, 3, 1, false, x.on_day::date, x.cents, 'Visa', 'From'
			from (values (10, '2026-09-01', -5000), (11, '2026-09-02', -5000), (12, '2026-09-03', -5000), (13, '2026-09-04', -5000), (null, '2026-09-05', -700), (14, '2026-09-06', -5000)) x(id, on_day, cents)`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	if err := db.MigrateTo(ctx, pool, 27); err != nil {
		t.Fatalf("migrate to 27: %v", err)
	}
	var got string
	if err := pool.QueryRow(ctx, `select string_agg(concat_ws(' ', coalesce(transaction_id, 0), counted_cents), ', ' order by snap_posted_on) from payment_links`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "10 5000, 11 5400, 12 0, 13 0, 0 700, 14 0"; got != want {
		t.Errorf("counted = %q, want %q", got, want)
	}
}

// TestPaymentsKnowTheirCurrencies: each payment is in the currency of its own account, and
// counts in that of the account it pays. An account that is gone says nothing.
func TestPaymentsKnowTheirCurrencies(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Empty(t)
	if err := db.MigrateTo(ctx, pool, 32); err != nil {
		t.Fatalf("migrate to 32: %v", err)
	}
	for _, sql := range []string{
		`insert into people (id, sub, display_name) values (1, 's1', 'Jordan')`,
		`insert into accounts (id, owner_id, bank_name, manual, kind, name, currency) values
			(1, 1, '', true, 'checking', 'Lisbon', 'EUR'), (2, 1, '', true, 'loan', 'Car loan', 'USD')`,
		`insert into transactions (id, account_id, posted_on, amount_cents, description, source) values (10, 1, '2026-09-01', -5000, 'Car', 'manual')`,
		`insert into payment_links (transaction_id, target_account_id, linked_by, automatic, snap_posted_on, snap_amount_cents, counted_cents, snap_description, snap_account_name) values
			(10, 2, 1, false, '2026-09-01', -5000, 5400, 'Car', 'Lisbon'), (null, 2, 1, false, '2026-09-02', -5000, 5000, 'Car', 'Old')`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	if err := db.MigrateTo(ctx, pool, 33); err != nil {
		t.Fatalf("migrate to 33: %v", err)
	}
	var got string
	if err := pool.QueryRow(ctx, `select string_agg(concat_ws(' ', coalesce(snap_currency, 'unknown'), counted_currency), ', ' order by snap_posted_on) from payment_links`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "EUR USD, unknown USD"; got != want {
		t.Errorf("currencies = %q, want %q", got, want)
	}
}

// TestPaymentsKnowTheirDueDates: a payment that has a due date can pay it again. One
// without a due date, and one whose transaction is gone, have none to know.
func TestPaymentsKnowTheirDueDates(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Empty(t)
	if err := db.MigrateTo(ctx, pool, 27); err != nil {
		t.Fatalf("migrate to 27: %v", err)
	}
	for _, sql := range []string{
		`insert into people (id, sub, display_name) values (1, 's1', 'Jordan')`,
		`insert into accounts (id, owner_id, bank_name, manual, kind, name, currency) values
			(1, 1, '', true, 'checking', 'Checking', 'USD'), (2, 1, '', true, 'loan', 'Car loan', 'USD')`,
		`insert into bills (id, owner_id, account_id, name, repeat, first_on) values (1, 1, 2, 'Car loan', 'monthly', '2026-09-10')`,
		`insert into bill_dues (id, bill_id, scheduled_on, due_on, expected_cents) values (5, 1, '2026-09-10', '2026-09-10', 5000)`,
		`insert into transactions (id, account_id, posted_on, amount_cents, description, source) values
			(10, 1, '2026-09-01', -5000, 'Car', 'manual'), (11, 1, '2026-09-02', -5000, 'Car', 'manual')`,
		`insert into payment_links (transaction_id, target_account_id, bill_due_id, linked_by, automatic, snap_posted_on, snap_amount_cents, counted_cents, snap_description, snap_account_name) values
			(10, 2, 5, 1, false, '2026-09-01', -5000, 5000, 'Car', 'Checking'), (11, 2, null, 1, false, '2026-09-02', -5000, 5000, 'Car', 'Checking'),
			(null, 2, 5, 1, false, '2026-09-03', -5000, 5000, 'Car', 'Checking')`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	if err := db.MigrateTo(ctx, pool, 28); err != nil {
		t.Fatalf("migrate to 28: %v", err)
	}
	var got string
	if err := pool.QueryRow(ctx, `select string_agg(concat_ws(' ', transaction_id, bill_due_id), ', ') from payment_dues`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "10 5" {
		t.Errorf("due dates = %q, want %q", got, "10 5")
	}
}

// TestPaymentsKeepTheirDueDates: a payment that had two due dates still names both, each
// with its own place in the order, as linked by a person. One that is no longer linked
// was unlinked from its due date. A due date that a payment raised keeps its amounts, and
// nobody knows since when or from what.
func TestPaymentsKeepTheirDueDates(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Empty(t)
	if err := db.MigrateTo(ctx, pool, 29); err != nil {
		t.Fatalf("migrate to 29: %v", err)
	}
	for _, sql := range []string{
		`insert into people (id, sub, display_name) values (1, 's1', 'Jordan')`,
		`insert into accounts (id, owner_id, bank_name, manual, kind, name, currency) values
			(1, 1, '', true, 'checking', 'Checking', 'USD'), (2, 1, '', true, 'loan', 'Car loan', 'USD')`,
		`insert into bills (id, owner_id, account_id, name, repeat, first_on) values (1, 1, 2, 'Car loan', 'monthly', '2026-09-10')`,
		`insert into bill_dues (id, bill_id, scheduled_on, due_on, expected_cents, actual_cents, highest_cents, higher_on) values
			(5, 1, '2026-09-10', '2026-09-10', 5000, null, null, null), (6, 1, '2026-10-10', '2026-10-10', 7000, 7000, 7000, '2026-10-02')`,
		`insert into transactions (id, account_id, posted_on, amount_cents, description, source) values
			(10, 1, '2026-10-01', -7000, 'Car', 'manual'), (11, 1, '2026-10-02', -100, 'Car', 'manual'),
			(12, 1, '2026-09-08', -5000, 'Car', 'manual')`,
		`insert into payment_links (transaction_id, target_account_id, bill_due_id, linked_by, automatic, snap_posted_on, snap_amount_cents, counted_cents, snap_description, snap_account_name) values
			(10, 2, 6, 1, false, '2026-10-01', -7000, 7000, 'Car', 'Checking'), (11, 2, 6, 1, false, '2026-10-02', -100, 100, 'Car', 'Checking')`,
		`insert into payment_dues (transaction_id, bill_due_id) values (10, 5), (10, 6), (11, 6), (12, 5)`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	if err := db.MigrateTo(ctx, pool, 32); err != nil {
		t.Fatalf("migrate to 32: %v", err)
	}
	for _, c := range []struct{ name, sql, want string }{
		{"payments", `select string_agg(concat_ws(' ', transaction_id, bill_due_id, how), ', ' order by transaction_id, bill_due_id) from payment_dues`, "10 5 linked, 10 6 linked, 11 6 linked, 12 5 unlinked"},
		{"places in the order", `select count(distinct seq)::text from payment_dues`, "4"},
		{"linked to", `select string_agg(concat_ws(' ', transaction_id, bill_due_id), ', ' order by transaction_id) from payment_links`, "10 6, 11 6"},
		{"due dates", `select string_agg(concat_ws(' ', id, expected_cents, actual_cents, highest_cents, higher_on, coalesce(highest_on::text, '-'), coalesce(unraised_cents::text, '-')), ', ' order by id) from bill_dues`,
			"5 5000 - -, 6 7000 7000 7000 2026-10-02 - -"},
	} {
		var got string
		if err := pool.QueryRow(ctx, c.sql).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("%s = %q, want %q", c.name, got, c.want)
		}
	}
	// A payment linked now comes after them.
	var last bool
	if err := pool.QueryRow(ctx, `insert into payment_dues (transaction_id, bill_due_id) values (11, 5)
		returning seq > (select max(seq) from payment_dues)`).Scan(&last); err != nil || !last {
		t.Errorf("a new one comes last = %v, %v", last, err)
	}
}

// TestExpectedSidesOfTransfers: the expected other side goes once the transaction it
// belongs to is in a transfer. A repeating one moves to its next date that is not over,
// counted from its anchor, and stands on its own. One that still waits, and a plain
// expected transaction, stay as they are.
func TestExpectedSidesOfTransfers(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Empty(t)
	if err := db.MigrateTo(ctx, pool, 34); err != nil {
		t.Fatalf("migrate to 34: %v", err)
	}
	for _, sql := range []string{
		`insert into people (id, sub, display_name) values (1, 's1', 'Jordan')`,
		`insert into accounts (id, owner_id, bank_name, manual, kind, name, currency) values
			(1, 1, 'Bank', true, 'checking', 'Everyday', 'USD'), (2, 1, '', true, 'card', 'Visa', 'USD'), (3, 1, '', true, 'savings', 'Jar', 'USD')`,
		`insert into transactions (id, account_id, posted_on, amount_cents, description, source) values
			(10, 1, '2026-09-02', -5000, 'VISA', 'manual'), (11, 1, '2026-09-03', 700, 'JAR', 'manual'), (12, 1, '2026-09-04', -900, 'SHOP', 'manual'), (13, 1, '2026-09-05', 800, 'JAR', 'manual'),
			(20, 2, '2026-09-01', 5000, 'Payment', 'manual'), (21, 3, '2026-09-01', -700, 'To checking', 'manual'), (22, 2, '2026-09-01', 6000, 'Payment', 'manual'),
			(23, 3, '2026-09-01', -800, 'To checking', 'manual')`,
		`insert into transactions (id, account_id, posted_on, amount_cents, description, source)
			select n, 3, '2026-09-01'::date, -n, 'To checking', 'manual' from generate_series(40, 46) n union all
			select n + 10, 1, '2026-09-02'::date, n, 'JAR', 'manual' from generate_series(40, 46) n`,
		`insert into transactions (id, account_id, posted_on, amount_cents, description, source, repeat, repeat_anchor, other_side_id) values
			(30, 1, '2026-09-01', -5000, 'Payment', 'expected', 'none', null, 20), (31, 1, '2026-09-01', 700, 'To checking', 'expected', 'none', null, 21),
			(32, 1, '2026-09-01', -6000, 'Payment', 'expected', 'none', null, 22), (33, 1, '2026-10-01', 800, 'To checking', 'expected', 'monthly', '2026-10-01', 23),
			(34, 1, '2026-09-01', 5000, 'Refund', 'expected', 'none', null, null),
			(60, 1, '2026-09-30', 40, 'Rent back', 'expected', 'monthly', '2026-08-31', 40), (61, 1, '2099-01-31', 41, 'Rent back', 'expected', 'monthly', '2026-08-31', 41),
			(62, 1, '2095-02-28', 42, 'Bonus', 'expected', 'yearly', '2024-02-29', 42), (63, 1, '2025-12-05', 43, 'Bonus', 'expected', 'yearly', '2024-12-05', 43),
			(64, 1, '2099-09-20', 44, 'Rent back', 'expected', 'monthly', '2026-08-15', 44), (65, 1, '2099-09-10', 45, 'Rent back', 'expected', 'monthly', '2026-08-15', 45),
			(66, 1, '2026-09-10', 46, 'Rent back', 'expected', 'monthly', '2026-09-10', 46)`,
		`insert into transfer_pairs (out_transaction_id, in_transaction_id, linked_by, automatic) values (10, 20, 1, false), (21, 11, 1, false), (23, 13, 1, false)`,
		`insert into transfer_pairs (out_transaction_id, in_transaction_id, linked_by, automatic) select n, n + 10, 1, false from generate_series(40, 45) n`,
		`insert into suggestions (transaction_id, person_id, target_kind, target_id, score, state) values
			(12, 1, 'expected', 30, 80, 'open'), (12, 1, 'expected', 33, 80, 'open'), (12, 1, 'expected', 32, 80, 'open'), (12, 1, 'expected', 34, 80, 'rejected'), (12, 1, 'payment', 30, 80, 'open')`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	if err := db.MigrateTo(ctx, pool, 35); err != nil {
		t.Fatalf("migrate to 35: %v", err)
	}
	// The first day that is not over everywhere.
	today := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -1)
	// next is the date of a repeat that was due by today.
	next := func(anchor, kind string) string {
		on, err := time.Parse(time.DateOnly, anchor)
		if err != nil {
			t.Fatal(err)
		}
		return budget.Repeat(on, kind, today, today.AddDate(1, 1, 0))[0].Format(time.DateOnly)
	}
	for _, c := range []struct{ name, sql, want string }{
		{"expected transactions", `select string_agg(concat_ws(' ', id, posted_on, repeat, 'of', other_side_id), ', ' order by id) from transactions where source = 'expected'`,
			"32 2026-09-01 none of 22, 33 " + next("2026-10-01", "monthly") + " monthly of, 34 2026-09-01 none of, " +
				"60 " + next("2026-08-31", "monthly") + " monthly of, 61 2099-02-28 monthly of, 62 2096-02-29 yearly of, 63 " + next("2024-12-05", "yearly") + " yearly of, " +
				"64 2099-10-15 monthly of, 65 2099-09-15 monthly of, 66 2026-09-10 monthly of 46"},
		{"other transactions", `select count(*)::text from transactions where source <> 'expected'`, "22"},
		{"transfers", `select count(*)::text from transfer_pairs`, "9"},
		{"suggestions", `select string_agg(concat_ws(' ', target_kind, target_id, state), ', ' order by target_kind, target_id) from suggestions`,
			"expected 32 open, expected 34 rejected, payment 30 open"},
	} {
		var got string
		if err := pool.QueryRow(ctx, c.sql).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("%s = %q, want %q", c.name, got, c.want)
		}
	}
}

// TestExpectedSidesOnAnyDatabase: an expected other side that repeats today, or did
// yesterday, keeps that date, whatever the time zone of the database is.
func TestExpectedSidesOnAnyDatabase(t *testing.T) {
	ctx := context.Background()
	for _, zone := range []string{"Etc/GMT+12", "UTC", "Pacific/Kiritimati"} {
		t.Run(zone, func(t *testing.T) {
			pool := testdb.Empty(t)
			if err := db.MigrateTo(ctx, pool, 34); err != nil {
				t.Fatalf("migrate to 34: %v", err)
			}
			for _, sql := range []string{
				`insert into people (id, sub, display_name) values (1, 's1', 'Jordan')`,
				`insert into accounts (id, owner_id, bank_name, manual, kind, name, currency) values
					(1, 1, '', true, 'checking', 'Everyday', 'USD'), (2, 1, '', true, 'savings', 'Jar', 'USD')`,
				`insert into transactions (id, account_id, posted_on, amount_cents, description, source)
					select n, 2, '2024-01-01'::date, -700, 'To checking', 'manual' from generate_series(20, 21) n union all
					select n, 1, '2024-01-01'::date, 700, 'JAR', 'manual' from generate_series(10, 11) n`,
				`insert into transactions (id, account_id, posted_on, amount_cents, description, source, repeat, repeat_anchor, other_side_id)
					select 30 + n, 1, x.day - interval '1 year', 700, 'To checking', 'expected', 'yearly', x.day - interval '1 year', 20 + n
					from (select n, (now() at time zone 'UTC')::date - n as day from generate_series(0, 1) n) x`,
				`insert into transfer_pairs (out_transaction_id, in_transaction_id, linked_by, automatic) values (20, 10, 1, false), (21, 11, 1, false)`,
				`do $$ begin execute format('alter database %I set timezone to %L', current_database(), '` + zone + `'); end $$`,
			} {
				if _, err := pool.Exec(ctx, sql); err != nil {
					t.Fatalf("%s: %v", sql, err)
				}
			}
			pool.Reset() // new connections have the time zone
			if err := db.MigrateTo(ctx, pool, 35); err != nil {
				t.Fatalf("migrate to 35: %v", err)
			}
			var got string
			if err := pool.QueryRow(ctx, `select string_agg((now() at time zone 'UTC')::date - posted_on || ' days ago', ', ' order by id) from transactions
				where source = 'expected'`).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if want := "0 days ago, 1 days ago"; got != want {
				t.Errorf("expected transactions = %q, want %q", got, want)
			}
		})
	}
}

// TestTransfersKnowTheirAmounts: each side of a transfer is as it is now, in the currency
// of its account. A transfer of two banks whose money no longer goes that way comes apart,
// with a line by myFi on both accounts, unless it is a payment or a person typed a side.
func TestTransfersKnowTheirAmounts(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Empty(t)
	if err := db.MigrateTo(ctx, pool, 35); err != nil {
		t.Fatalf("migrate to 35: %v", err)
	}
	for _, sql := range []string{
		`insert into people (id, sub, display_name) values (1, 's1', 'Jordan')`,
		`insert into accounts (id, owner_id, bank_name, manual, kind, name, currency) values
			(1, 1, '', true, 'checking', 'Lisbon', 'EUR'), (2, 1, '', true, 'savings', 'Jar', 'USD'), (3, 1, '', true, 'loan', 'Car loan', 'USD')`,
		`insert into transactions (id, account_id, posted_on, amount_cents, description, source) values
			(10, 1, '2026-09-01', -5000, 'To the jar', 'manual'), (11, 1, '2026-09-02', 700, 'From the jar', 'manual'), (12, 1, '2026-09-03', -900, 'Shop', 'manual'),
			(20, 2, '2026-09-01', 5400, 'From Lisbon', 'manual'), (21, 2, '2026-09-02', -750, 'To Lisbon', 'manual')`,
		`insert into transfer_pairs (out_transaction_id, in_transaction_id, linked_by, automatic) values (10, 20, 1, false), (21, 11, 1, true)`,
		// Two banks: as linked, money out that came back, money in that is gone, the same
		// as a payment, and one with a typed side.
		`insert into transactions (id, account_id, posted_on, amount_cents, description, source, simplefin_id) values
			(30, 2, '2026-09-05', -100, 'Out', 'synced', 'a'), (31, 3, '2026-09-05', 100, 'In', 'synced', 'a'),
			(32, 2, '2026-09-06', 200, 'Out', 'synced', 'b'), (33, 3, '2026-09-06', 200, 'In', 'synced', 'b'),
			(34, 2, '2026-09-07', -300, 'Out', 'synced', 'c'), (35, 3, '2026-09-07', 0, 'In', 'synced', 'c'),
			(36, 2, '2026-09-08', -400, 'Out', 'synced', 'd'), (37, 3, '2026-09-08', -400, 'In', 'synced', 'd'),
			(38, 2, '2026-09-09', 500, 'Out', 'synced', 'e')`,
		`insert into transactions (id, account_id, posted_on, amount_cents, description, source) values (39, 3, '2026-09-09', 500, 'In', 'manual')`,
		`insert into transfer_pairs (out_transaction_id, in_transaction_id, linked_by, automatic) values
			(30, 31, 1, false), (32, 33, 1, true), (34, 35, 1, false), (36, 37, 1, false), (38, 39, 1, false)`,
		`insert into payment_links (transaction_id, target_account_id, linked_by, automatic, snap_posted_on, snap_amount_cents, counted_cents, counted_currency, snap_description, snap_account_name)
			values (36, 3, 1, false, '2026-09-08', -400, 400, 'USD', 'Out', 'Jar')`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	if err := db.MigrateTo(ctx, pool, 36); err != nil {
		t.Fatalf("migrate to 36: %v", err)
	}
	var got string
	if err := pool.QueryRow(ctx, `select string_agg(concat_ws(' ', out_transaction_id, out_cents, out_currency, in_transaction_id, in_cents, in_currency, automatic), ', '
		order by out_transaction_id) from transfer_pairs`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "10 -5000 EUR 20 5400 USD f, 21 -750 USD 11 700 EUR t, 30 -100 USD 31 100 USD f, 36 -400 USD 37 -400 USD f, 38 500 USD 39 500 USD f"; got != want {
		t.Errorf("transfers = %q, want %q", got, want)
	}
	if err := pool.QueryRow(ctx, `select string_agg(concat_ws(' ', account_id, action, actor_id is null, before->>'kind', before->>'transactionId',
		before->>'inTransactionId', before->>'automatic'), ', ' order by before->>'transactionId', account_id) from account_history`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "2 unlink t transfer 32 33 true, 3 unlink t transfer 32 33 true, 2 unlink t transfer 34 35 false, 3 unlink t transfer 34 35 false"; got != want {
		t.Errorf("history = %q, want %q", got, want)
	}
}

// TestOwnersKeepRemovedPayments: a payment whose account is gone keeps its text for the
// owner of the loan who linked it, and for nobody else.
func TestOwnersKeepRemovedPayments(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Empty(t)
	if err := db.MigrateTo(ctx, pool, 28); err != nil {
		t.Fatalf("migrate to 28: %v", err)
	}
	for _, sql := range []string{
		`insert into people (id, sub, display_name) values (1, 's1', 'Jordan'), (2, 's2', 'Casey')`,
		`insert into accounts (id, owner_id, bank_name, manual, kind, name, currency) values
			(1, 1, '', true, 'checking', 'Checking', 'USD'), (2, 1, '', true, 'loan', 'Car loan', 'USD')`,
		`insert into transactions (id, account_id, posted_on, amount_cents, description, source) values (10, 1, '2026-09-01', -5000, 'Car', 'manual')`,
		`insert into payment_links (transaction_id, target_account_id, linked_by, automatic, snap_posted_on, snap_amount_cents, counted_cents, snap_description, snap_account_name) values
			(10, 2, 1, false, '2026-09-01', -5000, 5000, 'Car', 'Checking'), (null, 2, 1, false, '2026-09-02', -5000, 5000, 'Car', 'Old'),
			(null, 2, 2, false, '2026-09-03', -5000, 5000, 'Car', 'Hers')`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	if err := db.MigrateTo(ctx, pool, 29); err != nil {
		t.Fatalf("migrate to 29: %v", err)
	}
	var got string
	if err := pool.QueryRow(ctx, `select string_agg(snap_account_name || ' ' || owner_sees, ', ' order by snap_posted_on) from payment_links`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "Checking false, Old true, Hers false"; got != want {
		t.Errorf("owner sees = %q, want %q", got, want)
	}
}

// TestBillsKnowTheirDay: a bill gets the day of the month of its first date, or the
// one it had before a change of its repeat left it on the last day of a shorter month.
func TestBillsKnowTheirDay(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Empty(t)
	if err := db.MigrateTo(ctx, pool, 37); err != nil {
		t.Fatalf("migrate to 37: %v", err)
	}
	for _, sql := range []string{
		`insert into people (id, sub, display_name) values (1, 's1', 'Jordan')`,
		`insert into bills (id, owner_id, name, expected_cents, repeat, first_on, from_on) values
			(1, 1, 'Rent', 150000, 'monthly', '2026-08-31', '2026-09-01'), (2, 1, 'Water', 6000, 'yearly', '2027-02-28', null), (3, 1, 'Repair', 9000, 'never', '2026-11-05', null),
			(4, 1, 'Phone', 6500, 'yearly', '2027-02-28', null), (5, 1, 'Gas', 4000, 'monthly', '2027-02-28', null), (6, 1, 'Trash', 3000, 'yearly', '2027-02-27', null)`,
		// Phone was on the 31st, and has another amount since. A person gave Gas a new
		// date, and Trash one that is not the last of its month.
		`insert into bill_history (bill_id, actor_id, action, before, after) values
			(4, 1, 'bill.changed', '{"firstOn": "2026-10-31", "repeat": "monthly"}', '{"firstOn": "2027-02-28", "repeat": "yearly"}'),
			(4, 1, 'bill.changed', '{"firstOn": "2027-02-28", "repeat": "yearly"}', '{"firstOn": "2027-02-28", "repeat": "yearly"}'),
			(5, 1, 'bill.changed', '{"firstOn": "2026-10-31", "repeat": "monthly"}', '{"firstOn": "2027-02-28", "repeat": "monthly"}'),
			(6, 1, 'bill.changed', '{"firstOn": "2026-10-31", "repeat": "monthly"}', '{"firstOn": "2027-02-27", "repeat": "yearly"}')`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	if err := db.MigrateTo(ctx, pool, 38); err != nil {
		t.Fatalf("migrate to 38: %v", err)
	}
	var got string
	if err := pool.QueryRow(ctx, `select string_agg(name || ' ' || due_day, ', ' order by id) from bills`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "Rent 31, Water 28, Repair 5, Phone 31, Gas 28, Trash 27"; got != want {
		t.Errorf("days = %q, want %q", got, want)
	}
}

// TestMovedMonthsKeepTheirMarks: the marks of an account's months that stay on a bill that
// moved to it are kept, and no others.
func TestMovedMonthsKeepTheirMarks(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Empty(t)
	if err := db.MigrateTo(ctx, pool, 38); err != nil {
		t.Fatalf("migrate to 38: %v", err)
	}
	for _, sql := range []string{
		`insert into people (id, sub, display_name) values (1, 's1', 'Jordan')`,
		`insert into accounts (id, owner_id, bank_name, manual, kind, name, currency) values (1, 1, '', true, 'loan', 'Car loan', 'USD'), (2, 1, '', true, 'loan', 'Mortgage', 'USD')`,
		`insert into bills (id, owner_id, name, repeat, first_on, due_day, account_id) values (1, 1, 'Car loan', 'monthly', '2026-01-15', 15, 1)`,
		`insert into bill_dues (bill_id, scheduled_on, due_on, unshared) values (1, '2026-10-15', '2026-10-15', true), (1, '2026-11-15', '2026-11-15', false)`,
		`insert into due_handled (account_id, due_on, by_person, payoff) values
			(1, '2026-10-20', 1, false), (1, '2026-10-20', 1, true), (1, '2026-11-15', 1, false), (2, '2026-10-15', 1, false)`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	if err := db.MigrateTo(ctx, pool, 39); err != nil {
		t.Fatalf("migrate to 39: %v", err)
	}
	var got string
	if err := pool.QueryRow(ctx, `select string_agg(concat_ws(' ', account_id, due_on, payoff), ', ') from due_handled where moved`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "1 2026-10-20 f"; got != want {
		t.Errorf("kept = %q, want %q", got, want)
	}
}

// TestMovedBillsNameTheirAccount: a bill that moved to an account gets it from the history
// of the move, or without one from the marks that were there before.
func TestMovedBillsNameTheirAccount(t *testing.T) {
	ctx := context.Background()
	const before, move, later = "2026-12-01T09:00:00Z", "2026-12-10T09:00:00Z", "2026-12-11T09:00:00Z"
	stop := func(bill int, at string) string {
		return fmt.Sprintf(`insert into bill_history (bill_id, actor_id, action, at) values (%d, 1, 'bill.stopped', '%s')`, bill, at)
	}
	// mark is a mark on the first loan. byMove adds the history of a move at that time.
	mark := func(on, at string, moved, byMove bool) string {
		sql := fmt.Sprintf(`insert into due_handled (account_id, due_on, by_person, moved, at) values (1, '%s', 1, %v, '%s')`, on, moved, at)
		if byMove {
			sql += fmt.Sprintf(`; insert into account_history (account_id, actor_id, action, at) values (1, 1, 'due.handled', '%s')`, at)
		}
		return sql
	}
	due := func(bill int, on string) string {
		return fmt.Sprintf(`insert into bill_dues (bill_id, scheduled_on, due_on) values (%d, '%s', '%[2]s')`, bill, on)
	}
	for name, tc := range map[string]struct {
		rows []string
		want string // the account of bills 2 and 3
	}{
		"one bill": {[]string{due(2, "2026-11-18"), stop(2, move), mark("2026-11-15", move, true, true)}, "1 0"},
		"one bill, one month marked before": {[]string{due(2, "2026-10-18"), due(2, "2026-11-18"), stop(2, move),
			mark("2026-10-15", before, true, false), mark("2026-11-15", move, true, true)}, "1 0"},
		"every month marked before": {[]string{due(2, "2026-10-18"), due(2, "2026-11-18"), stop(2, move),
			mark("2026-10-15", before, true, false), mark("2026-11-15", before, true, false)}, "1 0"},
		"every month marked before, split": {[]string{due(2, "2026-11-18"), stop(2, move), mark("2026-11-15", later, true, false),
			`insert into bill_history (bill_id, actor_id, action, at) values (1, 1, 'bill.changed', '` + move + `')`}, "1 0"},
		"two bills in one month": {[]string{due(2, "2026-11-18"), due(3, "2026-11-20"), stop(2, move), stop(3, later),
			mark("2026-11-15", move, true, true)}, "1 1"},
		"a bill that was only stopped": {[]string{due(2, "2026-10-18"), due(2, "2026-11-18"), stop(2, move),
			mark("2026-10-15", before, true, false), mark("2026-11-15", before, false, false)}, "0 0"},
		"a bill of a person with no rights on the account": {[]string{due(2, "2026-11-18"), mark("2026-11-15", before, true, false),
			`insert into bill_history (bill_id, actor_id, action, at) values (2, 2, 'bill.stopped', '` + move + `')`}, "0 0"},
		"a bill with nothing left": {[]string{stop(2, move)}, "0 0"},
	} {
		t.Run(name, func(t *testing.T) {
			pool := testdb.Empty(t)
			if err := db.MigrateTo(ctx, pool, 40); err != nil {
				t.Fatalf("migrate to 40: %v", err)
			}
			for _, sql := range append([]string{
				`insert into people (id, sub, display_name) values (1, 's1', 'Jordan'), (2, 's2', 'Casey')`,
				`insert into accounts (id, owner_id, bank_name, manual, kind, name, currency) values (1, 1, '', true, 'loan', 'Car loan', 'USD'), (2, 1, '', true, 'loan', 'Mortgage', 'USD')`,
				`insert into bills (id, owner_id, name, repeat, first_on, due_day, account_id, stopped_on) values (1, 1, 'Car loan', 'monthly', '2026-01-15', 15, 1, null),
					(2, 1, 'Car', 'monthly', '2026-07-18', 18, null, '2026-12-10'), (3, 1, 'Van', 'monthly', '2026-07-20', 20, null, '2026-12-11')`,
			}, tc.rows...) {
				if _, err := pool.Exec(ctx, sql, pgx.QueryExecModeSimpleProtocol); err != nil {
					t.Fatalf("%s: %v", sql, err)
				}
			}
			if err := db.MigrateTo(ctx, pool, 41); err != nil {
				t.Fatalf("migrate to 41: %v", err)
			}
			var got string
			if err := pool.QueryRow(ctx, `select string_agg(coalesce(moved_to_account_id, 0)::text, ' ' order by id) from bills where id > 1`).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("accounts = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestPaymentsKnowTheirPayer: a linked payment gets the owner of its account as its
// payer. From an account that is gone, the entry of the due date says who paid, else nobody
// knows.
func TestPaymentsKnowTheirPayer(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Empty(t)
	if err := db.MigrateTo(ctx, pool, 36); err != nil {
		t.Fatalf("migrate to 36: %v", err)
	}
	for _, sql := range []string{
		`insert into people (id, sub, display_name) values (1, 's1', 'Jordan'), (2, 's2', 'Casey')`,
		`insert into accounts (id, owner_id, bank_name, manual, kind, name, currency) values
			(1, 2, '', true, 'checking', 'Hers', 'USD'), (2, 1, '', true, 'loan', 'Car loan', 'USD')`,
		`insert into transactions (id, account_id, posted_on, amount_cents, description, source) values (10, 1, '2026-09-01', -5000, 'Car', 'manual')`,
		`insert into payment_links (transaction_id, target_account_id, linked_by, automatic, snap_posted_on, snap_amount_cents, counted_cents, counted_currency, snap_description, snap_account_name) values
			(10, 2, 1, false, '2026-09-01', -5000, 5000, 'USD', 'Car', 'Hers'), (null, 2, 1, false, '2026-09-02', -5000, 5000, 'USD', 'Car', 'Old')`,
		`insert into split_groups (id, name) values (1, 'Home')`,
		`insert into bill_types (id, group_id, name) values (1, 1, 'Phone')`,
		`insert into bills (id, owner_id, name, repeat, first_on) values (1, 1, 'Phone', 'monthly', '2026-09-10')`,
		`insert into bill_dues (id, bill_id, scheduled_on, due_on) values (1, 1, '2026-09-10', '2026-09-10'), (2, 1, '2026-10-10', '2026-10-10'), (3, 1, '2026-11-10', '2026-11-10')`,
		`insert into split_entries (group_id, bill_type_id, payee, payer_id, bill_date, month, expected_cents, bill_due_id) values
			(1, 1, 'Phone', 1, '2026-09-10', '2026-09-01', 100, 1), (1, 1, 'Phone', 2, '2026-10-10', '2026-10-01', 100, 2)`,
		`insert into transactions (id, account_id, posted_on, amount_cents, description, source) values (11, 1, '2026-09-10', -100, 'Phone', 'manual')`,
		`insert into bill_links (bill_due_id, transaction_id, linked_by, snap_posted_on, snap_amount_cents, snap_description, snap_account_name) values
			(1, 11, 1, '2026-09-10', -100, 'Phone', 'Hers'), (2, null, 1, '2026-10-10', -100, 'Phone', 'Shared'), (3, null, 1, '2026-11-10', -100, 'Phone', 'Private')`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	if err := db.MigrateTo(ctx, pool, 37); err != nil {
		t.Fatalf("migrate to 37: %v", err)
	}
	for table, want := range map[string]string{"payment_links": "Hers 2, Old 0", "bill_links": "Hers 2, Shared 2, Private 0"} {
		var got string
		if err := pool.QueryRow(ctx, `select string_agg(snap_account_name || ' ' || coalesce(payer_id, 0), ', ' order by snap_posted_on) from `+table).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("payers of %s = %q, want %q", table, got, want)
		}
	}
}

// TestRemovedEntriesStayWithTheOwner: a due date whose entry a member removed is
// marked, in dollars when something was paid. One with its entry, and one that lost
// its entry when a split ended, stay as they are.
func TestRemovedEntriesStayWithTheOwner(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Empty(t)
	if err := db.MigrateTo(ctx, pool, 23); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`insert into people (id, sub, display_name) values (1, 's1', 'Jordan')`)
	exec(`insert into split_groups (id, name) values (1, 'Household')`)
	exec(`insert into bill_types (id, group_id, name) values (1, 1, 'Phone')`)
	exec(`insert into accounts (id, owner_id, bank_name, manual, kind, name, currency) values
		(1, 1, '', true, 'checking', 'Euros', 'EUR'), (2, 1, '', true, 'checking', 'Dollars', 'USD')`)
	exec(`insert into bills (id, owner_id, name, repeat, first_on, from_on, paid_from_account_id) values
		(1, 1, 'Phone', 'monthly', '2026-08-10', '2026-08-10', 1), (2, 1, 'Plumber', 'never', '2026-09-02', '2026-09-02', null),
		(3, 1, 'Water', 'monthly', '2026-08-10', '2026-08-10', 1)`)
	exec(`insert into bill_dues (id, bill_id, scheduled_on, due_on, expected_cents, actual_cents) values
		(1, 1, '2026-08-10', '2026-08-10', 6500, 6400), (2, 1, '2026-09-10', '2026-09-10', 6500, null),
		(3, 1, '2026-10-10', '2026-10-10', 6500, 6300), (4, 1, '2026-11-10', '2026-11-10', 6500, null),
		(5, 2, '2026-09-02', '2026-09-02', 9000, 9000), (6, 3, '2026-08-10', '2026-08-10', 4000, 4000)`)
	exec(`insert into split_entries (id, group_id, bill_type_id, payee, payer_id, bill_date, month, expected_cents, bill_due_id, deleted_at) values
		(1, 1, 1, 'Phone', 1, '2026-10-10', '2026-10-01', 6500, 3, null)`)
	exec(`insert into transactions (id, account_id, posted_on, amount_cents, description, source) values (1, 2, '2026-08-10', -4000, 'WATER CO', 'manual')`)
	exec(`insert into bill_links (transaction_id, linked_by, snap_posted_on, snap_amount_cents, snap_description, snap_account_name, bill_due_id)
		values (1, 1, '2026-08-10', -4000, 'WATER CO', 'Dollars', 6)`)
	for i, x := range []struct{ bill, on, kind, action string }{
		{"1", "2026-08-10", "bill.deleted", "bill.due"},
		{"1", "2026-09-10", "bill.deleted", "bill.due"},
		{"1", "2026-11-10", "bill.removed", "bill.updated"}, // the split ended
		{"2", "2026-08-30", "bill.deleted", "bill.due"},     // its one date moved since
	} {
		at := fmt.Sprintf("2026-12-0%dT10:00:00Z", i+1)
		exec(`insert into history (group_id, actor_id, kind, at) values (1, 1, '` + x.kind + `', '` + at + `')`)
		exec(`insert into bill_history (bill_id, actor_id, action, at, before, after) values (` + x.bill + `, 1, '` + x.action + `', '` + at + `',
			'{"scheduledOn": "` + x.on + `", "split": {"groupId": 1, "billTypeName": "Phone"}}', '{"scheduledOn": "` + x.on + `"}')`)
	}
	if err := db.MigrateTo(ctx, pool, 24); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := pool.QueryRow(ctx, `select string_agg(concat_ws(' ', id, unshared, coalesce(currency, '-')), '; ' order by id) from bill_dues`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "1 t USD; 2 t -; 3 f -; 4 f -; 5 t USD; 6 f USD"; got != want {
		t.Errorf("due dates = %s, want %s", got, want)
	}
}

// TestOlderHistoryInDollars: an older record with an amount is in dollars when the whole
// database is. With another currency anywhere, only the records of a manual account in
// dollars, and those of a bill that one pays, are certain. Nothing else in a record changes.
func TestOlderHistoryInDollars(t *testing.T) {
	// Accounts: 1 manual, 2 synced, 3 synced and removed.
	const (
		added   = `{"name": "Cash", "startingBalanceCents": 1000}`
		kind    = `{"kind": "card", "details": {"rateBp": 600, "minPaymentCents": 2500}, "promotions": [{"id": 1, "balanceCents": -40000}]}`
		renamed = `{"displayName": "Cents", "paymentCents": null, "note": "amountCents"}`
		euros   = `{"amountCents": 700, "currency": "EUR"}`
		listed  = `[{"amountCents": 700}]`
		byOne   = `{"name": "Phone", "expectedCents": 6500, "paidFromAccountId": 1}`
		byTwo   = `{"name": "Phone", "expectedCents": 6500, "paidFromAccountId": 2}`
		byNone  = `{"name": "Phone", "expectedCents": 6500}`
	)
	in := func(r string) string { return strings.TrimSuffix(r, "}") + `, "currency": "USD"}` }
	type row struct {
		table         string
		of            int
		before, after string // "" for null
	}
	rows := []row{
		{"account_history", 1, "", added},
		{"account_history", 1, kind, renamed},
		{"account_history", 2, added, added},
		{"account_history", 3, kind, ""},
		{"account_history", 2, renamed, listed},
		{"bill_history", 1, "", byOne},
		{"bill_history", 1, byOne, byTwo},
		{"bill_history", 1, byTwo, byNone},
	}
	allDollars := []row{
		{"account_history", 1, "", in(added)},
		{"account_history", 1, in(kind), renamed},
		{"account_history", 2, in(added), in(added)},
		{"account_history", 3, in(kind), ""},
		{"account_history", 2, renamed, listed},
		{"bill_history", 1, "", in(byOne)},
		{"bill_history", 1, in(byOne), in(byTwo)},
		{"bill_history", 1, in(byTwo), in(byNone)},
	}
	certain := []row{
		{"account_history", 1, "", in(added)},
		{"account_history", 1, in(kind), renamed},
		{"account_history", 2, added, added},
		{"account_history", 3, kind, ""},
		{"account_history", 2, renamed, listed},
		{"bill_history", 1, "", in(byOne)},
		{"bill_history", 1, in(byOne), byTwo},
		{"bill_history", 1, byTwo, byNone},
	}
	labeled := row{"account_history", 1, euros, in(added)}
	for name, c := range map[string]struct {
		setup string
		more  []row // stay as they are
		want  []row
	}{
		"only dollars":               {`select 1`, []row{{"account_history", 1, "", in(added)}}, allDollars},
		"an account in euros":        {`update accounts set currency = 'EUR' where id = 2`, nil, certain},
		"a removed account in euros": {`update accounts set currency = 'EUR' where id = 3`, nil, certain},
		"a bill in euros":            {`update bills set currency = 'EUR'`, nil, certain},
		"a due date in euros": {`insert into bill_dues (bill_id, scheduled_on, due_on, expected_cents, currency)
			values (1, '2026-08-10', '2026-08-10', 6500, 'EUR')`, nil, certain},
		"a record in euros": {`select 1`, []row{labeled}, certain},
		"a bill's record in euros": {`select 1`, []row{{"bill_history", 1,
			`{"scheduledOn": "2026-08-10", "actualCents": 700, "currency": "EUR"}`, ""}}, certain},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			pool := testdb.Empty(t)
			if err := db.MigrateTo(ctx, pool, 25); err != nil {
				t.Fatal(err)
			}
			exec := func(sql string, args ...any) {
				t.Helper()
				if _, err := pool.Exec(ctx, sql, args...); err != nil {
					t.Fatal(err)
				}
			}
			exec(`insert into people (id, sub, display_name) values (1, 's1', 'Jordan')`)
			exec(`insert into simplefin_connections (id, person_id, access_url_enc, sync_minute) values (1, 1, 'x', 0)`)
			exec(`insert into accounts (id, owner_id, connection_id, simplefin_id, bank_name, manual, kind, name, removed_at) values
				(1, 1, null, null, 'Manual', true, 'checking', 'Cash', null), (2, 1, 1, 'A', 'Bank', false, 'checking', 'Everyday', null),
				(3, 1, 1, 'B', 'Bank', false, 'card', 'Card', '2026-09-01')`)
			exec(`insert into bills (id, owner_id, name, repeat, first_on, from_on) values (1, 1, 'Phone', 'monthly', '2026-08-10', '2026-08-10')`)
			exec(c.setup)
			all := append(slices.Clone(rows), c.more...)
			for i, r := range all {
				exec(`insert into `+r.table+` (id, `+strings.TrimSuffix(r.table, "_history")+`_id, actor_id, action, at, before, after)
					values ($1, $2, 1, 'x', '2026-08-01', nullif($3, '')::jsonb, nullif($4, '')::jsonb)`, i+1, r.of, r.before, r.after)
			}
			if err := db.MigrateTo(ctx, pool, 26); err != nil {
				t.Fatal(err)
			}
			for i, w := range append(slices.Clone(c.want), c.more...) {
				var same bool
				var before, after string
				if err := pool.QueryRow(ctx, `select (before, after, action, at) is not distinct from (nullif($2, '')::jsonb, nullif($3, '')::jsonb, 'x'::text, '2026-08-01'::timestamptz),
					coalesce(before::text, ''), coalesce(after::text, '') from `+w.table+` where id = $1`, i+1, w.before, w.after).Scan(&same, &before, &after); err != nil {
					t.Fatal(err)
				}
				if !same {
					t.Errorf("%s of %d:\n%s > %s\nwant\n%s > %s", w.table, w.of, before, after, w.before, w.after)
				}
			}
		})
	}
}

func ptr[T any](v T) *T { return &v }

// TestTermsMigration: the due dates of a loan, a card with a promotion and a promotion account
// stay as they were, with their payments and marks.
func TestTermsMigration(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Empty(t)
	if err := db.MigrateTo(ctx, pool, 41); err != nil {
		t.Fatalf("migrate to 41: %v", err)
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`insert into people (id, sub, display_name) values (1, 's1', 'Jordan')`)
	exec(`insert into finance_days (person_id, day) values (1, 1), (1, 15)`)
	exec(`insert into simplefin_connections (id, person_id, access_url_enc, sync_minute) values (1, 1, 'x', 0)`)
	exec(`insert into accounts (id, owner_id, connection_id, simplefin_id, bank_name, kind, name, currency, created_at) values
		(1, 1, 1, 'A', 'Bank', 'checking', 'Checking', 'USD', '2026-08-01'), (2, 1, 1, 'B', 'Bank', 'loan', 'Mortgage', 'USD', '2026-09-01'),
		(3, 1, 1, 'C', 'Bank', 'card', 'Visa', 'USD', '2026-09-01'), (4, 1, 1, 'D', 'Bank', 'promotion', 'Sofa', 'USD', '2026-09-01')`)
	exec(`insert into account_balances (account_id, day, balance_cents) values (2, '2026-08-20', -25000000), (3, '2026-09-02', -200000), (4, '2026-11-20', -225000)`)
	exec(`insert into account_details (account_id, due_day, rate_bp, payment_cents, term_months, min_payment_cents, card_payment, promo_end_on, post_promo_rate_bp, payoff_days) values
		(2, 31, 600, 185000, 360, null, null, null, null, null), (3, 15, 2499, null, null, 3500, 'due_date', null, null, null),
		(4, 5, 0, 25000, null, null, null, '2026-12-25', 2499, 3)`)
	exec(`insert into promotions (id, account_id, name, purchase_on, end_on, payment_cents, post_promo_rate_bp, payoff_days, purchase_cents, created_at) values
		(1, 3, 'Laptop', '2026-08-10', '2026-12-20', 10000, 2499, 5, 60000, '2026-09-01')`)
	exec(`insert into transactions (id, account_id, posted_on, amount_cents, description, source) values
		(1, 1, '2026-09-30', -185000, 'Lender', 'manual'), (2, 1, '2026-09-30', -25000, 'Sofa', 'manual'), (3, 1, '2026-11-04', -50000, 'Sofa', 'manual')`)
	exec(`insert into payment_links (transaction_id, target_account_id, linked_by, automatic, snap_posted_on, snap_amount_cents, snap_description, snap_account_name, counted_cents, counted_currency)
		select id, case id when 1 then 2 else 4 end, 1, false, posted_on, amount_cents, description, 'Checking', -amount_cents, 'USD' from transactions`)
	exec(`insert into due_handled (account_id, due_on, by_person) values (2, '2026-10-31', 1), (3, '2026-09-15', 1), (4, '2026-12-05', 1)`)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	s := accounts.NewService(pool, nil, nil, time.UTC, func() time.Time { return now })
	for account, want := range map[int64][]string{
		2: {"2026-09-30 185000/185000", "2026-10-31 0/185000 marked", "2026-11-30 0/185000 overdue", "2026-12-31 0/185000"},
		3: {"2026-11-15 0/200000 overdue", "2026-12-15 0/20000 payoff"},
		4: {"2026-09-05 25000/25000", "2026-10-05 25000/25000", "2026-11-05 25000/25000", "2026-12-05 0/25000 marked", "2026-12-22 0/225000 payoff"},
	} {
		due, err := s.DueFor(ctx, 1, account)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, d := range due {
			line := fmt.Sprintf("%s %d/%d", d.DueOn.Format(time.DateOnly), d.Paid, d.Amount)
			for word, is := range map[string]bool{" payoff": d.Payoff, " marked": d.Handled, " overdue": d.Overdue} {
				if is {
					line += word
				}
			}
			got = append(got, line)
		}
		if !slices.Equal(got, want) {
			t.Errorf("account %d: due = %q, want %q", account, got, want)
		}
	}
}

// TestLoanBillTakesItsDueDay: the bill of a loan whose details got another due day repeats
// on that day. One that agrees stays as it is.
func TestLoanBillTakesItsDueDay(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Empty(t)
	if err := db.MigrateTo(ctx, pool, 43); err != nil {
		t.Fatalf("migrate to 43: %v", err)
	}
	if _, err := pool.Exec(ctx, `insert into people (id, sub, display_name) values (1, 's1', 'Jordan');
		insert into simplefin_connections (id, person_id, access_url_enc, sync_minute) values (1, 1, 'x', 0);
		insert into accounts (id, owner_id, connection_id, simplefin_id, bank_name, kind, name, currency) values
			(1, 1, 1, 'A', 'Bank', 'loan', 'Changed', 'USD'), (2, 1, 1, 'B', 'Bank', 'loan', 'Same', 'USD');
		insert into account_details (account_id, due_day, rate_bp, payment_cents) values (1, 31, 600, 185000), (2, 15, 600, 185000);
		insert into bills (owner_id, account_id, name, repeat, first_on, due_day) values (1, 1, 'Changed', 'monthly', '2026-01-15', 15), (1, 2, 'Same', 'monthly', '2026-01-15', 15)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := pool.QueryRow(ctx, `select string_agg(concat_ws(' ', name, first_on, due_day), ', ' order by account_id) from bills`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "Changed 2026-01-31 31, Same 2026-01-15 15"; got != want {
		t.Errorf("bills = %s, want %s", got, want)
	}
}

// TestShortfallDismissalsStartOver: a dismissal without the amount of each payoff goes, so the
// warning shows again.
func TestShortfallDismissalsStartOver(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Empty(t)
	if err := db.MigrateTo(ctx, pool, 44); err != nil {
		t.Fatalf("migrate to 44: %v", err)
	}
	if _, err := pool.Exec(ctx, `insert into people (id, sub, display_name) values (1, 's1', 'Jordan');
		insert into shortfall_dismissals (person_id, short_cents, payoff_keys) values (1, 70000, '{a1,a2}')`); err != nil {
		t.Fatal(err)
	}
	if err := db.MigrateTo(ctx, pool, 45); err != nil {
		t.Fatalf("migrate to 45: %v", err)
	}
	var left int
	if err := pool.QueryRow(ctx, `select count(*) from shortfall_dismissals`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("dismissals left = %d, %v, want none", left, err)
	}
}
