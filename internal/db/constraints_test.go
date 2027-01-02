package db_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/ReignBock/myfi/internal/testdb"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestConstraintsRejectBadRows(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)

	setup := []string{
		`insert into people (id, sub, display_name) values (1, 's1', 'Jordan')`,
		`insert into split_groups (id, name) values (1, 'One'), (2, 'Two')`,
		`insert into bill_types (id, group_id, name) values (1, 1, 'Rent'), (2, 2, 'Food')`,
		`insert into bills (owner_id, name, expected_cents, repeat, first_on, due_day) values (1, 'Landlord', 100, 'monthly', '2026-01-01', 1)`,
		`insert into bill_dues (bill_id, scheduled_on, due_on, expected_cents) values (1, '2026-01-01', '2026-01-01', 100)`,
		`insert into bill_splits (bill_id, group_id, bill_type_id, payer_id, from_on) values (1, 1, 1, 1, '2026-01-01')`,
		`insert into split_entries (group_id, bill_type_id, payee, payer_id, bill_date, month, expected_cents, bill_due_id)
		 values (1, 1, 'Landlord', 1, '2026-01-01', '2026-01-01', 100, 1)`,
	}
	for _, q := range setup {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("setup %q: %v", q, err)
		}
	}
	tests := []struct{ name, sql, code string }{
		{"bill type of another group", `insert into split_entries (group_id, bill_type_id, payee, payer_id, bill_date, month, expected_cents)
			values (1, 2, 'x', 1, '2026-01-01', '2026-01-01', 100)`, ""},
		{"split with a bill type of another group", `insert into bill_splits (bill_id, group_id, bill_type_id, payer_id, from_on, ended_on)
			values (1, 1, 2, 1, '2026-01-01', '2026-02-01')`, "23503"},
		{"second running split of a bill", `insert into bill_splits (bill_id, group_id, bill_type_id, payer_id, from_on)
			values (1, 2, 2, 1, '2026-02-01')`, "23505"},
		{"bill with an unknown repeat", `insert into bills (owner_id, name, expected_cents, repeat, first_on, due_day)
			values (1, 'x', 100, 'weekly', '2026-01-01', 1)`, "23514"},
		{"second due date on one scheduled day", `insert into bill_dues (bill_id, scheduled_on, due_on) values (1, '2026-01-01', '2026-01-09')`, "23505"},
		{"split percentage above 100", `insert into bill_split_portions (split_id, person_id, bp) values (1, 1, 10001)`, "23514"},
		{"link to a due date and an entry", `insert into bill_links (bill_due_id, entry_id, linked_by, snap_posted_on, snap_amount_cents, snap_description, snap_account_name)
			select 1, id, 1, '2026-01-01', -100, 'x', 'Hand' from split_entries`, "23514"},
		{"link to nothing", `insert into bill_links (linked_by, snap_posted_on, snap_amount_cents, snap_description, snap_account_name)
			values (1, '2026-01-01', -100, 'x', 'Hand')`, "23514"},
		{"history for a missing bill", `insert into history (group_id, kind, entry_id) values (1, 'edit', 999)`, ""},
		{"month before the bill date", `insert into split_entries (group_id, bill_type_id, payee, payer_id, bill_date, month, expected_cents)
			values (1, 1, 'x', 1, '2026-02-15', '2026-01-01', 100)`, "23514"},
		{"expected amount above the maximum", `insert into split_entries (group_id, bill_type_id, payee, payer_id, bill_date, month, expected_cents)
			values (1, 1, 'x', 1, '2026-01-01', '2026-01-01', 100000000000)`, "23514"},
		{"actual amount above the maximum", `insert into split_entries (group_id, bill_type_id, payee, payer_id, bill_date, month, actual_cents)
			values (1, 1, 'x', 1, '2026-01-01', '2026-01-01', 100000000000)`, "23514"},
		{"bill amount above the maximum", `insert into bills (owner_id, name, expected_cents, repeat, first_on, due_day)
			values (1, 'x', 100000000000, 'monthly', '2026-01-01', 1)`, "23514"},
		{"second entry of a due date", `insert into split_entries (group_id, bill_type_id, payee, payer_id, bill_date, month, expected_cents, bill_due_id)
			values (1, 1, 'x', 1, '2026-01-01', '2026-01-01', 100, 1)`, "23505"},
	}
	for _, tt := range tests {
		_, err := pool.Exec(ctx, tt.sql)
		if err == nil {
			t.Errorf("%s: insert succeeded, want a constraint error", tt.name)
			continue
		}
		if tt.code != "" {
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != tt.code {
				t.Errorf("%s: err = %v, want PostgreSQL code %s", tt.name, err, tt.code)
			}
		}
	}
}

func TestBillRevisionDefaultsToZero(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	setup := []string{
		`insert into people (id, sub, display_name) values (1, 's1', 'Jordan')`,
		`insert into split_groups (id, name) values (1, 'One')`,
		`insert into bill_types (id, group_id, name) values (1, 1, 'Rent')`,
	}
	for _, q := range setup {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("setup %q: %v", q, err)
		}
	}
	var revision int64
	err := pool.QueryRow(ctx, `insert into split_entries (group_id, bill_type_id, payee, payer_id, bill_date, month, expected_cents)
		values (1, 1, 'x', 1, '2026-01-15', '2026-01-01', 100) returning revision`).Scan(&revision)
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	if revision != 0 {
		t.Errorf("revision = %d, want 0", revision)
	}
}

func TestAccountConstraintsRejectBadRows(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	setup := []string{
		`insert into people (id, sub, display_name) values (1, 's1', 'Jordan'), (2, 's2', 'Casey')`,
		`insert into simplefin_connections (id, person_id, access_url_enc, sync_minute) values (1, 1, '\x00', 10)`,
		`insert into accounts (id, owner_id, connection_id, simplefin_id, bank_name, name, kind, manual)
		 values (1, 1, 1, 'ext-1', 'Test Bank', 'Main', 'checking', false)`,
		`insert into transactions (id, account_id, simplefin_id, posted_on, amount_cents, description, source)
		 values (1, 1, 'tx-1', '2026-01-01', -500, 'Coffee', 'synced')`,
		`insert into accounts (id, owner_id, bank_name, name, kind, manual) values (2, 2, 'B', 'Card', 'card', true)`,
		`insert into promotions (id, account_id, name, purchase_on, end_on, payment_cents, post_promo_rate_bp)
		 values (1, 2, 'Sofa', '2026-01-01', '2027-01-01', 5000, 2000)`,
	}
	for _, q := range setup {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("setup %q: %v", q, err)
		}
	}
	tests := []struct{ name, sql, code string }{
		{"synced account without a connection", `insert into accounts (owner_id, bank_name, name, kind, manual)
			values (1, 'B', 'N', 'checking', false)`, "23514"},
		{"manual account with a connection", `insert into accounts (owner_id, connection_id, bank_name, name, kind, manual)
			values (1, 1, 'B', 'N', 'checking', true)`, "23514"},
		{"account with an unknown kind", `insert into accounts (owner_id, bank_name, name, kind, manual)
			values (1, 'B', 'N', 'brokerage', true)`, "23514"},
		{"duplicate account simplefin id", `insert into accounts (owner_id, connection_id, simplefin_id, bank_name, name, kind, manual)
			values (1, 1, 'ext-1', 'B', 'N', 'checking', false)`, "23505"},
		{"duplicate transaction simplefin id", `insert into transactions (account_id, simplefin_id, posted_on, amount_cents, description, source)
			values (1, 'tx-1', '2026-01-02', 1, 'x', 'synced')`, "23505"},
		{"transaction with an unknown source", `insert into transactions (account_id, posted_on, amount_cents, description, source)
			values (1, '2026-01-02', 1, 'x', 'other')`, "23514"},
		{"finance day 0", `insert into finance_days (person_id, day) values (1, 0)`, "23514"},
		{"finance day 32", `insert into finance_days (person_id, day) values (1, 32)`, "23514"},
		{"share with owner rights", `insert into account_shares (account_id, person_id, rights) values (1, 2, 'owner')`, "23514"},
		{"sync minute 1440", `insert into simplefin_connections (person_id, access_url_enc, sync_minute) values (2, '\x00', 1440)`, "23514"},
		{"comment over 500 characters", `insert into transaction_comments (transaction_id, person_id, body)
			values (1, 1, repeat('x', 501))`, "23514"},
		{"details with due day 0", `insert into account_details (account_id, due_day, rate_bp) values (1, 0, 0)`, "23514"},
		{"details with rate above 100 percent", `insert into account_details (account_id, due_day, rate_bp) values (1, 5, 10001)`, "23514"},
		{"details with an unknown loan type", `insert into account_details (account_id, due_day, rate_bp, loan_type) values (1, 5, 0, 'boat')`, "23514"},
		{"suggestion with an unknown state", `insert into suggestions (transaction_id, person_id, target_kind, target_id, score, state)
			values (1, 1, 'bill', 1, 5, 'accepted')`, "23514"},
		{"account with a connection and no simplefin id", `insert into accounts (owner_id, connection_id, bank_name, name, kind, manual)
			values (1, 1, 'B', 'N', 'checking', false)`, "23514"},
		{"account with a simplefin id and no connection", `insert into accounts (owner_id, simplefin_id, bank_name, name, kind, manual)
			values (1, 'x', 'B', 'N', 'checking', true)`, "23514"},
		{"synced transaction without a simplefin id", `insert into transactions (account_id, posted_on, amount_cents, description, source)
			values (1, '2026-01-02', 1, 'x', 'synced')`, "23514"},
		{"manual transaction with a simplefin id", `insert into transactions (account_id, simplefin_id, posted_on, amount_cents, description, source)
			values (1, 'tx-9', '2026-01-02', 1, 'x', 'manual')`, "23514"},
		{"pending manual transaction", `insert into transactions (account_id, posted_on, amount_cents, description, source, pending)
			values (1, '2026-01-02', 1, 'x', 'manual', true)`, "23514"},
		{"confirmed balance naming another account's promotion", `insert into confirmed_balances (account_id, promotion_id, on_day, balance_cents, confirmed_by)
			values (1, 1, '2026-01-01', 0, 1)`, "23503"},
		{"second open connection for one person", `insert into simplefin_connections (person_id, access_url_enc, sync_minute) values (1, '\x00', 20)`, "23505"},
		{"negative empty backfill windows", `update simplefin_connections set backfill_empty_windows = -1`, "23514"},
		{"auto-confirm with an unknown target kind", `insert into auto_confirm (person_id, target_kind, target_id, "on", streak)
			values (1, 'recurring', 1, true, 0)`, "23514"},
	}
	for _, tt := range tests {
		_, err := pool.Exec(ctx, tt.sql)
		if err == nil {
			t.Errorf("%s: insert succeeded, want a constraint error", tt.name)
			continue
		}
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != tt.code {
			t.Errorf("%s: err = %v, want PostgreSQL code %s", tt.name, err, tt.code)
		}
	}
	good := []string{
		`insert into accounts (owner_id, bank_name, name, kind, manual) values (1, 'B', 'Hand', 'savings', true)`,
		`insert into finance_days (person_id, day) values (1, 1), (1, 31)`,
		`insert into account_shares (account_id, person_id, rights) values (1, 2, 'view')`,
	}
	for _, q := range good {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Errorf("valid row %q rejected: %v", q, err)
		}
	}
}

func TestBillLinkKeepsSnapshotWhenTransactionIsRemoved(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	setup := []string{
		`insert into people (id, sub, display_name) values (1, 's1', 'Jordan')`,
		`insert into split_groups (id, name) values (1, 'One')`,
		`insert into bill_types (id, group_id, name) values (1, 1, 'Rent')`,
		`insert into split_entries (id, group_id, bill_type_id, payee, payer_id, bill_date, month, expected_cents)
		 values (1, 1, 1, 'x', 1, '2026-01-01', '2026-01-01', 100)`,
		`insert into accounts (id, owner_id, bank_name, name, kind, manual) values (1, 1, 'B', 'Hand', 'checking', true)`,
		`insert into transactions (id, account_id, posted_on, amount_cents, description, source)
		 values (1, 1, '2026-01-01', -100, 'Rent', 'manual')`,
		`insert into bill_links (entry_id, transaction_id, linked_by, automatic, snap_posted_on, snap_amount_cents, snap_description, snap_account_name)
		 values (1, 1, 1, false, '2026-01-01', -100, 'Rent', 'Hand')`,
	}
	for _, q := range setup {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("setup %q: %v", q, err)
		}
	}
	dup := `insert into bill_links (entry_id, transaction_id, linked_by, automatic, snap_posted_on, snap_amount_cents, snap_description, snap_account_name)
		values (1, 1, 1, false, '2026-01-01', -100, 'Rent', 'Hand')`
	if _, err := pool.Exec(ctx, dup); err == nil {
		t.Error("second link of one transaction succeeded, want a unique violation")
	}
	if _, err := pool.Exec(ctx, `delete from transactions where id = 1`); err != nil {
		t.Fatalf("delete transaction: %v", err)
	}
	var name string
	var txID *int64
	if err := pool.QueryRow(ctx, `select snap_account_name, transaction_id from bill_links`).Scan(&name, &txID); err != nil {
		t.Fatalf("read link: %v", err)
	}
	if name != "Hand" || txID != nil {
		t.Errorf("link = (%q, %v), want snapshot kept and transaction_id null", name, txID)
	}
}

func TestTransactionDeleteCascades(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	setup := []string{
		`insert into people (id, sub, display_name) values (1, 's1', 'Jordan')`,
		`insert into accounts (id, owner_id, bank_name, name, kind, manual)
		 values (1, 1, 'B', 'A', 'checking', true), (2, 1, 'B', 'Card', 'card', true)`,
		`insert into transactions (id, account_id, posted_on, amount_cents, description, source)
		 values (1, 1, '2026-01-01', -100, 'Pay', 'manual'), (2, 2, '2026-01-01', 100, 'Pay', 'manual')`,
		`insert into transaction_comments (transaction_id, person_id, body) values (1, 1, 'note')`,
		`insert into suggestions (transaction_id, person_id, target_kind, target_id, score) values (1, 1, 'bill', 1, 5)`,
		`insert into transfer_pairs (out_transaction_id, in_transaction_id, linked_by) values (1, 2, 1)`,
	}
	for _, q := range setup {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("setup %q: %v", q, err)
		}
	}
	if _, err := pool.Exec(ctx, `delete from transactions where id = 1`); err != nil {
		t.Fatalf("delete transaction: %v", err)
	}
	for _, table := range []string{"transaction_comments", "suggestions", "transfer_pairs"} {
		var n int
		if err := pool.QueryRow(ctx, `select count(*) from `+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%s has %d rows after the transaction was deleted, want 0", table, n)
		}
	}
}

func TestPaymentLinkKeepsSnapshotWhenTransactionIsRemoved(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	setup := []string{
		`insert into people (id, sub, display_name) values (1, 's1', 'Jordan')`,
		`insert into accounts (id, owner_id, bank_name, name, kind, manual)
		 values (1, 1, 'B', 'Hand', 'checking', true), (2, 1, 'B', 'Card', 'card', true)`,
		`insert into transactions (id, account_id, posted_on, amount_cents, description, source)
		 values (1, 1, '2026-01-01', -100, 'Pay', 'manual')`,
		`insert into payment_links (transaction_id, target_account_id, linked_by, automatic, snap_posted_on, snap_amount_cents, snap_description, snap_account_name, counted_cents, counted_currency)
		 values (1, 2, 1, false, '2026-01-01', -100, 'Pay', 'Hand', 100, 'USD')`,
	}
	for _, q := range setup {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("setup %q: %v", q, err)
		}
	}
	dup := `insert into payment_links (transaction_id, target_account_id, linked_by, automatic, snap_posted_on, snap_amount_cents, snap_description, snap_account_name, counted_cents, counted_currency)
		values (1, 2, 1, false, '2026-01-01', -100, 'Pay', 'Hand', 100, 'USD')`
	if _, err := pool.Exec(ctx, dup); err == nil {
		t.Error("second link of one transaction succeeded, want a unique violation")
	}
	if _, err := pool.Exec(ctx, `delete from transactions where id = 1`); err != nil {
		t.Fatalf("delete transaction: %v", err)
	}
	var name string
	var txID *int64
	if err := pool.QueryRow(ctx, `select snap_account_name, transaction_id from payment_links`).Scan(&name, &txID); err != nil {
		t.Fatalf("read link: %v", err)
	}
	if name != "Hand" || txID != nil {
		t.Errorf("link = (%q, %v), want snapshot kept and transaction_id null", name, txID)
	}
}

func TestRepeatOnlyOnExpected(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	setup := []string{
		`insert into people (id, sub, display_name) values (1, 's1', 'Jordan')`,
		`insert into accounts (id, owner_id, bank_name, name, kind, manual) values (1, 1, 'Bank', 'Checking', 'checking', true)`,
	}
	for _, q := range setup {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("setup %q: %v", q, err)
		}
	}
	bad := []string{
		`insert into transactions (account_id, simplefin_id, posted_on, amount_cents, description, source, repeat)
		 values (1, 'x1', '2026-01-01', -100, 'x', 'synced', 'yearly')`,
		`insert into transactions (account_id, posted_on, amount_cents, description, source, repeat)
		 values (1, '2026-01-01', -100, 'x', 'manual', 'monthly')`,
		`insert into transactions (account_id, posted_on, amount_cents, description, source, repeat)
		 values (1, '2026-01-01', -100, 'x', 'expected', 'weekly')`,
		`insert into transactions (account_id, posted_on, amount_cents, description, source, repeat)
		 values (1, '2026-01-01', -100, 'x', 'expected', 'yearly')`,
		`insert into transactions (account_id, posted_on, amount_cents, description, source, repeat_anchor)
		 values (1, '2026-01-01', -100, 'x', 'expected', '2026-01-01')`,
		`insert into transactions (account_id, posted_on, amount_cents, description, source, budget_bill)
		 values (1, '2026-01-01', -100, 'x', 'expected', true)`,
	}
	for _, q := range bad {
		_, err := pool.Exec(ctx, q)
		wantCode(t, q, err, "23514")
	}
	good := []string{
		`insert into transactions (account_id, posted_on, amount_cents, description, source, repeat, repeat_anchor)
		 values (1, '2026-01-01', -100, 'x', 'expected', 'yearly', '2026-01-01')`,
		`insert into transactions (account_id, posted_on, amount_cents, description, source)
		 values (1, '2026-01-01', -100, 'x', 'manual')`,
	}
	for _, q := range good {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Errorf("valid insert rejected: %v", err)
		}
	}
	var repeat string
	if err := pool.QueryRow(ctx, `select repeat from transactions where source = 'manual'`).Scan(&repeat); err != nil || repeat != "none" {
		t.Errorf("default repeat = %q, %v; want none", repeat, err)
	}
}

func TestPaySourceDayChecks(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	setup := []string{
		`insert into people (id, sub, display_name) values (1, 's1', 'Jordan')`,
		`insert into accounts (id, owner_id, bank_name, name, kind, manual) values (1, 1, 'Bank', 'Checking', 'checking', true)`,
	}
	for _, q := range setup {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("setup %q: %v", q, err)
		}
	}
	ins := func(amount int, schedule, day1, day2 string) string {
		return `insert into pay_sources (account_id, name, amount_cents, schedule, day1, day2, start_on)
			values (1, 'Pay', ` + fmt.Sprint(amount) + `, '` + schedule + `', ` + day1 + `, ` + day2 + `, '2026-01-02')`
	}
	bad := map[string]string{
		"monthly day1 0":             ins(100, "monthly", "0", "null"),
		"monthly day1 32":            ins(100, "monthly", "32", "null"),
		"monthly without day1":       ins(100, "monthly", "null", "null"),
		"monthly with day2":          ins(100, "monthly", "1", "15"),
		"semimonthly without day2":   ins(100, "semimonthly", "1", "null"),
		"semimonthly day2 not after": ins(100, "semimonthly", "15", "15"),
		"semimonthly day2 32":        ins(100, "semimonthly", "1", "32"),
		"weekly with a day":          ins(100, "weekly", "1", "null"),
		"biweekly with a day":        ins(100, "biweekly", "null", "5"),
		"unknown schedule":           ins(100, "daily", "null", "null"),
		"zero amount":                ins(0, "weekly", "null", "null"),
		"unknown closed day": `insert into pay_sources (account_id, name, amount_cents, schedule, start_on, closed_day)
			values (1, 'Pay', 100, 'weekly', '2026-01-02', 'never')`,
	}
	for name, q := range bad {
		_, err := pool.Exec(ctx, q)
		wantCode(t, name, err, "23514")
	}
	good := []string{
		ins(100, "weekly", "null", "null"),
		ins(100, "biweekly", "null", "null"),
		ins(100, "semimonthly", "1", "15"),
		ins(100, "monthly", "31", "null"),
	}
	for _, q := range good {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Errorf("valid pay source rejected: %v", err)
		}
	}
}

func TestBudgetChecks(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	bad := map[string]string{
		"empty members":     `insert into budgets (members) values ('{}')`,
		"unsorted members":  `insert into budgets (members) values ('{2,1}')`,
		"repeated members":  `insert into budgets (members) values ('{1,1}')`,
		"null member":       `insert into budgets (members) values ('{1,null}')`,
		"negative spending": `insert into budget_amounts (budget_id, from_on, amount_cents) values (1, '2026-01-01', -1)`,
	}
	if _, err := pool.Exec(ctx, `insert into budgets (id, members) values (1, '{1,2}')`); err != nil {
		t.Fatalf("valid budget rejected: %v", err)
	}
	for name, q := range bad {
		_, err := pool.Exec(ctx, q)
		wantCode(t, name, err, "23514")
	}
	_, err := pool.Exec(ctx, `insert into budgets (members) values ('{1,2}')`)
	wantCode(t, "duplicate member set", err, "23505")
	if _, err := pool.Exec(ctx, `insert into budget_amounts (budget_id, from_on, amount_cents) values (1, '2026-01-01', 0)`); err != nil {
		t.Errorf("zero spending amount rejected: %v", err)
	}
}

// wantCode fails the test unless err is a PostgreSQL error with the given
// SQLSTATE code.
func wantCode(t *testing.T, name string, err error, code string) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != code {
		t.Errorf("%s: err = %v, want PostgreSQL code %s", name, err, code)
	}
}

func TestPayoffDaysRange(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	setup := []string{
		`insert into people (id, sub, display_name) values (1, 's1', 'Jordan')`,
		`insert into accounts (id, owner_id, bank_name, name, kind, manual) values (1, 1, 'Bank', 'Card', 'card', true)`,
		`insert into account_details (account_id, due_day, rate_bp) values (1, 15, 2499)`,
	}
	for _, q := range setup {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("setup %q: %v", q, err)
		}
	}
	promo := func(days string) string {
		return `insert into promotions (account_id, name, purchase_on, end_on, payment_cents, post_promo_rate_bp, payoff_days)
			values (1, 'Sofa', '2026-01-01', '2027-01-01', 5000, 2699, ` + days + `)`
	}
	detail := func(days string) string {
		return `update account_details set payoff_days = ` + days + ` where account_id = 1`
	}
	for _, days := range []string{"0", "1096", "-1"} {
		_, err := pool.Exec(ctx, promo(days))
		wantCode(t, "promotion payoff_days "+days, err, "23514")
		_, err = pool.Exec(ctx, detail(days))
		wantCode(t, "details payoff_days "+days, err, "23514")
	}
	for _, days := range []string{"1", "1095", "null"} {
		if _, err := pool.Exec(ctx, promo(days)); err != nil {
			t.Errorf("promotion payoff_days %s rejected: %v", days, err)
		}
		if _, err := pool.Exec(ctx, detail(days)); err != nil {
			t.Errorf("details payoff_days %s rejected: %v", days, err)
		}
	}
	for _, col := range []string{"purchase_cents"} {
		_, err := pool.Exec(ctx, `update promotions set `+col+` = 0`)
		wantCode(t, "promotions "+col, err, "23514")
		_, err = pool.Exec(ctx, `update account_details set `+col+` = 0 where account_id = 1`)
		wantCode(t, "details "+col, err, "23514")
	}
	for _, col := range []string{"original_cents"} {
		_, err := pool.Exec(ctx, `update account_details set `+col+` = 0 where account_id = 1`)
		wantCode(t, "details "+col, err, "23514")
	}
	_, err := pool.Exec(ctx, `insert into loan_escrow (account_id, from_on, amount_cents) values (1, '2026-01-01', 0)`)
	wantCode(t, "zero escrow", err, "23514")
	if _, err := pool.Exec(ctx, `insert into loan_escrow (account_id, from_on, amount_cents) values (1, '2026-01-01', 10000)`); err != nil {
		t.Fatalf("valid escrow rejected: %v", err)
	}
	_, err = pool.Exec(ctx, `insert into loan_escrow (account_id, from_on, amount_cents) values (1, '2026-01-01', 20000)`)
	wantCode(t, "duplicate escrow date", err, "23505")
	if _, err := pool.Exec(ctx, `insert into promotion_dismissals (person_id, account_id) values (1, 1)`); err != nil {
		t.Fatalf("valid dismissal rejected: %v", err)
	}
	_, err = pool.Exec(ctx, `insert into promotion_dismissals (person_id, account_id) values (1, 1)`)
	wantCode(t, "duplicate card dismissal", err, "23505")
	var promoID int64
	if err := pool.QueryRow(ctx, `select id from promotions where account_id = 1 limit 1`).Scan(&promoID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into promotion_dismissals (person_id, account_id, promotion_id) values (1, 1, $1)`, promoID); err != nil {
		t.Fatalf("valid promotion dismissal rejected: %v", err)
	}
	_, err = pool.Exec(ctx, `insert into promotion_dismissals (person_id, account_id, promotion_id) values (1, 1, $1)`, promoID)
	wantCode(t, "duplicate promotion dismissal", err, "23505")
}

func TestDueHandledKeepsAPayoffApart(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	setup := []string{
		`insert into people (id, sub, display_name) values (1, 's1', 'Jordan')`,
		`insert into accounts (id, owner_id, bank_name, name, kind, manual) values (1, 1, 'Bank', 'Card', 'card', true)`,
		`insert into account_details (account_id, due_day, rate_bp) values (1, 15, 2499)`,
		`insert into promotions (id, account_id, name, purchase_on, end_on, payment_cents, post_promo_rate_bp, payoff_days)
			values (7, 1, 'Sofa', '2026-01-01', '2027-01-01', 5000, 2699, 30)`,
	}
	for _, q := range setup {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("setup %q: %v", q, err)
		}
	}
	ins := `insert into due_handled (account_id, due_on, by_person, payoff, promotion_id) values (1, '2026-12-02', 1, $1, $2)`
	for _, tt := range []struct {
		payoff bool
		promo  *int64
	}{{false, nil}, {true, nil}, {true, new(int64(7))}} {
		if _, err := pool.Exec(ctx, ins, tt.payoff, tt.promo); err != nil {
			t.Fatalf("handled payoff %v promotion %v rejected: %v", tt.payoff, tt.promo, err)
		}
		_, err := pool.Exec(ctx, ins, tt.payoff, tt.promo)
		wantCode(t, "duplicate handled mark", err, "23505")
	}
	_, err := pool.Exec(ctx, `insert into due_handled (account_id, due_on, by_person, payoff, promotion_id) values (1, '2026-12-03', 1, false, 7)`)
	wantCode(t, "a promotion on a regular item", err, "23514")
}

func savingsAccount(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	pool := testdb.New(t)
	setup := []string{
		`insert into people (id, sub, display_name) values (1, 's1', 'Jordan')`,
		`insert into accounts (id, owner_id, bank_name, name, kind, manual) values (1, 1, 'Bank', 'Savings', 'savings', true)`,
	}
	for _, q := range setup {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("setup %q: %v", q, err)
		}
	}
	return pool
}

func TestSavingsRateRange(t *testing.T) {
	ctx := context.Background()
	pool := savingsAccount(t)
	ins := `insert into savings_rates (account_id, from_on, rate_bp) values (1, $1, $2)`
	for _, rate := range []int{-1, 10001} {
		_, err := pool.Exec(ctx, ins, "2026-01-01", rate)
		wantCode(t, fmt.Sprintf("rate %d", rate), err, "23514")
	}
	for i, rate := range []int{0, 410, 10000} {
		if _, err := pool.Exec(ctx, ins, fmt.Sprintf("2026-0%d-01", i+1), rate); err != nil {
			t.Errorf("rate %d rejected: %v", rate, err)
		}
	}
}

func TestSavingsRateUniquePerDate(t *testing.T) {
	ctx := context.Background()
	pool := savingsAccount(t)
	ins := `insert into savings_rates (account_id, from_on, rate_bp) values (1, '2026-01-01', $1)`
	if _, err := pool.Exec(ctx, ins, 410); err != nil {
		t.Fatalf("valid rate rejected: %v", err)
	}
	_, err := pool.Exec(ctx, ins, 385)
	wantCode(t, "duplicate rate date", err, "23505")
}

func TestDateSettings(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	if _, err := pool.Exec(ctx, `insert into people (id, sub, display_name) values (1, 's1', 'Jordan')`); err != nil {
		t.Fatal(err)
	}
	var format, clock string
	if err := pool.QueryRow(ctx, `select date_format, clock from people where id = 1`).Scan(&format, &clock); err != nil {
		t.Fatal(err)
	}
	if format != "mdy-short" || clock != "12h" {
		t.Errorf("defaults = %q, %q, want mdy-short, 12h", format, clock)
	}
	for _, f := range []string{"mdy-short", "dmy-short", "mdy-slash", "dmy-slash", "iso"} {
		if _, err := pool.Exec(ctx, `update people set date_format = $1 where id = 1`, f); err != nil {
			t.Errorf("date format %q rejected: %v", f, err)
		}
	}
	for _, c := range []string{"12h", "24h"} {
		if _, err := pool.Exec(ctx, `update people set clock = $1 where id = 1`, c); err != nil {
			t.Errorf("clock %q rejected: %v", c, err)
		}
	}
	_, err := pool.Exec(ctx, `update people set date_format = 'ymd' where id = 1`)
	wantCode(t, "date format ymd", err, "23514")
	_, err = pool.Exec(ctx, `update people set clock = '13h' where id = 1`)
	wantCode(t, "clock 13h", err, "23514")
}

// TestPayMatchChecks: a pay match is of money in and never repeats, and one
// pay date takes one deposit.
func TestPayMatchChecks(t *testing.T) {
	ctx := context.Background()
	pool := savingsAccount(t)
	for _, sql := range []string{
		`insert into pay_sources (id, account_id, name, amount_cents, schedule, start_on) values (1, 1, 'Salary', 100, 'weekly', '2026-01-02')`,
		`insert into transactions (id, account_id, posted_on, amount_cents, description, source)
			select n, 1, '2026-01-02', 100, 'x', 'manual' from generate_series(901, 903) n`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	ins := `insert into expected_matches (transaction_id, account_id, description, expected_on, expected_cents, repeat, automatic, pay, pay_source_id)
		values ($1, 1, 'Salary', '2026-01-02', $2, $3, true, $4, 1)`
	_, err := pool.Exec(ctx, ins, 901, -100, "none", true)
	wantCode(t, "money out", err, "23514")
	_, err = pool.Exec(ctx, ins, 901, 100, "monthly", true)
	wantCode(t, "a repeating pay match", err, "23514")
	_, err = pool.Exec(ctx, ins, 901, 100, "none", false)
	wantCode(t, "a pay source without pay", err, "23514")
	if _, err := pool.Exec(ctx, ins, 901, 100, "none", true); err != nil {
		t.Fatalf("valid pay match rejected: %v", err)
	}
	_, err = pool.Exec(ctx, ins, 902, 100, "none", true)
	wantCode(t, "a second deposit for one date", err, "23505")
}

// depositAccounts returns a database with Jordan's savings account 1, checking account 2
// and promotion account 3, which has details and the promotion 1.
func depositAccounts(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := savingsAccount(t)
	for _, sql := range []string{
		`insert into accounts (id, owner_id, bank_name, name, kind, manual) values
			(2, 1, 'Bank', 'Everyday', 'checking', true), (3, 1, 'Bank', 'Sofa', 'promotion', true)`,
		`insert into account_details (account_id, due_day, rate_bp) values (3, 15, 0)`,
		`insert into promotions (id, account_id, name, purchase_on, end_on, payment_cents, post_promo_rate_bp)
			values (1, 3, 'Laptop', '2026-01-01', '2027-01-01', 0, 2699)`,
	} {
		if _, err := pool.Exec(context.Background(), sql); err != nil {
			t.Fatalf("setup %q: %v", sql, err)
		}
	}
	return pool
}

func TestSavingsDepositConstraints(t *testing.T) {
	ctx := context.Background()
	pool := depositAccounts(t)
	ins := `insert into savings_deposits (account_id, amount_cents, from_account_id, person_id, set_on) values (1, $1, $2, 1, '2026-12-16')`
	for _, amount := range []int64{-1, 0, 100_000_000_000} {
		_, err := pool.Exec(ctx, ins, amount, 2)
		wantCode(t, fmt.Sprintf("amount %d", amount), err, "23514")
	}
	_, err := pool.Exec(ctx, ins, 20000, 1)
	wantCode(t, "a deposit from the account itself", err, "23514")
	_, err = pool.Exec(ctx, ins, 20000, nil)
	wantCode(t, "a deposit from no account", err, "23502")
	if _, err := pool.Exec(ctx, ins, 99_999_999_999, 2); err != nil {
		t.Fatalf("valid deposit rejected: %v", err)
	}
	_, err = pool.Exec(ctx, ins, 20000, 2)
	wantCode(t, "a second deposit into the account", err, "23505")

	tick := `insert into savings_deposit_ticks (account_id, on_day, person_id) values ($1, '2026-12-15', 1)`
	_, err = pool.Exec(ctx, tick, 2)
	wantCode(t, "a tick without a deposit", err, "23503")
	if _, err := pool.Exec(ctx, tick, 1); err != nil {
		t.Fatalf("valid tick rejected: %v", err)
	}
	_, err = pool.Exec(ctx, tick, 1)
	wantCode(t, "a second tick on a day", err, "23505")
	if _, err := pool.Exec(ctx, `delete from savings_deposits where account_id = 1`); err != nil {
		t.Fatal(err)
	}
	var ticks int
	if err := pool.QueryRow(ctx, `select count(*) from savings_deposit_ticks`).Scan(&ticks); err != nil || ticks != 0 {
		t.Fatalf("ticks left without their deposit = %d, %v", ticks, err)
	}
}

func TestDepositDismissalConstraints(t *testing.T) {
	ctx := context.Background()
	pool := depositAccounts(t)
	ins := `insert into deposit_dismissals (person_id, account_id, kind, amount_cents, payoff_keys) values (1, 1, $1, $2, $3)`
	keys := map[string][]string{"raise": {"a3"}, "correct": {}}
	_, err := pool.Exec(ctx, ins, "lower", 100, keys["raise"])
	wantCode(t, "kind lower", err, "23514")
	_, err = pool.Exec(ctx, ins, "raise", 0, keys["raise"])
	wantCode(t, "amount 0", err, "23514")
	_, err = pool.Exec(ctx, ins, "raise", 100, keys["correct"])
	wantCode(t, "a raise for no payoff", err, "23514")
	_, err = pool.Exec(ctx, ins, "correct", 100, keys["raise"])
	wantCode(t, "a correction for a payoff", err, "23514")
	for _, kind := range []string{"raise", "correct"} {
		if _, err := pool.Exec(ctx, ins, kind, 100, keys[kind]); err != nil {
			t.Errorf("kind %s rejected: %v", kind, err)
		}
	}
	_, err = pool.Exec(ctx, ins, "raise", 200, keys["raise"])
	wantCode(t, "a second dismissal of one kind", err, "23505")
}

func TestShortfallDismissalConstraints(t *testing.T) {
	ctx := context.Background()
	pool := depositAccounts(t)
	ins := `insert into shortfall_dismissals (person_id, payoff_keys, payoff_short_cents) values (1, $1, $2)`
	for _, c := range []struct {
		name  string
		keys  []*string
		short []*int64
	}{
		{"no payoff", []*string{}, []*int64{}},
		{"a payoff without an amount", []*string{ptr("a3"), ptr("p1")}, []*int64{ptr[int64](100)}},
		{"an amount without a payoff", []*string{ptr("a3")}, []*int64{ptr[int64](100), ptr[int64](200)}},
		{"an amount of 0", []*string{ptr("a3"), ptr("p1")}, []*int64{ptr[int64](100), ptr[int64](0)}},
		{"a null amount", []*string{ptr("a3")}, []*int64{nil}},
		{"a null payoff", []*string{nil}, []*int64{ptr[int64](100)}},
	} {
		_, err := pool.Exec(ctx, ins, c.keys, c.short)
		wantCode(t, c.name, err, "23514")
	}
	if _, err := pool.Exec(ctx, ins, []string{"a3", "p1"}, []int64{100, 200}); err != nil {
		t.Fatalf("valid dismissal rejected: %v", err)
	}
}

func TestPayoffAccountConstraints(t *testing.T) {
	ctx := context.Background()
	pool := depositAccounts(t)
	for _, table := range []string{"account_details", "promotions"} {
		set := `update ` + table + ` set payoff_account_id = $1 where account_id = 3`
		_, err := pool.Exec(ctx, set, 99)
		wantCode(t, table+": an account that does not exist", err, "23503")
		if _, err := pool.Exec(ctx, set, 1); err != nil {
			t.Fatalf("%s: valid payoff account rejected: %v", table, err)
		}
		_, err = pool.Exec(ctx, `delete from accounts where id = 1`)
		if err == nil {
			t.Fatalf("%s: a payoff account was deleted", table)
		}
		if _, err := pool.Exec(ctx, set, nil); err != nil {
			t.Fatalf("%s: no payoff account rejected: %v", table, err)
		}
	}
}
