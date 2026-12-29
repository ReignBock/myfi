package accounts_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

// dueSeen returns the due date of a bill as a person sees it, with false when they do
// not see it.
func (f *linkFixture) dueSeen(who money.PersonID, id int64, on string) (accounts.BillDue, bool) {
	f.t.Helper()
	_, dues, err := f.svc.GetBill(f.ctx, who, id)
	if isNotFound(err) {
		return accounts.BillDue{}, false
	}
	f.check(err)
	i := slices.IndexFunc(dues, func(d accounts.BillDue) bool { return d.ScheduledOn.Equal(day(on)) })
	if i < 0 {
		return accounts.BillDue{}, false
	}
	return dues[i], true
}

// TestRemovedEntryKeepsItsCurrency: what a group shared was in US dollars, and is so
// after a member takes the entry out of a bill paid from euros since.
func TestRemovedEntryKeepsItsCurrency(t *testing.T) {
	for name, c := range map[string]struct {
		pay  func(f *linkFixture, bill, entry int64)
		want string
	}{
		"a typed amount": {func(*linkFixture, int64, int64) {}, "USD"},
		"Paid another way": {func(f *linkFixture, bill, _ int64) {
			f.must(f.changeDue(f.jordan, bill, "2026-10-10", accounts.DueInput{ClearActual: ptr(true)}))
			f.must(f.changeDue(f.jordan, bill, "2026-10-10", accounts.DueInput{Closed: ptr(true)}))
		}, "USD"},
		"a linked payment": {func(f *linkFixture, bill, _ int64) {
			f.linkDue(f.jordan, f.tx(f.everyday, "2026-10-10", -6500, "PHONE CO"), bill, "2026-10-10")
		}, "USD"},
		"nothing paid": {func(f *linkFixture, bill, _ int64) {
			f.must(f.changeDue(f.jordan, bill, "2026-10-10", accounts.DueInput{ClearActual: ptr(true)}))
		}, "EUR"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			bill, entry := f.endedPhone()
			c.pay(f, bill, entry)
			f.must(f.update(f.jordan, bill, f.paidFrom(phone("2026-10-10"), f.inEuros())))
			f.check(f.svc.RemoveEntry(f.ctx, f.casey, f.group, entry))
			d, _ := f.dueSeen(f.jordan, bill, "2026-10-10")
			if d.Currency != c.want || d.Entry != nil {
				t.Fatalf("due date in %s with entry %v, want %s", d.Currency, d.Entry, c.want)
			}
			if c.want == "EUR" {
				return
			}
			h := f.billHistory(f.jordan, bill)
			if got := rec(t, h[0].After, "currency"); got != "USD" {
				t.Errorf("the removal is in %v", got)
			}
			// Not paid after all: it is due in the bill's currency.
			for _, id := range f.linkedTo(bill) {
				f.check(f.svc.Unlink(f.ctx, f.jordan, id))
			}
			f.must(f.changeDue(f.jordan, bill, "2026-10-10", accounts.DueInput{ClearActual: ptr(true)}))
			if d, _ := f.dueSeen(f.jordan, bill, "2026-10-10"); d.Currency != "EUR" {
				t.Errorf("with nothing paid it is in %s", d.Currency)
			}
		})
	}
}

// linkedTo returns the transactions that pay a bill.
func (f *linkFixture) linkedTo(bill int64) []int64 {
	f.t.Helper()
	var ids []int64
	f.check(f.db.QueryRow(f.ctx, `select coalesce(array_agg(l.transaction_id), '{}') from bill_links l join bill_dues d on d.id = l.bill_due_id
		where d.bill_id = $1`, bill).Scan(&ids))
	return ids
}

// TestPaidDueKeepsItsCurrency: a bill saved with an account in another currency, or
// with none, leaves what is paid as it was. What is not paid follows.
func TestPaidDueKeepsItsCurrency(t *testing.T) {
	for name, change := range map[string]func(f *linkFixture, bill int64){
		"another account": func(f *linkFixture, bill int64) {
			f.must(f.update(f.jordan, bill, f.paidFrom(phone("2026-10-10"), f.everyday)))
		},
		"no account": func(f *linkFixture, bill int64) { f.must(f.update(f.jordan, bill, phone("2026-10-10"))) },
		"no account after a removed one": func(f *linkFixture, bill int64) {
			v, _ := f.readBill(f.jordan, bill)
			f.check(f.svc.RemoveAccount(f.ctx, f.jordan, *v.PaidFrom))
			f.must(f.update(f.jordan, bill, phone("2026-10-10")))
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			bill := f.addBill(f.jordan, f.paidFrom(phone("2026-10-10"), f.inEuros())).ID
			f.must(f.changeDue(f.jordan, bill, "2026-10-10", accounts.DueInput{Actual: cents(6400)}))
			change(f, bill)
			paid, _ := f.dueSeen(f.jordan, bill, "2026-10-10")
			next, _ := f.dueSeen(f.jordan, bill, "2026-11-10")
			if paid.Currency != "EUR" || next.Currency != "USD" {
				t.Fatalf("paid in %s, next in %s, want EUR and USD", paid.Currency, next.Currency)
			}
			// A split has US dollars only, so it passes over what was paid in euros.
			v := f.split(f.jordan, bill, f.halves("2026-10-10"))
			if on := v.Split.FromOn.Format(time.DateOnly); on != "2026-11-10" {
				t.Errorf("the split starts on %s", on)
			}
			if f.entryAt(bill, "2026-10-10") != nil {
				t.Error("the group shares euros")
			}
		})
	}
}

// TestUnsharedAccountKeepsTheCurrency: a bill whose owner may not use its account any
// more stays in that currency, with what is paid.
func TestUnsharedAccountKeepsTheCurrency(t *testing.T) {
	f := newLinkFixture(t)
	euros := f.inEuros()
	f.share(euros, f.casey, accounts.RightsEdit)
	bill := f.addBill(f.casey, f.paidFrom(phone("2026-10-10"), euros)).ID
	f.must(f.changeDue(f.casey, bill, "2026-10-10", accounts.DueInput{Actual: cents(6400)}))
	f.check(f.svc.Share(f.ctx, f.jordan, euros, f.casey, ""))
	v, _ := f.readBill(f.casey, bill)
	paid, _ := f.dueSeen(f.casey, bill, "2026-10-10")
	if v.Currency != "EUR" || paid.Currency != "EUR" {
		t.Fatalf("bill in %s, paid in %s", v.Currency, paid.Currency)
	}
}

// TestRemovedEntryStaysPrivate: a due date whose entry a member removed is the
// owner's alone. The split of another group that runs does not take it, nor does one
// of the same group.
func TestRemovedEntryStaysPrivate(t *testing.T) {
	for _, same := range []bool{true, false} {
		for _, paid := range []bool{true, false} {
			f := newLinkFixture(t)
			bill, entry := f.endedPhone()
			other := f.cabin("2026-10-01", f.jordan, f.riley)
			member := f.riley
			if same {
				other, member = f.halves("2026-10-01"), f.casey
				// While its split runs, an entry has no form of its own.
				other.FromOn = day("2026-11-01")
			}
			if !paid {
				f.must(f.changeDue(f.jordan, bill, "2026-10-10", accounts.DueInput{ClearActual: ptr(true)}))
			}
			f.split(f.jordan, bill, other)
			// The start is before October 10 whatever the split could cover then.
			f.exec(`update bill_splits set from_on = '2026-10-01' where ended_on is null and $1::boolean`, !same)
			f.check(f.svc.RemoveEntry(f.ctx, f.casey, f.group, entry))
			f.exec(`update bill_splits set from_on = '2026-10-01' where ended_on is null`)
			f.generate()
			f.must(f.changeDue(f.jordan, bill, "2026-10-10", accounts.DueInput{Comment: ptr("ours")}))
			if n := f.count(`split_entries e join bill_dues d on d.id = e.bill_due_id where d.scheduled_on = '2026-10-10' and e.deleted_at is null`); n != 0 {
				t.Errorf("same group %v, paid %v: %d entries", same, paid, n)
			}
			if _, ok := f.dueSeen(member, bill, "2026-10-10"); ok {
				t.Errorf("same group %v, paid %v: a member of the running split sees it", same, paid)
			}
			d, ok := f.dueSeen(f.jordan, bill, "2026-10-10")
			if !ok || d.Entry != nil || d.Can.Percentages {
				t.Errorf("same group %v, paid %v: the owner reads %+v", same, paid, d)
			}
			if _, err := f.changeDue(member, bill, "2026-10-10", accounts.DueInput{Comment: ptr("mine")}); !isNotFound(err) {
				t.Errorf("same group %v, paid %v: a member changes it: %v", same, paid, err)
			}
			for _, e := range f.billHistory(member, bill) {
				if strings.Contains(string(e.After)+string(e.Before), "ours") {
					t.Errorf("a member reads %s of it", e.Action)
				}
			}
		}
	}
}

// TestNewSplitTakesARemovedEntry: a split that the owner starts later takes the due
// date again, and one that a member starts with another group does not.
func TestNewSplitTakesARemovedEntry(t *testing.T) {
	f := newLinkFixture(t)
	bill, entry := f.endedPhone()
	f.check(f.svc.RemoveEntry(f.ctx, f.casey, f.group, entry))
	v := f.split(f.jordan, bill, f.halves("2026-10-10"))
	if on := v.Split.FromOn.Format(time.DateOnly); on != "2026-10-10" || f.entryAt(bill, "2026-10-10") == nil {
		t.Fatalf("the split starts on %s, entry %v", on, f.entryAt(bill, "2026-10-10"))
	}

	f = newLinkFixture(t)
	bill, entry = f.endedPhone()
	f.check(f.svc.RemoveEntry(f.ctx, f.casey, f.group, entry))
	f.split(f.jordan, bill, f.halves("2026-11-10"))
	cabin := f.cabin("2026-11-10", f.jordan, f.casey)
	f.exec(`update bill_splits set from_on = '2026-10-10' where ended_on is null`)
	cabin.FromOn = day("2026-10-10")
	v = f.split(f.casey, bill, cabin)
	if on := v.Split.FromOn.Format(time.DateOnly); on != "2026-11-10" || f.entryAt(bill, "2026-10-10") != nil {
		t.Fatalf("a member's split starts on %s, entry %v", on, f.entryAt(bill, "2026-10-10"))
	}
}

// TestUnsharedDueSurvivesANewDay: it stays marked when the bill's day changes.
func TestUnsharedDueSurvivesANewDay(t *testing.T) {
	f := newLinkFixture(t)
	bill, entry := f.endedPhone()
	f.must(f.changeDue(f.jordan, bill, "2026-10-10", accounts.DueInput{On: ptr(day("2026-11-25")), ClearActual: ptr(true)}))
	f.check(f.svc.RemoveEntry(f.ctx, f.casey, f.group, entry))
	f.must(f.changeDue(f.jordan, bill, "2026-10-10", accounts.DueInput{On: ptr(day("2026-10-10"))}))
	f.must(f.update(f.jordan, bill, phone("2026-10-12")))
	if n := f.count(`bill_dues where unshared and deleted_at is null`); n != 1 {
		t.Errorf("%d marked due dates", n)
	}
}

// TestHistoryNamesNoHiddenBill: an older row of a group entry, and a panel's row of
// the account a split was paid from, name the bill only for who can open it now.
func TestHistoryNamesNoHiddenBill(t *testing.T) {
	f := newLinkFixture(t)
	in := f.shared(phone("2026-10-10"))
	in.Split.Payer = f.casey
	bill := f.addBill(f.jordan, in).ID
	acct := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking")
	f.check(f.svc.SetSplitPaidFrom(f.ctx, f.casey, bill, &acct))
	f.must(f.changeDue(f.jordan, bill, "2026-10-10", accounts.DueInput{Actual: cents(6500)}))
	entry := f.entryAt(bill, "2026-10-10").ID
	f.exec(`insert into history (group_id, actor_id, kind, entry_id, before, after) values ($1, $2, 'bill.updated', $3::bigint,
		jsonb_build_object('id', $3::bigint, 'payee', 'Old phone', 'recurringBillId', $4::bigint),
		jsonb_build_object('id', $3::bigint, 'payee', 'Phone', 'recurringBillId', $4::bigint))`, f.group, int64(f.jordan), entry, bill)
	read := func(who money.PersonID) string {
		t.Helper()
		group, err := f.svc.GroupHistory(f.ctx, who, f.group, 0, 100)
		f.check(err)
		var all []json.RawMessage
		for _, e := range group.Entries {
			if e.EntryID != nil {
				all = append(all, e.Before, e.After)
			}
		}
		for _, e := range f.feed(who).Entries {
			if e.EntryID != nil || e.Action == accounts.ActionBillPaidFrom {
				all = append(all, e.Before, e.After)
			}
		}
		if who == f.casey {
			for _, e := range f.budgetHistory(f.casey, f.casey) {
				all = append(all, e.Before, e.After)
			}
		}
		text := string(slices.Concat(all...))
		if strings.Contains(text, "recurringBillId") {
			t.Errorf("person %d reads the older name of the bill: %s", who, text)
		}
		return text
	}
	if text := read(f.casey); !strings.Contains(text, `"billId"`) {
		t.Errorf("while it is split, Casey reads no bill: %s", text)
	}
	f.must(f.svc.EndBillSplit(f.ctx, f.jordan, bill))
	secret := phone("2026-10-10")
	secret.Name = "Surprise trip"
	f.must(f.update(f.jordan, bill, secret))
	if text := read(f.casey); strings.Contains(text, `"billId"`) || strings.Contains(text, "Surprise") {
		t.Errorf("after the split, Casey reads the bill: %s", text)
	}
	if text := read(f.jordan); !strings.Contains(text, `"billId"`) {
		t.Errorf("after the split, Jordan reads no bill: %s", text)
	}
}
