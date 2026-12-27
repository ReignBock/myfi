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
	"github.com/ReignBock/myfi/internal/budget"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/origin"
	"github.com/ReignBock/myfi/internal/splits"
)

func (f *linkFixture) panels(who money.PersonID) []accounts.Panel {
	f.t.Helper()
	p, err := f.svc.Panels(f.ctx, who)
	f.check(err)
	return p
}

// panelOf returns who's panel with exactly the given members, failing when
// there is none.
func (f *linkFixture) panelOf(who money.PersonID, members ...money.PersonID) accounts.Panel {
	f.t.Helper()
	slices.Sort(members)
	for _, p := range f.panels(who) {
		if slices.Equal(p.Members, members) {
			return p
		}
	}
	f.t.Fatalf("no panel %v for %d", members, who)
	return accounts.Panel{}
}

func panelAccountIDs(p accounts.Panel) []int64 {
	var out []int64
	for _, a := range p.Accounts {
		out = append(out, a.ID)
	}
	slices.Sort(out)
	return out
}

func cents(c money.Cents) *money.Cents { return &c }

func (f *linkFixture) budgetHistory(who money.PersonID, members ...money.PersonID) []accounts.HistoryEntry {
	f.t.Helper()
	h, err := f.svc.BudgetHistory(f.ctx, who, members, 0, 50)
	f.check(err)
	return h
}

func historyActions(h []accounts.HistoryEntry) []string {
	var out []string
	for _, e := range h {
		out = append(out, e.Action)
	}
	return out
}

func validationField(err error) string {
	var v *accounts.ValidationError
	if errors.As(err, &v) {
		return v.Field
	}
	return ""
}

// pay is a monthly pay source of $2,500 on the 1st from 2026-11-01, also when
// that is a weekend.
func pay(name string) accounts.PaySourceInput {
	return accounts.PaySourceInput{Name: name, Amount: 250000, Schedule: "monthly", Day1: 1, StartOn: day("2026-11-01"), ClosedDay: "keep"}
}

func TestPanelsGroupByMembers(t *testing.T) {
	f := newLinkFixture(t)
	checking := f.everyday
	savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Savings")
	f.share(savings, f.casey, accounts.RightsEdit)
	joint := f.syncedAccount(f.jordan, accounts.KindChecking, "Joint")
	f.share(joint, f.casey, accounts.RightsEdit)
	f.share(joint, f.riley, accounts.RightsView)
	caseys := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking")
	// Hidden and non-dollar accounts are in no panel, as in the overview.
	hidden := f.syncedAccount(f.jordan, accounts.KindChecking, "Hidden")
	f.exec(`update accounts set hidden = true where id = $1`, hidden)
	euro := f.syncedAccount(f.jordan, accounts.KindChecking, "Euro")
	f.exec(`update accounts set currency = 'EUR' where id = $1`, euro)

	type want struct {
		members []money.PersonID
		names   []string
		accts   []int64
	}
	check := func(who money.PersonID, wants []want) {
		t.Helper()
		got := f.panels(who)
		if len(got) != len(wants) {
			t.Fatalf("%d sees %d panels, want %d: %+v", who, len(got), len(wants), got)
		}
		for i, w := range wants {
			p := got[i]
			if !slices.Equal(p.Members, w.members) || !slices.Equal(p.MemberNames, w.names) || !slices.Equal(panelAccountIDs(p), w.accts) {
				t.Fatalf("%d panel %d = members %v names %v accounts %v, want %+v", who, i, p.Members, p.MemberNames, panelAccountIDs(p), w)
			}
		}
	}
	jc := []money.PersonID{f.jordan, f.casey}
	jcr := []money.PersonID{f.jordan, f.casey, f.riley}
	check(f.jordan, []want{
		{[]money.PersonID{f.jordan}, []string{"Jordan"}, []int64{checking}},
		{jc, []string{"Jordan", "Casey"}, []int64{savings}},
		{jcr, []string{"Jordan", "Casey", "Riley"}, []int64{joint}},
	})
	check(f.casey, []want{
		{[]money.PersonID{f.casey}, []string{"Casey"}, []int64{caseys}},
		{jc, []string{"Jordan", "Casey"}, []int64{savings}},
		{jcr, []string{"Jordan", "Casey", "Riley"}, []int64{joint}},
	})
	check(f.riley, []want{{jcr, []string{"Jordan", "Casey", "Riley"}, []int64{joint}}})

	if p := f.panelOf(f.jordan, f.jordan); p.SpendingAmount != nil || p.DefaultAccountID != nil || !p.CanEdit || len(p.PaySources) != 0 {
		t.Fatalf("a panel without settings = %+v", p)
	}
	if p := f.panelOf(f.riley, jcr...); p.CanEdit {
		t.Fatal("Riley, with view rights, can edit the joint panel")
	}
}

func TestSharingMovesAccountBetweenPanels(t *testing.T) {
	f := newLinkFixture(t)
	savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Savings")
	ps, err := f.svc.AddPaySource(f.ctx, f.jordan, savings, pay("Salary"))
	f.check(err)
	f.check(f.svc.SetBudget(f.ctx, f.jordan, []money.PersonID{f.jordan}, cents(50000), &f.everyday))

	mine := f.panelOf(f.jordan, f.jordan)
	if !slices.Equal(panelAccountIDs(mine), []int64{f.everyday, savings}) || len(mine.PaySources) != 1 || mine.PaySources[0].ID != ps.ID {
		t.Fatalf("Mine before sharing = %+v", mine)
	}

	f.share(savings, f.casey, accounts.RightsEdit)

	mine = f.panelOf(f.jordan, f.jordan)
	if !slices.Equal(panelAccountIDs(mine), []int64{f.everyday}) || len(mine.PaySources) != 0 {
		t.Fatalf("Mine after sharing = accounts %v, pay %+v", panelAccountIDs(mine), mine.PaySources)
	}
	if mine.SpendingAmount == nil || *mine.SpendingAmount != 50000 || mine.DefaultAccountID == nil || *mine.DefaultAccountID != f.everyday {
		t.Fatalf("Mine lost its settings: %+v", mine)
	}
	for _, who := range []money.PersonID{f.jordan, f.casey} {
		shared := f.panelOf(who, f.jordan, f.casey)
		if !slices.Equal(panelAccountIDs(shared), []int64{savings}) || len(shared.PaySources) != 1 || shared.PaySources[0].ID != ps.ID {
			t.Fatalf("%d sees the shared panel as %+v", who, shared)
		}
		if shared.SpendingAmount != nil {
			t.Fatalf("the shared panel took Mine's spending amount: %d", *shared.SpendingAmount)
		}
	}
	if slices.ContainsFunc(f.panels(f.casey), func(p accounts.Panel) bool { return slices.Equal(p.Members, []money.PersonID{f.jordan}) }) {
		t.Fatal("Casey sees Jordan's Mine panel")
	}

	// The default paying account must be in the panel, and savings left Mine.
	f.exec(`update budgets set default_account_id = $1 where members = $2`, savings, []int64{int64(f.jordan)})
	if p := f.panelOf(f.jordan, f.jordan); p.DefaultAccountID != nil {
		t.Fatalf("Mine shows a default outside it: %d", *p.DefaultAccountID)
	}
	if err := f.svc.SetBudget(f.ctx, f.jordan, []money.PersonID{f.jordan}, nil, &savings); validationField(err) != "defaultAccountId" {
		t.Fatalf("a default outside Mine = %v", err)
	}
}

func TestPanelEditNeedsEditOnEveryAccount(t *testing.T) {
	f := newLinkFixture(t)
	checking := f.syncedAccount(f.jordan, accounts.KindChecking, "Joint checking")
	savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Joint savings")
	f.share(checking, f.casey, accounts.RightsEdit)
	f.share(savings, f.casey, accounts.RightsView)
	jc := []money.PersonID{f.casey, f.jordan} // any order

	if p := f.panelOf(f.casey, f.jordan, f.casey); p.CanEdit {
		t.Fatal("Casey can edit with view rights on one account")
	}
	if !f.panelOf(f.jordan, f.jordan, f.casey).CanEdit {
		t.Fatal("the owner cannot edit")
	}
	if err := f.svc.SetBudget(f.ctx, f.casey, jc, cents(40000), nil); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("Casey's change = %v, want forbidden", err)
	}
	if err := f.svc.SetBudget(f.ctx, f.riley, jc, cents(40000), nil); !isNotFound(err) {
		t.Fatalf("Riley's change = %v, want not found", err)
	}
	if err := f.svc.SetBudget(f.ctx, f.casey, []money.PersonID{f.jordan}, cents(40000), nil); !isNotFound(err) {
		t.Fatalf("Casey's change to Jordan's Mine = %v, want not found", err)
	}
	f.share(savings, f.casey, accounts.RightsEdit)
	if !f.panelOf(f.casey, f.jordan, f.casey).CanEdit {
		t.Fatal("Casey cannot edit with edit rights on every account")
	}
	f.check(f.svc.SetBudget(f.ctx, f.casey, jc, cents(40000), &savings))
	p := f.panelOf(f.jordan, f.jordan, f.casey)
	if p.SpendingAmount == nil || *p.SpendingAmount != 40000 || p.DefaultAccountID == nil || *p.DefaultAccountID != savings {
		t.Fatalf("panel = %+v", p)
	}

	// The default paying account is checking or savings in the panel.
	card := f.card(f.jordan, "Visa", 20)
	f.share(card, f.casey, accounts.RightsEdit)
	if err := f.svc.SetBudget(f.ctx, f.jordan, jc, nil, &card); validationField(err) != "defaultAccountId" {
		t.Fatalf("a card as default = %v", err)
	}
	if err := f.svc.SetBudget(f.ctx, f.jordan, jc, nil, &f.everyday); validationField(err) != "defaultAccountId" {
		t.Fatalf("an account outside the panel as default = %v", err)
	}
	if err := f.svc.SetBudget(f.ctx, f.jordan, jc, cents(-1), nil); validationField(err) != "spendingAmountCents" {
		t.Fatalf("a negative amount = %v", err)
	}
}

func TestSpendingAmountFromCurrentPeriod(t *testing.T) {
	f := newLinkFixture(t)
	mine := []money.PersonID{f.jordan}
	amounts := func() map[string]int64 {
		t.Helper()
		rows, err := f.db.Query(f.ctx, `select a.from_on, a.amount_cents from budget_amounts a join budgets b on b.id = a.budget_id
			where b.members = $1`, []int64{int64(f.jordan)})
		f.check(err)
		defer rows.Close()
		out := map[string]int64{}
		for rows.Next() {
			var on time.Time
			var c int64
			f.check(rows.Scan(&on, &c))
			out[on.Format("2006-01-02")] = c
		}
		f.check(rows.Err())
		return out
	}
	// Without finance days the change applies from today.
	f.check(f.svc.SetBudget(f.ctx, f.jordan, mine, cents(60000), nil))
	if got := amounts(); len(got) != 1 || got["2026-11-15"] != 60000 {
		t.Fatalf("amounts = %v", got)
	}
	// Finance days on the 1st and the 10th: today, the 15th, is in the period
	// from the 10th. The change replaces nothing before it and anything after.
	f.check(f.svc.SetFinanceDays(f.ctx, f.jordan, []int{1, 10}))
	f.check(f.svc.SetBudget(f.ctx, f.jordan, mine, cents(70000), nil))
	if got := amounts(); len(got) != 1 || got["2026-11-10"] != 70000 {
		t.Fatalf("amounts = %v", got)
	}
	f.check(f.svc.SetBudget(f.ctx, f.jordan, mine, cents(75000), nil))
	if got := amounts(); len(got) != 1 || got["2026-11-10"] != 75000 {
		t.Fatalf("a second change in the period = %v", got)
	}
	f.today("2026-12-02")
	if p := f.panelOf(f.jordan, f.jordan); p.SpendingAmount == nil || *p.SpendingAmount != 75000 {
		t.Fatalf("next period's amount = %+v", p.SpendingAmount)
	}
	f.check(f.svc.SetBudget(f.ctx, f.jordan, mine, cents(80000), nil))
	if got := amounts(); len(got) != 2 || got["2026-11-10"] != 75000 || got["2026-12-01"] != 80000 {
		t.Fatalf("amounts = %v", got)
	}
	if p := f.panelOf(f.jordan, f.jordan); p.SpendingAmount == nil || *p.SpendingAmount != 80000 {
		t.Fatalf("amount = %+v", p.SpendingAmount)
	}
	// The same amount again changes and records nothing.
	before := len(f.budgetHistory(f.jordan, f.jordan))
	f.check(f.svc.SetBudget(f.ctx, f.jordan, mine, cents(80000), nil))
	h := f.budgetHistory(f.jordan, f.jordan)
	if len(h) != before {
		t.Fatalf("the same amount wrote a record: %v", historyActions(h))
	}
	if h[0].Action != accounts.ActionBudgetAmount || rec(t, h[0].Before, "amountCents") != float64(75000) ||
		rec(t, h[0].After, "amountCents") != float64(80000) || rec(t, h[0].After, "fromOn") != "2026-12-01" {
		t.Fatalf("record = %s %s %s", h[0].Action, h[0].Before, h[0].After)
	}
}

func TestPaySourceRightsAndHistory(t *testing.T) {
	f := newLinkFixture(t)
	joint := f.syncedAccount(f.jordan, accounts.KindChecking, "Joint")
	f.share(joint, f.casey, accounts.RightsView)
	if _, err := f.svc.AddPaySource(f.ctx, f.casey, joint, pay("Salary")); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("view rights add = %v", err)
	}
	if _, err := f.svc.AddPaySource(f.ctx, f.riley, joint, pay("Salary")); !isNotFound(err) {
		t.Fatalf("no rights add = %v", err)
	}
	for _, c := range []struct {
		field string
		in    accounts.PaySourceInput
	}{
		{"name", accounts.PaySourceInput{Name: " ", Amount: 1, Schedule: "weekly", StartOn: day("2026-11-01")}},
		{"amountCents", accounts.PaySourceInput{Name: "Pay", Amount: 0, Schedule: "weekly", StartOn: day("2026-11-01")}},
		{"schedule", accounts.PaySourceInput{Name: "Pay", Amount: 1, Schedule: "daily", StartOn: day("2026-11-01")}},
		{"day1", accounts.PaySourceInput{Name: "Pay", Amount: 1, Schedule: "monthly", Day1: 0, StartOn: day("2026-11-01")}},
		{"day2", accounts.PaySourceInput{Name: "Pay", Amount: 1, Schedule: "semimonthly", Day1: 15, StartOn: day("2026-11-01")}},
		{"day2", accounts.PaySourceInput{Name: "Pay", Amount: 1, Schedule: "semimonthly", Day1: 15, Day2: 15, StartOn: day("2026-11-01")}},
		{"day1", accounts.PaySourceInput{Name: "Pay", Amount: 1, Schedule: "weekly", Day1: 3, StartOn: day("2026-11-01")}},
		{"startOn", accounts.PaySourceInput{Name: "Pay", Amount: 1, Schedule: "weekly"}},
		{"stoppedOn", accounts.PaySourceInput{Name: "Pay", Amount: 1, Schedule: "weekly", StartOn: day("2026-11-01"), StoppedOn: ptr(day("2026-11-01"))}},
		{"closedDay", accounts.PaySourceInput{Name: "Pay", Amount: 1, Schedule: "weekly", StartOn: day("2026-11-01"), ClosedDay: "never"}},
	} {
		if _, err := f.svc.AddPaySource(f.ctx, f.jordan, joint, c.in); validationField(err) != c.field {
			t.Fatalf("%+v = %v, want field %s", c.in, err, c.field)
		}
	}
	card := f.card(f.jordan, "Visa", 20)
	if _, err := f.svc.AddPaySource(f.ctx, f.jordan, card, pay("Salary")); validationField(err) != "accountId" {
		t.Fatalf("pay into a card = %v", err)
	}
	// Pay never shows on a hidden or non-USD account, so it is refused there.
	hidden := f.syncedAccount(f.jordan, accounts.KindChecking, "Hidden")
	f.exec(`update accounts set hidden = true where id = $1`, hidden)
	euro := f.syncedAccount(f.jordan, accounts.KindSavings, "Euro savings")
	f.exec(`update accounts set currency = 'EUR' where id = $1`, euro)
	for name, acct := range map[string]int64{"hidden": hidden, "non-USD": euro} {
		if _, err := f.svc.AddPaySource(f.ctx, f.jordan, acct, pay("Salary")); validationField(err) != "accountId" {
			t.Fatalf("pay into a %s account = %v", name, err)
		}
	}
	// A start date before 2000 is refused.
	if _, err := f.svc.AddPaySource(f.ctx, f.jordan, joint, accounts.PaySourceInput{Name: "Pay", Amount: 1, Schedule: "weekly",
		StartOn: day("1999-12-31")}); validationField(err) != "startOn" {
		t.Fatalf("a start before 2000 = %v", err)
	}

	in := accounts.PaySourceInput{Name: " Salary ", Amount: 210000, Schedule: "semimonthly", Day1: 31, Day2: 15, StartOn: day("2026-11-01")}
	ps, err := f.svc.AddPaySource(origin.WithAI(f.ctx), f.jordan, joint, in)
	f.check(err)
	if ps.Name != "Salary" || ps.AccountID != joint || ps.Day1 != 15 || ps.Day2 != 31 || ps.Amount != 210000 || ps.StoppedOn != nil || ps.ClosedDay != "before" {
		t.Fatalf("pay source = %+v", ps)
	}
	if got := f.panelOf(f.casey, f.jordan, f.casey).PaySources; len(got) != 1 || got[0] != ps {
		t.Fatalf("Casey sees pay %+v, want %+v", got, ps)
	}
	if _, err := f.svc.UpdatePaySource(f.ctx, f.casey, ps.ID, pay("Mine now")); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("view rights update = %v", err)
	}
	if err := f.svc.RemovePaySource(f.ctx, f.riley, ps.ID); !isNotFound(err) {
		t.Fatalf("no rights remove = %v", err)
	}
	stop := day("2027-06-01")
	in.StoppedOn = &stop
	up, err := f.svc.UpdatePaySource(f.ctx, f.jordan, ps.ID, in)
	f.check(err)
	if up.StoppedOn == nil || !up.StoppedOn.Equal(stop) || up.ID != ps.ID {
		t.Fatalf("updated = %+v", up)
	}
	// The same values again, a stop date included, change and record nothing.
	same, err := f.svc.UpdatePaySource(f.ctx, f.jordan, ps.ID, in)
	f.check(err)
	if !reflect.DeepEqual(same, up) {
		t.Fatalf("same values = %+v, want %+v", same, up)
	}
	// Once its account is hidden or not in US dollars, a pay source cannot
	// be changed, and the refusal says to remove it.
	side, err := f.svc.AddPaySource(f.ctx, f.jordan, f.everyday, pay("Side job"))
	f.check(err)
	for _, c := range []struct{ set, undo string }{
		{`update accounts set hidden = true where id = $1`, `update accounts set hidden = false where id = $1`},
		{`update accounts set currency = 'EUR' where id = $1`, `update accounts set currency = 'USD' where id = $1`},
	} {
		f.exec(c.set, f.everyday)
		_, err := f.svc.UpdatePaySource(f.ctx, f.jordan, side.ID, pay("Night job"))
		var v *accounts.ValidationError
		if !errors.As(err, &v) || v.Field != "accountId" || !strings.Contains(v.Message, "Remove the pay source") {
			t.Fatalf("update after %q = %v", c.set, err)
		}
		f.exec(c.undo, f.everyday)
	}
	f.check(f.svc.RemovePaySource(f.ctx, f.jordan, ps.ID))
	if err := f.svc.RemovePaySource(f.ctx, f.jordan, ps.ID); !isNotFound(err) {
		t.Fatalf("remove twice = %v", err)
	}

	if h := f.budgetHistory(f.casey, f.jordan, f.casey); len(h) != 0 {
		t.Fatalf("the panel's history = %v, want none: pay is on Income", historyActions(h))
	}
	h, err := f.svc.IncomeHistory(f.ctx, f.casey, 0, 50)
	f.check(err)
	if got := historyActions(h); !slices.Equal(got, []string{accounts.ActionPayRemoved, accounts.ActionPayUpdated, accounts.ActionPayAdded}) {
		t.Fatalf("history = %v", got)
	}
	if !h[2].ViaAI || h[1].ViaAI || h[2].ActorID == nil || *h[2].ActorID != f.jordan || h[2].ActorName != "Jordan" {
		t.Fatalf("added record = %+v", h[2])
	}
	if rec(t, h[1].After, "stoppedOn") != "2027-06-01" || rec(t, h[1].Before, "stoppedOn") != nil || rec(t, h[0].Before, "name") != "Salary" || h[0].After != nil {
		t.Fatalf("records = %s %s / %s", h[1].Before, h[1].After, h[0].Before)
	}
}

func TestRepeatingExpectedMovesOnMatch(t *testing.T) {
	f := newLinkFixture(t)
	exp, err := f.svc.AddExpected(f.ctx, f.jordan, f.everyday, accounts.EntryInput{PostedOn: day("2026-10-31"), Amount: 5000,
		Description: "Allowance", Repeat: accounts.RepeatMonthly})
	f.check(err)
	if exp.Repeat != accounts.RepeatMonthly {
		t.Fatalf("repeat = %q", exp.Repeat)
	}
	tx := f.tx(f.everyday, "2026-11-02", 5200, "ALLOWANCE")
	f.suggestRun(f.jordan)
	f.check(f.svc.Accept(f.ctx, f.jordan, f.only(f.jordan, tx).ID))
	got := f.txList(f.jordan, f.everyday)[exp.ID]
	if got.ID != exp.ID || got.PostedOn.Format("2006-01-02") != "2026-11-30" || got.Repeat != accounts.RepeatMonthly || got.Amount != 5000 {
		t.Fatalf("expected after the match = %+v", got)
	}
	h, err := f.svc.History(f.ctx, f.jordan, f.everyday)
	f.check(err)
	last := h[len(h)-1]
	if last.Action != accounts.ActionExpectedMatched || rec(t, last.After, "transactionId") != float64(tx) || rec(t, last.After, "nextOn") != "2026-11-30" {
		t.Fatalf("record = %s %s", last.Action, last.After)
	}
	// The repeat counts from its first date, the 31st, not from the 30th.
	f.check(f.svc.MarkExpectedHandled(f.ctx, f.jordan, exp.ID))
	if got := f.txList(f.jordan, f.everyday)[exp.ID]; got.PostedOn.Format("2006-01-02") != "2026-12-31" {
		t.Fatalf("after November = %s", got.PostedOn.Format("2006-01-02"))
	}
	// A manual entry does not repeat, and neither does an update to one.
	m := f.manualOf(f.jordan, accounts.KindChecking, "Cash", 1000, "2026-11-01")
	if _, err := f.svc.AddEntry(f.ctx, f.jordan, m, accounts.EntryInput{PostedOn: day("2026-11-02"), Amount: -100,
		Description: "Coffee", Repeat: accounts.RepeatYearly}); validationField(err) != "repeat" {
		t.Fatalf("a repeating manual entry = %v", err)
	}
	if _, err := f.svc.AddExpected(f.ctx, f.jordan, m, accounts.EntryInput{PostedOn: day("2026-11-02"), Amount: -100,
		Description: "Coffee", Repeat: "weekly"}); validationField(err) != "repeat" {
		t.Fatalf("a weekly repeat = %v", err)
	}
	// An update without a repeat keeps it; one with a repeat changes it.
	up, err := f.svc.UpdateEntry(f.ctx, f.jordan, exp.ID, accounts.EntryInput{PostedOn: day("2026-11-30"), Amount: 5500, Description: "Allowance"})
	f.check(err)
	if up.Repeat != accounts.RepeatMonthly {
		t.Fatalf("update without a repeat = %q", up.Repeat)
	}
	up, err = f.svc.UpdateEntry(f.ctx, f.jordan, exp.ID, accounts.EntryInput{PostedOn: day("2026-11-30"), Amount: 5500,
		Description: "Allowance", Repeat: accounts.RepeatYearly})
	f.check(err)
	if up.Repeat != accounts.RepeatYearly || f.txList(f.jordan, f.everyday)[exp.ID].Repeat != accounts.RepeatYearly {
		t.Fatalf("update with a repeat = %+v", up)
	}
	if up.RepeatAnchor == nil || up.RepeatAnchor.Format("2006-01-02") != "2026-11-30" {
		t.Fatalf("a new date or repeat starts a new anchor: %v", up.RepeatAnchor)
	}
}

func TestHandledOneOffDeletesRepeatingMoves(t *testing.T) {
	f := newLinkFixture(t)
	oneOff, err := f.svc.AddExpected(f.ctx, f.jordan, f.everyday, accounts.EntryInput{PostedOn: day("2026-11-03"), Amount: 9000, Description: "Refund"})
	f.check(err)
	if oneOff.Repeat != accounts.RepeatNone {
		t.Fatalf("default repeat = %q", oneOff.Repeat)
	}
	yearly, err := f.svc.AddExpected(f.ctx, f.jordan, f.everyday, accounts.EntryInput{PostedOn: day("2028-02-29"), Amount: 120000,
		Description: "Bonus", Repeat: accounts.RepeatYearly})
	f.check(err)
	f.share(f.everyday, f.casey, accounts.RightsView)
	if err := f.svc.MarkExpectedHandled(f.ctx, f.casey, oneOff.ID); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("view rights = %v", err)
	}
	if err := f.svc.MarkExpectedHandled(f.ctx, f.riley, oneOff.ID); !isNotFound(err) {
		t.Fatalf("no rights = %v", err)
	}
	synced := f.tx(f.everyday, "2026-11-02", -100, "Coffee")
	if err := f.svc.MarkExpectedHandled(f.ctx, f.jordan, synced); validationField(err) != "transactionId" {
		t.Fatalf("a synced transaction = %v", err)
	}

	f.check(f.svc.MarkExpectedHandled(origin.WithAI(f.ctx), f.jordan, oneOff.ID))
	if n := f.count(`transactions where id = $1`, oneOff.ID); n != 0 {
		t.Fatal("the one-off expected transaction is still there")
	}
	f.check(f.svc.MarkExpectedHandled(f.ctx, f.jordan, yearly.ID))
	if got := f.txList(f.jordan, f.everyday)[yearly.ID]; got.PostedOn.Format("2006-01-02") != "2029-02-28" || got.Repeat != accounts.RepeatYearly {
		t.Fatalf("yearly after handled = %+v", got)
	}
	h, err := f.svc.History(f.ctx, f.jordan, f.everyday)
	f.check(err)
	var handled []accounts.HistoryEntry
	for _, e := range h {
		if e.Action == accounts.ActionExpectedHandled {
			handled = append(handled, e)
		}
	}
	if len(handled) != 2 || !handled[0].ViaAI || handled[0].After != nil || rec(t, handled[0].Before, "description") != "Refund" ||
		rec(t, handled[1].After, "nextOn") != "2029-02-28" || rec(t, handled[1].Before, "repeat") != "yearly" {
		t.Fatalf("handled records = %+v", handled)
	}
	// February 29 comes back in the next leap year.
	for _, want := range []string{"2030-02-28", "2031-02-28", "2032-02-29"} {
		f.check(f.svc.MarkExpectedHandled(f.ctx, f.jordan, yearly.ID))
		if got := f.txList(f.jordan, f.everyday)[yearly.ID]; got.PostedOn.Format("2006-01-02") != want {
			t.Fatalf("yearly = %s, want %s", got.PostedOn.Format("2006-01-02"), want)
		}
	}
}

func TestPaymentOfAPrivateBillIsABill(t *testing.T) {
	f := newLinkFixture(t)
	f.days(f.jordan, 1, 15)
	gym := *f.expected(f.everyday, "2026-11-03", -5000, "Gym membership", accounts.RepeatNone).BillID
	paid := f.tx(f.everyday, "2026-11-05", -5200, "GYM CLUB")
	f.tx(f.everyday, "2026-11-05", -800, "Lunch")
	// The synced charge links on its own.
	f.suggestRun(f.jordan)
	want := func(when string, w budget.Summary) {
		t.Helper()
		if got := f.panelDay(f.financeDay(f.jordan, ""), f.jordan).Summary; got != w {
			t.Fatalf("%s: summary = %+v, want %+v", when, got, w)
		}
	}
	want("linked", budget.Summary{Out: 6000, Spending: 800, Bills: 5200})
	f.check(f.svc.Unlink(f.ctx, f.jordan, paid))
	f.wantOpen(gym, "2026-11-03")
	want("unlinked", budget.Summary{Out: 6000, Spending: 6000})

	// A payment ahead of a split bill's month counts by its due date, and in full
	// once no group splits the bill.
	b := f.addBill(f.jordan, utilities("2026-12-10"))
	f.split(f.jordan, b.ID, f.halves("2026-12-10"))
	f.linkDue(f.jordan, f.tx(f.everyday, "2026-11-06", -13840, "CITY UTIL"), b.ID, "2026-12-10")
	want("split", budget.Summary{Out: 19840, Spending: 6000})
	f.endSplit(b.ID)
	want("not split", budget.Summary{Out: 19840, Spending: 6000, Bills: 13840})
}

func TestPaidFromMustBeEditableCash(t *testing.T) {
	f := newLinkFixture(t)
	card := f.card(f.jordan, "Visa", 20)
	otherCard := f.card(f.jordan, "Store card", 10)
	savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Savings")
	caseysView := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking")
	f.share(caseysView, f.jordan, accounts.RightsView)
	caseysEdit := f.syncedAccount(f.casey, accounts.KindChecking, "Casey joint")
	f.share(caseysEdit, f.jordan, accounts.RightsEdit)
	rileys := f.syncedAccount(f.riley, accounts.KindChecking, "Riley checking")
	hidden := f.syncedAccount(f.jordan, accounts.KindSavings, "Old savings")
	f.exec(`update accounts set hidden = true where id = $1`, hidden)
	euro := f.syncedAccount(f.jordan, accounts.KindChecking, "Euro checking")
	f.exec(`update accounts set currency = 'EUR' where id = $1`, euro)
	details := func(from int64) accounts.Details {
		return accounts.Details{DueDay: 20, RateBP: 2499, MinPaymentCents: cents(2500), PaidFromAccountID: &from}
	}
	for name, from := range map[string]int64{"a card": otherCard, "itself": card, "view rights": caseysView, "no rights": rileys, "no account": 0,
		"hidden": hidden, "not US dollars": euro} {
		if err := f.svc.SetDetails(f.ctx, f.jordan, card, details(from)); validationField(err) != "paidFromAccountId" {
			t.Fatalf("%s = %v", name, err)
		}
	}
	f.check(f.svc.SetDetails(f.ctx, f.jordan, card, details(savings)))
	d, err := f.svc.Details(f.ctx, f.jordan, card)
	f.check(err)
	if d.PaidFromAccountID == nil || *d.PaidFromAccountID != savings {
		t.Fatalf("details = %+v", d)
	}
	f.check(f.svc.SetDetails(f.ctx, f.jordan, card, details(caseysEdit)))
	h, err := f.svc.History(f.ctx, f.jordan, card)
	f.check(err)
	last := h[len(h)-1]
	if last.Action != accounts.ActionDetails || rec(t, last.Before, "paidFromAccountId") != float64(savings) || rec(t, last.After, "paidFromAccountId") != float64(caseysEdit) {
		t.Fatalf("record = %s %s", last.Before, last.After)
	}
}

func TestRecurringPaidFromOnlyPayer(t *testing.T) {
	f := newLinkFixture(t)
	r := f.mortgage()
	savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Savings")
	card := f.card(f.jordan, "Visa", 20)
	caseys := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking")
	if err := f.svc.SetRecurringPaidFrom(f.ctx, f.casey, r.ID, &caseys); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("a group member who does not pay = %v", err)
	}
	if err := f.svc.SetRecurringPaidFrom(f.ctx, f.riley, r.ID, &savings); !isNotFound(err) {
		t.Fatalf("someone outside the group = %v", err)
	}
	if err := f.svc.SetRecurringPaidFrom(f.ctx, f.jordan, r.ID+1000, &savings); !isNotFound(err) {
		t.Fatalf("no such recurring bill = %v", err)
	}
	hidden := f.syncedAccount(f.jordan, accounts.KindSavings, "Old savings")
	f.exec(`update accounts set hidden = true where id = $1`, hidden)
	euro := f.syncedAccount(f.jordan, accounts.KindChecking, "Euro checking")
	f.exec(`update accounts set currency = 'EUR' where id = $1`, euro)
	for name, from := range map[string]int64{"a card": card, "someone else's": caseys, "hidden": hidden, "not US dollars": euro} {
		if err := f.svc.SetRecurringPaidFrom(f.ctx, f.jordan, r.ID, &from); validationField(err) != "accountId" {
			t.Fatalf("%s = %v", name, err)
		}
	}
	f.check(f.svc.SetRecurringPaidFrom(f.ctx, f.jordan, r.ID, &savings))
	if n := f.count(`bill_splits where bill_id = $1 and payer_id = $2 and paid_from_account_id = $3`, r.ID, int64(f.jordan), savings); n != 1 {
		t.Fatal("the pick is not stored")
	}
	// Moving the pick to an account in another panel records in both.
	f.share(savings, f.casey, accounts.RightsEdit)
	f.check(f.svc.SetRecurringPaidFrom(f.ctx, f.jordan, r.ID, &f.everyday))
	f.check(f.svc.SetRecurringPaidFrom(f.ctx, f.jordan, r.ID, nil))
	if n := f.count(`bill_splits where paid_from_account_id is not null`); n != 0 {
		t.Fatal("clearing the pick left the account")
	}
	mine := f.budgetHistory(f.jordan, f.jordan)
	if got := historyActions(mine); !slices.Equal(got, []string{accounts.ActionRecurringPaidFrom, accounts.ActionRecurringPaidFrom, accounts.ActionRecurringPaidFrom}) {
		t.Fatalf("Mine history = %v", got)
	}
	shared := f.budgetHistory(f.casey, f.jordan, f.casey)
	if len(shared) != 1 || rec(t, shared[0].Before, "accountId") != float64(savings) || shared[0].After != nil {
		t.Fatalf("shared history = %+v", shared)
	}
	if rec(t, mine[1].After, "accountId") != float64(f.everyday) || mine[1].Before != nil || rec(t, mine[0].Before, "accountId") != float64(f.everyday) {
		t.Fatalf("Mine records = %s %s / %s", mine[1].Before, mine[1].After, mine[0].Before)
	}
}

func TestBudgetHistoryIsPrivate(t *testing.T) {
	f := newLinkFixture(t)
	joint := f.syncedAccount(f.jordan, accounts.KindChecking, "Joint")
	f.share(joint, f.casey, accounts.RightsEdit)
	f.check(f.svc.SetBudget(f.ctx, f.jordan, []money.PersonID{f.jordan}, cents(50000), nil))
	f.check(f.svc.SetBudget(f.ctx, f.jordan, []money.PersonID{f.jordan, f.casey}, cents(90000), &joint))
	if _, err := f.svc.BudgetHistory(f.ctx, f.casey, []money.PersonID{f.jordan}, 0, 50); !isNotFound(err) {
		t.Fatalf("Casey reads Jordan's Mine = %v", err)
	}
	if _, err := f.svc.BudgetHistory(f.ctx, f.riley, []money.PersonID{f.jordan, f.casey}, 0, 50); !isNotFound(err) {
		t.Fatalf("Riley reads the shared panel = %v", err)
	}
	if _, err := f.svc.BudgetHistory(f.ctx, f.jordan, []money.PersonID{f.jordan}, 0, 0); validationField(err) != "limit" {
		t.Fatalf("limit 0 = %v", err)
	}
	h := f.budgetHistory(f.casey, f.casey, f.jordan)
	if got := historyActions(h); !slices.Equal(got, []string{accounts.ActionBudgetDefault, accounts.ActionBudgetAmount}) {
		t.Fatalf("shared history = %v", got)
	}
	if rec(t, h[0].After, "defaultAccountId") != float64(joint) {
		t.Fatalf("default record = %s", h[0].After)
	}
	page := f.budgetHistory(f.jordan, f.jordan)
	if len(page) != 1 || page[0].Action != accounts.ActionBudgetAmount {
		t.Fatalf("Mine history = %+v", page)
	}
	if h := f.budgetHistory(f.riley, f.riley); len(h) != 0 {
		t.Fatalf("Riley's empty Mine history = %+v", h)
	}
}

// TestProfileHistoryLeavesOutBudgets: a Personal panel's changes are in the
// panel's own history, not the profile's.
func TestProfileHistoryLeavesOutBudgets(t *testing.T) {
	f := newLinkFixture(t)
	f.check(f.svc.SetFinanceDays(f.ctx, f.jordan, []int{1}))
	f.check(f.svc.SetBudget(f.ctx, f.jordan, []money.PersonID{f.jordan}, cents(50000), nil))
	f.check(f.svc.SetAIAccess(f.ctx, f.jordan, accounts.AIAccess{Access: true}))
	if got := historyActions(f.profile(f.jordan)); !slices.Equal(got, []string{accounts.ActionAIAccessSet, accounts.ActionFinanceDaysSet}) {
		t.Fatalf("profile = %v", got)
	}
}

func TestDefaultLeavesWithItsAccount(t *testing.T) {
	f := newLinkFixture(t)
	mine := []money.PersonID{f.jordan}
	savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Savings")
	f.check(f.svc.SetBudget(f.ctx, f.jordan, mine, nil, &savings))
	f.share(savings, f.casey, accounts.RightsEdit)
	if n := f.count(`budgets where default_account_id is not null`); n != 0 {
		t.Fatal("the default stayed with Mine after its account was shared")
	}
	h := f.budgetHistory(f.jordan, f.jordan)
	if len(h) != 2 || h[0].Action != accounts.ActionBudgetDefault || rec(t, h[0].Before, "defaultAccountId") != float64(savings) ||
		rec(t, h[0].After, "defaultAccountId") != nil {
		t.Fatalf("Mine history = %v %s %s", historyActions(h), h[0].Before, h[0].After)
	}
	// Sharing back does not bring it back unseen.
	f.share(savings, f.casey, "")
	if p := f.panelOf(f.jordan, f.jordan); p.DefaultAccountID != nil {
		t.Fatalf("the default came back: %d", *p.DefaultAccountID)
	}
	// A stored default outside the panel shows as none: clearing it records
	// nothing, and a new pick records from none.
	joint := f.syncedAccount(f.jordan, accounts.KindChecking, "Joint")
	f.share(joint, f.casey, accounts.RightsEdit)
	f.exec(`update budgets set default_account_id = $1 where members = $2`, f.everyday, []int64{int64(f.jordan), int64(f.casey)})
	jc := []money.PersonID{f.jordan, f.casey}
	f.check(f.svc.SetBudget(f.ctx, f.jordan, jc, nil, nil))
	f.check(f.svc.SetBudget(f.ctx, f.jordan, jc, nil, nil))
	if h := f.budgetHistory(f.jordan, jc...); len(h) != 0 {
		t.Fatalf("clearing a default nobody saw = %v", historyActions(h))
	}
	f.exec(`update budgets set default_account_id = $1 where members = $2`, f.everyday, []int64{int64(f.jordan), int64(f.casey)})
	f.check(f.svc.SetBudget(f.ctx, f.jordan, jc, nil, &joint))
	if h := f.budgetHistory(f.jordan, jc...); len(h) != 1 || rec(t, h[0].Before, "defaultAccountId") != nil {
		t.Fatalf("a new pick = %v %s", historyActions(h), h[0].Before)
	}
}

func TestPaidFromHiddenFromViewers(t *testing.T) {
	f := newLinkFixture(t)
	card := f.card(f.jordan, "Visa", 20)
	f.share(card, f.casey, accounts.RightsEdit)
	caseys := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking")
	d := accounts.Details{DueDay: 20, RateBP: 2499, MinPaymentCents: cents(2500), PaidFromAccountID: &caseys}
	f.check(f.svc.SetDetails(f.ctx, f.casey, card, d))
	got, err := f.svc.Details(f.ctx, f.jordan, card)
	f.check(err)
	if got.PaidFromAccountID != nil {
		t.Fatalf("Jordan sees Casey's private account: %d", *got.PaidFromAccountID)
	}
	h, err := f.svc.History(f.ctx, f.jordan, card)
	f.check(err)
	if last := h[len(h)-1]; last.Action != accounts.ActionDetails || rec(t, last.After, "paidFromAccountId") != nil || rec(t, last.After, "paidFromHidden") != true || rec(t, last.After, "dueDay") != float64(20) {
		t.Fatalf("Jordan's history = %s", last.After)
	}
	h, err = f.svc.History(f.ctx, f.casey, card)
	f.check(err)
	if rec(t, h[len(h)-1].After, "paidFromAccountId") != float64(caseys) {
		t.Fatalf("Casey's history = %s", h[len(h)-1].After)
	}
	// Jordan's change to the details keeps the account he was not shown.
	d.PaidFromAccountID = nil
	d.DueDay = 21
	f.check(f.svc.SetDetails(f.ctx, f.jordan, card, d))
	got, err = f.svc.Details(f.ctx, f.casey, card)
	f.check(err)
	if got.PaidFromAccountID == nil || *got.PaidFromAccountID != caseys || got.DueDay != 21 {
		t.Fatalf("Casey's details after Jordan's change = %+v", got)
	}
	// An explicit clear from another editor who cannot see the account keeps
	// it; from the card's owner it clears it.
	f.share(card, f.riley, accounts.RightsEdit)
	d.PaidFromClear = true
	f.check(f.svc.SetDetails(f.ctx, f.riley, card, d))
	if got, err = f.svc.Details(f.ctx, f.casey, card); err != nil || got.PaidFromAccountID == nil {
		t.Fatalf("after Riley's clear = %+v, %v", got, err)
	}
	f.check(f.svc.SetDetails(f.ctx, f.jordan, card, d))
	if got, err = f.svc.Details(f.ctx, f.casey, card); err != nil || got.PaidFromAccountID != nil {
		t.Fatalf("after the owner's clear = %+v, %v", got, err)
	}
	d.PaidFromClear = false
	f.check(f.svc.SetDetails(f.ctx, f.casey, card, accounts.Details{DueDay: 21, RateBP: 2499, MinPaymentCents: cents(2500), PaidFromAccountID: &caseys}))
	// A kind change records the details it removed, without the account.
	f.must(f.svc.UpdateAccount(f.ctx, f.jordan, card, accounts.AccountUpdate{Kind: ptr(accounts.KindChecking)}))
	h, err = f.svc.History(f.ctx, f.jordan, card)
	f.check(err)
	last := h[len(h)-1]
	details, _ := rec(t, last.Before, "details").(map[string]any)
	if last.Action != accounts.ActionKind || details == nil || details["paidFromAccountId"] != nil {
		t.Fatalf("kind record = %s", last.Before)
	}
}

func TestRecurringPaidFromHidesBillOutsideGroup(t *testing.T) {
	f := newLinkFixture(t)
	r := f.mortgage()
	savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Savings")
	f.share(savings, f.riley, accounts.RightsEdit)
	f.check(f.svc.SetRecurringPaidFrom(f.ctx, f.jordan, r.ID, &savings))
	for who, want := range map[money.PersonID]any{f.jordan: float64(r.ID), f.riley: nil} {
		h := f.budgetHistory(who, f.jordan, f.riley)
		if len(h) != 1 || rec(t, h[0].After, "recurringBillId") != want || rec(t, h[0].After, "accountId") != float64(savings) {
			t.Fatalf("%d sees %s", who, h[0].After)
		}
	}
}

// TestSetBudgetWithNothingMakesNoRow: a save that changes nothing creates no
// budgets row.
func TestSetBudgetWithNothingMakesNoRow(t *testing.T) {
	f := newLinkFixture(t)
	f.check(f.svc.SetBudget(f.ctx, f.jordan, []money.PersonID{f.jordan}, nil, nil))
	if n := f.count(`budgets`); n != 0 {
		t.Fatalf("%d budgets rows after a save that changed nothing", n)
	}
}

// TestHidingClearsADefault: a default paying account that is hidden leaves
// the panel's settings with a record, so unhiding does not bring it back
// unseen.
func TestHidingClearsADefault(t *testing.T) {
	f := newLinkFixture(t)
	mine := []money.PersonID{f.jordan}
	savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Savings")
	f.check(f.svc.SetBudget(f.ctx, f.jordan, mine, nil, &savings))
	f.must(f.svc.UpdateAccount(f.ctx, f.jordan, savings, accounts.AccountUpdate{Hidden: ptr(true)}))
	if n := f.count(`budgets where default_account_id is not null`); n != 0 {
		t.Fatal("the default stayed after its account was hidden")
	}
	h := f.budgetHistory(f.jordan, f.jordan)
	if len(h) != 2 || h[0].Action != accounts.ActionBudgetDefault || rec(t, h[0].Before, "defaultAccountId") != float64(savings) ||
		rec(t, h[0].After, "defaultAccountId") != nil {
		t.Fatalf("Mine history = %v", historyActions(h))
	}
	f.must(f.svc.UpdateAccount(f.ctx, f.jordan, savings, accounts.AccountUpdate{Hidden: ptr(false)}))
	if p := f.panelOf(f.jordan, f.jordan); p.DefaultAccountID != nil {
		t.Fatalf("the default came back: %d", *p.DefaultAccountID)
	}
}

func TestRecurringPaidFromReadsThePayersPick(t *testing.T) {
	f := newLinkFixture(t)
	r := f.mortgage()
	savings := f.syncedAccount(f.jordan, accounts.KindSavings, "Savings")
	caseys := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking")
	f.share(caseys, f.jordan, accounts.RightsEdit)
	if _, err := f.svc.RecurringPaidFrom(f.ctx, f.casey, r.ID); !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("a group member who does not pay = %v", err)
	}
	if _, err := f.svc.RecurringPaidFrom(f.ctx, f.riley, r.ID); !isNotFound(err) {
		t.Fatalf("someone outside the group = %v", err)
	}
	if _, err := f.svc.RecurringPaidFrom(f.ctx, f.jordan, r.ID+1000); !isNotFound(err) {
		t.Fatalf("no such recurring bill = %v", err)
	}
	got, err := f.svc.RecurringPaidFrom(f.ctx, f.jordan, r.ID)
	f.check(err)
	if got != nil {
		t.Fatalf("before a pick = %d", *got)
	}
	f.check(f.svc.SetRecurringPaidFrom(f.ctx, f.jordan, r.ID, &savings))
	got, err = f.svc.RecurringPaidFrom(f.ctx, f.jordan, r.ID)
	f.check(err)
	if got == nil || *got != savings {
		t.Fatalf("after a pick = %v", got)
	}
	// A pick Jordan can no longer edit reads as none.
	f.check(f.svc.SetRecurringPaidFrom(f.ctx, f.jordan, r.ID, &caseys))
	f.exec(`delete from account_shares where account_id = $1`, caseys)
	got, err = f.svc.RecurringPaidFrom(f.ctx, f.jordan, r.ID)
	f.check(err)
	if got != nil {
		t.Fatalf("a stale pick = %d", *got)
	}
	// A pick that was hidden later reads as none too.
	f.check(f.svc.SetRecurringPaidFrom(f.ctx, f.jordan, r.ID, &savings))
	f.exec(`update accounts set hidden = true where id = $1`, savings)
	got, err = f.svc.RecurringPaidFrom(f.ctx, f.jordan, r.ID)
	f.check(err)
	if got != nil {
		t.Fatalf("a hidden pick = %d", *got)
	}
}

// TestDefaultOnlySaveKeepsTheAmount: a save that resends the amount in
// effect today changes and records only the default, even when the actor's
// period starts before the one the amount was set from.
func TestDefaultOnlySaveKeepsTheAmount(t *testing.T) {
	f := newLinkFixture(t)
	joint := f.syncedAccount(f.jordan, accounts.KindChecking, "Joint")
	f.share(joint, f.casey, accounts.RightsEdit)
	jc := []money.PersonID{f.jordan, f.casey}
	f.check(f.svc.SetFinanceDays(f.ctx, f.jordan, []int{10}))
	f.check(f.svc.SetFinanceDays(f.ctx, f.casey, []int{1}))
	f.check(f.svc.SetBudget(f.ctx, f.jordan, jc, cents(50000), nil))
	f.check(f.svc.SetBudget(f.ctx, f.casey, jc, cents(50000), &joint))
	if n := f.count(`budget_amounts where from_on = '2026-11-10' and amount_cents = 50000`); n != 1 {
		t.Fatal("the amount Jordan set was rewritten")
	}
	if n := f.count(`budget_amounts`); n != 1 {
		t.Fatalf("%d spending amounts, want 1", n)
	}
	if got := historyActions(f.budgetHistory(f.casey, jc...)); !slices.Equal(got, []string{accounts.ActionBudgetDefault, accounts.ActionBudgetAmount}) {
		t.Fatalf("history = %v", got)
	}
}

// TestSetDetailsKeepsAnUnchangedPayingAccount: an editor of a card with only
// view rights on its paying account can still change the card's other details.
// Picking that account anew is still refused.
func TestSetDetailsKeepsAnUnchangedPayingAccount(t *testing.T) {
	f := newLinkFixture(t)
	card := f.card(f.casey, "Visa", 20)
	f.share(card, f.jordan, accounts.RightsEdit)
	caseys := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking")
	f.share(caseys, f.jordan, accounts.RightsView)
	d := accounts.Details{DueDay: 20, RateBP: 2499, MinPaymentCents: cents(2500), PaidFromAccountID: &caseys}
	f.check(f.svc.SetDetails(f.ctx, f.casey, card, d))
	d.DueDay = 22
	f.check(f.svc.SetDetails(f.ctx, f.jordan, card, d))
	got, err := f.svc.Details(f.ctx, f.casey, card)
	f.check(err)
	if got.DueDay != 22 || got.PaidFromAccountID == nil || *got.PaidFromAccountID != caseys {
		t.Fatalf("details = %+v", got)
	}
	other := f.card(f.casey, "Store card", 10)
	f.share(other, f.jordan, accounts.RightsEdit)
	if err := f.svc.SetDetails(f.ctx, f.jordan, other, d); validationField(err) != "paidFromAccountId" {
		t.Fatalf("a new pick with view rights = %v", err)
	}
}

// TestSetDetailsRefusesAGuessedPayingAccount: an editor of a card who cannot
// see its paying account gets the same refusal for the right ID as for a
// wrong one, so a guess confirms nothing.
func TestSetDetailsRefusesAGuessedPayingAccount(t *testing.T) {
	f := newLinkFixture(t)
	card := f.card(f.casey, "Visa", 20)
	f.share(card, f.jordan, accounts.RightsEdit)
	caseys := f.syncedAccount(f.casey, accounts.KindChecking, "Casey checking")
	other := f.syncedAccount(f.casey, accounts.KindChecking, "Casey other")
	d := accounts.Details{DueDay: 20, RateBP: 2499, MinPaymentCents: cents(2500), PaidFromAccountID: &caseys}
	f.check(f.svc.SetDetails(f.ctx, f.casey, card, d))
	d.DueDay = 22
	right := f.svc.SetDetails(f.ctx, f.jordan, card, d)
	d.PaidFromAccountID = &other
	wrong := f.svc.SetDetails(f.ctx, f.jordan, card, d)
	if validationField(right) != "paidFromAccountId" || validationField(wrong) != "paidFromAccountId" || right.Error() != wrong.Error() {
		t.Fatalf("right guess = %v, wrong guess = %v", right, wrong)
	}
	// Leaving it out still keeps it.
	d.PaidFromAccountID = nil
	f.check(f.svc.SetDetails(f.ctx, f.jordan, card, d))
	got, err := f.svc.Details(f.ctx, f.casey, card)
	f.check(err)
	if got.DueDay != 22 || got.PaidFromAccountID == nil || *got.PaidFromAccountID != caseys {
		t.Fatalf("details = %+v", got)
	}
}

// TestRecurringPaidFromWaitsForPayerChange: a pick that waits for a change of
// payer sees the new payer, and never puts the former one's account on the
// new payer's split.
func TestRecurringPaidFromWaitsForPayerChange(t *testing.T) {
	f := newLinkFixture(t)
	r := f.mortgage()
	tx, err := f.db.Begin(f.ctx)
	f.check(err)
	defer func() { _ = tx.Rollback(f.ctx) }()
	b, err := bills.Lock(f.ctx, tx, r.ID)
	f.check(err)
	_, err = f.sp.SetSplit(f.ctx, tx, f.jordan, b, splits.SplitInput{GroupID: f.group, BillTypeID: f.electric, Payer: f.casey,
		FromOn: day("2026-11-01")})
	f.check(err)

	picked := make(chan error, 1)
	go func() { picked <- f.svc.SetRecurringPaidFrom(f.ctx, f.jordan, r.ID, &f.everyday) }()
	f.waitForLock()
	f.check(tx.Commit(f.ctx))
	if err := <-picked; !errors.Is(err, accounts.ErrForbidden) {
		t.Fatalf("pick by the former payer = %v, want ErrForbidden", err)
	}
	if n := f.count(`bill_splits where paid_from_account_id is not null`); n != 0 {
		t.Fatal("Jordan's account is on Casey's split")
	}
}

// waitForLock waits until a session waits for a lock another one holds.
func (f *linkFixture) waitForLock() {
	f.t.Helper()
	for i := 0; f.count(`pg_stat_activity where datname = current_database() and wait_event_type = 'Lock'`) == 0; i++ {
		if i == 500 {
			f.t.Fatal("nothing waits for the lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestLockOrder: a write that touches a split, a bill and an account locks
// them in that order. While the first is held by another session, the later
// ones stay free.
func TestLockOrder(t *testing.T) {
	const (
		group   = `select 1 from split_groups where id = $1 for update nowait`
		bill    = `select 1 from bills where id = $1 for update nowait`
		account = `select 1 from accounts where id = $1 for update nowait`
	)
	for name, c := range map[string]struct {
		held, free string
		run        func(f *linkFixture, bill int64) error
	}{
		"pick, group before bill": {group, bill, func(f *linkFixture, bill int64) error {
			return f.svc.SetRecurringPaidFrom(f.ctx, f.jordan, bill, nil)
		}},
		"pick, bill before account": {bill, account, func(f *linkFixture, bill int64) error {
			return f.svc.SetRecurringPaidFrom(f.ctx, f.jordan, bill, &f.everyday)
		}},
		"remove account, group before account": {group, account, func(f *linkFixture, _ int64) error {
			return f.svc.RemoveAccount(f.ctx, f.jordan, f.everyday)
		}},
		"remove account, bill before account": {bill, account, func(f *linkFixture, _ int64) error {
			return f.svc.RemoveAccount(f.ctx, f.jordan, f.everyday)
		}},
		"share, bill before account": {bill, account, func(f *linkFixture, _ int64) error {
			return f.svc.Share(f.ctx, f.jordan, f.everyday, f.casey, accounts.RightsView)
		}},
		"hide, bill before account": {bill, account, func(f *linkFixture, _ int64) error {
			_, err := f.svc.UpdateAccount(f.ctx, f.jordan, f.everyday, accounts.AccountUpdate{Hidden: ptr(true)})
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			r := f.mortgage()
			f.check(f.svc.SetRecurringPaidFrom(f.ctx, f.jordan, r.ID, &f.everyday))
			ids := map[string]int64{group: f.group, bill: r.ID, account: f.everyday}
			tx, err := f.db.Begin(f.ctx)
			f.check(err)
			defer func() { _ = tx.Rollback(f.ctx) }()
			_, err = tx.Exec(f.ctx, c.held, ids[c.held])
			f.check(err)
			done := make(chan error, 1)
			go func() { done <- c.run(f, r.ID) }()
			f.waitForLock()
			if _, err := tx.Exec(f.ctx, c.free, ids[c.free]); err != nil {
				t.Errorf("the later lock is taken: %v", err)
				f.check(tx.Rollback(f.ctx))
			} else {
				f.check(tx.Commit(f.ctx))
			}
			f.check(<-done)
		})
	}
}
