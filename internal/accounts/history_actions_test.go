package accounts_test

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/origin"
)

func rec(t *testing.T, raw json.RawMessage, key string) any {
	t.Helper()
	if raw == nil {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("record %s: %v", raw, err)
	}
	return m[key]
}

func (f *fixture) profile(who money.PersonID) []accounts.HistoryEntry {
	f.t.Helper()
	h, err := f.svc.ProfileHistory(f.ctx, who, 0, 50, true)
	f.check(err)
	return h
}

func TestSetFinanceDaysRecordsHistory(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan := f.person("Jordan")
	f.check(f.svc.SetFinanceDays(origin.WithAI(f.ctx), jordan, []int{15, 1}))
	h := f.profile(jordan)
	if len(h) != 1 || h[0].Action != "financedays.set" || h[0].ActorID == nil || *h[0].ActorID != jordan || !h[0].ViaAI {
		t.Fatalf("history = %+v", h)
	}
	if h[0].ActorName != "Jordan" {
		t.Fatalf("actor name = %q", h[0].ActorName)
	}
	if string(h[0].Before) != `{"days": []}` || string(h[0].After) != `{"days": [1, 15]}` {
		t.Fatalf("before %s after %s", h[0].Before, h[0].After)
	}
	f.check(f.svc.SetFinanceDays(f.ctx, jordan, []int{1, 15}))
	if n := len(f.profile(jordan)); n != 1 {
		t.Fatalf("setting the same days wrote a record: %d rows", n)
	}
}

func TestAIAccessRoundTrip(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan := f.person("Jordan")
	got, err := f.svc.AIAccess(f.ctx, jordan)
	if err != nil || got != (accounts.AIAccess{}) {
		t.Fatalf("default = %+v, %v", got, err)
	}
	f.check(f.svc.SetAIAccess(f.ctx, jordan, accounts.AIAccess{Access: true, Changes: true}))
	f.check(f.svc.SetAIAccess(f.ctx, jordan, accounts.AIAccess{Access: false, Changes: true}))
	got, err = f.svc.AIAccess(f.ctx, jordan)
	if err != nil || got != (accounts.AIAccess{Access: false, Changes: true}) {
		t.Fatalf("after turning access off = %+v, %v", got, err)
	}
	h := f.profile(jordan)
	if len(h) != 2 || h[0].Action != "aiaccess.set" || h[1].Action != "aiaccess.set" {
		t.Fatalf("history = %+v", h)
	}
	if rec(t, h[0].Before, "access") != true || rec(t, h[0].After, "access") != false || rec(t, h[0].After, "changes") != true {
		t.Fatalf("newest: before %s after %s", h[0].Before, h[0].After)
	}
	f.check(f.svc.SetAIAccess(f.ctx, jordan, accounts.AIAccess{Access: false, Changes: true}))
	if n := len(f.profile(jordan)); n != 2 {
		t.Fatalf("setting the same switches wrote a record: %d rows", n)
	}
	if err := f.svc.SetAIAccess(f.ctx, 0, accounts.AIAccess{}); !isNotFound(err) {
		t.Fatalf("no person: %v", err)
	}
}

func TestProfileHistoryIsPrivate(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	f.check(f.svc.SetFinanceDays(f.ctx, jordan, []int{5}))
	if h := f.profile(casey); len(h) != 0 {
		t.Fatalf("Casey sees %+v", h)
	}
	f.check(f.svc.SetFinanceDays(f.ctx, casey, []int{9}))
	h := f.profile(jordan)
	if len(h) != 1 || rec(t, h[0].After, "days").([]any)[0] != float64(5) {
		t.Fatalf("Jordan sees %+v", h)
	}
}

func TestProfileHistoryPages(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan := f.person("Jordan")
	for _, d := range []int{1, 2, 3} {
		f.check(f.svc.SetFinanceDays(f.ctx, jordan, []int{d}))
	}
	first, err := f.svc.ProfileHistory(f.ctx, jordan, 0, 2, true)
	f.check(err)
	if len(first) != 2 || first[0].ID < first[1].ID {
		t.Fatalf("first page = %+v", first)
	}
	next, err := f.svc.ProfileHistory(f.ctx, jordan, first[1].ID, 2, true)
	f.check(err)
	if len(next) != 1 {
		t.Fatalf("second page = %+v", next)
	}
	var ve *accounts.ValidationError
	if _, err := f.svc.ProfileHistory(f.ctx, jordan, 0, 0, true); !asValidation(err, &ve) {
		t.Fatalf("limit 0: %v", err)
	}
}

func asValidation(err error, target **accounts.ValidationError) bool {
	for err != nil {
		if v, ok := err.(*accounts.ValidationError); ok {
			*target = v
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

func TestCommentHistoryOmitsBody(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan := f.person("Jordan")
	acct, tx := f.synced(jordan, "Everyday")
	_, err := f.svc.Comment(origin.WithAI(f.ctx), jordan, tx, "secret remark about coffee")
	f.check(err)
	h, err := f.svc.History(f.ctx, jordan, acct)
	f.check(err)
	e := h[len(h)-1]
	if e.Action != "comment.added" || !e.ViaAI || e.ActorID == nil || *e.ActorID != jordan {
		t.Fatalf("history = %+v", h)
	}
	if rec(t, e.After, "transactionId") != float64(tx) || rec(t, e.After, "description") != "Coffee" || e.Before != nil {
		t.Fatalf("before %s after %s", e.Before, e.After)
	}
	if s := string(e.After) + string(e.Before); json.Valid(e.After) && contains(s, "secret") {
		t.Fatalf("record holds the comment text: %s", s)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestRejectRecordsHistory(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan := f.mortgageLoan()
	f.moveTo("2026-12-03")
	tx := f.tx(f.everyday, "2026-12-01", -180000, "MORTGAGE PMT")
	f.suggestRun(f.jordan)
	s := f.only(f.jordan, tx)
	f.check(f.svc.Reject(origin.WithAI(f.ctx), f.jordan, s.ID))
	h, err := f.svc.History(f.ctx, f.jordan, f.everyday)
	f.check(err)
	e := h[len(h)-1]
	if e.Action != "suggestion.rejected" || e.ActorID == nil || *e.ActorID != f.jordan || !e.ViaAI {
		t.Fatalf("history = %+v", h)
	}
	if rec(t, e.After, "transactionId") != float64(tx) || rec(t, e.After, "description") != "MORTGAGE PMT" {
		t.Fatalf("after %s", e.After)
	}
	_ = loan
}

func TestAutoConfirmRecordsHistoryForAccounts(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	loan := f.mortgageLoan()
	f.exec(`insert into auto_confirm (person_id, target_kind, target_id, streak) values ($1, 'account', $2, 3)`, int64(f.jordan), loan)
	f.check(f.svc.SetAutoConfirm(origin.WithAI(f.ctx), f.jordan, accounts.AutoAccount, loan, true))
	h, err := f.svc.History(f.ctx, f.jordan, loan)
	f.check(err)
	e := h[len(h)-1]
	if e.Action != "autoconfirm.set" || e.ActorID == nil || *e.ActorID != f.jordan || !e.ViaAI ||
		rec(t, e.Before, "on") != false || rec(t, e.After, "on") != true {
		t.Fatalf("history = %+v", e)
	}
	n := len(h)
	f.check(f.svc.SetAutoConfirm(f.ctx, f.jordan, accounts.AutoAccount, loan, true))
	if h, _ = f.svc.History(f.ctx, f.jordan, loan); len(h) != n {
		t.Fatal("setting the same value wrote a record")
	}
	f.check(f.svc.SetAutoConfirm(f.ctx, f.jordan, accounts.AutoAccount, loan, false))
	if h, _ = f.svc.History(f.ctx, f.jordan, loan); len(h) != n+1 || rec(t, h[n].After, "on") != false {
		t.Fatalf("turning off: %+v", h)
	}
}

func TestAutoConfirmRecordsHistoryForBills(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	r := f.mortgage()
	f.exec(`insert into auto_confirm (person_id, target_kind, target_id, streak) values ($1, 'bill', $2, 3)`, int64(f.jordan), r)
	f.check(f.svc.SetAutoConfirm(f.ctx, f.jordan, accounts.AutoBill, r, true))
	var kind string
	var actor int64
	var before, after string
	var ai bool
	err := f.db.QueryRow(f.ctx, `select kind, actor_id, before::text, after::text, via_ai from history
		where group_id = $1 and kind = 'autoconfirm.set'`, f.group).Scan(&kind, &actor, &before, &after, &ai)
	f.check(err)
	if actor != int64(f.jordan) || ai || before != `{"on": false, "payee": "Mortgage", "recurringBillId": `+strconv.FormatInt(r, 10)+`}` ||
		after != `{"on": true, "payee": "Mortgage", "recurringBillId": `+strconv.FormatInt(r, 10)+`}` {
		t.Fatalf("actor %d before %s after %s", actor, before, after)
	}
	f.check(f.svc.SetAutoConfirm(f.ctx, f.jordan, accounts.AutoBill, r, true))
	if n := f.scalar(`select count(*) from history where group_id = $1 and kind = 'autoconfirm.set'`, f.group); n != 1 {
		t.Fatalf("rows = %d, want 1", n)
	}
}

// TestProfileHistoryLeavesOutAIAccessUnlessAsked: a read that is not an app
// session leaves out aiaccess.set rows, and paging stays right.
func TestProfileHistoryLeavesOutAIAccessUnlessAsked(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan := f.person("Jordan")
	f.check(f.svc.SetFinanceDays(f.ctx, jordan, []int{1}))
	f.check(f.svc.SetAIAccess(f.ctx, jordan, accounts.AIAccess{Access: true, Changes: true}))
	f.check(f.svc.SetAIAccess(f.ctx, jordan, accounts.AIAccess{Access: false, Changes: true}))
	f.check(f.svc.SetFinanceDays(f.ctx, jordan, []int{2}))
	all, err := f.svc.ProfileHistory(f.ctx, jordan, 0, 50, true)
	f.check(err)
	if len(all) != 4 {
		t.Fatalf("with AI access: %d rows", len(all))
	}
	// A page of 2 holds two finance-day rows, not a short page.
	page, err := f.svc.ProfileHistory(f.ctx, jordan, 0, 2, false)
	f.check(err)
	if len(page) != 2 || page[0].Action != "financedays.set" || page[1].Action != "financedays.set" {
		t.Fatalf("without AI access: %+v", page)
	}
	rest, err := f.svc.ProfileHistory(f.ctx, jordan, page[1].ID, 2, false)
	f.check(err)
	if len(rest) != 0 {
		t.Fatalf("rest: %+v", rest)
	}
}
