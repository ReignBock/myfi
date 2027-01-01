package api_test

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReignBock/myfi/internal/api/apitest"
	"github.com/ReignBock/myfi/internal/money"
)

type paySourceBody struct {
	ID        int64   `json:"id"`
	AccountID int64   `json:"accountId"`
	Name      string  `json:"name"`
	Amount    int64   `json:"amountCents"`
	Schedule  string  `json:"schedule"`
	Day1      *int    `json:"day1"`
	Day2      *int    `json:"day2"`
	StartOn   string  `json:"startOn"`
	StoppedOn *string `json:"stoppedOn"`
	ClosedDay string  `json:"closedDay"`
}

type fdTxBody struct {
	txBody
	Repeat string `json:"repeat"`
}

type budgetBillBody struct {
	EntryID     *int64 `json:"entryId"`
	BillID      *int64 `json:"billId"`
	GroupID     int64  `json:"groupId"`
	Payee       string `json:"payee"`
	PayerID     int64  `json:"payerId"`
	Date        string `json:"date"`
	Expected    *bool  `json:"expected"`
	ExpectedC   *int64 `json:"expectedCents"`
	ActualCents *int64 `json:"actualCents"`
}

type payItemBody struct {
	Kind        string          `json:"kind"`
	On          string          `json:"on"`
	Name        string          `json:"name"`
	Amount      int64           `json:"amountCents"`
	Share       *int64          `json:"shareCents"`
	Due         *dueBody        `json:"due"`
	Bill        *budgetBillBody `json:"bill"`
	Transaction *fdTxBody       `json:"transaction"`
	Match       *matchBody      `json:"match"`
	Covered     *bool           `json:"covered"`
	Overdue     *bool           `json:"overdue"`
	Predicted   *bool           `json:"predicted"`
	Expected    *bool           `json:"expected"`
	RefKind     string          `json:"refKind"`
	RefID       *int64          `json:"refId"`
	BillID      *int64          `json:"billId"`
	ScheduledOn string          `json:"scheduledOn"`
	AccountID   *int64          `json:"accountId"`
}

type lookAheadItemBody struct {
	On        string `json:"on"`
	AccountID *int64 `json:"accountId"`
	Amount    int64  `json:"amountCents"`
	Label     string `json:"label"`
	Kind      string `json:"kind"`
	RefID     *int64 `json:"refId"`
	BillID    *int64 `json:"billId"`
	Expected  *bool  `json:"expected"`
	Predicted *bool  `json:"predicted"`
}

type pointBody struct {
	On        string              `json:"on"`
	Balance   int64               `json:"balanceCents"`
	Cause     *string             `json:"cause"`
	Expected  *bool               `json:"expected"`
	Predicted *bool               `json:"predicted"`
	Items     []lookAheadItemBody `json:"items"`
}

type lookAheadBody struct {
	Points   []pointBody `json:"points"`
	Lowest   pointBody   `json:"lowest"`
	Accounts []struct {
		AccountID int64       `json:"accountId"`
		Points    []pointBody `json:"points"`
		Lowest    pointBody   `json:"lowest"`
	} `json:"accounts"`
}

type panelBody struct {
	Members        []personBody   `json:"members"`
	Mine           bool           `json:"mine"`
	CanEdit        bool           `json:"canEdit"`
	Accounts       []accountBody  `json:"accounts"`
	SpendingAmount *int64         `json:"spendingAmountCents"`
	PeriodSpending *int64         `json:"periodSpendingAmountCents"`
	DefaultAccount *int64         `json:"defaultAccountId"`
	Confirm        []struct{}     `json:"confirm"`
	Summary        summaryBody    `json:"summary"`
	Transfers      []struct{}     `json:"possibleTransfers"`
	BillPayments   []struct{}     `json:"possibleBillPayments"`
	ToPay          []payItemBody  `json:"toPay"`
	LookAhead      *lookAheadBody `json:"lookAhead"`
	Upcoming       *struct {
		Balance pointBody `json:"balance"`
		ToPay   int64     `json:"toPayCents"`
		Unknown *int      `json:"unknownCount"`
		Pay     int64     `json:"payCents"`
		PayList []struct {
			Label string `json:"label"`
			On    string `json:"on"`
		} `json:"pay"`
	} `json:"upcoming"`
}

type summaryBody struct {
	In       int64      `json:"inCents"`
	Out      int64      `json:"outCents"`
	Spending int64      `json:"spendingCents"`
	Bills    int64      `json:"billsCents"`
	InTx     []fdTxBody `json:"in"`
	OutTx    []fdTxBody `json:"out"`
	SpendTx  []fdTxBody `json:"spending"`
	BillList []struct {
		Bill  budgetBillBody `json:"bill"`
		Share int64          `json:"shareCents"`
	} `json:"bills"`
	BillTx []fdTxBody `json:"billTransactions"`
}

type financeDayBody struct {
	FinanceDaysSet bool        `json:"financeDaysSet"`
	On             string      `json:"on"`
	PeriodStartOn  string      `json:"periodStartOn"`
	PeriodEndOn    string      `json:"periodEndOn"`
	NextOn         string      `json:"nextOn"`
	LookAheadShown bool        `json:"lookAheadShown"`
	Upcoming       *bool       `json:"upcoming"`
	Panels         []panelBody `json:"panels"`
}

type budgetHistoryBody struct {
	Entries []struct {
		ID     int64          `json:"id"`
		Action string         `json:"action"`
		ViaAI  bool           `json:"viaAi"`
		Actor  *personBody    `json:"actor"`
		Before map[string]any `json:"before"`
		After  map[string]any `json:"after"`
	} `json:"entries"`
	NextBefore *int64 `json:"nextBefore"`
}

func setDays(t *testing.T, e *apitest.Env, who money.PersonID, days ...int) {
	t.Helper()
	wantStatus(t, e.As(who).Do("PUT", at("/me/finance-days"), map[string]any{"days": days}), 200)
}

func financeDay(t *testing.T, e *apitest.Env, who money.PersonID, query string) financeDayBody {
	t.Helper()
	res := e.As(who).Do("GET", at("/finance-day"+query), nil)
	wantStatus(t, res, 200)
	var fd financeDayBody
	res.Decode(&fd)
	return fd
}

func panelWith(t *testing.T, fd financeDayBody, members ...money.PersonID) panelBody {
	t.Helper()
	for _, p := range fd.Panels {
		var ids []money.PersonID
		for _, m := range p.Members {
			ids = append(ids, money.PersonID(m.ID))
		}
		if slices.Equal(ids, members) {
			return p
		}
	}
	t.Fatalf("no panel %v in %+v", members, fd.Panels)
	return panelBody{}
}

func isTrue(b *bool) bool { return b != nil && *b }

func isFalse(b *bool) bool { return b != nil && !*b }

// TestFinanceDayEndpoint: the finance day of the test clock (2026-11-15,
// finance days on the 1st and 15th) through the API, with every expected
// value labeled.
func TestFinanceDayEndpoint(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, riley := e.Person("Jordan"), e.Person("Riley")

	// Without finance days the screen asks for them and shows nothing else.
	if fd := financeDay(t, e, riley, ""); fd.FinanceDaysSet || fd.On != "" || fd.Panels == nil || len(fd.Panels) != 0 {
		t.Fatalf("no finance days = %+v", fd)
	}

	setDays(t, e, jordan, 1, 15)
	checking := syncedAccount(t, e, jordan, "Everyday", "checking", 300000)
	syncedTx(t, e, checking, "2026-11-03", 100000, "Payroll")
	coffee := syncedTx(t, e, checking, "2026-11-05", -2500, "Coffee")
	wantStatus(t, e.As(jordan).Do("PUT", at("/budgets"), map[string]any{"members": []int64{int64(jordan)},
		"spendingAmountCents": 50000, "defaultAccountId": checking}), 204)
	wantStatus(t, e.As(jordan).Do("POST", at("/accounts/%d/pay-sources", checking), map[string]any{"name": "Salary",
		"amountCents": 250000, "schedule": "monthly", "day1": 1, "startOn": "2026-11-01", "closedDay": "keep"}), 201)
	insurance := newBill(t, e, jordan, billFrom(checking, "Car insurance", "2026-11-20", 12000, "yearly"))

	fd := financeDay(t, e, jordan, "")
	if !fd.FinanceDaysSet || fd.On != "2026-11-15" || fd.PeriodStartOn != "2026-11-01" || fd.PeriodEndOn != "2026-11-14" ||
		fd.NextOn != "2026-12-01" || !fd.LookAheadShown || len(fd.Panels) != 1 {
		t.Fatalf("finance day = %+v", fd)
	}
	p := fd.Panels[0]
	if !p.Mine || !p.CanEdit || len(p.Members) != 1 || p.Members[0] != (personBody{int64(jordan), "Jordan"}) ||
		len(p.Accounts) != 1 || p.Accounts[0].ID != checking || p.SpendingAmount == nil || *p.SpendingAmount != 50000 ||
		p.PeriodSpending != nil || p.DefaultAccount == nil || *p.DefaultAccount != checking ||
		p.Confirm == nil || p.Transfers == nil || p.BillPayments == nil {
		t.Fatalf("panel = %+v", p)
	}
	s := p.Summary
	if s.In != 100000 || s.Out != 2500 || s.Spending != 2500 || s.Bills != 0 || len(s.InTx) != 1 ||
		len(s.SpendTx) != 1 || s.SpendTx[0].ID != coffee || s.SpendTx[0].Repeat != "none" || s.BillList == nil || s.BillTx == nil {
		t.Fatalf("summary = %+v", s)
	}
	if len(p.ToPay) != 1 {
		t.Fatalf("to pay = %+v", p.ToPay)
	}
	if it := p.ToPay[0]; it.Kind != "bill" || it.On != "2026-11-20" || it.Name != "Car insurance" || it.Amount != 12000 ||
		!isTrue(it.Expected) || !isFalse(it.Predicted) || !isFalse(it.Covered) || !isFalse(it.Overdue) ||
		it.RefKind != "bill" || it.RefID != nil || it.BillID == nil ||
		*it.BillID != insurance.ID || it.AccountID == nil || *it.AccountID != checking || it.Transaction != nil || it.Share != nil || it.Bill != nil || it.Due != nil {
		t.Fatalf("to pay = %+v", it)
	}

	la := p.LookAhead
	if la == nil || len(la.Points) != 25 || len(la.Accounts) != 1 || la.Accounts[0].AccountID != checking ||
		len(la.Accounts[0].Points) != 25 {
		t.Fatalf("look-ahead = %+v", la)
	}
	first, second := la.Points[0], la.Points[1]
	if first.On != "2026-11-15" || first.Balance != 300000-50000 || first.Cause == nil || *first.Cause != "Spending Budget" ||
		!isTrue(first.Expected) || !isFalse(first.Predicted) || len(first.Items) != 1 {
		t.Fatalf("first point = %+v", first)
	}
	if it := first.Items[0]; it.Kind != "spending" || it.Amount != -50000 || it.RefID != nil || !isTrue(it.Expected) ||
		it.AccountID == nil || *it.AccountID != checking {
		t.Fatalf("spending item = %+v", it)
	}
	if second.On != "2026-12-01" || second.Balance != 300000-50000-12000+250000-50000 || len(second.Items) != 3 {
		t.Fatalf("second point = %+v", second)
	}
	var kinds []string
	for _, it := range second.Items {
		kinds = append(kinds, it.Kind)
		if !isTrue(it.Expected) || !isFalse(it.Predicted) {
			t.Fatalf("item %+v is not labeled expected", it)
		}
	}
	if slices.Sort(kinds); !slices.Equal(kinds, []string{"bill", "pay", "spending"}) {
		t.Fatalf("second point items = %v", kinds)
	}
	if la.Accounts[0].Points[1].Items != nil || la.Lowest.On == "" || !isTrue(la.Lowest.Expected) || la.Lowest.Items != nil {
		t.Fatalf("account line %+v, lowest %+v", la.Accounts[0].Points[1], la.Lowest)
	}

	// A past finance day has steps 1 to 3 and no look-ahead.
	past := financeDay(t, e, jordan, "?on=2026-11-10")
	if past.On != "2026-11-01" || past.PeriodStartOn != "2026-10-15" || past.LookAheadShown || past.Panels[0].LookAhead != nil {
		t.Fatalf("past finance day = %+v", past)
	}
	// A finance day after the current one is refused.
	// The upcoming finance day has the look-ahead's balance and no look-ahead.
	next := financeDay(t, e, jordan, "?on=2026-12-01")
	if next.On != "2026-12-01" || next.LookAheadShown || !isTrue(next.Upcoming) || !isFalse(past.Upcoming) {
		t.Fatalf("upcoming finance day = %+v", next)
	}
	if u := next.Panels[0].Upcoming; u == nil || u.Balance.On != second.On || u.Balance.Balance != second.Balance ||
		u.ToPay != 0 || u.Pay != 250000 || len(u.PayList) != 1 || u.PayList[0].On != "2026-12-01" || u.Unknown == nil || *u.Unknown != 0 || next.Panels[0].LookAhead != nil || past.Panels[0].Upcoming != nil {
		t.Fatalf("upcoming = %+v", u)
	}
	if p := wantProblem(t, e.As(jordan).Do("GET", at("/finance-day?on=2026-12-15"), nil), 422); p.Field != "on" {
		t.Fatalf("later day = %+v", p)
	}
	wantProblem(t, e.As(jordan).Do("GET", at("/finance-day?on=someday"), nil), 400)
	wantStatus(t, e.AsToken(jordan, "read:accounts").Do("GET", at("/finance-day"), nil), 200)
}

// TestSetBudgetNeedsEditOnPanel: a panel's settings need edit rights on all
// its accounts; a panel the caller does not see is not found.
func TestSetBudgetNeedsEditOnPanel(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey, riley := e.Person("Jordan"), e.Person("Casey"), e.Person("Riley")
	joint := syncedAccount(t, e, jordan, "Joint", "checking", 100000)
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/shares/%d", joint, casey), map[string]any{"rights": "view"}), 204)
	members := []int64{int64(casey), int64(jordan)}
	body := map[string]any{"members": members, "spendingAmountCents": 80000, "defaultAccountId": joint}

	wantProblem(t, e.As(casey).Do("PUT", at("/budgets"), body), 403)
	wantProblem(t, e.As(riley).Do("PUT", at("/budgets"), body), 404)
	wantProblem(t, e.As(jordan).Do("PUT", at("/budgets"), map[string]any{"members": members, "defaultAccountId": joint}), 400)
	wantProblem(t, e.As(jordan).Do("PUT", at("/budgets"), map[string]any{"members": members, "spendingAmountCents": nil,
		"defaultAccountId": joint}), 400)
	// An omitted default never clears: it answers 400.
	wantProblem(t, e.As(jordan).Do("PUT", at("/budgets"), map[string]any{"members": members, "spendingAmountCents": 80000}), 400)
	if p := wantProblem(t, e.As(jordan).Do("PUT", at("/budgets"), map[string]any{"members": members,
		"spendingAmountCents": -1, "defaultAccountId": nil}), 422); p.Field != "spendingAmountCents" {
		t.Fatalf("negative amount = %+v", p)
	}
	other := syncedAccount(t, e, jordan, "Other", "checking", 0)
	if p := wantProblem(t, e.As(jordan).Do("PUT", at("/budgets"), map[string]any{"members": members,
		"spendingAmountCents": 80000, "defaultAccountId": other}), 422); p.Field != "defaultAccountId" {
		t.Fatalf("default outside the panel = %+v", p)
	}
	if p := wantProblem(t, e.As(jordan).Do("PUT", at("/budgets"), map[string]any{"members": []int64{},
		"spendingAmountCents": 0, "defaultAccountId": nil}), 422); p.Field != "members" {
		t.Fatalf("no members = %+v", p)
	}
	wantProblem(t, e.AsToken(jordan, "read:accounts").Do("PUT", at("/budgets"), body), 403)

	wantStatus(t, e.As(jordan).Do("PUT", at("/budgets"), body), 204)
	setDays(t, e, casey, 1, 15)
	p := panelWith(t, financeDay(t, e, casey, ""), jordan, casey)
	if p.Mine || p.CanEdit || p.SpendingAmount == nil || *p.SpendingAmount != 80000 || p.DefaultAccount == nil || *p.DefaultAccount != joint {
		t.Fatalf("Casey's view = %+v", p)
	}

	// Null clears the default; the amount stays as sent.
	wantStatus(t, e.As(jordan).Do("PUT", at("/budgets"), map[string]any{"members": members, "spendingAmountCents": 80000,
		"defaultAccountId": nil}), 204)
	if p := panelWith(t, financeDay(t, e, casey, ""), jordan, casey); p.DefaultAccount != nil || *p.SpendingAmount != 80000 {
		t.Fatalf("after clearing the default = %+v", p)
	}
}

// TestPaySourceCRUD: pay sources are added, changed and removed with edit
// rights on their account.
func TestPaySourceCRUD(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey, riley := e.Person("Jordan"), e.Person("Casey"), e.Person("Riley")
	checking := syncedAccount(t, e, jordan, "Everyday", "checking", 100000)
	card := syncedAccount(t, e, jordan, "Visa", "card", -5000)
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/shares/%d", checking, casey), map[string]any{"rights": "view"}), 204)
	add := at("/accounts/%d/pay-sources", checking)
	body := map[string]any{"name": " Salary ", "amountCents": 250000, "schedule": "semimonthly", "day1": 20, "day2": 5,
		"startOn": "2026-11-05"}

	res := e.As(jordan).Do("POST", add, body)
	wantStatus(t, res, 201)
	var ps paySourceBody
	res.Decode(&ps)
	if ps.ID == 0 || ps.AccountID != checking || ps.Name != "Salary" || ps.Amount != 250000 || ps.Schedule != "semimonthly" ||
		ps.Day1 == nil || *ps.Day1 != 5 || ps.Day2 == nil || *ps.Day2 != 20 || ps.StartOn != "2026-11-05" || ps.StoppedOn != nil || ps.ClosedDay != "before" {
		t.Fatalf("added = %+v", ps)
	}
	wantProblem(t, e.As(casey).Do("POST", add, body), 403)
	wantProblem(t, e.As(riley).Do("POST", add, body), 404)
	if p := wantProblem(t, e.As(jordan).Do("POST", at("/accounts/%d/pay-sources", card), body), 422); p.Field != "accountId" {
		t.Fatalf("pay into a card = %+v", p)
	}
	for field, bad := range map[string]map[string]any{
		"schedule":    {"name": "Salary", "amountCents": 100, "schedule": "daily", "startOn": "2026-11-05"},
		"amountCents": {"name": "Salary", "amountCents": 0, "schedule": "weekly", "startOn": "2026-11-05"},
		"day1":        {"name": "Salary", "amountCents": 100, "schedule": "weekly", "day1": 3, "startOn": "2026-11-05"},
		"stoppedOn":   {"name": "Salary", "amountCents": 100, "schedule": "weekly", "startOn": "2026-11-05", "stoppedOn": "2026-11-01"},
	} {
		if p := wantProblem(t, e.As(jordan).Do("POST", add, bad), 422); p.Field != field {
			t.Fatalf("%s: %+v", field, p)
		}
	}

	one := at("/pay-sources/%d", ps.ID)
	res = e.As(jordan).Do("PUT", one, map[string]any{"name": "Salary", "amountCents": 260000, "schedule": "biweekly",
		"startOn": "2026-11-06", "stoppedOn": "2027-06-01"})
	wantStatus(t, res, 200)
	ps = paySourceBody{}
	res.Decode(&ps)
	if ps.Amount != 260000 || ps.Schedule != "biweekly" || ps.Day1 != nil || ps.Day2 != nil || ps.StoppedOn == nil || *ps.StoppedOn != "2027-06-01" {
		t.Fatalf("changed = %+v", ps)
	}
	wantProblem(t, e.As(casey).Do("PUT", one, body), 403)
	wantProblem(t, e.As(riley).Do("PUT", one, body), 404)
	wantProblem(t, e.As(jordan).Do("PUT", at("/pay-sources/%d", ps.ID+1000), body), 404)

	// An account that no longer takes pay: remove the pay source instead.
	wantStatus(t, e.As(jordan).Do("PATCH", at("/accounts/%d", checking), map[string]any{"hidden": true}), 200)
	if p := wantProblem(t, e.As(jordan).Do("PUT", one, body), 422); p.Field != "accountId" || !strings.Contains(p.Detail, "Remove the pay source") {
		t.Fatalf("hidden account = %+v", p)
	}
	wantStatus(t, e.As(jordan).Do("PATCH", at("/accounts/%d", checking), map[string]any{"hidden": false}), 200)

	wantProblem(t, e.As(casey).Do("DELETE", one, nil), 403)
	wantStatus(t, e.As(jordan).Do("DELETE", one, nil), 204)
	wantProblem(t, e.As(jordan).Do("DELETE", one, nil), 404)

	var h budgetHistoryBody
	e.As(jordan).Do("GET", at("/income/history"), nil).Decode(&h)
	var actions []string
	for _, en := range h.Entries {
		actions = append(actions, en.Action)
	}
	if !slices.Equal(actions, []string{"pay.removed", "pay.updated", "pay.added"}) {
		t.Fatalf("history = %v", actions)
	}
}

// TestAnswerPay: late pay shows on the current finance day until a deposit is
// matched to it or it is not coming.
func TestAnswerPay(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	checking := syncedAccount(t, e, jordan, "Everyday", "checking", 100000)
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/shares/%d", checking, casey), map[string]any{"rights": "view"}), 204)
	wantStatus(t, e.As(jordan).Do("PUT", at("/me/finance-days"), map[string]any{"days": []int{1, 15}}), 200)
	var me struct {
		Today string `json:"today"`
	}
	e.As(jordan).Do("GET", at("/me"), nil).Decode(&me)
	today, err := time.Parse("2006-01-02", me.Today)
	if err != nil {
		t.Fatal(err)
	}
	ago := func(n int) string { return today.AddDate(0, 0, -n).Format("2006-01-02") }
	res := e.As(jordan).Do("POST", at("/accounts/%d/pay-sources", checking), map[string]any{"name": "Salary", "amountCents": 250000,
		"schedule": "weekly", "closedDay": "keep", "startOn": ago(9), "stoppedOn": today.AddDate(0, 0, 1).Format("2006-01-02")})
	wantStatus(t, res, 201)
	var ps paySourceBody
	res.Decode(&ps)
	tx := syncedTx(t, e, checking, ago(1), 90000, "PAYROLL")

	type late struct {
		Source   int64      `json:"paySourceId"`
		On       string     `json:"on"`
		Amount   int64      `json:"amountCents"`
		Expected bool       `json:"expected"`
		Deposits []fdTxBody `json:"deposits"`
	}
	read := func() []late {
		var fd struct {
			Panels []struct {
				Accounts []accountBody `json:"accounts"`
				LatePay  []late        `json:"latePay"`
			} `json:"panels"`
		}
		res := e.As(jordan).Do("GET", at("/finance-day"), nil)
		wantStatus(t, res, 200)
		res.Decode(&fd)
		for _, p := range fd.Panels {
			if len(p.Accounts) > 0 {
				return p.LatePay
			}
		}
		t.Fatal("no panel with accounts")
		return nil
	}
	got := read()
	if len(got) != 1 || got[0].Source != ps.ID || got[0].On != ago(2) || got[0].Amount != 250000 || !got[0].Expected || len(got[0].Deposits) != 1 {
		t.Fatalf("late = %+v", got)
	}
	path := at("/pay-sources/%d/answers", ps.ID)
	body := map[string]any{"on": ago(2), "transactionId": tx}
	wantProblem(t, e.As(casey).Do("POST", path, body), 403)
	if p := wantProblem(t, e.As(jordan).Do("POST", path, map[string]any{"on": ago(3)}), 422); p.Field != "on" {
		t.Fatalf("a day without pay = %+v", p)
	}
	wantStatus(t, e.As(jordan).Do("POST", path, body), 204)
	wantProblem(t, e.As(jordan).Do("POST", path, map[string]any{"on": ago(2)}), 409)
	if got := read(); len(got) != 0 {
		t.Fatalf("late after the answer = %+v", got)
	}
	wantStatus(t, e.As(jordan).Do("DELETE", at("/transactions/%d/links", tx), nil), 204)
	wantStatus(t, e.As(jordan).Do("POST", path, map[string]any{"on": ago(2)}), 204)
	if got := read(); len(got) != 0 {
		t.Fatalf("late after not coming = %+v", got)
	}
}

// TestExpectedRepeatRoundTrip: an expected transaction's repeat is set when
// added, kept when a change leaves it out, and shown in the list.
func TestExpectedRepeatRoundTrip(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	checking := syncedAccount(t, e, jordan, "Everyday", "checking", 100000)
	res := e.As(jordan).Do("POST", at("/accounts/%d/expected", checking), map[string]any{"postedOn": "2026-12-01",
		"amountCents": 150000, "description": "Allowance", "repeat": "monthly"})
	wantStatus(t, res, 201)
	var tx fdTxBody
	res.Decode(&tx)
	if tx.Repeat != "monthly" || tx.Source != "expected" {
		t.Fatalf("added = %+v", tx)
	}
	one := at("/entries/%d", tx.ID)
	res = e.As(jordan).Do("PATCH", one, map[string]any{"postedOn": "2026-12-02", "amountCents": 155000, "description": "Allowance"})
	wantStatus(t, res, 200)
	res.Decode(&tx)
	if tx.Repeat != "monthly" || tx.Amount != 155000 {
		t.Fatalf("changed without a repeat = %+v", tx)
	}
	res = e.As(jordan).Do("PATCH", one, map[string]any{"postedOn": "2026-12-02", "amountCents": 155000, "description": "Allowance",
		"repeat": "yearly"})
	wantStatus(t, res, 200)
	res.Decode(&tx)
	if tx.Repeat != "yearly" {
		t.Fatalf("changed to yearly = %+v", tx)
	}
	var page struct {
		Transactions []fdTxBody `json:"transactions"`
	}
	e.As(jordan).Do("GET", at("/accounts/%d/transactions", checking), nil).Decode(&page)
	if len(page.Transactions) != 1 || page.Transactions[0].Repeat != "yearly" {
		t.Fatalf("list = %+v", page.Transactions)
	}
	// One-off by default.
	res = e.As(jordan).Do("POST", at("/accounts/%d/expected", checking), map[string]any{"postedOn": "2026-12-03",
		"amountCents": 2000, "description": "Refund"})
	res.Decode(&tx)
	if res.Status != 201 || tx.Repeat != "none" {
		t.Fatalf("no repeat = %d %+v", res.Status, tx)
	}
	if p := wantProblem(t, e.As(jordan).Do("POST", at("/accounts/%d/expected", checking), map[string]any{"postedOn": "2026-12-03",
		"amountCents": 2000, "description": "Refund", "repeat": "weekly"}), 422); p.Field != "repeat" {
		t.Fatalf("weekly = %+v", p)
	}
	cash := createManual(t, e, jordan, "Cash box", "checking", 5000, "2026-11-01")
	if p := wantProblem(t, e.As(jordan).Do("POST", at("/accounts/%d/entries", cash.ID), map[string]any{"postedOn": "2026-11-03",
		"amountCents": -2000, "description": "Lunch", "repeat": "monthly"}), 422); p.Field != "repeat" {
		t.Fatalf("a repeating hand entry = %+v", p)
	}
}

// TestMarkExpectedHandled: a one-off expected transaction goes, a repeating
// one moves to its next date, and anything else is refused.
func TestMarkExpectedHandled(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	checking := syncedAccount(t, e, jordan, "Everyday", "checking", 100000)
	add := func(on, repeat string) int64 {
		res := e.As(jordan).Do("POST", at("/accounts/%d/expected", checking), map[string]any{"postedOn": on,
			"amountCents": 4000, "description": "Refund", "repeat": repeat})
		wantStatus(t, res, 201)
		var tx fdTxBody
		res.Decode(&tx)
		return tx.ID
	}
	once, monthly := add("2026-11-10", "none"), add("2026-11-12", "monthly")
	wantProblem(t, e.As(casey).Do("POST", at("/transactions/%d/handled", once), nil), 404)
	wantStatus(t, e.As(jordan).Do("POST", at("/transactions/%d/handled", once), nil), 204)
	wantProblem(t, e.As(jordan).Do("POST", at("/transactions/%d/handled", once), nil), 404)
	wantStatus(t, e.As(jordan).Do("POST", at("/transactions/%d/handled", monthly), nil), 204)

	var page struct {
		Transactions []fdTxBody `json:"transactions"`
	}
	e.As(jordan).Do("GET", at("/accounts/%d/transactions", checking), nil).Decode(&page)
	if len(page.Transactions) != 1 || page.Transactions[0].ID != monthly || page.Transactions[0].PostedOn != "2026-12-12" {
		t.Fatalf("after handling = %+v", page.Transactions)
	}
	synced := syncedTx(t, e, checking, "2026-11-10", -4000, "GYM")
	if p := wantProblem(t, e.As(jordan).Do("POST", at("/transactions/%d/handled", synced), nil), 422); p.Field != "transactionId" {
		t.Fatalf("synced = %+v", p)
	}
	var hist []struct {
		Action string         `json:"action"`
		After  map[string]any `json:"after"`
	}
	e.As(jordan).Do("GET", at("/accounts/%d/history", checking), nil).Decode(&hist)
	// Oldest first: the one-off has nothing after it, the monthly its next date.
	n := len(hist)
	if n < 2 || hist[n-2].Action != "expected.handled" || hist[n-2].After != nil || hist[n-1].Action != "expected.handled" ||
		hist[n-1].After["nextOn"] != "2026-12-12" {
		t.Fatalf("history = %+v", hist)
	}
}

// TestSplitPaidFrom: only a split bill's payer picks the account it is paid
// from; the pick moves the bill into that account's panel.
func TestSplitPaidFrom(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey, riley := e.Person("Jordan"), e.Person("Casey"), e.Person("Riley")
	setDays(t, e, jordan, 1, 15)
	checking := syncedAccount(t, e, jordan, "Everyday", "checking", 100000)
	joint := syncedAccount(t, e, jordan, "Joint", "checking", 200000)
	card := syncedAccount(t, e, jordan, "Visa", "card", -5000)
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/shares/%d", joint, casey), map[string]any{"rights": "edit"}), 204)
	g := createHouse(t, e, jordan, casey)
	var bt billTypeBody
	e.As(jordan).Do("POST", fmt.Sprintf("/api/v1/groups/%d/bill-types", g.ID), halfBody("Power", int64(jordan), int64(casey))).Decode(&bt)
	r := newBill(t, e, jordan, map[string]any{"name": "Power Co", "expectedCents": 10000, "firstOn": "2026-12-20", "repeat": "monthly",
		"split": map[string]any{"groupId": g.ID, "billTypeId": bt.ID, "payerId": int64(jordan)}})
	pick := at("/bills/%d/split/paid-from", r.ID)

	wantProblem(t, e.As(casey).Do("PUT", pick, map[string]any{"paidFromAccountId": joint}), 403)
	wantProblem(t, e.As(riley).Do("PUT", pick, map[string]any{"paidFromAccountId": joint}), 404)
	if p := wantProblem(t, e.As(jordan).Do("PUT", pick, map[string]any{"paidFromAccountId": card}), 422); p.Field != "paidFromAccountId" {
		t.Fatalf("a card = %+v", p)
	}
	read := func() *int64 {
		t.Helper()
		var b oneBillBody
		e.As(jordan).Do("GET", at("/bills/%d", r.ID), nil).Decode(&b)
		return b.PaidFrom
	}
	if got := read(); got != nil {
		t.Fatalf("before a pick = %d", *got)
	}
	wantStatus(t, e.As(jordan).Do("PUT", pick, map[string]any{"paidFromAccountId": joint}), 204)
	if got := read(); got == nil || *got != joint {
		t.Fatalf("after a pick = %v", got)
	}

	// The December due date lands in the joint panel, named by its bill.
	fd := financeDay(t, e, jordan, "")
	var found bool
	for _, pt := range panelWith(t, fd, jordan, casey).LookAhead.Points {
		for _, it := range pt.Items {
			if it.Kind == "bill" && it.On == "2026-12-20" {
				found = it.BillID != nil && *it.BillID == r.ID && it.RefID == nil && it.Amount == -10000 &&
					it.AccountID != nil && *it.AccountID == joint
			}
		}
	}
	if !found {
		t.Fatalf("joint panel = %+v", panelWith(t, fd, jordan, casey).LookAhead)
	}

	// An omitted account never clears the pick: it answers 400.
	wantProblem(t, e.As(jordan).Do("PUT", pick, map[string]any{}), 400)
	if got := read(); got == nil || *got != joint {
		t.Fatalf("after an empty body = %v", got)
	}
	wantStatus(t, e.As(jordan).Do("PUT", pick, map[string]any{"paidFromAccountId": nil}), 204)
	var h budgetHistoryBody
	e.As(jordan).Do("GET", at("/budgets/history?members=%d&members=%d", jordan, casey), nil).Decode(&h)
	if len(h.Entries) != 2 || h.Entries[0].Action != "recurring.paidfrom" || h.Entries[0].After != nil ||
		h.Entries[1].After["accountId"] != float64(joint) {
		t.Fatalf("history = %+v", h.Entries)
	}

	// A card's details take the account its payments come from.
	visa := createManual(t, e, jordan, "Store card", "card", -30000, "2026-11-01")
	details := at("/accounts/%d/details", visa.ID)
	if p := wantProblem(t, e.As(jordan).Do("PUT", details, map[string]any{"dueDay": 20, "rateBp": 0, "minPaymentCents": 2500,
		"paidFromAccountId": card}), 422); p.Field != "paidFromAccountId" {
		t.Fatalf("paid from a card = %+v", p)
	}
	wantStatus(t, e.As(jordan).Do("PUT", details, map[string]any{"dueDay": 20, "rateBp": 0, "minPaymentCents": 2500,
		"paidFromAccountId": checking}), 204)
	var view struct {
		Details struct {
			PaidFrom *int64 `json:"paidFromAccountId"`
			Clear    *bool  `json:"paidFromClear"`
		} `json:"details"`
	}
	e.As(jordan).Do("GET", details, nil).Decode(&view)
	if view.Details.PaidFrom == nil || *view.Details.PaidFrom != checking || view.Details.Clear != nil {
		t.Fatalf("details = %+v", view.Details)
	}
	// Casey sees the card but not the checking account it is paid from.
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/shares/%d", visa.ID, casey), map[string]any{"rights": "view"}), 204)
	view.Details.PaidFrom = nil
	e.As(casey).Do("GET", details, nil).Decode(&view)
	if view.Details.PaidFrom != nil {
		t.Fatalf("Casey sees paid from %d", *view.Details.PaidFrom)
	}
	// The owner's paidFromClear removes an account another editor picked.
	caseys := syncedAccount(t, e, casey, "Casey checking", "checking", 0)
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/shares/%d", visa.ID, casey), map[string]any{"rights": "edit"}), 204)
	wantStatus(t, e.As(casey).Do("PUT", details, map[string]any{"dueDay": 20, "rateBp": 0, "minPaymentCents": 2500,
		"paidFromAccountId": caseys}), 204)
	wantStatus(t, e.As(jordan).Do("PUT", details, map[string]any{"dueDay": 20, "rateBp": 0, "minPaymentCents": 2500}), 204)
	view.Details.PaidFrom = nil
	e.As(casey).Do("GET", details, nil).Decode(&view)
	if view.Details.PaidFrom == nil || *view.Details.PaidFrom != caseys {
		t.Fatalf("Jordan's save without the account cleared it: %+v", view.Details)
	}
	wantStatus(t, e.As(jordan).Do("PUT", details, map[string]any{"dueDay": 20, "rateBp": 0, "minPaymentCents": 2500,
		"paidFromClear": true}), 204)
	view.Details.PaidFrom = nil
	e.As(casey).Do("GET", details, nil).Decode(&view)
	if view.Details.PaidFrom != nil {
		t.Fatalf("after the owner's clear = %d", *view.Details.PaidFrom)
	}
}

// TestBudgetHistoryEndpoint: a panel's history pages newest first, and only
// people who see the panel read it.
func TestBudgetHistoryEndpoint(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, riley := e.Person("Jordan"), e.Person("Riley")
	setDays(t, e, jordan, 1, 15)
	checking := syncedAccount(t, e, jordan, "Everyday", "checking", 100000)
	mine := []int64{int64(jordan)}
	wantStatus(t, e.As(jordan).Do("PUT", at("/budgets"), map[string]any{"members": mine, "spendingAmountCents": 50000,
		"defaultAccountId": nil}), 204)
	wantStatus(t, e.As(jordan).Do("PUT", at("/budgets"), map[string]any{"members": mine, "spendingAmountCents": 60000,
		"defaultAccountId": checking}), 204)
	// The same values record nothing.
	wantStatus(t, e.As(jordan).Do("PUT", at("/budgets"), map[string]any{"members": mine, "spendingAmountCents": 60000,
		"defaultAccountId": checking}), 204)

	path := at("/budgets/history?members=%d", jordan)
	var h budgetHistoryBody
	res := e.As(jordan).Do("GET", path, nil)
	wantStatus(t, res, 200)
	res.Decode(&h)
	var actions []string
	for _, en := range h.Entries {
		actions = append(actions, en.Action)
	}
	if !slices.Equal(actions, []string{"budget.default", "budget.amount", "budget.amount"}) || h.NextBefore != nil {
		t.Fatalf("history = %+v", h)
	}
	en := h.Entries[1]
	if en.ViaAI || en.Actor == nil || en.Actor.ID != int64(jordan) || en.Before["amountCents"] != float64(50000) ||
		en.After["amountCents"] != float64(60000) || en.After["fromOn"] != "2026-11-15" {
		t.Fatalf("amount entry = %+v", en)
	}

	var page budgetHistoryBody
	e.As(jordan).Do("GET", path+"&limit=2", nil).Decode(&page)
	if len(page.Entries) != 2 || page.NextBefore == nil || *page.NextBefore != page.Entries[1].ID {
		t.Fatalf("first page = %+v", page)
	}
	e.As(jordan).Do("GET", fmt.Sprintf("%s&limit=2&before=%d", path, *page.NextBefore), nil).Decode(&page)
	if len(page.Entries) != 1 || page.Entries[0].ID != h.Entries[2].ID || page.NextBefore != nil {
		t.Fatalf("second page = %+v", page)
	}

	wantProblem(t, e.As(riley).Do("GET", path, nil), 404)
	wantProblem(t, e.As(jordan).Do("GET", at("/budgets/history"), nil), 400)
	if p := wantProblem(t, e.As(jordan).Do("GET", path+"&limit=0", nil), 422); p.Field != "limit" {
		t.Fatalf("limit 0 = %+v", p)
	}
	// Riley reads their own Mine panel's history, empty, without accounts.
	res = e.As(riley).Do("GET", at("/budgets/history?members=%d", riley), nil)
	wantStatus(t, res, 200)
	res.Decode(&h)
	if len(h.Entries) != 0 || h.Entries == nil {
		t.Fatalf("Riley's history = %+v", h)
	}
}

// TestOverdueBillAttention: the alert of an overdue bill names what its button
// opens: the account of a private one, and the split bill of a shared one.
func TestOverdueBillAttention(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	checking := syncedAccount(t, e, jordan, "Everyday", "checking", 100000)
	phone := newBill(t, e, jordan, billFrom(checking, "Phone", "2026-11-10", 6500, "never"))
	g := createHouse(t, e, jordan, casey)
	var bt billTypeBody
	e.As(jordan).Do("POST", fmt.Sprintf("/api/v1/groups/%d/bill-types", g.ID), halfBody("Power", int64(jordan), int64(casey))).Decode(&bt)
	power := newBill(t, e, casey, map[string]any{"name": "Power Co", "expectedCents": 10000, "firstOn": "2026-11-05", "repeat": "monthly",
		"split": map[string]any{"groupId": g.ID, "billTypeId": bt.ID, "payerId": int64(casey)}})

	type item struct {
		Kind      string `json:"kind"`
		Level     string `json:"level"`
		Name      string `json:"name"`
		On        string `json:"on"`
		Scheduled string `json:"scheduledOn"`
		Amount    int64  `json:"amountCents"`
		AccountID *int64 `json:"accountId"`
		BillID    *int64 `json:"billId"`
		GroupID   *int64 `json:"groupId"`
		EntryID   *int64 `json:"entryId"`
	}
	bills := func(who money.PersonID) []item {
		t.Helper()
		var all []item
		e.As(who).Do("GET", at("/attention"), nil).Decode(&all)
		return slices.DeleteFunc(all, func(a item) bool { return a.Kind != "bill" })
	}
	if got := bills(jordan); len(got) != 1 || got[0].Level != "alert" || got[0].Name != "Phone" || got[0].On != "2026-11-10" || got[0].Scheduled != "2026-11-10" ||
		got[0].Amount != 6500 || got[0].AccountID == nil || *got[0].AccountID != checking || *got[0].BillID != phone.ID ||
		got[0].GroupID != nil || got[0].EntryID != nil {
		t.Fatalf("Jordan's = %+v", got)
	}
	if got := bills(casey); len(got) != 1 || got[0].Name != "Power Co" || got[0].On != "2026-11-05" || got[0].Amount != 10000 ||
		got[0].AccountID != nil || *got[0].BillID != power.ID || got[0].GroupID == nil || *got[0].GroupID != g.ID || got[0].EntryID == nil {
		t.Fatalf("Casey's = %+v", got)
	}
}

// TestBillAmountsNameTheirCurrency: what waits for a bill paid in euros, and a payment
// suggested for it, say that the amounts are in euros.
func TestBillAmountsNameTheirCurrency(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	euros := syncedAccount(t, e, jordan, "Lisbon", "checking", 100000)
	scalar(t, e, `update accounts set currency = 'EUR' where id = $1 returning 0`, euros)
	newBill(t, e, jordan, billFrom(euros, "Flat", "2026-11-10", 6500, "never"))
	water := newBill(t, e, jordan, billFrom(euros, "Water", "2026-11-12", 4500, "never"))
	phone := newBill(t, e, jordan, billFrom(euros, "Phone", "2026-11-14", 2000, "never"))
	paid := syncedTx(t, e, euros, "2026-11-12", -5500, "WATER CO")
	wantStatus(t, e.As(jordan).Do("POST", at("/transactions/%d/links", paid),
		map[string]any{"kind": "bill", "billId": water.ID, "scheduledOn": "2026-11-12"}), 204)
	scalar(t, e, `insert into suggestions (transaction_id, person_id, target_kind, target_id, score)
		select $1, $2, 'bill', id, 90 from bill_dues where bill_id = $3 returning 0`,
		syncedTx(t, e, euros, "2026-11-14", -2100, "PHONE CO"), int64(jordan), phone.ID)

	var waiting []struct {
		Kind     string `json:"kind"`
		Name     string `json:"name"`
		Currency string `json:"currency"`
	}
	e.As(jordan).Do("GET", at("/attention"), nil).Decode(&waiting)
	got := map[string]string{}
	for _, a := range waiting {
		got[a.Kind+" "+a.Name] = a.Currency
	}
	if want := map[string]string{"bill Flat": "EUR", "bill Phone": "EUR", "difference Water": "EUR"}; !maps.Equal(got, want) {
		t.Errorf("attention = %v, want %v", got, want)
	}
	var suggested []struct {
		TargetName string `json:"targetName"`
		Currency   string `json:"currency"`
	}
	e.As(jordan).Do("GET", at("/suggestions"), nil).Decode(&suggested)
	if len(suggested) != 1 || suggested[0].TargetName != "Phone" || suggested[0].Currency != "EUR" {
		t.Errorf("suggestions = %+v", suggested)
	}
}
