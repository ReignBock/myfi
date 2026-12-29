package accounts_test

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/budget"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/simplefin"
	"github.com/ReignBock/myfi/internal/splits"
)

// Bills on the finance day and the look-ahead: private ones, split ones, and
// what a person outside the group sees.

// aheadOf returns the look-ahead items of a panel that stand for a bill.
func aheadOf(p accounts.PanelDay, bill int64) []budget.Item {
	var out []budget.Item
	for _, g := range p.LookAheadItems {
		for _, it := range g {
			if it.BillID == bill {
				out = append(out, it)
			}
		}
	}
	return out
}

// TestPrivateAndSharedBillOnOneAccount: each due date is in the list once, as a
// bill, and only a split one has a share.
func TestPrivateAndSharedBillOnOneAccount(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	f.days(f.jordan, 1, 15)
	f.balance(f.everyday, "2026-12-16", 100000)
	private := f.addBill(f.jordan, f.paidFrom(phone("2026-12-20"), f.everyday))
	shared := f.addBill(f.jordan, f.shared(f.paidFrom(utilities("2026-12-21"), f.everyday)))

	fd := f.financeDay(f.jordan, "")
	p := f.panelDay(fd, f.jordan)
	want := []payRow{
		{Kind: accounts.PayBill, On: "2026-12-20", Name: "Phone", Amount: 6500, Expected: true},
		{Kind: accounts.PayBill, On: "2026-12-21", Name: "City Utilities", Amount: 13840, Share: 8304, Expected: true},
	}
	if got := payRows(p.ToPay); !slices.Equal(got, want) {
		t.Fatalf("to pay = %+v, want %+v", got, want)
	}
	if a, b := p.ToPay[0], p.ToPay[1]; *a.BillID != private.ID || *b.BillID != shared.ID || a.Bill != nil || b.Bill == nil {
		t.Fatalf("to pay = %+v", p.ToPay)
	}
	if got := pointAt(t, p.LookAhead.Points, "2027-01-01"); got.Balance != 100000-6500-13840 {
		t.Fatalf("Jan 1 = %+v", got)
	}
	for _, id := range []int64{private.ID, shared.ID} {
		// Dec 2026 to Dec 16, 2027 has twelve due dates.
		if got := aheadOf(p, id); len(got) != 12 || got[0].Kind != budget.ItemBill || got[0].AccountID != f.everyday {
			t.Fatalf("the look-ahead has %d of bill %d: %+v", len(got), id, got)
		}
	}
	agree(t, fd)
}

// TestUnpaidMonthsEachCount: a monthly bill unpaid in October and November
// counts twice.
func TestUnpaidMonthsEachCount(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-01")
	f.days(f.jordan, 1, 15)
	f.balance(f.everyday, "2026-12-01", 100000)
	f.addBill(f.jordan, f.paidFrom(phone("2026-10-20"), f.everyday))

	p := f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	want := []payRow{
		{Kind: accounts.PayBill, On: "2026-10-20", Name: "Phone", Amount: 6500, Overdue: true, Expected: true},
		{Kind: accounts.PayBill, On: "2026-11-20", Name: "Phone", Amount: 6500, Overdue: true, Expected: true},
	}
	if got := payRows(p.ToPay); !slices.Equal(got, want) {
		t.Fatalf("to pay = %+v, want %+v", got, want)
	}
	if got := p.LookAhead.Points[0].Balance; got != 100000-2*6500 {
		t.Fatalf("first point = %d", got)
	}
}

// TestBillOnACard: a bill on a card is in the card's panel and comes off the
// account the card is paid from.
func TestBillOnACard(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	f.days(f.jordan, 1, 15)
	f.balance(f.everyday, "2026-12-16", 100000)
	savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Savings")
	f.balance(savings, "2026-12-16", 50000)
	visa := f.card(f.jordan, "Visa", 20)
	f.check(f.svc.SetDetails(f.ctx, f.jordan, visa, accounts.Details{DueDay: 20, MinPaymentCents: ptr[money.Cents](2500), PaidFromAccountID: &savings}))
	b := f.addBill(f.jordan, f.paidFrom(plumber("2026-12-28"), visa))

	fd := f.financeDay(f.jordan, "")
	p := f.panelDay(fd, f.jordan)
	if got := aheadOf(p, b.ID); len(got) != 1 || got[0].AccountID != savings || got[0].Amount != -20000 {
		t.Fatalf("look-ahead = %+v", got)
	}
	i := slices.IndexFunc(p.ToPay, func(it accounts.PayItem) bool { return it.BillID != nil })
	if i < 0 || p.ToPay[i].AccountID != visa || p.ToPay[i].Amount != 20000 {
		t.Fatalf("to pay = %+v", p.ToPay)
	}
	agree(t, fd)
}

// TestBillWithoutAPayingAccount: a private bill with no Paid from is its
// owner's, on their default paying account, else on their first one, else in a
// Personal panel with no accounts.
func TestBillWithoutAPayingAccount(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (*linkFixture, int64) {
		f := newLinkFixture(t)
		f.today("2026-12-16")
		f.days(f.jordan, 1, 15)
		f.days(f.casey, 1, 15)
		f.balance(f.everyday, "2026-12-16", 100000)
		savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Savings")
		f.balance(savings, "2026-12-16", 50000)
		return f, savings
	}
	want := []payRow{
		{Kind: accounts.PayBill, On: "2026-11-20", Name: "Phone", Amount: 6500, Overdue: true, Expected: true},
		{Kind: accounts.PayBill, On: "2026-12-20", Name: "Phone", Amount: 6500, Expected: true},
	}
	check := func(t *testing.T, f *linkFixture, who money.PersonID, bill, account int64, start money.Cents) {
		t.Helper()
		fd := f.financeDay(who, "")
		p := f.panelDay(fd, who)
		if got := payRows(p.ToPay); !slices.Equal(got, want) {
			t.Fatalf("to pay = %+v, want %+v", got, want)
		}
		if p.ToPay[0].AccountID != 0 || p.Summary.Bills != 0 || len(p.PossibleBillPayments) != 0 {
			t.Fatalf("panel = %+v", p)
		}
		if got := p.LookAhead.Points[0].Balance; got != start-6500 {
			t.Fatalf("first point = %d", got)
		}
		if got := pointAt(t, p.LookAhead.Points, "2027-01-01"); got.Balance != start-13000 {
			t.Fatalf("Jan 1 = %+v", got)
		}
		for _, it := range aheadOf(p, bill) {
			if it.AccountID != account {
				t.Fatalf("it comes off %d, want %d", it.AccountID, account)
			}
		}
		agree(t, fd)
	}
	t.Run("default paying account", func(t *testing.T) {
		f, savings := setup(t)
		f.check(f.svc.SetBudget(f.ctx, f.jordan, []money.PersonID{f.jordan}, nil, &savings))
		b := f.addBill(f.jordan, phone("2026-11-20"))
		check(t, f, f.jordan, b.ID, savings, 150000)
		for _, p := range f.financeDay(f.casey, "").Panels {
			if len(p.ToPay) != 0 {
				t.Fatalf("Casey sees %+v", p.ToPay)
			}
		}
	})
	t.Run("no default", func(t *testing.T) {
		f, _ := setup(t)
		b := f.addBill(f.jordan, phone("2026-11-20"))
		check(t, f, f.jordan, b.ID, f.everyday, 150000)
	})
	t.Run("no account of their own", func(t *testing.T) {
		f, _ := setup(t)
		// Pay into the shared account stays in its panel.
		joint := f.syncedAccount(f.jordan, accounts.KindChecking, "Joint")
		f.share(joint, f.casey, accounts.RightsEdit)
		_, err := f.svc.AddPaySource(f.ctx, f.jordan, joint, pay("Salary"))
		f.check(err)
		b := f.addBill(f.casey, phone("2026-11-20"))
		check(t, f, f.casey, b.ID, 0, 0)
		jc := f.panelDay(f.financeDay(f.casey, ""), f.jordan, f.casey)
		if got := pointAt(t, jc.LookAhead.Points, "2027-01-01"); got.Balance != 250000 {
			t.Fatalf("the joint panel on Jan 1 = %+v, want its pay", got)
		}
	})
}

// TestBillOnAHiddenAccount: a hidden account is left out of everything, so its
// bill is not moved to another account.
func TestBillOnAHiddenAccount(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	f.days(f.jordan, 1, 15)
	old := f.syncedAccount(f.jordan, accounts.KindChecking, "Old checking")
	f.addBill(f.jordan, f.paidFrom(phone("2026-11-20"), old))
	f.must(f.svc.UpdateAccount(f.ctx, f.jordan, old, accounts.AccountUpdate{Hidden: ptr(true)}))
	if got := f.panelDay(f.financeDay(f.jordan, ""), f.jordan).ToPay; len(got) != 0 {
		t.Fatalf("to pay = %+v", payRows(got))
	}
	if got := f.attention(f.jordan); slices.ContainsFunc(got, func(a accounts.Attention) bool { return a.Kind == accounts.KindAttentionBill }) {
		t.Fatalf("attention = %v", kindsOf(got))
	}
}

// TestSeveralPaymentsAreOneItem: a due date paid by two transactions is in the
// list once, with what both paid.
func TestSeveralPaymentsAreOneItem(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-22")
	f.days(f.jordan, 1, 15)
	b := f.addBill(f.jordan, f.paidFrom(phone("2026-12-20"), f.everyday))
	first := f.tx(f.everyday, "2026-12-20", -4000, "PHONE CO")
	second := f.tx(f.everyday, "2026-12-21", -2500, "PHONE CO")
	f.linkDue(f.jordan, first, b.ID, "2026-12-20")
	f.linkDue(f.jordan, second, b.ID, "2026-12-20")

	p := f.panelDay(f.financeDay(f.jordan, ""), f.jordan)
	want := []payRow{{Kind: accounts.PayBill, On: "2026-12-20", Name: "Phone", Amount: 6500, Covered: true}}
	if got := payRows(p.ToPay); !slices.Equal(got, want) {
		t.Fatalf("to pay = %+v, want %+v", got, want)
	}
	if it := p.ToPay[0]; *it.BillID != b.ID || it.Transaction.ID != second || it.Match == nil || it.Match.Actual != -6500 {
		t.Fatalf("item = %+v", it)
	}
}

// TestOneTimeSplitBillOnItsAccount: a split bill that does not repeat lands in
// the panel of the account it is paid from too. Someone outside the group sees
// it there without names.
func TestOneTimeSplitBillOnItsAccount(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	joint := f.syncedAccount(f.jordan, accounts.KindChecking, "Joint")
	f.share(joint, f.riley, accounts.RightsView)
	f.balance(joint, "2026-12-16", 100000)
	for _, who := range []money.PersonID{f.jordan, f.riley} {
		f.days(who, 1, 15)
	}
	soon := f.addBill(f.jordan, f.shared(f.paidFrom(plumber("2026-12-22"), joint)))
	later := f.addBill(f.jordan, f.shared(f.paidFrom(plumber("2027-02-20"), joint)))

	fd := f.financeDay(f.jordan, "")
	p := f.panelDay(fd, f.jordan, f.riley)
	if len(p.ToPay) != 1 || *p.ToPay[0].BillID != soon.ID || p.ToPay[0].Name != "Plumber" || p.ToPay[0].Share != 12000 ||
		len(aheadOf(p, soon.ID)) != 1 || len(aheadOf(p, later.ID)) != 1 {
		t.Fatalf("Jordan's joint panel = %+v, ahead %+v", p.ToPay, p.LookAheadItems)
	}
	agree(t, fd)

	fd = f.financeDay(f.riley, "")
	p = f.panelDay(fd, f.jordan, f.riley)
	want := []payRow{{Kind: accounts.PayBill, On: "2026-12-22", Name: accounts.LabelSplitBill, Amount: 20000, Expected: true}}
	if got := payRows(p.ToPay); !slices.Equal(got, want) {
		t.Fatalf("Riley's to pay = %+v, want %+v", got, want)
	}
	if it := p.ToPay[0]; it.Bill != nil || it.BillID != nil || it.RefID != 0 || it.AccountID != 0 {
		t.Fatalf("Riley's item = %+v", it)
	}
	if got := pointAt(t, p.LookAhead.Points, "2027-03-01"); got.Balance != 100000-40000 {
		t.Fatalf("Riley's Mar 1 = %+v", got)
	}
	for _, g := range p.LookAheadItems {
		for _, it := range g {
			if it.Label != accounts.LabelSplitBill || it.BillID != 0 || it.RefID != 0 {
				t.Fatalf("Riley's look-ahead names %+v", it)
			}
		}
	}
	agree(t, fd)
}

// TestPrivatePartOfASplitBill: what was due before the split is the owner's
// alone, and each due date still counts once.
func TestPrivatePartOfASplitBill(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-16")
	f.days(f.jordan, 1, 15)
	f.days(f.casey, 1, 15)
	b := f.addBill(f.jordan, f.paidFrom(phone("2026-11-20"), f.everyday))
	f.split(f.jordan, b.ID, f.halves("2026-12-01"))

	fd := f.financeDay(f.jordan, "")
	want := []payRow{
		{Kind: accounts.PayBill, On: "2026-11-20", Name: "Phone", Amount: 6500, Overdue: true, Expected: true},
		{Kind: accounts.PayBill, On: "2026-12-20", Name: "Phone", Amount: 6500, Share: 3250, Expected: true},
	}
	if got := payRows(f.panelDay(fd, f.jordan).ToPay); !slices.Equal(got, want) {
		t.Fatalf("Jordan's = %+v, want %+v", got, want)
	}
	agree(t, fd)
	casey := f.panelDay(f.financeDay(f.casey, ""), f.casey)
	if got := payRows(casey.ToPay); len(got) != 1 || got[0].On != "2026-12-20" || got[0].Amount != 3250 {
		t.Fatalf("Casey's = %+v", got)
	}
}

// billAlerts returns the alerts about overdue bills.
func (f *linkFixture) billAlerts(who money.PersonID) []accounts.Attention {
	f.t.Helper()
	out := []accounts.Attention{}
	for _, a := range f.attention(who) {
		if a.Kind != accounts.KindAttentionBill {
			continue
		}
		if a.Level != accounts.LevelAlert || a.On == nil || a.BillID == nil && a.EntryID == nil {
			f.t.Fatalf("item = %+v", a)
		}
		out = append(out, a)
	}
	return out
}

// TestAttentionOverduePrivateBill: the owner and people who can edit its account
// get one alert for each overdue due date, until it is paid or closed.
func TestAttentionOverduePrivateBill(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.share(f.everyday, f.casey, accounts.RightsEdit)
	f.share(f.everyday, f.riley, accounts.RightsView)
	b := f.addBill(f.jordan, f.paidFrom(phone("2026-11-20"), f.everyday))
	if got := f.billAlerts(f.jordan); len(got) != 0 {
		t.Fatalf("before it is due: %+v", got)
	}
	f.today("2026-11-20")
	if got := f.billAlerts(f.jordan); len(got) != 0 {
		t.Fatalf("on its day: %+v", got)
	}
	f.today("2026-12-22")
	for _, who := range []money.PersonID{f.jordan, f.casey} {
		got := f.billAlerts(who)
		if len(got) != 2 {
			t.Fatalf("person %d has %d alerts, want one for each month", who, len(got))
		}
		for i, on := range []string{"2026-11-20", "2026-12-20"} {
			if a := got[i]; a.Name != "Phone" || !a.On.Equal(day(on)) || a.Amount != 6500 || *a.BillID != b.ID || a.AccountID == nil ||
				*a.AccountID != f.everyday || a.AccountName != "Everyday" || a.GroupID != nil || a.EntryID != nil {
				t.Fatalf("alert = %+v", a)
			}
		}
	}
	if got := f.billAlerts(f.riley); len(got) != 0 {
		t.Fatalf("view only: %+v", got)
	}
	f.linkDue(f.jordan, f.tx(f.everyday, "2026-11-20", -6500, "PHONE CO"), b.ID, "2026-11-20")
	_, err := f.changeDue(f.jordan, b.ID, "2026-12-20", accounts.DueInput{Closed: ptr(true)})
	f.check(err)
	if got := f.billAlerts(f.jordan); len(got) != 0 {
		t.Fatalf("paid and closed: %+v", got)
	}
}

// TestAttentionBillWithoutAnAccount: only its owner is told.
func TestAttentionBillWithoutAnAccount(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.share(f.everyday, f.casey, accounts.RightsEdit)
	f.addBill(f.jordan, plumber("2026-11-20"))
	f.today("2026-11-21")
	if got := f.billAlerts(f.jordan); len(got) != 1 || got[0].AccountID != nil || got[0].AccountName != "" {
		t.Fatalf("Jordan's = %+v", got)
	}
	if got := f.billAlerts(f.casey); len(got) != 0 {
		t.Fatalf("Casey's = %+v", got)
	}
}

// TestAttentionOverdueSplitBill: the payer alone gets the alert, also when
// others own the bill or see its account.
func TestAttentionOverdueSplitBill(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.share(f.everyday, f.riley, accounts.RightsEdit)
	b := f.addBill(f.jordan, f.shared(f.paidFrom(phone("2026-11-20"), f.everyday)))
	f.today("2026-11-22")
	entry := f.entryAt(b.ID, "2026-11-20")
	got := f.billAlerts(f.jordan)
	if len(got) != 1 || got[0].Name != "Phone" || got[0].Amount != 6500 || *got[0].BillID != b.ID || *got[0].GroupID != f.group ||
		*got[0].EntryID != entry.ID || got[0].AccountID != nil {
		t.Fatalf("the payer's = %+v", got)
	}
	for _, who := range []money.PersonID{f.casey, f.riley} {
		if got := f.billAlerts(who); len(got) != 0 {
			t.Fatalf("person %d has %+v", who, got)
		}
	}
	// The next due date's payer is Casey, though Jordan owns the bill.
	in := f.halves("2026-11-20")
	in.Payer = f.casey
	f.split(f.jordan, b.ID, in)
	_, err := f.changeDue(f.jordan, b.ID, "2026-11-20", accounts.DueInput{Closed: ptr(true)})
	f.check(err)
	f.today("2026-12-22")
	_, err = f.sp.GenerateDue(f.ctx)
	f.check(err)
	if got := f.billAlerts(f.casey); len(got) != 1 || !got[0].On.Equal(day("2026-12-20")) {
		t.Fatalf("Casey's = %+v", got)
	}
	if got := f.billAlerts(f.jordan); len(got) != 0 {
		t.Fatalf("the owner's = %+v", got)
	}
	_, err = f.changeDue(f.casey, b.ID, "2026-12-20", accounts.DueInput{Actual: cents(6500)})
	f.check(err)
	if got := f.billAlerts(f.casey); len(got) != 0 {
		t.Fatalf("paid: %+v", got)
	}
}

// TestAttentionBillBeforeItsSplit: what was due before a split is the owner's,
// not the payer's.
func TestAttentionBillBeforeItsSplit(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.share(f.everyday, f.riley, accounts.RightsEdit)
	b := f.addBill(f.jordan, f.paidFrom(phone("2026-11-20"), f.everyday))
	in := f.halves("2026-12-01")
	in.Payer = f.casey
	f.split(f.jordan, b.ID, in)
	f.today("2026-11-22")
	if got := f.billAlerts(f.jordan); len(got) != 1 || got[0].GroupID != nil {
		t.Fatalf("the owner's = %+v", got)
	}
	for _, who := range []money.PersonID{f.casey, f.riley} {
		if got := f.billAlerts(who); len(got) != 0 {
			t.Fatalf("person %d has %+v", who, got)
		}
	}
}

// TestAttentionNamesADueDateOnce: the payment of a card has the alert of its
// amount due, and no second one for its bill.
func TestAttentionNamesADueDateOnce(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.today("2026-12-05")
	f.days(f.jordan, 1, 15)
	card := f.card(f.jordan, "Visa", 10)
	f.balance(card, "2026-12-01", -30000)
	if f.billOf(card) == 0 {
		t.Fatal("the card's payment has no bill")
	}
	f.today("2026-12-12")
	if a := f.one(f.jordan, accounts.KindAttentionDue); a.Level != accounts.LevelAlert || *a.AccountID != card {
		t.Fatalf("due alert = %+v", a)
	}
	if got := f.billAlerts(f.jordan); len(got) != 0 {
		t.Fatalf("a second alert: %+v", got)
	}
}

// TestAttentionTellsDueDatesApart: two due dates of one bill moved to one day
// are two alerts, each with its scheduled date.
func TestAttentionTellsDueDatesApart(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.addBill(f.jordan, f.paidFrom(phone("2026-11-20"), f.everyday))
	f.today("2026-12-22")
	on := day("2026-12-20")
	_, err := f.changeDue(f.jordan, b.ID, "2026-11-20", accounts.DueInput{On: &on})
	f.check(err)
	got := f.billAlerts(f.jordan)
	if len(got) != 2 {
		t.Fatalf("alerts = %+v", got)
	}
	for i, want := range []string{"2026-11-20", "2026-12-20"} {
		if a := got[i]; !a.On.Equal(on) || a.ScheduledOn == nil || !a.ScheduledOn.Equal(day(want)) {
			t.Fatalf("alert %d = %+v, want the one of %s", i, a, want)
		}
	}
}

// queryCount counts the statements a pool runs.
type queryCount struct{ n atomic.Int64 }

func (c *queryCount) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.n.Add(1)
	return ctx
}

func (c *queryCount) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// TestAttentionReadsOnlyOpenBills: bills with nothing left to pay, and bills
// of others, add no statements to a person's alerts.
func TestAttentionReadsOnlyOpenBills(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	var c queryCount
	cfg := f.db.Config()
	cfg.ConnConfig.Tracer = &c
	db, err := pgxpool.NewWithConfig(f.ctx, cfg)
	f.check(err)
	t.Cleanup(db.Close)
	svc := accounts.NewService(db, f.box, &simplefin.Client{}, time.UTC, f.clk.now).
		WithSplits(splits.NewService(db, time.UTC, f.clk.now))
	statements := func(who money.PersonID) int64 {
		t.Helper()
		before := c.n.Load()
		_, err := svc.NeedsAttention(f.ctx, who)
		f.check(err)
		return c.n.Load() - before
	}
	f.today("2027-03-01")
	jordan, casey := statements(f.jordan), statements(f.casey)
	f.today("2026-11-15")
	once := f.addBill(f.jordan, f.paidFrom(plumber("2026-11-16"), f.everyday))
	stopped := f.addBill(f.jordan, phone("2026-11-17"))
	f.today("2026-11-20")
	for id, on := range map[int64]string{once.ID: "2026-11-16", stopped.ID: "2026-11-17"} {
		_, err := f.changeDue(f.jordan, id, on, accounts.DueInput{Closed: ptr(true)})
		f.check(err)
	}
	f.check(f.svc.StopBill(f.ctx, f.jordan, stopped.ID))
	f.today("2027-03-01")
	if got := statements(f.jordan); got != jordan {
		t.Errorf("%d statements with two bills that are over, want %d", got, jordan)
	}
	f.addBill(f.jordan, phone("2027-01-20"))
	if got := f.billAlerts(f.jordan); len(got) != 2 {
		t.Fatalf("Jordan's = %+v", got)
	}
	if got := statements(f.casey); got != casey {
		t.Errorf("%d statements for Casey with Jordan's bill overdue, want %d", got, casey)
	}
}

// jointDay is a panel of Jordan's and Riley's joint account, and Jordan's own.
func (f *linkFixture) jointDay() (joint int64) {
	f.t.Helper()
	f.today("2026-12-16")
	joint = f.syncedAccount(f.jordan, accounts.KindChecking, "Joint")
	f.share(joint, f.riley, accounts.RightsEdit)
	f.days(f.jordan, 1, 15)
	f.days(f.riley, 1, 15)
	f.balance(f.everyday, "2026-12-16", 100000)
	f.balance(joint, "2026-12-16", 100000)
	f.check(f.svc.SetBudget(f.ctx, f.jordan, []money.PersonID{f.jordan}, nil, &f.everyday))
	return joint
}

// TestKeptEntryStaysOnItsPanel: an entry with an amount typed in stays, after
// its split ends, on the account the payer picked for that split, also when
// another split runs, until that account cannot pay any more.
func TestKeptEntryStaysOnItsPanel(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	joint := f.jointDay()
	b := f.addBill(f.jordan, f.shared(f.paidFrom(utilities("2026-12-21"), joint)))
	_, err := f.changeDue(f.jordan, b.ID, "2026-12-21", accounts.DueInput{Actual: cents(14000)})
	f.check(err)
	onJoint := func(when string) {
		t.Helper()
		fd := f.financeDay(f.jordan, "")
		want := []payRow{{Kind: accounts.PayBill, On: "2026-12-21", Name: "City Utilities", Amount: 14000, Share: 8400, Covered: true}}
		if got := payRows(f.panelDay(fd, f.jordan, f.riley).ToPay); !slices.Equal(got, want) {
			t.Fatalf("%s: the joint panel = %+v, want %+v", when, got, want)
		}
		if got := f.panelDay(fd, f.jordan).ToPay; len(got) != 0 {
			t.Fatalf("%s: Jordan's own panel = %+v", when, payRows(got))
		}
		agree(t, fd)
		// Riley is outside the group, and sees one only while it is to pay.
		if got := payRows(f.panelDay(f.financeDay(f.riley, ""), f.jordan, f.riley).ToPay); len(got) != 0 {
			t.Fatalf("%s: Riley's = %+v", when, got)
		}
	}
	onJoint("while it is split")
	_, err = f.svc.EndBillSplit(f.ctx, f.jordan, b.ID)
	f.check(err)
	onJoint("after the split")
	f.split(f.jordan, b.ID, f.cabin("2027-01-21", f.jordan))
	f.check(f.svc.SetSplitPaidFrom(f.ctx, f.jordan, b.ID, &f.everyday))
	onJoint("with a later split on another account")

	f.must(f.svc.UpdateAccount(f.ctx, f.jordan, joint, accounts.AccountUpdate{Hidden: ptr(true)}))
	if got := payRows(f.panelDay(f.financeDay(f.jordan, ""), f.jordan).ToPay); len(got) != 1 || got[0].Amount != 14000 {
		t.Fatalf("with the account hidden = %+v", got)
	}
}

// billMoney is what a panel counts for one bill due on 2026-12-21: the items of
// step 3 and the look-ahead's money out for it on 2026-12-16, and Bills and
// Spending once that period is over.
type billMoney struct {
	Items              int
	Ahead              money.Cents
	Bills, Spending    money.Cents
	Covered, PaysWhole bool
}

func (f *linkFixture) billMoney(bill int64, whole money.Cents, members ...money.PersonID) billMoney {
	f.t.Helper()
	fd := f.financeDay(f.jordan, "")
	p := f.panelDay(fd, members...)
	var m billMoney
	for _, it := range p.ToPay {
		if it.BillID == nil || *it.BillID != bill {
			f.t.Fatalf("to pay = %+v", payRows(p.ToPay))
		}
		m.Items++
		m.Covered, m.PaysWhole = it.Covered, it.Amount == whole
	}
	for _, it := range aheadOf(p, bill) {
		if it.On.Before(day("2027-01-01")) {
			m.Ahead += it.Amount
		}
	}
	agree(f.t, fd)
	f.today("2027-01-02")
	sum := f.panelDay(f.financeDay(f.jordan, ""), members...).Summary
	m.Bills, m.Spending = sum.Bills, sum.Spending
	f.today("2026-12-16")
	return m
}

// TestUnlinkedBillCountsOnce: a payment moves a due date from the look-ahead to
// Bills. An unlink moves it back, split or not, with the transaction as spending.
func TestUnlinkedBillCountsOnce(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		share         bool
		before, after money.Cents // Bills in the period, unpaid and paid
	}{
		"private": {false, 0, 13840},
		"split":   {true, 8304, 8304},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			joint := f.jointDay()
			in := f.paidFrom(utilities("2026-12-21"), joint)
			if c.share {
				in = f.shared(in)
			}
			b := f.addBill(f.jordan, in)
			tx := f.tx(joint, "2026-12-16", -13840, "CITY UTILITIES")
			open := billMoney{Items: 1, Ahead: -13840, Bills: c.before, Spending: 13840, PaysWhole: true}
			if got := f.billMoney(b.ID, 13840, f.jordan, f.riley); got != open {
				t.Fatalf("before = %+v, want %+v", got, open)
			}
			f.linkDue(f.jordan, tx, b.ID, "2026-12-21")
			paid := billMoney{Items: 1, Bills: c.after, Covered: true, PaysWhole: true}
			if got := f.billMoney(b.ID, 13840, f.jordan, f.riley); got != paid {
				t.Fatalf("paid = %+v, want %+v", got, paid)
			}
			f.check(f.svc.Unlink(f.ctx, f.jordan, tx))
			if got := f.billMoney(b.ID, 13840, f.jordan, f.riley); got != open {
				t.Fatalf("after the unlink = %+v, want %+v", got, open)
			}
		})
	}
}

// TestBillPaidByHandIsCovered: a due date that a person marked paid, with a typed
// amount or Paid another way, is covered and takes nothing off the cash any more.
// Its share still counts under Bills. Undone, it is owed once again.
func TestBillPaidByHandIsCovered(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		pay, undo accounts.DueInput
		amount    money.Cents
	}{
		"typed amount":     {accounts.DueInput{Actual: ptr[money.Cents](13000)}, accounts.DueInput{ClearActual: ptr(true)}, 13000},
		"Paid another way": {accounts.DueInput{Closed: ptr(true)}, accounts.DueInput{Closed: ptr(false)}, 13840},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			joint := f.jointDay()
			b := f.addBill(f.jordan, f.shared(f.paidFrom(utilities("2026-12-21"), joint)))
			// The panel's cash on the next finance day, and what is safe to spend.
			cash := func() [2]money.Cents {
				t.Helper()
				p := f.panelDay(f.financeDay(f.jordan, ""), f.jordan, f.riley)
				return [2]money.Cents{pointAt(t, p.LookAhead.Points, "2027-01-01").Balance, p.After.Balance}
			}
			open := billMoney{Items: 1, Ahead: -13840, Bills: 8304, PaysWhole: true}
			check := func(when string, whole money.Cents, want billMoney, left money.Cents) {
				t.Helper()
				if got := f.billMoney(b.ID, whole, f.jordan, f.riley); got != want {
					t.Fatalf("%s = %+v, want %+v", when, got, want)
				}
				if got := cash(); got != [2]money.Cents{left, left} {
					t.Fatalf("%s, the cash = %v, want %d", when, got, left)
				}
			}
			check("unpaid", 13840, open, 100000-13840)
			f.must(f.changeDue(f.jordan, b.ID, "2026-12-21", c.pay))
			check("paid", c.amount, billMoney{Items: 1, Bills: c.amount * 6 / 10, Covered: true, PaysWhole: true}, 100000)
			f.must(f.changeDue(f.jordan, b.ID, "2026-12-21", c.undo))
			check("undone", 13840, open, 100000-13840)
		})
	}
}

// TestBillCountsOnceAfterItsSplit: when a split ends, an unpaid due date is the
// owner's alone and a paid one stays the group's, each counted once.
func TestBillCountsOnceAfterItsSplit(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (*linkFixture, int64, int64) {
		f := newLinkFixture(t)
		joint := f.jointDay()
		return f, joint, f.addBill(f.jordan, f.shared(f.paidFrom(utilities("2026-12-21"), joint))).ID
	}
	end := func(f *linkFixture, id int64) {
		f.t.Helper()
		_, err := f.svc.EndBillSplit(f.ctx, f.jordan, id)
		f.check(err)
	}
	t.Run("unpaid", func(t *testing.T) {
		f, _, id := setup(t)
		end(f, id)
		// The owner's own pick is the joint account too.
		if got, want := f.billMoney(id, 13840, f.jordan, f.riley), (billMoney{Items: 1, Ahead: -13840, PaysWhole: true}); got != want {
			t.Fatalf("the joint panel = %+v, want %+v", got, want)
		}
		if got := f.billMoney(id, 13840, f.jordan); got != (billMoney{}) {
			t.Fatalf("Jordan's own panel = %+v", got)
		}
	})
	t.Run("paid", func(t *testing.T) {
		f, joint, id := setup(t)
		f.linkDue(f.jordan, f.tx(joint, "2026-12-16", -13840, "CITY UTILITIES"), id, "2026-12-21")
		end(f, id)
		if got, want := f.billMoney(id, 13840, f.jordan, f.riley), (billMoney{Items: 1, Bills: 8304, Covered: true, PaysWhole: true}); got != want {
			t.Fatalf("the joint panel = %+v, want %+v", got, want)
		}
		if got := f.billMoney(id, 13840, f.jordan); got != (billMoney{}) {
			t.Fatalf("Jordan's own panel = %+v", got)
		}
	})
}

// stoppedAhead is Jordan's monthly bill from 2026-12-20, split with House from
// 2027-03-01 on. Casey, who sees only the split, stopped it on 2026-12-16, so it
// stops on the split's first due date, 2027-03-20. December is closed.
func stoppedAhead(t *testing.T) (*linkFixture, int64) {
	f := newLinkFixture(t)
	f.today("2026-12-16")
	f.days(f.jordan, 1, 15)
	b := f.addBill(f.jordan, f.paidFrom(phone("2026-12-20"), f.everyday))
	f.split(f.jordan, b.ID, f.halves("2027-03-01"))
	f.check(f.svc.StopBill(f.ctx, f.casey, b.ID))
	_, err := f.changeDue(f.jordan, b.ID, "2026-12-20", accounts.DueInput{Closed: ptr(true)})
	f.check(err)
	return f, b.ID
}

// storedDues returns the scheduled dates of the bill's rows, deleted ones
// too, each with " entry" when it has a split entry.
func (f *linkFixture) storedDues(bill int64) []string {
	f.t.Helper()
	rows, err := f.db.Query(f.ctx, `select d.scheduled_on::text || case when e.id is null then '' else ' entry' end
		from bill_dues d left join split_entries e on e.bill_due_id = d.id where d.bill_id = $1 order by d.scheduled_on`, bill)
	f.check(err)
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	f.check(err)
	return out
}

// TestAttentionUntilABillStops: the owner's due dates before a stop still to
// come are overdue like any other, whether or not they are stored yet.
func TestAttentionUntilABillStops(t *testing.T) {
	t.Parallel()
	f, id := stoppedAhead(t)
	f.today("2027-01-22")
	overdue := func(want ...string) {
		t.Helper()
		var got []string
		for _, a := range f.billAlerts(f.jordan) {
			got = append(got, a.On.Format(time.DateOnly))
		}
		if !slices.Equal(got, want) {
			t.Fatalf("alerts for %v, want %v", got, want)
		}
		got = nil
		for _, it := range f.panelDay(f.financeDay(f.jordan, ""), f.jordan).ToPay {
			if *it.BillID == id && it.Overdue {
				got = append(got, it.On.Format(time.DateOnly))
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("overdue on the finance day %v, want %v", got, want)
		}
	}
	overdue("2027-01-20")
	f.moveTo("2027-01-22")
	overdue("2027-01-20")
	f.moveTo("2027-05-22")
	overdue("2027-01-20", "2027-02-20")
	if got := f.billAlerts(f.casey); len(got) != 0 {
		t.Fatalf("Casey's = %+v", got)
	}
}

// TestDueDatesUntilABillStops: the generator stores each due date before the stop
// once, and no split entry.
func TestDueDatesUntilABillStops(t *testing.T) {
	t.Parallel()
	december, january, february := "2026-12-20", "2027-01-20", "2027-02-20"
	stored := func(f *linkFixture, id int64, today string, want ...string) {
		f.t.Helper()
		for range 2 {
			f.moveTo(today)
			if got := f.storedDues(id); !slices.Equal(got, want) {
				f.t.Fatalf("on %s: %v, want %v", today, got, want)
			}
		}
	}
	t.Run("each month", func(t *testing.T) {
		f, id := stoppedAhead(t)
		stored(f, id, "2027-01-02", december, january)
		stored(f, id, "2027-02-02", december, january, february)
		stored(f, id, "2027-03-02", december, january, february)
		// Nothing is left to make, so the generator leaves the bill alone.
		made := f.scalar(`select made_through - date '2027-01-01' from bills where id = $1`, id)
		stored(f, id, "2027-06-02", december, january, february)
		if got := f.scalar(`select made_through - date '2027-01-01' from bills where id = $1`, id); got != made {
			t.Fatalf("the generator still makes a bill that is over: %d, was %d", got, made)
		}
	})
	t.Run("the server was down", func(t *testing.T) {
		f, id := stoppedAhead(t)
		stored(f, id, "2027-05-02", december, january, february)
	})
	t.Run("deleted", func(t *testing.T) {
		f, id := stoppedAhead(t)
		f.moveTo("2027-01-02")
		f.exec(`update bill_dues set deleted_at = now() where bill_id = $1 and scheduled_on = '2027-01-20'`, id)
		stored(f, id, "2027-02-02", december, january, february)
		if n := f.count(`bill_dues where bill_id = $1 and deleted_at is not null`, id); n != 1 {
			t.Fatalf("%d deleted due dates, want 1", n)
		}
	})
	t.Run("the owner stops it too", func(t *testing.T) {
		f, id := stoppedAhead(t)
		f.moveTo("2027-01-10")
		f.check(f.svc.StopBill(f.ctx, f.jordan, id))
		stored(f, id, "2027-04-02", december)
	})
	t.Run("the split ends", func(t *testing.T) {
		f, id := stoppedAhead(t)
		f.endSplit(id)
		stored(f, id, "2027-05-02", december, january, february)
	})
	t.Run("split again before the stop", func(t *testing.T) {
		f, id := stoppedAhead(t)
		f.endSplit(id)
		f.split(f.jordan, id, f.halves("2027-01-20"))
		stored(f, id, "2027-01-02", december, january+" entry")
		// February's is stored in January's last week, and gets its entry in February.
		stored(f, id, "2027-02-02", december, january+" entry", february+" entry")
		stored(f, id, "2027-05-02", december, january+" entry", february+" entry")
	})
	t.Run("stored a week ahead of its month", func(t *testing.T) {
		f := newLinkFixture(t)
		f.today("2026-12-16")
		b := f.addBill(f.jordan, phone("2027-01-03"))
		f.split(f.jordan, b.ID, f.halves("2027-02-03"))
		f.check(f.svc.StopBill(f.ctx, f.casey, b.ID))
		f.endSplit(b.ID)
		f.split(f.jordan, b.ID, f.halves("2027-01-03"))
		stored(f, b.ID, "2026-12-30", "2027-01-03")
		stored(f, b.ID, "2027-01-01", "2027-01-03 entry")
		stored(f, b.ID, "2027-03-01", "2027-01-03 entry")
	})
	t.Run("stored a week ahead, and the server was down until after the stop", func(t *testing.T) {
		f := newLinkFixture(t)
		f.today("2026-12-30")
		b := f.addBill(f.jordan, phone("2027-01-03"))
		f.split(f.jordan, b.ID, f.halves("2027-01-03"))
		stored(f, b.ID, "2026-12-30", "2027-01-03")
		f.exec(`update bills set stopped_on = '2027-01-05' where id = $1`, b.ID)
		stored(f, b.ID, "2027-03-01", "2027-01-03 entry")
	})
}

// TestStoppedSplitHoldsNothingBack: a bill that stops where its split starts
// makes no entries, so its bill type can be archived. One that still makes some
// holds it until the stop.
func TestStoppedSplitHoldsNothingBack(t *testing.T) {
	t.Parallel()
	f, _ := stoppedAhead(t)
	f.check(f.sp.ArchiveBillType(f.ctx, f.jordan, f.group, f.electric))

	f, id := stoppedAhead(t)
	f.endSplit(id)
	f.split(f.jordan, id, f.halves("2027-01-20"))
	if err := f.sp.ArchiveBillType(f.ctx, f.jordan, f.group, f.electric); !errors.As(err, new(*splits.ConflictError)) {
		t.Fatalf("archive with two months to split = %v", err)
	}
	f.moveTo("2027-03-22")
	f.check(f.sp.ArchiveBillType(f.ctx, f.jordan, f.group, f.electric))
}
