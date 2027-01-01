package accounts_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// TestAskAboutTypedPayment: when several bank records linked as payments can be a typed
// one, or the one that can is 4 to 7 days off, myFi asks and pairs nothing by itself. The
// payment counts once after Accept.
func TestAskAboutTypedPayment(t *testing.T) {
	t.Parallel()
	const owed money.Cents = 25000000
	setup := func(t *testing.T) (f *linkFixture, loan int64) {
		f = newLinkFixture(t)
		loan, _ = f.splitHomeLoan()
		f.today("2026-12-14")
		return f, loan
	}
	typed := func(f *linkFixture, loan int64, on string, amount money.Cents) accounts.Transaction {
		f.t.Helper()
		e, err := f.svc.AddEntryBetween(f.ctx, f.jordan, loan, f.everyday, accounts.EntryInput{PostedOn: day(on), Amount: amount, Description: "To the lender"})
		f.check(err)
		return e
	}
	// asked fails unless these records are asked about, with this kind and no pair made.
	asked := func(f *linkFixture, kind string, records ...int64) []accounts.Suggestion {
		f.t.Helper()
		got := f.suggestions(f.jordan)
		var ids []int64
		for _, g := range got {
			if g.TargetKind != kind {
				f.t.Fatalf("a suggestion of kind %s, want %s", g.TargetKind, kind)
			}
			if !g.Linked {
				f.t.Fatal("the suggestion does not say that the record is linked")
			}
			ids = append(ids, g.TransactionID)
		}
		slices.Sort(ids)
		if fmt.Sprint(ids) != fmt.Sprint(records) {
			f.t.Fatalf("asked about %v, want %v", ids, records)
		}
		if n := f.count(`transfer_pairs`); n != 0 {
			f.t.Fatalf("%d transfer pairs before an answer", n)
		}
		return got
	}
	about := func(list []accounts.Suggestion, tx int64) int64 {
		return list[slices.IndexFunc(list, func(s accounts.Suggestion) bool { return s.TransactionID == tx })].ID
	}
	// once fails unless the loan's balance and December count this much paid, and the
	// record tx is with the typed payment e.
	once := func(f *linkFixture, loan, tx, e int64, paid money.Cents) {
		f.t.Helper()
		if got := f.account(f.jordan, loan).Balance; got != paid-owed {
			f.t.Fatalf("balance = %d, want %d", got, paid-owed)
		}
		if n := f.count(`transfer_pairs where out_transaction_id = $1 and in_transaction_id = $2`, tx, e); n != 1 {
			f.t.Fatal("the record is not with the typed payment")
		}
		if n := f.count(`transactions where source = 'expected'`); n != 0 {
			f.t.Fatalf("%d expected transactions, want 0", n)
		}
		if got := f.suggestions(f.jordan); len(got) != 0 {
			f.t.Fatalf("still asked: %+v", got)
		}
	}
	t.Run("two records within 1%", func(t *testing.T) {
		f, loan := setup(t)
		a, b := f.pay(loan, "2026-12-10", 92600), f.pay(loan, "2026-12-10", 92750)
		e := typed(f, loan, "2026-12-09", 92500)
		got := asked(f, accounts.TargetExpected, a, b)
		f.check(f.svc.Accept(f.ctx, f.jordan, about(got, b)))
		// The other record is a payment of its own.
		if got := f.scalar(`select amount_cents from transactions where id = $1`, e.ID); got != 92750 {
			t.Fatalf("the typed side is %d", got)
		}
		once(f, loan, b, e.ID, 92600+92750)
		if d := f.dueOn(f.dueFor(f.jordan, loan), "2026-12-15"); d.Paid != mortgagePayment {
			t.Fatalf("due = %+v", d)
		}
	})
	t.Run("one record 5 days before the typed day", func(t *testing.T) {
		f, loan := setup(t)
		tx := f.pay(loan, "2026-12-06", 92500)
		e := typed(f, loan, "2026-12-11", 92500)
		got := asked(f, accounts.TargetExpected, tx)
		f.check(f.svc.Accept(f.ctx, f.jordan, got[0].ID))
		once(f, loan, tx, e.ID, 92500)
	})
	t.Run("8 days before, or not within 1%", func(t *testing.T) {
		f, loan := setup(t)
		f.pay(loan, "2026-12-03", 92500)
		f.pay(loan, "2026-12-10", 93500)
		typed(f, loan, "2026-12-11", 92500)
		asked(f, accounts.TargetExpected)
	})
	t.Run("typed on the loan alone", func(t *testing.T) {
		f, loan := setup(t)
		tx := f.pay(loan, "2026-12-10", 92500)
		f.entry(loan, "2026-12-06", 92500, "Typed")
		e := f.scalar(`select id from transactions where account_id = $1`, loan)
		got := asked(f, accounts.TargetTransfer, tx)
		f.check(f.svc.Accept(f.ctx, f.jordan, got[0].ID))
		once(f, loan, tx, e, 92500)
	})
	t.Run("typed on the loan alone, two records of its amount", func(t *testing.T) {
		f, loan := setup(t)
		a, b := f.pay(loan, "2026-12-08", 92500), f.pay(loan, "2026-12-10", 92500)
		f.entry(loan, "2026-12-09", 92500, "Typed")
		asked(f, accounts.TargetTransfer, a, b)
	})
	t.Run("the record is linked last", func(t *testing.T) {
		f, loan := setup(t)
		first, second := typed(f, loan, "2026-12-08", 92500), typed(f, loan, "2026-12-09", 92600)
		tx := f.pay(loan, "2026-12-10", 92750)
		got := asked(f, accounts.TargetExpected, tx, tx)
		if got[0].TargetAmount == nil || *got[0].TargetAmount != 92600 {
			t.Fatalf("the best is %+v", got[0])
		}
		f.check(f.svc.Accept(f.ctx, f.jordan, got[0].ID))
		if n := f.count(`transfer_pairs where in_transaction_id = $1`, second.ID); n != 1 {
			t.Fatal("the record is not with the one accepted")
		}
		if n := f.count(`transactions where other_side_id = $1`, first.ID); n != 1 {
			t.Fatal("the other typed payment no longer waits")
		}
	})
	t.Run("another record after an unlink", func(t *testing.T) {
		f, loan := setup(t)
		e := typed(f, loan, "2026-12-09", 92500)
		f.check(f.svc.Unlink(f.ctx, f.jordan, f.pay(loan, "2026-12-09", 92500)))
		tx := f.pay(loan, "2026-12-14", 92500)
		got := slices.DeleteFunc(f.suggestions(f.jordan), func(s accounts.Suggestion) bool { return s.TransactionID != tx })
		if len(got) != 1 || got[0].TargetKind != accounts.TargetTransfer || got[0].TargetID != e.ID {
			t.Fatalf("suggestions = %+v", got)
		}
	})
	t.Run("rejected stays rejected", func(t *testing.T) {
		f, loan := setup(t)
		tx := f.pay(loan, "2026-12-06", 92500)
		e := typed(f, loan, "2026-12-11", 92500)
		f.check(f.svc.Reject(f.ctx, f.jordan, asked(f, accounts.TargetExpected, tx)[0].ID))
		asked(f, accounts.TargetExpected)
		f.must(f.svc.UpdateEntry(f.ctx, f.jordan, e.ID, accounts.EntryInput{PostedOn: day("2026-12-12"), Amount: 92500, Description: "To the lender"}))
		f.suggestRun(f.jordan)
		f.check(f.svc.SuggestLinks(f.ctx, []int64{tx}))
		asked(f, accounts.TargetExpected)
	})
	t.Run("rejected, then the expected side goes", func(t *testing.T) {
		f, loan := setup(t)
		tx := f.pay(loan, "2026-12-06", 92500)
		e := typed(f, loan, "2026-12-11", 92500)
		f.check(f.svc.Reject(f.ctx, f.jordan, asked(f, accounts.TargetExpected, tx)[0].ID))
		side := f.scalar(`select id from transactions where other_side_id = $1`, e.ID)
		f.check(f.svc.MarkExpectedHandled(f.ctx, f.jordan, int64(side)))
		f.suggestRun(f.jordan)
		f.check(f.svc.SuggestLinks(f.ctx, []int64{tx}))
		asked(f, accounts.TargetTransfer)
		// Another record can still be the typed payment.
		other := f.pay(loan, "2026-12-07", 92500)
		f.check(f.svc.SuggestLinks(f.ctx, []int64{tx, other}))
		asked(f, accounts.TargetTransfer, other)
	})
	t.Run("rejected, then linked as a payment", func(t *testing.T) {
		f, loan := setup(t)
		typed(f, loan, "2026-12-08", 92500)
		typed(f, loan, "2026-12-09", 92600)
		tx := f.tx(f.everyday, "2026-12-10", -92750, "HOME LENDER")
		f.check(f.svc.SuggestLinks(f.ctx, []int64{tx}))
		for _, s := range f.suggestions(f.jordan) {
			if s.TargetKind == accounts.TargetExpected {
				f.check(f.svc.Reject(f.ctx, f.jordan, s.ID))
			}
		}
		f.check(f.svc.LinkPayment(f.ctx, f.jordan, tx, loan, nil))
		asked(f, accounts.TargetExpected)
	})
	t.Run("no longer asked", func(t *testing.T) {
		f, loan := setup(t)
		tx := f.pay(loan, "2026-12-06", 92500)
		e := typed(f, loan, "2026-12-11", 92500)
		id := asked(f, accounts.TargetExpected, tx)[0].ID
		f.exec(`update transactions set amount_cents = -80000 where id = $1`, tx)
		asked(f, accounts.TargetExpected)
		if err := f.svc.Accept(f.ctx, f.jordan, id); conflictReason(err) != "This suggestion no longer applies." {
			t.Fatalf("accept = %v", err)
		}
		f.check(f.svc.DeleteEntry(f.ctx, f.jordan, e.ID))
		asked(f, accounts.TargetExpected)
	})
	t.Run("someone who cannot edit the loan", func(t *testing.T) {
		f, loan := setup(t)
		f.pay(loan, "2026-12-06", 92500)
		f.exec(`insert into account_shares (account_id, person_id, rights) values ($1, $2, 'edit')`, f.everyday, int64(f.casey))
		typed(f, loan, "2026-12-11", 92500)
		if got := f.suggestions(f.casey); len(got) != 0 {
			t.Fatalf("Casey is asked: %+v", got)
		}
	})
	t.Run("after a sync", func(t *testing.T) {
		f, loan := setup(t)
		tx := f.pay(loan, "2026-12-06", 92500)
		typed(f, loan, "2026-12-11", 92500)
		f.exec(`delete from suggestions`)
		f.suggestRun(f.jordan)
		asked(f, accounts.TargetExpected, tx)
	})
}
