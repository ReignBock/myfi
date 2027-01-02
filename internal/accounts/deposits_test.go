package accounts_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

func (f *dueFixture) checking(who money.PersonID, name string) int64 {
	f.t.Helper()
	return f.manualOf(who, accounts.KindChecking, name, 100000, "2026-01-01")
}

func (f *dueFixture) deposit(acct int64) *accounts.SavingsDeposit {
	f.t.Helper()
	d, err := f.svc.ReadDeposit(f.ctx, acct)
	f.check(err)
	return d
}

func TestSetSavingsDeposit(t *testing.T) {
	t.Parallel()
	f := newDueFixture(t, "2026-12-16")
	jordan, casey, riley := f.person("Jordan"), f.person("Casey"), f.person("Riley")
	savings := f.savings(jordan, "Rainy day")
	f.check(f.svc.Share(f.ctx, jordan, savings, casey, accounts.RightsEdit))
	f.check(f.svc.Share(f.ctx, jordan, savings, riley, accounts.RightsView))
	jordans, caseys := f.checking(jordan, "Jordan's checking"), f.checking(casey, "Casey's checking")
	if d := f.deposit(savings); d != nil {
		t.Fatalf("deposit before one is set = %+v", d)
	}

	if err := f.svc.SetSavingsDeposit(f.ctx, riley, savings, 20000, f.checking(riley, "Riley's checking")); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("view rights only = %v, want forbidden", err)
	}
	for _, amount := range []money.Cents{-1, 0, money.MaxBillCents + 1} {
		if err := f.svc.SetSavingsDeposit(f.ctx, jordan, savings, amount, jordans); validationField(err) != "amountCents" {
			t.Errorf("amount %d = %v", amount, err)
		}
	}
	hidden, euros := f.checking(jordan, "Hidden"), f.checking(jordan, "Euros")
	f.hide(jordan, hidden, true)
	f.exec(`update accounts set currency = 'EUR' where id = $1`, euros)
	missing := f.svc.SetSavingsDeposit(f.ctx, jordan, savings, 20000, 9999)
	if validationField(missing) != "fromAccountId" {
		t.Fatalf("from a missing account = %v", missing)
	}
	for name, from := range map[string]int64{"an account Jordan cannot see": caseys, "a hidden account": hidden, "one in euros": euros,
		"a savings account": f.savings(jordan, "Other"), "the account itself": savings} {
		if err := f.svc.SetSavingsDeposit(f.ctx, jordan, savings, 20000, from); validationField(err) != "fromAccountId" || err.Error() != missing.Error() {
			t.Errorf("from %s = %v, want the same as a missing one", name, err)
		}
	}
	var conflict *accounts.ConflictError
	if err := f.svc.SetSavingsDeposit(f.ctx, casey, caseys, 20000, caseys); !errors.As(err, &conflict) {
		t.Fatalf("into a checking account = %v, want a conflict", err)
	}

	for range 2 {
		f.check(f.svc.SetSavingsDeposit(f.ctx, jordan, savings, 20000, jordans))
	}
	want := accounts.SavingsDeposit{AccountID: savings, FromAccountID: jordans, Amount: 20000, Person: jordan, SetOn: day("2026-12-16")}
	if d := f.deposit(savings); d == nil || *d != want {
		t.Fatalf("deposit = %+v, want %+v", d, want)
	}
	if n := f.actions(savings, accounts.ActionDepositSet); n != 1 {
		t.Fatalf("history lines for one deposit = %d, want 1", n)
	}

	f.today("2026-12-20")
	f.check(f.svc.SetSavingsDeposit(f.ctx, casey, savings, 20000, caseys))
	want = accounts.SavingsDeposit{AccountID: savings, FromAccountID: caseys, Amount: 20000, Person: casey, SetOn: day("2026-12-20")}
	if d := f.deposit(savings); d == nil || *d != want {
		t.Fatalf("after Casey's change = %+v, want %+v", d, want)
	}
	h, err := f.svc.History(f.ctx, jordan, savings)
	f.check(err)
	e := h[len(h)-1]
	if rec(t, e.Before, "fromAccountId") != float64(jordans) || rec(t, e.After, "fromAccountId") != nil || rec(t, e.After, "fromAccountHidden") != true ||
		rec(t, e.After, "amountCents") != float64(20000) || rec(t, e.After, "currency") != "USD" || rec(t, e.After, "personId") != float64(casey) {
		t.Fatalf("Jordan reads %s to %s", e.Before, e.After)
	}

	if err := f.svc.RemoveSavingsDeposit(f.ctx, riley, savings); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("removing with view rights = %v, want forbidden", err)
	}
	f.check(f.svc.RemoveSavingsDeposit(f.ctx, jordan, savings))
	if d := f.deposit(savings); d != nil {
		t.Fatalf("deposit after it was removed = %+v", d)
	}
	if n := f.actions(savings, accounts.ActionDepositRemoved); n != 1 {
		t.Fatalf("history lines for the removal = %d, want 1", n)
	}
	if err := f.svc.RemoveSavingsDeposit(f.ctx, jordan, savings); !isNotFound(err) {
		t.Fatalf("removing none = %v, want not found", err)
	}
}

func TestDepositEnds(t *testing.T) {
	t.Parallel()
	kind := func(f *dueFixture, who money.PersonID, acct int64, kind string) {
		f.must(f.svc.UpdateAccount(f.ctx, who, acct, accounts.AccountUpdate{Kind: &kind}))
	}
	// Casey sets the deposit in each. The accounts belong to Casey, except the one that
	// jordans names, which Jordan shares with Casey.
	for _, c := range []struct {
		name    string
		jordans string
		change  func(f *dueFixture, owner money.PersonID, casey money.PersonID, savings, from int64)
		stays   bool
		lines   int64 // in the history of the savings account
	}{
		{"savings account removed", "savings", func(f *dueFixture, owner, _ money.PersonID, savings, _ int64) {
			f.check(f.svc.RemoveAccount(f.ctx, owner, savings))
		}, false, 0}, // its history goes with it
		{"savings account changes kind", "savings", func(f *dueFixture, owner, _ money.PersonID, savings, _ int64) {
			kind(f, owner, savings, accounts.KindChecking)
		}, false, 1},
		{"savings account no longer shared", "savings", func(f *dueFixture, owner, casey money.PersonID, savings, _ int64) {
			f.check(f.svc.Share(f.ctx, owner, savings, casey, ""))
		}, false, 1},
		{"savings account shared to view", "savings", func(f *dueFixture, owner, casey money.PersonID, savings, _ int64) {
			f.check(f.svc.Share(f.ctx, owner, savings, casey, accounts.RightsView))
		}, false, 1},
		{"savings account hidden by its owner", "savings", func(f *dueFixture, owner, _ money.PersonID, savings, _ int64) {
			f.hide(owner, savings, true)
		}, false, 1},
		{"savings account no longer shared with another person", "savings", func(f *dueFixture, owner, _ money.PersonID, savings, _ int64) {
			riley := f.person("Riley")
			f.check(f.svc.Share(f.ctx, owner, savings, riley, accounts.RightsEdit))
			f.check(f.svc.Share(f.ctx, owner, savings, riley, ""))
		}, true, 0},
		{"own savings account hidden", "from", func(f *dueFixture, _, casey money.PersonID, savings, _ int64) {
			f.hide(casey, savings, true)
		}, true, 0},
		{"From account removed", "from", func(f *dueFixture, owner, _ money.PersonID, _, from int64) {
			f.check(f.svc.RemoveAccount(f.ctx, owner, from))
		}, false, 1},
		{"From account changes kind", "from", func(f *dueFixture, owner, _ money.PersonID, _, from int64) {
			kind(f, owner, from, accounts.KindSavings)
		}, false, 1},
		{"From account no longer shared", "from", func(f *dueFixture, owner, casey money.PersonID, _, from int64) {
			f.check(f.svc.Share(f.ctx, owner, from, casey, ""))
		}, false, 1},
		{"From account hidden by its owner", "from", func(f *dueFixture, owner, _ money.PersonID, _, from int64) {
			f.hide(owner, from, true)
		}, false, 1},
		{"From account shared to view", "from", func(f *dueFixture, owner, casey money.PersonID, _, from int64) {
			f.check(f.svc.Share(f.ctx, owner, from, casey, accounts.RightsView))
		}, true, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newDueFixture(t, "2026-12-16")
			jordan, casey := f.person("Jordan"), f.person("Casey")
			owners := map[string]money.PersonID{"savings": casey, "from": casey}
			owners[c.jordans] = jordan
			savings, from := f.savings(owners["savings"], "Rainy day"), f.checking(owners["from"], "Everyday")
			f.check(f.svc.Share(f.ctx, jordan, map[string]int64{"savings": savings, "from": from}[c.jordans], casey, accounts.RightsEdit))
			f.check(f.svc.SetSavingsDeposit(f.ctx, casey, savings, 20000, from))
			f.exec(`insert into savings_deposit_ticks (account_id, on_day, person_id) values ($1, '2026-12-15', $2)`, savings, int64(casey))

			c.change(f, jordan, casey, savings, from)

			left := int64(0)
			if c.stays {
				left = 1
			}
			if n := f.scalar(`select count(*) from savings_deposits`); n != left {
				t.Errorf("deposits = %d, want %d", n, left)
			}
			if n := f.scalar(`select count(*) from savings_deposit_ticks`); n != left {
				t.Errorf("ticks = %d, want %d", n, left)
			}
			if n := f.actions(savings, accounts.ActionDepositRemoved); n != c.lines {
				t.Errorf("deposit.removed lines = %d, want %d", n, c.lines)
			}
			if n := f.scalar(`select count(*) from account_history where action = $1`, accounts.ActionDepositRemoved); n != c.lines {
				t.Errorf("deposit.removed lines anywhere = %d, want %d", n, c.lines)
			}
			for _, who := range []money.PersonID{jordan, casey} {
				f.namesOnlySeen(who, savings, from)
			}
		})
	}
}

// namesOnlySeen checks that the whole history a person reads names, as the From account
// of a deposit, no account that the person cannot see.
func (f *dueFixture) namesOnlySeen(who money.PersonID, savings, from int64) {
	f.t.Helper()
	page, err := f.svc.Feed(f.ctx, who, nil, 50, false)
	f.check(err)
	entries := []accounts.HistoryEntry{}
	for _, e := range page.Entries {
		entries = append(entries, e.HistoryEntry)
	}
	if h, err := f.svc.History(f.ctx, who, savings); err == nil {
		entries = append(entries, h...)
	} else if !isNotFound(err) {
		f.t.Fatal(err)
	}
	_, err = f.svc.GetAccount(f.ctx, who, from)
	sees := err == nil
	for _, e := range entries {
		if !strings.HasPrefix(e.Action, "deposit.") {
			continue
		}
		for _, raw := range [][]byte{e.Before, e.After} {
			if raw == nil {
				continue
			}
			if named := rec(f.t, raw, "fromAccountId") != nil; named != sees {
				f.t.Errorf("person %d, who sees the From account: %v, reads %s %s", who, sees, e.Action, raw)
			}
		}
	}
}

func TestDepositDismissalsGoWithTheSavingsAccount(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(f *dueFixture, who money.PersonID, acct int64) error{
		"removed": func(f *dueFixture, who money.PersonID, acct int64) error {
			return f.svc.RemoveAccount(f.ctx, who, acct)
		},
		"another kind": func(f *dueFixture, who money.PersonID, acct int64) error {
			_, err := f.svc.UpdateAccount(f.ctx, who, acct, accounts.AccountUpdate{Kind: ptr(accounts.KindChecking)})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newDueFixture(t, "2026-12-16")
			jordan := f.person("Jordan")
			savings, other := f.savings(jordan, "Rainy day"), f.savings(jordan, "Other")
			for _, acct := range []int64{savings, other} {
				f.exec(`insert into deposit_dismissals (person_id, account_id, kind, amount_cents, payoff_keys) values ($1, $2, 'raise', 100, '{a1}')`, int64(jordan), acct)
			}
			f.check(change(f, jordan, savings))
			if n := f.scalar(`select count(*) from deposit_dismissals where account_id = $1`, savings); n != 0 {
				t.Errorf("dismissals left = %d, want 0", n)
			}
			if n := f.scalar(`select count(*) from deposit_dismissals where account_id = $1`, other); n != 1 {
				t.Errorf("dismissals of the other account = %d, want 1", n)
			}
		})
	}
}

// TestRemovingLocksWhatItChanges: removing an account locks it with the accounts that name it,
// in ID order. So it never holds what another change waits for.
func TestRemovingLocksWhatItChanges(t *testing.T) {
	t.Parallel()
	const lock = `select 1 from accounts where id = $1 for update`
	begin := func(f *depositFixture, sql string, args ...any) pgx.Tx {
		f.t.Helper()
		tx, err := f.db.Begin(f.ctx)
		f.check(err)
		f.t.Cleanup(func() { _ = tx.Rollback(f.ctx) })
		_, err = tx.Exec(f.ctx, sql, args...)
		f.check(err)
		return tx
	}
	remove := func(f *depositFixture, acct int64) chan error {
		done := make(chan error, 1)
		go func() { done <- f.svc.RemoveAccount(f.ctx, f.jordan, acct) }()
		f.waitForLock()
		return done
	}
	t.Run("a deposit set while it waits", func(t *testing.T) {
		t.Parallel()
		f := newDepositFixture(t)
		f.check(f.svc.RemoveSavingsDeposit(f.ctx, f.jordan, f.savings))
		sets := begin(f, lock, f.wallet)
		_, err := sets.Exec(f.ctx, `insert into savings_deposits (account_id, from_account_id, amount_cents, person_id, set_on)
			values ($1, $2, 20000, $3, '2027-01-16')`, f.savings, f.wallet, int64(f.jordan))
		f.check(err)
		removed := remove(f, f.wallet)
		changed := make(chan error, 1)
		go func() {
			changed <- pgx.BeginFunc(f.ctx, f.db, func(tx pgx.Tx) error {
				for _, id := range []int64{f.savings, f.wallet} {
					if _, err := tx.Exec(f.ctx, lock, id); err != nil {
						return err
					}
				}
				return nil
			})
		}()
		f.waitForLocks(2)
		f.check(sets.Commit(f.ctx))
		f.check(<-removed)
		f.check(<-changed)
		if n := f.count(`savings_deposits`); n != 0 {
			t.Errorf("%d savings deposits are left", n)
		}
	})
	t.Run("the payoff account of a promotion account", func(t *testing.T) {
		t.Parallel()
		f := newDepositFixture(t)
		desk := f.manualOf(f.jordan, accounts.KindPromotion, "Desk", -100000, "2027-01-01")
		f.check(f.svc.SetDetails(f.ctx, f.jordan, desk, accounts.Details{DueDay: 20, PaymentCents: cents(5000),
			PromoEndOn: ptr(day("2027-06-30")), PostPromoRateBP: ptr(money.RateBP(2499)), PayoffDays: ptr(10)}))
		jar := f.manualOf(f.jordan, accounts.KindSavings, "Jar", 50000, "2027-01-01")
		f.check(f.svc.SetPayoffAccount(f.ctx, f.jordan, desk, nil, &jar))
		other := begin(f, lock, desk)
		_, err := other.Exec(f.ctx, `update account_details set payoff_days = 20 where account_id = $1`, desk)
		f.check(err)
		removed := remove(f, jar)
		_, err = other.Exec(f.ctx, lock, jar)
		f.check(err)
		f.check(other.Commit(f.ctx))
		f.check(<-removed)
		if n := f.count(`account_details where payoff_account_id is not null`); n != 0 {
			t.Error("the promotion still has its payoff account")
		}
	})
}
