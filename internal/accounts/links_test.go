package accounts_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
)

// linkFixture is a due fixture, today 2026-11-15, with a splits service on
// the same database and clock. Jordan and Casey share the group House with an
// Electric type at 60/40. Riley is in no group. Jordan owns a synced
// checking account, Everyday.
type linkFixture struct {
	*dueFixture
	sp                   *splits.Service
	jordan, casey, riley money.PersonID
	group, electric      int64
	everyday             int64
}

func newLinkFixture(t *testing.T) *linkFixture {
	t.Helper()
	d := newDueFixture(t, "2026-11-15")
	f := &linkFixture{dueFixture: d}
	f.sp = splits.NewService(f.db, time.UTC, f.clk.now).WithAccessGroups([]string{"family"}, []string{"admins"})
	f.svc = f.svc.WithSplits(f.sp)
	f.jordan, f.casey, f.riley = f.person("Jordan"), f.person("Casey"), f.person("Riley")
	g, err := f.sp.CreateGroup(f.ctx, f.jordan, "House")
	f.check(err)
	_, err = f.sp.AddMember(f.ctx, f.jordan, g.ID, f.casey)
	f.check(err)
	f.group = g.ID
	bt, err := f.sp.CreateBillType(f.ctx, f.jordan, g.ID, "Electric",
		[]money.Portion{{Person: f.jordan, BP: 6000}, {Person: f.casey, BP: 4000}})
	f.check(err)
	f.electric = bt.ID
	f.everyday = f.syncedAccount(f.jordan, accounts.KindChecking, "Everyday")
	// A split entry never has the ID of its due date here.
	f.scalar(`select setval('split_entries_id_seq', 1000)`)
	return f
}

// tx stores a synced transaction. amount keeps the bank's sign.
func (f *linkFixture) tx(acct int64, on string, amount money.Cents, desc string) int64 {
	f.t.Helper()
	return f.scalar(`insert into transactions (account_id, simplefin_id, posted_on, amount_cents, description, source, created_at)
		values ($1, 'sf' || nextval('transactions_id_seq'), $2, $3, $4, 'synced', $2::date + interval '12 hours') returning id`, acct, day(on), int64(amount), desc)
}

// Bills and links as tests name them: by the split entry.

// bill adds a bill of payer's that is paid: one due date, split as Electric.
func (f *linkFixture) bill(payer money.PersonID, date string, actual money.Cents) splits.Entry {
	f.t.Helper()
	return f.oneTime(payer, accounts.BillInput{Name: "Utility Co", Expected: actual, FirstOn: day(date), Actual: &actual},
		splits.SplitInput{GroupID: f.group, BillTypeID: f.electric, Payer: payer})
}

// oneTime adds a bill of owner's that does not repeat, split as sp says, and
// returns its entry.
func (f *linkFixture) oneTime(owner money.PersonID, in accounts.BillInput, sp splits.SplitInput) splits.Entry {
	f.t.Helper()
	in.Repeat, in.Split = bills.Never, &sp
	v, err := f.svc.CreateBill(f.ctx, owner, in)
	f.check(err)
	return *f.entryAt(v.ID, in.FirstOn.Format(time.DateOnly))
}

// monthly adds a bill of owner's that repeats, split with a group.
func (f *linkFixture) monthly(owner money.PersonID, name string, expected money.Cents, first string, sp splits.SplitInput) int64 {
	f.t.Helper()
	v, err := f.svc.CreateBill(f.ctx, owner, accounts.BillInput{Name: name, Expected: expected, FirstOn: day(first), Repeat: bills.Monthly, Split: &sp})
	f.check(err)
	return v.ID
}

// linkEntry links a transaction to the due date of a split entry.
func (f *linkFixture) linkEntry(who money.PersonID, tx, entry int64) error {
	f.t.Helper()
	bill, on := f.dueOfEntry(entry)
	return f.svc.LinkToDue(f.ctx, who, tx, bill, on)
}

// dueOfEntry returns the bill and the date that name the due date of an entry.
func (f *linkFixture) dueOfEntry(entry int64) (int64, time.Time) {
	f.t.Helper()
	var bill int64
	var on time.Time
	f.check(f.db.QueryRow(f.ctx, `select d.bill_id, d.scheduled_on from bill_dues d join split_entries e on e.bill_due_id = d.id where e.id = $1`, entry).Scan(&bill, &on))
	return bill, on
}

// changeEntryDue changes the due date of an entry.
func (f *linkFixture) changeEntryDue(who money.PersonID, entry int64, in accounts.DueInput) (splits.Entry, error) {
	f.t.Helper()
	bill, on := f.dueOfEntry(entry)
	d, err := f.svc.UpdateDue(f.ctx, who, bill, on, in)
	if err != nil {
		return splits.Entry{}, err
	}
	return *d.Entry, nil
}

func (f *linkFixture) getBill(id int64) splits.Entry {
	f.t.Helper()
	m, err := f.sp.ListMonths(f.ctx, f.jordan, f.group)
	f.check(err)
	for _, s := range m {
		v, err := f.sp.GetMonth(f.ctx, f.jordan, f.group, s.Month)
		f.check(err)
		for _, b := range v.Bills {
			if b.ID == id {
				return b
			}
		}
	}
	f.t.Fatalf("bill %d not found", id)
	return splits.Entry{}
}

func (f *linkFixture) links(who money.PersonID, billID int64) []splits.BillLink {
	f.t.Helper()
	v, err := f.svc.ReadEntry(f.ctx, who, f.group, billID)
	f.check(err)
	return v.Links
}

func (f *linkFixture) share(acct int64, who money.PersonID, r accounts.Rights) {
	f.t.Helper()
	owner := money.PersonID(f.scalar(`select owner_id from accounts where id = $1`, acct))
	f.check(f.svc.Share(f.ctx, owner, acct, who, r))
}

func (f *linkFixture) actions(acct int64) []string {
	f.t.Helper()
	h, err := f.svc.History(f.ctx, money.PersonID(f.scalar(`select owner_id from accounts where id = $1`, acct)), acct)
	f.check(err)
	var out []string
	for _, e := range h {
		if e.Action == accounts.ActionLink || e.Action == accounts.ActionUnlink {
			out = append(out, e.Action)
		}
	}
	return out
}

func isValidation(err error) bool {
	var v *accounts.ValidationError
	return errors.As(err, &v)
}

func actual(b splits.Entry) money.Cents {
	if b.Actual == nil {
		return -1
	}
	return *b.Actual
}

func TestLinkNeedsEditOnSourceAccount(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.bill(f.casey, "2026-11-10", 10000)
	tx := f.tx(f.everyday, "2026-11-10", -12000, "UTILITY CO")

	if err := f.linkEntry(f.casey, tx, b.ID); !isNotFound(err) {
		t.Fatalf("no rights: %v", err)
	}
	f.share(f.everyday, f.casey, accounts.RightsView)
	if err := f.linkEntry(f.casey, tx, b.ID); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("view rights: %v", err)
	}
	if n := f.scalar(`select count(*) from bill_links`); n != 0 {
		t.Fatalf("%d links after refusals", n)
	}
	f.share(f.everyday, f.casey, accounts.RightsEdit)
	f.check(f.linkEntry(f.casey, tx, b.ID))
	got := f.getBill(b.ID)
	if actual(got) != 12000 || got.Payer != f.jordan {
		t.Fatalf("bill = %+v, want actual 12000 paid by the account's owner", got)
	}
	if a := f.actions(f.everyday); len(a) != 1 || a[0] != accounts.ActionLink {
		t.Fatalf("account history = %v", a)
	}
}

func TestLinkToBillNeedsGroupMembership(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.bill(f.jordan, "2026-11-10", 10000)
	tx := f.tx(f.everyday, "2026-11-10", -12000, "UTILITY CO")
	f.share(f.everyday, f.riley, accounts.RightsEdit)
	if err := f.linkEntry(f.riley, tx, b.ID); !isNotFound(err) {
		t.Fatalf("non-member: %v", err)
	}
	if _, err := f.svc.SplitTransaction(f.ctx, f.riley, tx, accounts.TransactionSplit{GroupID: f.group, BillTypeID: f.electric, Name: ptr("Utility Co")}); !isNotFound(err) {
		t.Fatalf("non-member create: %v", err)
	}
	if err := f.svc.LinkToDue(f.ctx, f.jordan, tx, 999999, day("2026-11-10")); !isNotFound(err) {
		t.Fatalf("missing bill: %v", err)
	}
	if n := f.scalar(`select count(*) from bill_links`); n != 0 {
		t.Fatalf("%d links", n)
	}
	if got := f.getBill(b.ID); actual(got) != 10000 {
		t.Fatalf("bill changed: %+v", got)
	}
}

func TestLinkSetsActualAndSplit(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.bill(f.casey, "2026-11-10", 10000)
	tx := f.tx(f.everyday, "2026-11-11", -12345, "UTILITY CO")
	f.check(f.linkEntry(f.jordan, tx, b.ID))

	v, err := f.sp.GetMonth(f.ctx, f.jordan, f.group, months.Month{Year: 2026, Month: time.November})
	f.check(err)
	if len(v.Bills) != 1 || actual(v.Bills[0]) != 12345 || v.Bills[0].Payer != f.jordan || v.Bills[0].Revision != b.Revision+1 {
		t.Fatalf("bills = %+v", v.Bills)
	}
	// Casey's 40% of 12345 is 4938: Casey pays Jordan.
	want := []money.Transfer{{From: f.casey, To: f.jordan, Amount: 4938}}
	if len(v.Transfers) != 1 || v.Transfers[0] != want[0] {
		t.Fatalf("transfers = %+v, want %+v", v.Transfers, want)
	}
	h, err := f.sp.ListHistory(f.ctx, f.jordan, f.group, 0, 10)
	f.check(err)
	if h.Entries[0].Kind != splits.KindBillUpdated || !strings.Contains(string(h.Entries[0].After), `"actualCents": 12345`) {
		t.Fatalf("latest bill history = %+v", h.Entries[0])
	}
}

func TestTwoLinksSumActual(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.bill(f.jordan, "2026-11-10", 10000)
	later := f.tx(f.everyday, "2026-11-12", -2500, "UTILITY CO PART 2")
	earlier := f.tx(f.everyday, "2026-11-10", -5000, "UTILITY CO PART 1")
	f.check(f.linkEntry(f.jordan, later, b.ID))
	f.check(f.linkEntry(f.jordan, earlier, b.ID))
	if got := f.getBill(b.ID); actual(got) != 7500 {
		t.Fatalf("actual = %d, want 7500", actual(got))
	}
	l := f.links(f.jordan, b.ID)
	if len(l) != 2 || l[0].Description != "UTILITY CO PART 1" || l[1].Description != "UTILITY CO PART 2" ||
		l[0].Amount != -5000 || l[0].AccountName != "Everyday" || l[0].Automatic ||
		l[0].TransactionID == nil || *l[0].TransactionID != earlier || !l[0].PostedOn.Equal(day("2026-11-10")) {
		t.Fatalf("links = %+v", l)
	}
}

func TestLinksFromOneOwnerOnly(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.bill(f.jordan, "2026-11-10", 10000)
	f.check(f.linkEntry(f.jordan, f.tx(f.everyday, "2026-11-10", -5000, "A"), b.ID))
	caseys := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking")
	err := f.linkEntry(f.casey, f.tx(caseys, "2026-11-10", -2500, "B"), b.ID)
	if conflictReason(err) != "All of a bill's transactions must come from one person's accounts." {
		t.Fatalf("second owner: %v", err)
	}
	if got := f.getBill(b.ID); actual(got) != 5000 {
		t.Fatalf("actual = %d", actual(got))
	}
}

func TestLinkNeedsOwnerInGroup(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.bill(f.jordan, "2026-11-10", 10000)
	rileys := f.syncedAccount(f.riley, accounts.KindChecking, "Riley checking")
	f.share(rileys, f.casey, accounts.RightsEdit)
	err := f.linkEntry(f.casey, f.tx(rileys, "2026-11-10", -5000, "A"), b.ID)
	if conflictReason(err) == "" {
		t.Fatalf("owner outside the group: %v", err)
	}
	if n := f.scalar(`select count(*) from bill_links`); n != 0 {
		t.Fatalf("%d links", n)
	}
}

func TestLinkNeedsMoneyOut(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.bill(f.jordan, "2026-11-10", 10000)
	if err := f.linkEntry(f.jordan, f.tx(f.everyday, "2026-11-10", 5000, "REFUND"), b.ID); !isValidation(err) {
		t.Fatalf("money in: %v", err)
	}
}

func TestActualLockedWhileLinked(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.bill(f.jordan, "2026-11-10", 10000)
	f.check(f.linkEntry(f.jordan, f.tx(f.everyday, "2026-11-10", -12000, "UTILITY CO"), b.ID))
	if _, err := f.changeEntryDue(f.jordan, b.ID, accounts.DueInput{Actual: cents(9999)}); conflictReason(err) != splits.ReasonLinkedActual {
		t.Fatalf("typed over a linked actual: %v", err)
	}
	if got := f.getBill(b.ID); actual(got) != 12000 {
		t.Fatalf("bill = %+v", got)
	}
}

func TestUnlinkRestoresManualEntry(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.bill(f.jordan, "2026-11-10", 10000)
	tx := f.tx(f.everyday, "2026-11-10", -12000, "UTILITY CO")
	f.check(f.linkEntry(f.jordan, tx, b.ID))
	f.check(f.svc.Unlink(f.ctx, f.jordan, tx))
	if got := f.getBill(b.ID); got.Actual != nil || *got.Expected != 10000 || !got.Overdue {
		t.Fatalf("after the unlink = %+v, want it open again", got)
	}
	if l := f.links(f.jordan, b.ID); len(l) != 0 {
		t.Fatalf("links = %+v", l)
	}
	if got, err := f.changeEntryDue(f.jordan, b.ID, accounts.DueInput{Actual: cents(9999)}); err != nil || actual(got) != 9999 {
		t.Fatalf("typed amount after unlink: %+v, %v", got, err)
	}
	if a := f.actions(f.everyday); len(a) != 2 || a[1] != accounts.ActionUnlink {
		t.Fatalf("account history = %v", a)
	}
	// The transaction is linkable again.
	f.check(f.linkEntry(f.jordan, tx, b.ID))
	if err := f.svc.Unlink(f.ctx, f.jordan, f.tx(f.everyday, "2026-11-10", -1, "X")); conflictReason(err) == "" {
		t.Fatalf("unlink of an unlinked transaction: %v", err)
	}
	f.share(f.everyday, f.casey, accounts.RightsView)
	if err := f.svc.Unlink(f.ctx, f.casey, tx); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("unlink with view rights: %v", err)
	}
}

func TestNoLinkInSettledMonth(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	oct := f.bill(f.jordan, "2026-10-10", 10000)
	nov := f.bill(f.jordan, "2026-11-10", 10000)
	linked := f.tx(f.everyday, "2026-10-10", -12000, "OCT")
	f.check(f.linkEntry(f.jordan, linked, oct.ID))
	f.exec(`insert into settled_months (group_id, month, settled_at, settled_by, transfers) values ($1, '2026-10-01', now(), $2, '[]')`,
		f.group, int64(f.jordan))
	const reason = "This bill's month is settled. Reopen the month to change it."
	if err := f.linkEntry(f.jordan, f.tx(f.everyday, "2026-10-11", -100, "MORE"), oct.ID); conflictReason(err) != reason {
		t.Fatalf("link in a settled month: %v", err)
	}
	if err := f.svc.Unlink(f.ctx, f.jordan, linked); conflictReason(err) != reason {
		t.Fatalf("unlink in a settled month: %v", err)
	}
	// Deleting the bill is refused too, so the link stays.
	bill, _ := f.dueOfEntry(oct.ID)
	if err := f.svc.DeleteBill(f.ctx, f.jordan, bill); conflictReason(err) == "" {
		t.Fatalf("deleted a bill of a settled month: %v", err)
	}
	f.check(f.linkEntry(f.jordan, f.tx(f.everyday, "2026-11-11", -100, "NOV"), nov.ID))
}

func TestPendingCannotLink(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.bill(f.jordan, "2026-11-10", 10000)
	card := f.visa()
	pending := f.tx(f.everyday, "2026-11-10", -12000, "PENDING")
	f.exec(`update transactions set pending = true where id = $1`, pending)
	cardIn := f.tx(card, "2026-11-10", 12000, "PAYMENT")
	if err := f.linkEntry(f.jordan, pending, b.ID); !isValidation(err) {
		t.Fatalf("bill: %v", err)
	}
	if _, err := f.svc.SplitTransaction(f.ctx, f.jordan, pending, accounts.TransactionSplit{GroupID: f.group, BillTypeID: f.electric, Name: ptr("Utility Co")}); !isValidation(err) {
		t.Fatalf("create: %v", err)
	}
	if err := f.svc.LinkPayment(f.ctx, f.jordan, pending, card, nil); !isValidation(err) {
		t.Fatalf("payment: %v", err)
	}
	if err := f.svc.LinkTransfer(f.ctx, f.jordan, pending, cardIn); !isValidation(err) {
		t.Fatalf("transfer: %v", err)
	}
	// Expected transactions never link either.
	cash := f.manualOf(f.jordan, accounts.KindChecking, "Cash", 10000, "2026-11-01")
	exp := f.expectedOut(cash, "2026-11-20", -12000, "Rent")
	if err := f.linkEntry(f.jordan, exp, b.ID); !isValidation(err) {
		t.Fatalf("expected to bill: %v", err)
	}
	if err := f.svc.LinkPayment(f.ctx, f.jordan, exp, card, nil); !isValidation(err) {
		t.Fatalf("expected to payment: %v", err)
	}
	if n := f.scalar(`select (select count(*) from bill_links) + (select count(*) from payment_links) + (select count(*) from transfer_pairs)`); n != 0 {
		t.Fatalf("%d links", n)
	}
}

func TestTransactionLinksOnce(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	a := f.bill(f.jordan, "2026-11-10", 10000)
	b := f.bill(f.jordan, "2026-11-11", 10000)
	card := f.visa()
	tx := f.tx(f.everyday, "2026-11-10", -12000, "UTILITY CO")
	cardIn := f.tx(card, "2026-11-10", 12000, "PAYMENT")
	f.check(f.linkEntry(f.jordan, tx, a.ID))
	const reason = "This transaction is already linked."
	if err := f.linkEntry(f.jordan, tx, b.ID); conflictReason(err) != reason {
		t.Fatalf("second bill: %v", err)
	}
	if _, err := f.svc.SplitTransaction(f.ctx, f.jordan, tx, accounts.TransactionSplit{GroupID: f.group, BillTypeID: f.electric, Name: ptr("Utility Co")}); conflictReason(err) != paysABill {
		t.Fatalf("new entry: %v", err)
	}
	if err := f.svc.LinkPayment(f.ctx, f.jordan, tx, card, nil); conflictReason(err) != reason {
		t.Fatalf("payment: %v", err)
	}
	if err := f.svc.LinkTransfer(f.ctx, f.jordan, tx, cardIn); conflictReason(err) != reason {
		t.Fatalf("transfer: %v", err)
	}

	// A payment link and a transfer pair may share a transaction, but each
	// only once, and a bill link takes neither.
	pay := f.tx(f.everyday, "2026-11-12", -3000, "VISA PAYMENT")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, pay, card, nil))
	if err := f.svc.LinkPayment(f.ctx, f.jordan, pay, card, nil); conflictReason(err) != reason {
		t.Fatalf("second payment: %v", err)
	}
	if err := f.linkEntry(f.jordan, pay, b.ID); conflictReason(err) != reason {
		t.Fatalf("paid then bill: %v", err)
	}
	payIn := f.tx(card, "2026-11-13", 3000, "THANK YOU")
	f.check(f.svc.LinkTransfer(f.ctx, f.jordan, pay, payIn))
	if err := f.svc.LinkTransfer(f.ctx, f.jordan, pay, payIn); conflictReason(err) != reason {
		t.Fatalf("second transfer: %v", err)
	}
	if err := f.linkEntry(f.jordan, payIn, b.ID); conflictReason(err) != reason {
		t.Fatalf("paired then bill: %v", err)
	}
}

func TestGroupSeesLinkedTransactionOnly(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.bill(f.jordan, "2026-11-10", 10000)
	tx := f.tx(f.everyday, "2026-11-10", -12000, "UTILITY CO")
	f.tx(f.everyday, "2026-11-09", -999, "PRIVATE PURCHASE")
	f.check(f.linkEntry(f.jordan, tx, b.ID))

	l := f.links(f.casey, b.ID)
	if len(l) != 1 || l[0].Description != "UTILITY CO" || l[0].Amount != -12000 || l[0].AccountName != "Everyday" ||
		!l[0].PostedOn.Equal(day("2026-11-10")) {
		t.Fatalf("Casey sees %+v", l)
	}
	if _, err := f.svc.GetAccount(f.ctx, f.casey, f.everyday); !isNotFound(err) {
		t.Fatalf("account: %v", err)
	}
	if _, err := f.svc.Transactions(f.ctx, f.casey, f.everyday, nil); !isNotFound(err) {
		t.Fatalf("transactions: %v", err)
	}
	if _, err := f.svc.Comments(f.ctx, f.casey, tx); !isNotFound(err) {
		t.Fatalf("comments: %v", err)
	}
	if _, err := f.svc.History(f.ctx, f.casey, f.everyday); !isNotFound(err) {
		t.Fatalf("history: %v", err)
	}
	if _, err := f.svc.ReadEntry(f.ctx, f.riley, f.group, b.ID); !isNotFound(err) {
		t.Fatalf("non-member reads links: %v", err)
	}
	if err := f.svc.Unlink(f.ctx, f.casey, tx); !isNotFound(err) {
		t.Fatalf("Casey unlinks: %v", err)
	}
}

func TestPaymentNeedsEditOnBoth(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	card := f.visa()
	f.balance(card, "2026-10-15", -40000)
	pay := f.tx(f.everyday, "2026-11-05", -15000, "VISA PAYMENT")
	f.share(f.everyday, f.casey, accounts.RightsEdit)

	if err := f.svc.LinkPayment(f.ctx, f.casey, pay, card, nil); !isNotFound(err) {
		t.Fatalf("no rights on target: %v", err)
	}
	f.share(card, f.casey, accounts.RightsView)
	if err := f.svc.LinkPayment(f.ctx, f.casey, pay, card, nil); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("view on target: %v", err)
	}
	if err := f.svc.LinkPayment(f.ctx, f.jordan, pay, f.everyday, nil); !isValidation(err) {
		t.Fatalf("payment to itself: %v", err)
	}
	savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Savings")
	if err := f.svc.LinkPayment(f.ctx, f.jordan, pay, savings, nil); !isValidation(err) {
		t.Fatalf("payment to savings: %v", err)
	}
	if n := f.scalar(`select count(*) from payment_links`); n != 0 {
		t.Fatalf("%d links after refusals", n)
	}
	f.share(card, f.casey, accounts.RightsEdit)
	f.check(f.svc.LinkPayment(f.ctx, f.casey, pay, card, nil))
	if d := f.dueOn(f.dueFor(f.jordan, card), "2026-11-20"); d.Paid != 15000 {
		t.Fatalf("due = %+v, want 15000 paid", d)
	}
	for _, acct := range []int64{f.everyday, card} {
		if a := f.actions(acct); len(a) != 1 || a[0] != accounts.ActionLink {
			t.Fatalf("history of %d = %v", acct, a)
		}
	}
	f.check(f.svc.Unlink(f.ctx, f.casey, pay))
	if d := f.dueOn(f.dueFor(f.jordan, card), "2026-11-20"); d.Paid != 0 {
		t.Fatalf("due after unlink = %+v", d)
	}
}

func TestPaymentPairsMatchingTransfer(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	card := f.visa()
	pay := f.tx(f.everyday, "2026-11-05", -15000, "VISA PAYMENT")
	f.tx(card, "2026-11-01", 15000, "TOO EARLY")
	in := f.tx(card, "2026-11-07", 15000, "THANK YOU")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, pay, card, nil))
	if n := f.scalar(`select count(*) from transfer_pairs where out_transaction_id = $1 and in_transaction_id = $2`, pay, in); n != 1 {
		t.Fatal("the matching incoming payment was not paired")
	}
	// Unlinking the payment removes its pair too.
	f.check(f.svc.Unlink(f.ctx, f.jordan, pay))
	if n := f.scalar(`select count(*) from transfer_pairs`); n != 0 {
		t.Fatalf("%d pairs after unlink", n)
	}

	// Two candidates: no pair is guessed.
	f.tx(card, "2026-11-06", 15000, "THANK YOU AGAIN")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, pay, card, nil))
	if n := f.scalar(`select count(*) from transfer_pairs`); n != 0 {
		t.Fatalf("%d pairs with two candidates", n)
	}
}

func TestTransferNotCountedTwice(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.balance(f.everyday, "2026-11-14", 100000)
	savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Savings")
	f.balance(savings, "2026-11-14", 50000)
	card := f.visa()
	f.balance(card, "2026-10-15", -30000)
	out := f.tx(f.everyday, "2026-11-10", -20000, "TO SAVINGS")
	in := f.tx(savings, "2026-11-11", 20000, "FROM CHECKING")
	payOut := f.tx(f.everyday, "2026-11-12", -5000, "VISA PAYMENT")
	payIn := f.tx(card, "2026-11-13", 5000, "THANK YOU")

	before := f.overview(f.jordan, accounts.ViewMine)
	if len(before.Due) == 0 || before.Due[0].Paid != 0 {
		t.Fatalf("want an unpaid amount due, got %+v", before.Due)
	}
	if err := f.svc.LinkTransfer(f.ctx, f.jordan, out, f.tx(savings, "2026-11-11", 19999, "WRONG")); !isValidation(err) {
		t.Fatalf("amounts differ: %v", err)
	}
	if err := f.svc.LinkTransfer(f.ctx, f.jordan, out, f.tx(savings, "2026-11-14", 20000, "LATE")); !isValidation(err) {
		t.Fatalf("four days apart: %v", err)
	}
	if err := f.svc.LinkTransfer(f.ctx, f.jordan, out, f.tx(f.everyday, "2026-11-10", 20000, "SAME ACCOUNT")); !isValidation(err) {
		t.Fatalf("same account: %v", err)
	}
	if err := f.svc.LinkTransfer(f.ctx, f.jordan, in, out); !isValidation(err) {
		t.Fatalf("reversed: %v", err)
	}
	f.check(f.svc.LinkTransfer(f.ctx, f.jordan, out, in))
	f.check(f.svc.LinkTransfer(f.ctx, f.jordan, payOut, payIn))
	after := f.overview(f.jordan, accounts.ViewMine)
	if after.Cash != before.Cash || after.LeftAfter != before.LeftAfter || len(after.Due) != len(before.Due) {
		t.Fatalf("overview changed: before %+v, after %+v", before, after)
	}
	for i := range after.Due {
		if !reflect.DeepEqual(after.Due[i], before.Due[i]) {
			t.Fatalf("due changed: %+v, was %+v", after.Due[i], before.Due[i])
		}
	}
	if after.Cash != 150000 {
		t.Fatalf("cash = %d", after.Cash)
	}
	for _, acct := range []int64{f.everyday, savings} {
		if a := f.actions(acct); len(a) == 0 || a[0] != accounts.ActionLink {
			t.Fatalf("history of %d = %v", acct, a)
		}
	}
	// Unlinking from the incoming side removes the pair.
	f.check(f.svc.Unlink(f.ctx, f.jordan, in))
	if n := f.scalar(`select count(*) from transfer_pairs where out_transaction_id = $1`, out); n != 0 {
		t.Fatal("pair kept")
	}
}

func TestEntryInTransferMustBeUnlinked(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	cash := f.manualOf(f.jordan, accounts.KindChecking, "Cash", 10000, "2026-11-01")
	e, err := f.svc.AddEntry(f.ctx, f.jordan, cash, accounts.EntryInput{PostedOn: day("2026-11-10"), Amount: -2000, Description: "Deposit"})
	f.check(err)
	in := f.tx(f.everyday, "2026-11-10", 2000, "CASH DEPOSIT")
	f.check(f.svc.LinkTransfer(f.ctx, f.jordan, e.ID, in))
	if err := f.svc.DeleteEntry(f.ctx, f.jordan, e.ID); conflictReason(err) != "Unlink this transaction first." {
		t.Fatalf("delete: %v", err)
	}
	if _, err := f.svc.UpdateEntry(f.ctx, f.jordan, e.ID, accounts.EntryInput{PostedOn: day("2026-11-10"), Amount: -2001, Description: "Deposit"}); conflictReason(err) != "Unlink this transaction first." {
		t.Fatalf("update: %v", err)
	}
}

func TestRemoveAccountKeepsBillSnapshots(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.bill(f.casey, "2026-11-10", 10000)
	tx := f.tx(f.everyday, "2026-11-10", -12345, "UTILITY CO")
	f.check(f.linkEntry(f.jordan, tx, b.ID))
	f.must(f.svc.UpdateAccount(f.ctx, f.jordan, f.everyday, accounts.AccountUpdate{DisplayName: ptr("Joint bills")}))
	nov := months.Month{Year: 2026, Month: time.November}
	v, err := f.sp.GetMonth(f.ctx, f.jordan, f.group, nov)
	f.check(err)
	settled, err := f.sp.SettleMonth(f.ctx, f.jordan, f.group, nov, v.Version)
	f.check(err)

	f.check(f.svc.RemoveAccount(f.ctx, f.jordan, f.everyday))
	after, err := f.sp.GetMonth(f.ctx, f.casey, f.group, nov)
	f.check(err)
	if after.Version != settled.Version || len(after.Transfers) != 1 || after.Transfers[0] != settled.Transfers[0] ||
		actual(after.Bills[0]) != 12345 {
		t.Fatalf("settled month changed: %+v, was %+v", after, settled)
	}
	l := f.links(f.casey, b.ID)
	if len(l) != 1 || l[0].TransactionID != nil || l[0].AccountName != "Joint bills" || l[0].Description != "UTILITY CO" ||
		l[0].Amount != -12345 || !l[0].PostedOn.Equal(day("2026-11-10")) {
		t.Fatalf("links = %+v", l)
	}
}

// visa makes Jordan's synced card Visa, due on the 20th, created on
// 2026-10-01 so November's due date counts.
func (f *linkFixture) visa() int64 {
	f.t.Helper()
	card := f.card(f.jordan, "Visa", 20)
	f.exec(`update accounts set created_at = '2026-10-01T00:00:00Z' where id = $1`, card)
	return card
}

// planOn plans a payment on a card's due date while it is still to come.
func (f *linkFixture) planOn(card int64, on string, amount money.Cents) {
	f.t.Helper()
	now := f.clk.now()
	if due := day(on); due.Before(now) {
		f.clk.set(due)
	}
	f.check(f.svc.SetPlannedPayment(f.ctx, f.jordan, card, day(on), &amount))
	f.clk.set(now)
}

// TestPaymentToManualCardCountsOnce: a payment linked to a manual card pairs
// the matching manually added payment on the card as a transfer, and the card's
// balance counts the money once.
func TestPaymentToManualCardCountsOnce(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	card := f.manualOf(f.jordan, accounts.KindCard, "Store card", -100000, "2026-10-25")
	f.check(f.svc.SetDetails(f.ctx, f.jordan, card, accounts.Details{DueDay: 10, MinPaymentCents: ptr[money.Cents](2500)}))
	f.must(f.svc.AddEntry(f.ctx, f.jordan, card, accounts.EntryInput{PostedOn: day("2026-10-30"), Amount: 20000, Description: "Too early"}))
	entry, err := f.svc.AddEntry(f.ctx, f.jordan, card, accounts.EntryInput{PostedOn: day("2026-11-05"), Amount: 30000, Description: "Payment"})
	f.check(err)
	// The early entry is outside the window, so it is not a second match,
	// but it does count: the card owes 100000 - 20000 before the payment.
	pay := f.tx(f.everyday, "2026-11-04", -30000, "STORE CARD PAYMENT")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, pay, card, nil))
	if n := f.count(`transfer_pairs where out_transaction_id = $1 and in_transaction_id = $2`, pay, entry.ID); n != 1 {
		t.Fatal("the manually added payment was not paired")
	}
	// Owed 100000, less 20000 early, less the one 30000 payment: 50000 on Nov 10.
	if p := f.predictions(f.jordan, card); len(p) != 1 || p[0].Balance != -50000 {
		t.Fatalf("predictions = %+v, want one of -50000", p)
	}
	if a := f.account(f.jordan, card); a.Balance != -50000 {
		t.Fatalf("balance = %d, want -50000", a.Balance)
	}
	// Unlinking removes the pair; the manually added payment still counts once.
	f.check(f.svc.Unlink(f.ctx, f.jordan, pay))
	if a := f.account(f.jordan, card); a.Balance != -50000 {
		t.Fatalf("balance after unlink = %d, want -50000", a.Balance)
	}
}

// TestTransferNeedsEditOnBoth: a transfer needs edit rights on both accounts.
func TestTransferNeedsEditOnBoth(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Savings")
	out := f.tx(f.everyday, "2026-11-10", -20000, "TO SAVINGS")
	in := f.tx(savings, "2026-11-11", 20000, "FROM CHECKING")
	f.share(f.everyday, f.casey, accounts.RightsEdit)
	if err := f.svc.LinkTransfer(f.ctx, f.casey, out, in); !isNotFound(err) {
		t.Fatalf("no rights on the money in: %v", err)
	}
	f.share(savings, f.casey, accounts.RightsView)
	if err := f.svc.LinkTransfer(f.ctx, f.casey, out, in); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("view rights on the money in: %v", err)
	}
	f.share(f.everyday, f.casey, accounts.RightsView)
	f.share(savings, f.casey, accounts.RightsEdit)
	if err := f.svc.LinkTransfer(f.ctx, f.casey, out, in); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("view rights on the money out: %v", err)
	}
	if n := f.count(`transfer_pairs`); n != 0 {
		t.Fatalf("%d pairs after refusals", n)
	}
	f.share(f.everyday, f.casey, accounts.RightsEdit)
	f.check(f.svc.LinkTransfer(f.ctx, f.casey, out, in))
}

// TestExpectedNeverLinks: an expected transaction is no half of a transfer
// and makes no bill.
func TestExpectedNeverLinks(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Savings")
	expOut := f.expectedOut(f.everyday, "2026-11-20", -20000, "To savings")
	expIn, err := f.svc.AddExpected(f.ctx, f.jordan, savings, accounts.EntryInput{PostedOn: day("2026-11-20"), Amount: 20000, Description: "From checking"})
	f.check(err)
	out := f.tx(f.everyday, "2026-11-20", -20000, "TO SAVINGS")
	in := f.tx(savings, "2026-11-20", 20000, "FROM CHECKING")
	if err := f.svc.LinkTransfer(f.ctx, f.jordan, expOut, in); !isValidation(err) {
		t.Fatalf("expected money out: %v", err)
	}
	if err := f.svc.LinkTransfer(f.ctx, f.jordan, out, expIn.ID); !isValidation(err) {
		t.Fatalf("expected money in: %v", err)
	}
	if n := f.count(`transfer_pairs`); n != 0 {
		t.Fatalf("%d pairs with an expected half", n)
	}
	if _, err := f.svc.SplitTransaction(f.ctx, f.jordan, expOut, accounts.TransactionSplit{GroupID: f.group, BillTypeID: f.electric, Name: ptr("Savings")}); !isValidation(err) {
		t.Fatalf("bill from an expected transaction: %v", err)
	}
	if n := f.count(`split_entries where payee = 'Savings'`); n != 0 {
		t.Fatalf("%d bills from an expected transaction", n)
	}
}

// TestPairedPaymentCountsOnceAroundConfirmedDay: when a payment to a manual
// card is paired with a manually added payment, the balance counts the entry by
// its own date and skips the link, so a confirmed balance between the two dates
// neither drops nor doubles it.
func TestPairedPaymentCountsOnceAroundConfirmedDay(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		entryOn, confirmOn, linkOn string
		confirmed                  money.Cents
	}{
		// The confirmed balance is before the entry: the entry counts.
		"link on the confirmed day, entry after": {"2026-11-05", "2026-11-04", "2026-11-04", -100000},
		// The confirmed balance already holds the entry: nothing more counts.
		"entry before the confirmed day, link after": {"2026-11-03", "2026-11-04", "2026-11-05", -70000},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			card := f.manualOf(f.jordan, accounts.KindCard, "Store card", -100000, "2026-10-25")
			f.check(f.svc.SetDetails(f.ctx, f.jordan, card, accounts.Details{DueDay: 10, MinPaymentCents: ptr[money.Cents](2500)}))
			entry, err := f.svc.AddEntry(f.ctx, f.jordan, card, accounts.EntryInput{PostedOn: day(c.entryOn), Amount: 30000, Description: "Payment"})
			f.check(err)
			f.check(f.svc.Confirm(f.ctx, f.jordan, card, nil, day(c.confirmOn), c.confirmed))
			pay := f.tx(f.everyday, c.linkOn, -30000, "STORE CARD PAYMENT")
			f.check(f.svc.LinkPayment(f.ctx, f.jordan, pay, card, nil))
			if n := f.count(`transfer_pairs where out_transaction_id = $1 and in_transaction_id = $2`, pay, entry.ID); n != 1 {
				t.Fatal("the manually added payment was not paired")
			}
			if p := f.predictions(f.jordan, card); len(p) != 1 || p[0].Balance != -70000 {
				t.Fatalf("predictions = %+v, want one of -70000", p)
			}
			if a := f.account(f.jordan, card); a.Balance != -70000 {
				t.Fatalf("balance = %d, want -70000", a.Balance)
			}
		})
	}
}

// TestEntryAfterPaymentLinkPairs: a manually added payment on a manual card,
// entered after the payment link, pairs with the linked payment, so the
// card counts the money once whichever is entered first.
func TestEntryAfterPaymentLinkPairs(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	card := f.manualOf(f.jordan, accounts.KindCard, "Store card", -100000, "2026-10-25")
	f.check(f.svc.SetDetails(f.ctx, f.jordan, card, accounts.Details{DueDay: 10, MinPaymentCents: ptr[money.Cents](2500)}))
	pay := f.tx(f.everyday, "2026-11-04", -30000, "STORE CARD PAYMENT")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, pay, card, nil))
	// Wrong amount and too far apart: neither pairs.
	other, err := f.svc.AddEntry(f.ctx, f.jordan, card, accounts.EntryInput{PostedOn: day("2026-11-05"), Amount: 29999, Description: "Other"})
	f.check(err)
	late, err := f.svc.AddEntry(f.ctx, f.jordan, card, accounts.EntryInput{PostedOn: day("2026-11-08"), Amount: 30000, Description: "Late"})
	f.check(err)
	if n := f.count(`transfer_pairs where in_transaction_id = any($1)`, []int64{other.ID, late.ID}); n != 0 {
		t.Fatal("an entry that does not match was paired")
	}
	f.check(f.svc.DeleteEntry(f.ctx, f.jordan, other.ID))
	f.check(f.svc.DeleteEntry(f.ctx, f.jordan, late.ID))
	entry, err := f.svc.AddEntry(f.ctx, f.jordan, card, accounts.EntryInput{PostedOn: day("2026-11-06"), Amount: 30000, Description: "Payment"})
	f.check(err)
	if n := f.count(`transfer_pairs where out_transaction_id = $1 and in_transaction_id = $2`, pay, entry.ID); n != 1 {
		t.Fatal("the manually added payment was not paired")
	}
	if a := f.account(f.jordan, card); a.Balance != -70000 {
		t.Fatalf("balance = %d, want -70000", a.Balance)
	}
	// The payment is paired now: a second matching entry stays unpaired.
	again, err := f.svc.AddEntry(f.ctx, f.jordan, card, accounts.EntryInput{PostedOn: day("2026-11-06"), Amount: 30000, Description: "Again"})
	f.check(err)
	if n := f.count(`transfer_pairs where in_transaction_id = $1`, again.ID); n != 0 {
		t.Fatal("a payment was paired twice")
	}
}

// pairedEntry is a manual card owing 1000.00 with a 300.00 payment from
// Everyday linked to it, paired with its manually added 300.00 payment.
func (f *linkFixture) pairedEntry() (card, pay, entry int64) {
	f.t.Helper()
	card = f.manualOf(f.jordan, accounts.KindCard, "Store card", -100000, "2026-10-25")
	f.check(f.svc.SetDetails(f.ctx, f.jordan, card, accounts.Details{DueDay: 10, MinPaymentCents: ptr[money.Cents](2500)}))
	pay = f.tx(f.everyday, "2026-11-04", -30000, "STORE CARD PAYMENT")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, pay, card, nil))
	e, err := f.svc.AddEntry(f.ctx, f.jordan, card, accounts.EntryInput{PostedOn: day("2026-11-05"), Amount: 30000, Description: "Payment"})
	f.check(err)
	if n := f.count(`transfer_pairs where out_transaction_id = $1 and in_transaction_id = $2`, pay, e.ID); n != 1 {
		f.t.Fatal("the manually added payment was not paired")
	}
	return card, pay, e.ID
}

// TestUnlinkPairedEntryRemovesPayment: unlinking the manually added side of a
// paired payment removes the payment link too, as unlinking the payment
// does, so the card counts the money once.
func TestUnlinkPairedEntryRemovesPayment(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	card, pay, entry := f.pairedEntry()
	f.check(f.svc.Unlink(f.ctx, f.jordan, entry))
	if n := f.count(`payment_links where transaction_id = $1`, pay); n != 0 {
		t.Fatal("the payment link stayed")
	}
	if n := f.count(`transfer_pairs where in_transaction_id = $1`, entry); n != 0 {
		t.Fatal("the pair stayed")
	}
	if a := f.account(f.jordan, card); a.Balance != -70000 {
		t.Fatalf("balance = %d, want -70000", a.Balance)
	}
	if p := f.predictions(f.jordan, card); len(p) != 1 || p[0].Balance != -70000 {
		t.Fatalf("predictions = %+v, want one of -70000", p)
	}
	// Link, transfer link, payment unlink, transfer unlink on each account.
	want := []string{accounts.ActionLink, accounts.ActionLink, accounts.ActionUnlink, accounts.ActionUnlink}
	for _, acct := range []int64{f.everyday, card} {
		if a := f.actions(acct); !slices.Equal(a, want) {
			t.Fatalf("history of %d = %v, want %v", acct, a, want)
		}
	}
}

// TestUnlinkPairedEntryNeedsEditOnSource: without edit rights on the
// payment's account, unlinking the entry side is refused and changes
// nothing.
func TestUnlinkPairedEntryNeedsEditOnSource(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	card, pay, entry := f.pairedEntry()
	f.share(card, f.casey, accounts.RightsEdit)
	if err := f.svc.Unlink(f.ctx, f.casey, entry); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("no rights on the source: %v", err)
	}
	f.share(f.everyday, f.casey, accounts.RightsView)
	if err := f.svc.Unlink(f.ctx, f.casey, entry); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("view on the source: %v", err)
	}
	if n := f.count(`payment_links where transaction_id = $1`, pay); n != 1 {
		t.Fatal("the payment link went")
	}
	if n := f.count(`transfer_pairs where in_transaction_id = $1`, entry); n != 1 {
		t.Fatal("the pair went")
	}
	f.share(f.everyday, f.casey, accounts.RightsEdit)
	f.check(f.svc.Unlink(f.ctx, f.casey, entry))
	if n := f.count(`payment_links where transaction_id = $1`, pay); n != 0 {
		t.Fatal("the payment link stayed")
	}
}

// TestEntryPairsOnlyWithEditOnSource: a person with edit rights on the
// manual card only adds the matching entry, unpaired, and writes nothing on
// the payment's account.
func TestEntryPairsOnlyWithEditOnSource(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	card := f.manualOf(f.jordan, accounts.KindCard, "Store card", -100000, "2026-10-25")
	pay := f.tx(f.everyday, "2026-11-04", -30000, "STORE CARD PAYMENT")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, pay, card, nil))
	f.share(card, f.casey, accounts.RightsEdit)
	before := f.actions(f.everyday)
	e, err := f.svc.AddEntry(f.ctx, f.casey, card, accounts.EntryInput{PostedOn: day("2026-11-05"), Amount: 30000, Description: "Payment"})
	f.check(err)
	if n := f.count(`transfer_pairs where in_transaction_id = $1`, e.ID); n != 0 {
		t.Fatal("paired without edit rights on the source")
	}
	if a := f.actions(f.everyday); !slices.Equal(a, before) {
		t.Fatalf("history of the source = %v, want %v", a, before)
	}
}

// TestUnlinkLocksBothAccounts: an unlink writes on both accounts, so it takes them in the
// order of their IDs before it removes anything, as a sync and a correction do.
func TestUnlinkLocksBothAccounts(t *testing.T) {
	t.Parallel()
	for name, link := range map[string]func(f *linkFixture, out, card int64) error{
		"a payment": func(f *linkFixture, out, card int64) error { return f.svc.LinkPayment(f.ctx, f.jordan, out, card, nil) },
		"a transfer": func(f *linkFixture, out, card int64) error {
			return f.svc.LinkTransfer(f.ctx, f.jordan, out, f.tx(card, "2026-11-05", 5000, "THANK YOU"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			card := f.visa()
			// Its ID comes after the card's.
			from := f.syncedAccount(f.jordan, accounts.KindChecking, "Joint")
			out := f.tx(from, "2026-11-04", -5000, "VISA")
			f.check(link(f, out, card))
			tx, err := f.db.Begin(f.ctx)
			f.check(err)
			defer func() { _ = tx.Rollback(f.ctx) }()
			_, err = tx.Exec(f.ctx, `select 1 from accounts where id = $1 for update`, card)
			f.check(err)
			done := make(chan error, 1)
			go func() { done <- f.svc.Unlink(f.ctx, f.jordan, out) }()
			f.waitForLock()
			for _, taken := range []string{`select 1 from accounts where id = $1 for update nowait`, `select 1 from payment_links where transaction_id = $2 and $1 > 0 for update nowait`} {
				args := []any{from, out}
				if !strings.Contains(taken, "$2") {
					args = args[:1]
				}
				if _, err := tx.Exec(f.ctx, taken, args...); err != nil {
					t.Fatalf("%s: %v", taken, err)
				}
			}
			f.check(tx.Commit(f.ctx))
			f.check(<-done)
		})
	}
}
