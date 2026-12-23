package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// TestRelativeTimes: days_ago times resolve against the time the fake serves
// the data, at noon UTC; absolute times stay as given.
func TestRelativeTimes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seed.json")
	seed := `{"accounts": [{"id": "a1", "conn_id": "c1", "name": "Checking", "currency": "USD",
		"balance": "10.00", "balance_days_ago": 1,
		"transactions": [
			{"id": "t1", "posted_days_ago": 3, "amount": "-1.00", "description": "Coffee"},
			{"id": "t2", "posted": 1700000000, "amount": "-2.00", "description": "Fixed"},
			{"id": "t3", "amount": "-3.00", "description": "Pending", "pending": true}
		]}]}`
	if err := os.WriteFile(path, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := readSeed(path, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	for _, now := range []time.Time{
		time.Date(2027, 3, 2, 0, 30, 0, 0, time.UTC),
		time.Date(2027, 3, 2, 23, 30, 0, 0, time.UTC),
	} {
		as, err := f.accountsAt(now)
		if err != nil {
			t.Fatal(err)
		}
		a := as[0]
		if want := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC); !a.BalanceDate.Equal(want) {
			t.Errorf("at %v: balance date = %v, want %v", now, a.BalanceDate, want)
		}
		if want := time.Date(2027, 2, 27, 12, 0, 0, 0, time.UTC); !a.Transactions[0].Posted.Equal(want) {
			t.Errorf("at %v: posted = %v, want %v", now, a.Transactions[0].Posted, want)
		}
		if got := a.Transactions[1].Posted.Unix(); got != 1700000000 {
			t.Errorf("fixed posted = %d, want 1700000000", got)
		}
		if p := a.Transactions[2]; !p.Pending || p.Posted.Unix() != 0 {
			t.Errorf("pending = %+v, want pending with posted 0", p)
		}
	}
	// Serving twice a day apart moves every relative date.
	a1, _ := f.accountsAt(time.Date(2027, 3, 2, 9, 0, 0, 0, time.UTC))
	a2, _ := f.accountsAt(time.Date(2027, 3, 3, 9, 0, 0, 0, time.UTC))
	if d := a2[0].Transactions[0].Posted.Sub(a1[0].Transactions[0].Posted); d != 24*time.Hour {
		t.Errorf("a day later the posted time moved %v, want 24h", d)
	}
}

// TestDaysOfMonthReachToday: a repeating transaction posts on each of its
// days up to today with an ID of its own, and -since holds the others still.
func TestDaysOfMonthReachToday(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seed.json")
	seed := `{"accounts": [{"id": "a1", "conn_id": "c1", "name": "Checking", "currency": "USD", "balance": "10.00", "balance_days_ago": 0,
		"transactions": [
			{"id": "pay", "days_of_month": [5, 20], "amount": "100.00", "description": "Pay"},
			{"id": "t1", "posted_days_ago": 3, "amount": "-1.00", "description": "Coffee"}
		]}]}`
	if err := os.WriteFile(path, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := readSeed(path, time.Date(2027, 3, 2, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	for now, want := range map[time.Time][]string{
		time.Date(2027, 3, 2, 9, 0, 0, 0, time.UTC): {"pay-2026-12-05", "pay-2026-12-20", "pay-2027-01-05", "pay-2027-01-20",
			"pay-2027-02-05", "pay-2027-02-20", "t1"},
		time.Date(2027, 3, 20, 9, 0, 0, 0, time.UTC): {"pay-2026-12-20", "pay-2027-01-05", "pay-2027-01-20", "pay-2027-02-05",
			"pay-2027-02-20", "pay-2027-03-05", "pay-2027-03-20", "t1"},
	} {
		as, err := f.accountsAt(now)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, tx := range as[0].Transactions {
			got = append(got, tx.ID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("at %v: %v, want %v", now, got, want)
		}
		last := as[0].Transactions[len(got)-1].Posted
		if !last.Equal(time.Date(2027, 2, 27, 12, 0, 0, 0, time.UTC)) {
			t.Errorf("at %v: the one-off posted %v", now, last)
		}
	}
}

// TestDemoSeedReads: the demo's bank data is valid and has pay up to today.
func TestDemoSeedReads(t *testing.T) {
	if _, err := readSeed(filepath.Join("..", "..", "web", "demo", "bank.json"), time.Now()); err != nil {
		t.Fatal(err)
	}
}

// TestShippedSeedIsRelative: the e2e seed has no fixed time, so it never
// ages out of the sync window.
func TestShippedSeedIsRelative(t *testing.T) {
	f, err := readSeed(filepath.Join("..", "..", "web", "e2e", "simplefin-seed.json"), time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range f.Accounts {
		if a.BalanceDate != 0 || a.BalanceDaysAgo == nil {
			t.Errorf("account %s: balance date is not relative", a.ID)
		}
		for _, tx := range a.Transactions {
			if tx.Posted != 0 || (tx.PostedDaysAgo == nil && !tx.Pending) {
				t.Errorf("transaction %s: posted time is not relative", tx.ID)
			}
		}
	}
	if _, err := f.accountsAt(time.Now()); err != nil {
		t.Fatal(err)
	}
}
