package accounts_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
)

func (f *linkFixture) txList(who money.PersonID, acct int64) map[int64]accounts.Transaction {
	f.t.Helper()
	list, err := f.svc.Transactions(f.ctx, who, acct, nil)
	f.check(err)
	out := map[int64]accounts.Transaction{}
	for _, t := range list {
		out[t.ID] = t
	}
	return out
}

func summary(t accounts.Transaction, kind string) (accounts.LinkSummary, bool) {
	for _, l := range t.Links {
		if l.Kind == kind {
			return l, true
		}
	}
	return accounts.LinkSummary{}, false
}

// TestTransactionLinkSummaries: each transaction names its links. A bill's name
// and group show only to members of its group; another account's name and ID
// only to people who can see that account.
func TestTransactionLinkSummaries(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	visa := f.card(f.jordan, "Visa", 10)
	b := f.bill(f.jordan, "2026-11-10", 10000)
	billTx := f.tx(f.everyday, "2026-11-10", -12000, "UTILITY CO")
	payTx := f.tx(f.everyday, "2026-11-11", -5000, "VISA PAYMENT")
	inTx := f.tx(visa, "2026-11-12", 5000, "PAYMENT THANK YOU")
	plain := f.tx(f.everyday, "2026-11-12", -300, "COFFEE")
	f.check(f.linkEntry(f.jordan, billTx, b.ID))
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, payTx, visa, nil))
	f.share(f.everyday, f.casey, accounts.RightsView)
	f.share(f.everyday, f.riley, accounts.RightsView)

	mine := f.txList(f.jordan, f.everyday)
	if l, ok := summary(mine[billTx], "bill"); !ok || l.TargetName != "Utility Co" || l.GroupID == nil || *l.GroupID != f.group ||
		l.EntryID == nil || *l.EntryID != b.ID || l.BillID == nil || *l.BillID != *b.BillID ||
		l.ScheduledOn == nil || !l.ScheduledOn.Equal(day("2026-11-10")) || l.Automatic {
		t.Fatalf("owner bill summary = %+v", mine[billTx].Links)
	}
	if l, ok := summary(mine[payTx], "payment"); !ok || l.TargetName != "Visa" || l.TargetAccountID == nil || *l.TargetAccountID != visa {
		t.Fatalf("owner payment summary = %+v", mine[payTx].Links)
	}
	if l, ok := summary(mine[payTx], "transfer"); !ok || l.TargetName != "Visa" || l.TargetAccountID == nil || *l.TargetAccountID != visa {
		t.Fatalf("owner transfer summary = %+v", mine[payTx].Links)
	}
	if len(mine[plain].Links) != 0 || mine[plain].Links == nil {
		t.Fatalf("plain links = %#v, want an empty list", mine[plain].Links)
	}
	if l, ok := summary(f.txList(f.jordan, visa)[inTx], "transfer"); !ok || l.TargetName != "Everyday" {
		t.Fatalf("incoming half = %+v", f.txList(f.jordan, visa)[inTx].Links)
	}

	casey := f.txList(f.casey, f.everyday)
	if l, ok := summary(casey[billTx], "bill"); !ok || l.TargetName != "Utility Co" || l.GroupID == nil {
		t.Fatalf("member bill summary = %+v", casey[billTx].Links)
	}
	riley := f.txList(f.riley, f.everyday)
	if l, ok := summary(riley[billTx], "bill"); !ok || l.TargetName != "" || l.GroupID != nil || l.EntryID != nil || l.BillID != nil || l.ScheduledOn != nil {
		t.Fatalf("non-member bill summary = %+v", riley[billTx].Links)
	}
	for _, kind := range []string{"payment", "transfer"} {
		if l, ok := summary(riley[payTx], kind); !ok || l.TargetName != "" || l.TargetAccountID != nil {
			t.Fatalf("%s to an account Riley cannot see = %+v", kind, riley[payTx].Links)
		}
	}
}

// TestTransactionPage: pages run newest first, with a cursor after the last
// row, and since keeps only rows on or after a day.
func TestTransactionPage(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	var ids []int64
	for _, on := range []string{"2026-11-01", "2026-11-02", "2026-11-02", "2026-11-03", "2026-11-04"} {
		ids = append(ids, f.tx(f.everyday, on, -100, "X"))
	}
	page, next, err := f.svc.TransactionPage(f.ctx, f.jordan, f.everyday, nil, nil, nil, 2)
	f.check(err)
	if len(page) != 2 || page[0].ID != ids[4] || page[1].ID != ids[3] || next == nil {
		t.Fatalf("first page = %v next %v", page, next)
	}
	page, next, err = f.svc.TransactionPage(f.ctx, f.jordan, f.everyday, nil, nil, next, 2)
	f.check(err)
	if len(page) != 2 || page[0].ID != ids[2] || page[1].ID != ids[1] || next == nil {
		t.Fatalf("second page = %v next %v", page, next)
	}
	page, next, err = f.svc.TransactionPage(f.ctx, f.jordan, f.everyday, nil, nil, next, 2)
	f.check(err)
	if len(page) != 1 || page[0].ID != ids[0] || next != nil {
		t.Fatalf("last page = %v next %v", page, next)
	}
	since := day("2026-11-03")
	page, next, err = f.svc.TransactionPage(f.ctx, f.jordan, f.everyday, &since, nil, nil, 100)
	f.check(err)
	if len(page) != 2 || next != nil {
		t.Fatalf("since page = %v next %v", page, next)
	}
	until := day("2026-11-02")
	page, next, err = f.svc.TransactionPage(f.ctx, f.jordan, f.everyday, &until, &until, nil, 100)
	f.check(err)
	if len(page) != 2 || page[0].ID != ids[2] || page[1].ID != ids[1] || next != nil {
		t.Fatalf("one day's page = %v next %v", page, next)
	}
	if _, _, err := f.svc.TransactionPage(f.ctx, f.casey, f.everyday, nil, nil, nil, 2); !isNotFound(err) {
		t.Fatalf("no rights: %v", err)
	}
}

// TestPaymentLinks: anyone who can see the target sees its payments and the
// paying account's name. The transaction ID shows only to editors of the
// paying account.
func TestPaymentLinks(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	visa := f.card(f.jordan, "Visa", 10)
	payTx := f.tx(f.everyday, "2026-11-11", -5000, "VISA PAYMENT")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, payTx, visa, nil))
	f.share(visa, f.casey, accounts.RightsView)

	got, err := f.svc.PaymentLinks(f.ctx, f.jordan, visa)
	f.check(err)
	if len(got) != 1 || got[0].Amount != 5000 || got[0].AccountName != "Everyday" || got[0].Description != "VISA PAYMENT" ||
		!got[0].PostedOn.Equal(day("2026-11-11")) || got[0].TransactionID == nil || *got[0].TransactionID != payTx {
		t.Fatalf("owner = %+v", got)
	}
	got, err = f.svc.PaymentLinks(f.ctx, f.casey, visa)
	f.check(err)
	if len(got) != 1 || got[0].TransactionID != nil || got[0].AccountName != "Everyday" {
		t.Fatalf("viewer = %+v", got)
	}
	if _, err := f.svc.PaymentLinks(f.ctx, f.riley, visa); !isNotFound(err) {
		t.Fatalf("no rights: %v", err)
	}
	got, err = f.svc.PaymentLinks(f.ctx, f.jordan, f.everyday)
	f.check(err)
	if got == nil || len(got) != 0 {
		t.Fatalf("payments to checking = %#v, want an empty list", got)
	}
}

// TestEntryLinksTransactionIDOnlyForEditors: a group member sees an
// entry's links, but the transaction ID only when they can edit its account.
func TestEntryLinksTransactionIDOnlyForEditors(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.bill(f.jordan, "2026-11-10", 10000)
	tx := f.tx(f.everyday, "2026-11-10", -12000, "UTILITY CO")
	f.check(f.linkEntry(f.jordan, tx, b.ID))

	got := f.links(f.jordan, b.ID)
	if len(got) != 1 || got[0].TransactionID == nil || *got[0].TransactionID != tx || got[0].Amount != -12000 {
		t.Fatalf("owner = %+v", got)
	}
	got = f.links(f.casey, b.ID)
	if len(got) != 1 || got[0].TransactionID != nil || got[0].AccountName != "Everyday" {
		t.Fatalf("member = %+v", got)
	}
	f.share(f.everyday, f.casey, accounts.RightsView)
	got = f.links(f.casey, b.ID)
	if len(got) != 1 || got[0].TransactionID != nil {
		t.Fatalf("member with view rights = %+v", got)
	}
	if _, err := f.svc.ReadEntry(f.ctx, f.riley, f.group, b.ID); !isNotFound(err) {
		t.Fatalf("non-member: %v", err)
	}
}

// TestHistoryHidesGroupFromNonMembers: a link record keeps its group and bill
// IDs only for members of that group.
func TestHistoryHidesGroupFromNonMembers(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	b := f.bill(f.jordan, "2026-11-10", 10000)
	tx := f.tx(f.everyday, "2026-11-10", -12000, "UTILITY CO")
	f.check(f.linkEntry(f.jordan, tx, b.ID))
	f.share(f.everyday, f.casey, accounts.RightsView)
	f.share(f.everyday, f.riley, accounts.RightsView)

	linkAfter := func(who money.PersonID) map[string]any {
		h, err := f.svc.History(f.ctx, who, f.everyday)
		f.check(err)
		for _, e := range h {
			if e.Action == accounts.ActionLink {
				var m map[string]any
				f.check(json.Unmarshal(e.After, &m))
				return m
			}
		}
		t.Fatalf("no link row for %d", who)
		return nil
	}
	if m := linkAfter(f.casey); m["groupId"] == nil || m["entryId"] == nil || m["payee"] == nil || m["kind"] != "bill" {
		t.Fatalf("member sees %v", m)
	}
	if m := linkAfter(f.riley); m["groupId"] != nil || m["billId"] != nil || m["entryId"] != nil || m["payee"] != nil || m["kind"] != "bill" {
		t.Fatalf("non-member sees %v", m)
	}
}

// TestHistoryHidesOtherAccounts: a payment or transfer record in history
// names another account and its transaction only to someone who can see
// that account.
func TestHistoryHidesOtherAccounts(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	visa := f.card(f.jordan, "Visa", 10)
	savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Savings")
	payTx := f.tx(f.everyday, "2026-11-11", -5000, "VISA PAYMENT")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, payTx, visa, nil))
	outTx := f.tx(f.everyday, "2026-11-12", -2000, "TO SAVINGS")
	inTx := f.tx(savings, "2026-11-12", 2000, "FROM CHECKING")
	f.check(f.svc.LinkTransfer(f.ctx, f.jordan, outTx, inTx))
	f.share(f.everyday, f.casey, accounts.RightsView)
	f.share(visa, f.riley, accounts.RightsView)

	links := func(who money.PersonID, acct int64) map[string]map[string]any {
		h, err := f.svc.History(f.ctx, who, acct)
		f.check(err)
		out := map[string]map[string]any{}
		for _, e := range h {
			if e.Action == accounts.ActionLink {
				var m map[string]any
				f.check(json.Unmarshal(e.After, &m))
				out[m["kind"].(string)] = m
			}
		}
		return out
	}
	own := links(f.jordan, f.everyday)
	if own["payment"]["targetAccountId"] == nil || own["transfer"]["inTransactionId"] == nil ||
		own["payment"]["transactionId"] == nil || own["transfer"]["transactionId"] == nil {
		t.Fatalf("owner sees %v", own)
	}
	casey := links(f.casey, f.everyday)
	if p := casey["payment"]; p == nil || p["targetAccountId"] != nil || p["transactionId"] == nil {
		t.Fatalf("Casey's payment record = %v", p)
	}
	if tr := casey["transfer"]; tr == nil || tr["inTransactionId"] != nil || tr["transactionId"] == nil {
		t.Fatalf("Casey's transfer record = %v", tr)
	}
	riley := links(f.riley, visa)
	if p := riley["payment"]; p == nil || p["transactionId"] != nil || p["targetAccountId"] == nil || p["automatic"] != false {
		t.Fatalf("Riley's payment record on the card = %v", p)
	}
	// The transaction is named to whoever can see it, and to no one else.
	if p := casey["payment"]; p["description"] != "VISA PAYMENT" || p["amountCents"] != float64(-5000) {
		t.Errorf("Casey's payment has no name: %v", p)
	}
	if p := riley["payment"]; p["description"] != nil || p["amountCents"] != nil {
		t.Errorf("Riley reads a hidden transaction: %v", p)
	}
}

// TestConnectionsListsOwnWithNextSyncNow: a person sees only their own
// connections, with when Sync now may next run and how many runs are left.
func TestConnectionsListsOwnWithNextSyncNow(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	conn, err := f.svc.Connect(f.ctx, jordan, f.bank.SetupToken())
	f.check(err)
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)

	list, err := f.svc.Connections(f.ctx, jordan)
	f.check(err)
	if len(list) != 1 || list[0].ID != conn.ID || !list[0].Connected || !list[0].NextSyncNow.Equal(now) || list[0].SyncNowLeft != 10 || list[0].LastSyncedAt != nil {
		t.Fatalf("before sync = %+v", list)
	}
	if _, err := f.svc.SyncNow(f.ctx, jordan, conn.ID); err != nil {
		t.Fatal(err)
	}
	list, err = f.svc.Connections(f.ctx, jordan)
	f.check(err)
	if len(list) != 1 || !list[0].NextSyncNow.Equal(now.Add(15*time.Minute)) || list[0].SyncNowLeft != 9 || list[0].LastSyncedAt == nil {
		t.Fatalf("after sync = %+v", list)
	}
	other, err := f.svc.Connections(f.ctx, casey)
	f.check(err)
	if other == nil || len(other) != 0 {
		t.Fatalf("Casey sees %#v", other)
	}
	f.check(f.svc.Disconnect(f.ctx, jordan, conn.ID))
	list, err = f.svc.Connections(f.ctx, jordan)
	f.check(err)
	if len(list) != 1 || list[0].Connected || !list[0].NextSyncNow.IsZero() {
		t.Fatalf("disconnected = %+v", list)
	}
	if _, err := f.svc.Connections(f.ctx, 0); !isNotFound(err) {
		t.Fatalf("no person: %v", err)
	}
}

// TestSharesOwnerOnly: only the owner lists an account's shares.
func TestSharesOwnerOnly(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan, casey, riley := f.person("Jordan"), f.person("Casey"), f.person("Riley")
	a := f.manual(jordan, "Everyday")
	f.check(f.svc.Share(f.ctx, jordan, a.ID, casey, accounts.RightsEdit))
	f.check(f.svc.Share(f.ctx, jordan, a.ID, riley, accounts.RightsView))

	got, err := f.svc.Shares(f.ctx, jordan, a.ID)
	f.check(err)
	if len(got) != 2 || got[0].PersonID != casey || got[0].PersonName != "Casey" || got[0].Rights != accounts.RightsEdit ||
		got[1].PersonID != riley || got[1].Rights != accounts.RightsView {
		t.Fatalf("shares = %+v", got)
	}
	if _, err := f.svc.Shares(f.ctx, casey, a.ID); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("editor: %v", err)
	}
	stranger := f.person("Avery")
	if _, err := f.svc.Shares(f.ctx, stranger, a.ID); !isNotFound(err) {
		t.Fatalf("stranger: %v", err)
	}
}

// TestPaymentLinksInBalance: a payment linked to a manual account is in its
// balance as its own row, unless it is paired with a manually added payment on
// the account, which counts in its place. A synced account's bank sends its
// own payment rows, so none of its links are.
func TestPaymentLinksInBalance(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	card := f.manualOf(f.jordan, accounts.KindCard, "Store card", -100000, "2026-10-25")
	entry, err := f.svc.AddEntry(f.ctx, f.jordan, card, accounts.EntryInput{PostedOn: day("2026-11-05"), Amount: 30000, Description: "Payment"})
	f.check(err)
	paired := f.tx(f.everyday, "2026-11-04", -30000, "STORE CARD PAYMENT")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, paired, card, nil))
	if n := f.count(`transfer_pairs where in_transaction_id = $1`, entry.ID); n != 1 {
		t.Fatal("the manually added payment was not paired")
	}
	alone := f.tx(f.everyday, "2026-11-12", -4500, "STORE CARD ONLINE")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, alone, card, nil))

	got, err := f.svc.PaymentLinks(f.ctx, f.jordan, card)
	f.check(err)
	if len(got) != 2 || got[0].Amount != 4500 || !got[0].InBalance || got[1].Amount != 30000 || got[1].InBalance {
		t.Fatalf("manual card payments = %+v", got)
	}

	visa := f.visa()
	pay := f.tx(f.everyday, "2026-11-11", -5000, "VISA PAYMENT")
	f.check(f.svc.LinkPayment(f.ctx, f.jordan, pay, visa, nil))
	got, err = f.svc.PaymentLinks(f.ctx, f.jordan, visa)
	f.check(err)
	if len(got) != 1 || got[0].InBalance {
		t.Fatalf("synced card payments = %+v", got)
	}
}
