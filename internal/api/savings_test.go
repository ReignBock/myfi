package api_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/ReignBock/myfi/internal/api/apitest"
	"github.com/ReignBock/myfi/internal/money"
)

type savingsRateBody struct {
	FromOn string `json:"fromOn"`
	RateBp int    `json:"rateBp"`
}

type interestPaymentBody struct {
	TransactionID int64  `json:"transactionId"`
	On            string `json:"on"`
	Amount        int64  `json:"amountCents"`
	Description   string `json:"description"`
}

type interestMonthBody struct {
	Month   int   `json:"month"`
	Amount  int64 `json:"amountCents"`
	Pending *bool `json:"pending"`
	Future  *bool `json:"future"`
}

type rateCheckBody struct {
	Ran             *bool   `json:"ran"`
	Estimated       *bool   `json:"estimated"`
	Reason          *string `json:"reason"`
	TransactionID   *int64  `json:"transactionId"`
	InterestOn      *string `json:"interestOn"`
	PeriodFrom      *string `json:"periodFrom"`
	RateFrom        *string `json:"rateFrom"`
	Days            int     `json:"days"`
	MissingDays     int     `json:"missingDays"`
	Interest        int64   `json:"interestCents"`
	BalanceDays     int64   `json:"balanceDaysCents"`
	ImpliedBp       int     `json:"impliedBp"`
	TypedBp         int     `json:"typedBp"`
	Differs         *bool   `json:"differs"`
	ChangedInPeriod *bool   `json:"changedInPeriod"`
}

type savingsBody struct {
	AccountID int64             `json:"accountId"`
	Manual    *bool             `json:"manual"`
	Rates     []savingsRateBody `json:"rates"`
	Current   *savingsRateBody  `json:"current"`
	Pick      *struct {
		Description   string               `json:"description"`
		TransactionID *int64               `json:"transactionId"`
		Latest        *interestPaymentBody `json:"latest"`
	} `json:"pick"`
	Year      int                 `json:"year"`
	Months    []interestMonthBody `json:"months"`
	YearTotal int64               `json:"yearTotalCents"`
	Years     []int               `json:"years"`
	Check     rateCheckBody       `json:"check"`
}

type rateAttentionBody struct {
	Kind          string  `json:"kind"`
	AccountID     *int64  `json:"accountId"`
	AccountName   string  `json:"accountName"`
	At            string  `json:"at"`
	TransactionID *int64  `json:"transactionId"`
	InterestOn    *string `json:"interestOn"`
	RateFrom      *string `json:"rateFrom"`
	ImpliedBp     *int    `json:"impliedBp"`
	TypedBp       *int    `json:"typedBp"`
	CanEdit       *bool   `json:"canEdit"`
	Estimated     *bool   `json:"estimated"`
}

// savingsSeed is Jordan's synced "High-Yield Savings", shared with Casey
// (view): $20,000.00 every day from 2026-09-30 to 2026-10-29, 4.10% from
// 2026-09-01, and interest of $61.00 on 2026-09-30 and $62.10 on
// 2026-10-30, which suggests 3.85%. A $500.00 transfer in and a $1.00
// outgoing "INTEREST PAID ADJ" are not interest. Riley sees nothing.
type savingsSeed struct {
	jordan, casey, riley          money.PersonID
	acct, sep, oct, transfer, adj int64
}

func newSavingsSeed(t *testing.T, e *apitest.Env, pick bool) savingsSeed {
	t.Helper()
	s := savingsSeed{jordan: e.Person("Jordan"), casey: e.Person("Casey"), riley: e.Person("Riley")}
	s.acct = syncedAccount(t, e, s.jordan, "High-Yield Savings", "savings", 2000000)
	if _, err := e.DB.Exec(context.Background(), `insert into account_balances (account_id, day, balance_cents)
		select $1, d, 2000000 from generate_series('2026-09-30'::date, '2026-10-29'::date, interval '1 day') d`, s.acct); err != nil {
		t.Fatal(err)
	}
	s.sep = syncedTx(t, e, s.acct, "2026-09-30", 6100, "INTEREST PAID 09/30")
	s.oct = syncedTx(t, e, s.acct, "2026-10-30", 6210, "INTEREST PAID 10/30")
	s.transfer = syncedTx(t, e, s.acct, "2026-10-05", 50000, "Transfer from checking")
	s.adj = syncedTx(t, e, s.acct, "2026-10-06", -100, "INTEREST PAID ADJ")
	wantStatus(t, e.As(s.jordan).Do("PUT", at("/accounts/%d/shares/%d", s.acct, s.casey), map[string]any{"rights": "view"}), 204)
	wantStatus(t, e.As(s.jordan).Do("PUT", at("/accounts/%d/savings-rates/2026-09-01", s.acct), map[string]any{"rateBp": 410}), 204)
	if pick {
		wantStatus(t, e.As(s.jordan).Do("PUT", at("/accounts/%d/interest-pick", s.acct), map[string]any{"transactionId": s.oct}), 204)
	}
	return s
}

func getSavings(t *testing.T, e *apitest.Env, who money.PersonID, acct int64, query string) savingsBody {
	t.Helper()
	res := e.As(who).Do("GET", at("/accounts/%d/savings%s", acct, query), nil)
	wantStatus(t, res, 200)
	var s savingsBody
	res.Decode(&s)
	return s
}

func rateWarningsOf(t *testing.T, e *apitest.Env, who money.PersonID) []rateAttentionBody {
	t.Helper()
	var all, out []rateAttentionBody
	decodeAttention(e, who, &all)
	for _, a := range all {
		if a.Kind == "rate" {
			out = append(out, a)
		}
	}
	return out
}

func TestGetSavings(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	s := newSavingsSeed(t, e, true)

	v := getSavings(t, e, s.casey, s.acct, "")
	if v.AccountID != s.acct || !isFalse(v.Manual) || v.Year != 2026 || v.YearTotal != 12310 || len(v.Years) != 1 || v.Years[0] != 2026 {
		t.Fatalf("savings = %+v", v)
	}
	if len(v.Rates) != 1 || v.Rates[0] != (savingsRateBody{"2026-09-01", 410}) || v.Current == nil || *v.Current != v.Rates[0] {
		t.Fatalf("rates = %+v, current %+v", v.Rates, v.Current)
	}
	if p := v.Pick; p == nil || p.Description != "INTEREST PAID 10/30" || p.TransactionID == nil || *p.TransactionID != s.oct ||
		p.Latest == nil || *p.Latest != (interestPaymentBody{s.oct, "2026-10-30", 6210, "INTEREST PAID 10/30"}) {
		t.Fatalf("pick = %+v", v.Pick)
	}
	if len(v.Months) != 12 {
		t.Fatalf("months = %+v", v.Months)
	}
	for i, m := range v.Months {
		var amount int64
		switch i + 1 {
		case 9:
			amount = 6100
		case 10:
			amount = 6210
		}
		if m.Month != i+1 || m.Amount != amount || isTrue(m.Pending) != (i+1 == 11) || isTrue(m.Future) != (i+1 == 12) ||
			m.Pending == nil || m.Future == nil {
			t.Fatalf("month %d = %+v", i+1, m)
		}
	}
	c := v.Check
	if !isTrue(c.Ran) || !isTrue(c.Estimated) || c.Reason != nil || c.TransactionID == nil || *c.TransactionID != s.oct ||
		c.InterestOn == nil || *c.InterestOn != "2026-10-30" || c.PeriodFrom == nil || *c.PeriodFrom != "2026-09-30" ||
		c.RateFrom == nil || *c.RateFrom != "2026-10-01" || c.Days != 30 || c.MissingDays != 0 || c.Interest != 6210 ||
		c.BalanceDays != 60000000 || c.ImpliedBp != 385 || c.TypedBp != 410 || !isTrue(c.Differs) || !isFalse(c.ChangedInPeriod) {
		t.Fatalf("check = %+v", c)
	}

	// An earlier year has no pending or future months.
	old := getSavings(t, e, s.jordan, s.acct, "?year=2025")
	if old.Year != 2025 || old.YearTotal != 0 || len(old.Months) != 12 {
		t.Fatalf("2025 = %+v", old)
	}
	for _, m := range old.Months {
		if m.Amount != 0 || isTrue(m.Pending) || isTrue(m.Future) {
			t.Fatalf("2025 month = %+v", m)
		}
	}

	// A manual account is not checked.
	manual := createManual(t, e, s.jordan, "Cash savings", "savings", 100000, "2026-11-01").ID
	mv := getSavings(t, e, s.jordan, manual, "")
	if !isTrue(mv.Manual) || mv.Pick != nil || mv.Current != nil || mv.Rates == nil || len(mv.Rates) != 0 ||
		isTrue(mv.Check.Ran) || isTrue(mv.Check.Estimated) || mv.Check.Reason == nil || *mv.Check.Reason != "manual" {
		t.Fatalf("manual = %+v", mv)
	}

	if p := wantProblem(t, e.As(s.jordan).Do("GET", at("/accounts/%d/savings?year=1999", s.acct), nil), 422); p.Field != "year" {
		t.Errorf("1999: field %q", p.Field)
	}
	card := createManual(t, e, s.jordan, "Card", "card", -100, "2026-11-01")
	wantProblem(t, e.As(s.jordan).Do("GET", at("/accounts/%d/savings", card.ID), nil), 409)
	wantProblem(t, e.As(s.riley).Do("GET", at("/accounts/%d/savings", s.acct), nil), 404)
}

func TestSetSavingsRate(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	s := newSavingsSeed(t, e, false)
	path := at("/accounts/%d/savings-rates/2026-11-01", s.acct)

	wantStatus(t, e.As(s.jordan).Do("PUT", path, map[string]any{"rateBp": 385}), 204)
	v := getSavings(t, e, s.jordan, s.acct, "")
	if len(v.Rates) != 2 || v.Rates[0] != (savingsRateBody{"2026-11-01", 385}) || v.Current == nil || v.Current.RateBp != 385 {
		t.Fatalf("rates = %+v, current %+v", v.Rates, v.Current)
	}
	wantProblem(t, e.As(s.casey).Do("PUT", path, map[string]any{"rateBp": 400}), 403)
	wantProblem(t, e.As(s.riley).Do("PUT", path, map[string]any{"rateBp": 400}), 404)
	if p := wantProblem(t, e.As(s.jordan).Do("PUT", path, map[string]any{"rateBp": 10001}), 422); p.Field != "rateBp" {
		t.Errorf("10001: field %q", p.Field)
	}
	card := createManual(t, e, s.jordan, "Card", "card", -100, "2026-11-01")
	if p := wantProblem(t, e.As(s.jordan).Do("PUT", at("/accounts/%d/savings-rates/2026-11-01", card.ID),
		map[string]any{"rateBp": 400}), 422); p.Field != "fromOn" {
		t.Errorf("a card: field %q", p.Field)
	}
	wantProblem(t, e.As(s.jordan).Do("PUT", at("/accounts/%d/savings-rates/not-a-date", s.acct), map[string]any{"rateBp": 400}), 400)
}

func TestRemoveSavingsRate(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	s := newSavingsSeed(t, e, false)
	path := at("/accounts/%d/savings-rates/2026-09-01", s.acct)

	wantProblem(t, e.As(s.casey).Do("DELETE", path, nil), 403)
	wantStatus(t, e.As(s.jordan).Do("DELETE", path, nil), 204)
	if v := getSavings(t, e, s.jordan, s.acct, ""); len(v.Rates) != 0 || v.Current != nil {
		t.Fatalf("rates = %+v, current %+v", v.Rates, v.Current)
	}
	wantProblem(t, e.As(s.jordan).Do("DELETE", path, nil), 404)
}

func TestInterestPick(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	s := newSavingsSeed(t, e, false)
	path := at("/accounts/%d/interest-pick", s.acct)

	wantProblem(t, e.As(s.casey).Do("PUT", path, map[string]any{"transactionId": s.oct}), 403)
	wantStatus(t, e.As(s.jordan).Do("PUT", path, map[string]any{"transactionId": s.oct}), 204)
	if v := getSavings(t, e, s.jordan, s.acct, ""); v.Pick == nil || v.YearTotal != 12310 {
		t.Fatalf("picked = %+v", v)
	}
	if p := wantProblem(t, e.As(s.jordan).Do("PUT", path, map[string]any{"transactionId": s.adj}), 422); p.Field != "transactionId" {
		t.Errorf("outgoing: field %q", p.Field)
	}
	manual := createManual(t, e, s.jordan, "Cash savings", "savings", 100000, "2026-11-01").ID
	res := e.As(s.jordan).Do("POST", at("/accounts/%d/entries", manual), map[string]any{"postedOn": "2026-11-01",
		"amountCents": 300, "description": "Interest"})
	wantStatus(t, res, 201)
	var entry txBody
	res.Decode(&entry)
	if p := wantProblem(t, e.As(s.jordan).Do("PUT", at("/accounts/%d/interest-pick", manual),
		map[string]any{"transactionId": entry.ID}), 422); p.Field != "transactionId" {
		t.Errorf("manual: field %q", p.Field)
	}

	wantStatus(t, e.As(s.jordan).Do("DELETE", path, nil), 204)
	if v := getSavings(t, e, s.jordan, s.acct, ""); v.Pick != nil || v.YearTotal != 0 {
		t.Fatalf("cleared = %+v", v)
	}
	wantProblem(t, e.As(s.jordan).Do("DELETE", path, nil), 404)
}

func TestMarkInterest(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	s := newSavingsSeed(t, e, true)
	path := at("/transactions/%d/interest", s.transfer)

	wantProblem(t, e.As(s.casey).Do("PUT", path, map[string]any{"interest": true}), 403)
	wantProblem(t, e.As(s.jordan).Do("PUT", path, map[string]any{}), 400)
	wantStatus(t, e.As(s.jordan).Do("PUT", path, map[string]any{"interest": true}), 204)
	if v := getSavings(t, e, s.jordan, s.acct, ""); v.YearTotal != 12310+50000 || v.Months[9].Amount != 6210+50000 {
		t.Fatalf("marked: total %d, October %+v", v.YearTotal, v.Months[9])
	}
	wantStatus(t, e.As(s.jordan).Do("PUT", at("/transactions/%d/interest", s.sep), map[string]any{"interest": false}), 204)
	if v := getSavings(t, e, s.jordan, s.acct, ""); v.YearTotal != 6210+50000 {
		t.Fatalf("not interest: total %d", v.YearTotal)
	}
	if p := wantProblem(t, e.As(s.jordan).Do("PUT", at("/transactions/%d/interest", s.adj), map[string]any{"interest": true}),
		422); p.Field != "transactionId" {
		t.Errorf("outgoing: field %q", p.Field)
	}

	wantStatus(t, e.As(s.jordan).Do("DELETE", path, nil), 204)
	wantStatus(t, e.As(s.jordan).Do("DELETE", at("/transactions/%d/interest", s.sep), nil), 204)
	if v := getSavings(t, e, s.jordan, s.acct, ""); v.YearTotal != 12310 {
		t.Fatalf("cleared: total %d", v.YearTotal)
	}
	wantProblem(t, e.As(s.jordan).Do("DELETE", path, nil), 404)
	wantProblem(t, e.As(s.riley).Do("PUT", path, map[string]any{"interest": true}), 404)
}

func TestDismissRateWarning(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	s := newSavingsSeed(t, e, true)
	path := at("/accounts/%d/rate-warning/dismiss", s.acct)

	other := syncedAccount(t, e, s.jordan, "Everyday", "checking", 100000)
	coffee := syncedTx(t, e, other, "2026-11-05", -500, "Coffee")
	wantProblem(t, e.As(s.casey).Do("POST", path, map[string]any{"transactionId": coffee}), 404)
	wantProblem(t, e.As(s.riley).Do("POST", path, map[string]any{"transactionId": s.oct}), 404)

	// View rights are enough, and the dismissal is Casey's alone.
	wantStatus(t, e.As(s.casey).Do("POST", path, map[string]any{"transactionId": s.oct}), 204)
	if w := rateWarningsOf(t, e, s.casey); len(w) != 0 {
		t.Fatalf("casey after dismissing = %+v", w)
	}
	if w := rateWarningsOf(t, e, s.jordan); len(w) != 1 {
		t.Fatalf("jordan = %+v", w)
	}
}

func TestAttentionRate(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	s := newSavingsSeed(t, e, true)

	for _, who := range []money.PersonID{s.jordan, s.casey} {
		w := rateWarningsOf(t, e, who)
		if len(w) != 1 {
			t.Fatalf("warnings = %+v", w)
		}
		a := w[0]
		if a.AccountID == nil || *a.AccountID != s.acct || a.AccountName != "High-Yield Savings" ||
			a.At != "2026-10-30T00:00:00Z" || a.TransactionID == nil || *a.TransactionID != s.oct ||
			a.InterestOn == nil || *a.InterestOn != "2026-10-30" || a.RateFrom == nil || *a.RateFrom != "2026-10-01" ||
			a.ImpliedBp == nil || *a.ImpliedBp != 385 || a.TypedBp == nil || *a.TypedBp != 410 ||
			a.CanEdit == nil || *a.CanEdit != (who == s.jordan) || a.Estimated == nil || !*a.Estimated {
			t.Fatalf("warning = %+v", a)
		}
	}
	if w := rateWarningsOf(t, e, s.riley); len(w) != 0 {
		t.Fatalf("riley = %+v", w)
	}
	// A rate row covering the period clears it.
	wantStatus(t, e.As(s.jordan).Do("PUT", at("/accounts/%d/savings-rates/2026-10-01", s.acct), map[string]any{"rateBp": 385}), 204)
	if w := rateWarningsOf(t, e, s.jordan); len(w) != 0 {
		t.Fatalf("after a new rate = %+v", w)
	}
}

func TestTransactionInterestFlag(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	s := newSavingsSeed(t, e, true)

	for id, want := range map[int64]bool{s.sep: true, s.oct: true, s.transfer: false, s.adj: false} {
		if tx := transactionOf(t, e, s.casey, s.acct, id); tx.Interest == nil || *tx.Interest != want {
			t.Errorf("transaction %d: interest %v, want %v", id, tx.Interest, want)
		}
	}
	other := syncedAccount(t, e, s.jordan, "Everyday", "checking", 100000)
	pay := syncedTx(t, e, other, "2026-11-05", 6210, "INTEREST PAID 11/05")
	if tx := transactionOf(t, e, s.jordan, other, pay); !isFalse(tx.Interest) {
		t.Errorf("checking: interest %v, want false", tx.Interest)
	}
}

func TestGetLoanSavingsChoices(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	s := newSavingsSeed(t, e, false)
	loan := carLoan(t, e, s.jordan)
	wantStatus(t, e.As(s.jordan).Do("PUT", at("/accounts/%d/shares/%d", loan, s.riley), map[string]any{"rights": "view"}), 204)

	var l struct {
		SavingsChoices []struct {
			AccountID int64  `json:"accountId"`
			Name      string `json:"name"`
			Balance   int64  `json:"balanceCents"`
			RateBp    int    `json:"rateBp"`
		} `json:"savingsChoices"`
	}
	res := e.As(s.jordan).Do("GET", at("/accounts/%d/loan", loan), nil)
	wantStatus(t, res, 200)
	res.Decode(&l)
	if len(l.SavingsChoices) != 1 || l.SavingsChoices[0].AccountID != s.acct || l.SavingsChoices[0].Name != "High-Yield Savings" ||
		l.SavingsChoices[0].Balance != 2000000 || l.SavingsChoices[0].RateBp != 410 {
		t.Fatalf("choices = %+v", l.SavingsChoices)
	}
	// Riley sees the loan but no savings account: an empty list, not null.
	res = e.As(s.riley).Do("GET", at("/accounts/%d/loan", loan), nil)
	wantStatus(t, res, 200)
	l.SavingsChoices = nil
	res.Decode(&l)
	if l.SavingsChoices == nil || len(l.SavingsChoices) != 0 {
		t.Fatalf("riley's choices = %+v", l.SavingsChoices)
	}
}

type coveragePayoffBody struct {
	Anonymous       *bool  `json:"anonymous"`
	PayoffAccountID *int64 `json:"payoffAccountId"`
	Key             string `json:"key"`
	AccountID       int64  `json:"accountId"`
	AccountName     string `json:"accountName"`
	PromotionID     *int64 `json:"promotionId"`
	Name            string `json:"name"`
	On              string `json:"on"`
	Amount          int64  `json:"amountCents"`
	AmountUnknown   *bool  `json:"amountUnknown"`
	Predicted       *bool  `json:"predicted"`
	ResultPredicted *bool  `json:"resultPredicted"`
	Covered         *bool  `json:"covered"`
	Left            int64  `json:"leftCents"`
	Short           int64  `json:"shortCents"`
}

type coverageBody struct {
	Accounts []struct {
		ID         int64                `json:"accountId"`
		Name       string               `json:"name"`
		Balance    int64                `json:"balanceCents"`
		Predicted  *bool                `json:"predicted"`
		Deposit    *int64               `json:"depositCents"`
		Stopped    *bool                `json:"depositStopped"`
		Payoffs    []coveragePayoffBody `json:"payoffs"`
		Short      int64                `json:"shortCents"`
		ShortCount int                  `json:"shortCount"`
		ShortPred  *bool                `json:"shortPredicted"`
	} `json:"accounts"`
	Pick []coveragePayoffBody `json:"pick"`
}

type coverageAttentionBody struct {
	Kind              string  `json:"kind"`
	AccountID         *int64  `json:"accountId"`
	AccountName       string  `json:"accountName"`
	At                string  `json:"at"`
	PromotionName     *string `json:"promotionName"`
	PromotionID       *int64  `json:"promotionId"`
	Amount            *int64  `json:"amountCents"`
	Predicted         *bool   `json:"predicted"`
	PayoffOn          *string `json:"payoffOn"`
	EndOn             *string `json:"endOn"`
	TotalShort        *int64  `json:"totalShortCents"`
	ShortCount        *int    `json:"shortCount"`
	TotalShortPred    *bool   `json:"totalShortPredicted"`
	SavingsAccountID  *int64  `json:"savingsAccountId"`
	SavingsName       *string `json:"savingsAccountName"`
	SavingsChecked    *bool   `json:"savingsChecked"`
	SavingsShortCents *int64  `json:"savingsShortCents"`
}

func getCoverage(t *testing.T, e *apitest.Env, who money.PersonID) coverageBody {
	t.Helper()
	res := e.As(who).Do("GET", at("/savings-coverage"), nil)
	wantStatus(t, res, 200)
	var c coverageBody
	res.Decode(&c)
	return c
}

// decodeAttention reads the items of a person's attention list into out.
func decodeAttention(e *apitest.Env, who money.PersonID, out any) {
	e.As(who).Do("GET", at("/attention"), nil).Decode(&struct {
		Items any `json:"items"`
	}{out})
}

func attentionOfKind(t *testing.T, e *apitest.Env, who money.PersonID, kind string) []coverageAttentionBody {
	t.Helper()
	var all, out []coverageAttentionBody
	decodeAttention(e, who, &all)
	for _, a := range all {
		if a.Kind == kind {
			out = append(out, a)
		}
	}
	return out
}

func TestGetSavingsCoverage(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey, riley := e.Person("Jordan"), e.Person("Casey"), e.Person("Riley")
	d := desk(t, e, jordan)

	if c := getCoverage(t, e, jordan); c.Accounts == nil || len(c.Accounts) != 0 || c.Pick == nil || len(c.Pick) != 0 {
		t.Fatalf("without savings = %+v", c)
	}

	// Desk is $800.00 to pay off on 2026-12-10; the savings hold $500.00.
	sav := createManual(t, e, jordan, "Rainy day", "savings", 50000, "2026-11-15")
	c := getCoverage(t, e, jordan)
	if len(c.Accounts) != 1 || len(c.Accounts[0].Payoffs) != 1 || len(c.Pick) != 0 {
		t.Fatalf("coverage = %+v", c)
	}
	a := c.Accounts[0]
	if a.ID != sav.ID || a.Name != "Rainy day" || a.Balance != 50000 || a.Predicted == nil || *a.Predicted || a.Deposit != nil ||
		a.Short != 30000 || a.ShortCount != 1 || a.ShortPred == nil || *a.ShortPred {
		t.Fatalf("account = %+v", a)
	}
	p := a.Payoffs[0]
	if *p.Anonymous || p.Key != fmt.Sprintf("a%d", d) || p.AccountID != d || p.AccountName != "Desk" || p.PromotionID != nil || p.Name != "Desk" ||
		p.On != "2026-12-10" || p.Amount != 80000 || *p.AmountUnknown || *p.Predicted || *p.ResultPredicted ||
		*p.Covered || p.Left != 0 || p.Short != 30000 || p.PayoffAccountID == nil || *p.PayoffAccountID != sav.ID {
		t.Fatalf("payoff = %+v", p)
	}

	// A deposit of Jordan's: $200.00 for this period, and on Dec 1.
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/shares/%d", sav.ID, casey), map[string]any{"rights": "view"}), 204)
	checking := createManual(t, e, jordan, "Everyday", "checking", 100000, "2026-11-15")
	if err := e.Server.Accounts.SetFinanceDays(t.Context(), jordan, []int{1}); err != nil {
		t.Fatal(err)
	}
	if err := e.Server.Accounts.SetSavingsDeposit(t.Context(), jordan, sav.ID, 20000, checking.ID); err != nil {
		t.Fatal(err)
	}
	a = getCoverage(t, e, jordan).Accounts[0]
	if p := a.Payoffs[0]; !*p.Covered || p.Left != 10000 || p.Short != 0 || a.Short != 0 || a.ShortCount != 0 || a.Deposit == nil || *a.Deposit != 20000 ||
		a.Stopped == nil || *a.Stopped {
		t.Fatalf("covered = %+v", a)
	}

	// Casey reads the same result without the promotion.
	c = getCoverage(t, e, casey)
	if len(c.Accounts) != 1 || len(c.Accounts[0].Payoffs) != 1 {
		t.Fatalf("casey = %+v", c)
	}
	if p := c.Accounts[0].Payoffs[0]; !*p.Anonymous || p.Key != "" || p.AccountID != 0 || p.AccountName != "" || p.PromotionID != nil || p.Name != "" ||
		p.On != "2026-12-10" || p.Amount != 80000 || !*p.Covered || p.Left != 10000 {
		t.Fatalf("casey's payoff = %+v", p)
	}
	if c := getCoverage(t, e, riley); len(c.Accounts) != 0 || len(c.Pick) != 0 {
		t.Fatalf("riley = %+v", c)
	}
	if err := e.Server.Accounts.SetFinanceDays(t.Context(), jordan, nil); err != nil {
		t.Fatal(err)
	}
	if a := getCoverage(t, e, casey).Accounts[0]; a.Deposit != nil || a.Stopped == nil || !*a.Stopped {
		t.Fatalf("with the deposit stopped = %+v", a)
	}

	// With two accounts to choose from, the promotion waits for the choice.
	createManual(t, e, jordan, "More savings", "savings", 50000, "2026-11-15")
	c = getCoverage(t, e, jordan)
	if len(c.Accounts) != 2 || len(c.Accounts[0].Payoffs)+len(c.Accounts[1].Payoffs) != 0 || len(c.Pick) != 1 || c.Pick[0].AccountID != d ||
		c.Pick[0].PayoffAccountID != nil || *c.Pick[0].Covered || c.Pick[0].Short != 0 {
		t.Fatalf("pick = %+v", c)
	}
}

// confirm sets today's balance of a manual account.
func confirm(t *testing.T, e *apitest.Env, who money.PersonID, account, cents int64) {
	t.Helper()
	wantStatus(t, e.As(who).Do("POST", at("/accounts/%d/confirmations", account), map[string]any{"onDay": "2026-11-15", "balanceCents": cents}), 204)
}

// lamp is a promotion account with $800.00 left and no payments, ending 2026-12-20. Its
// warning does not show yet on 2026-11-15.
func lamp(t *testing.T, e *apitest.Env, jordan money.PersonID) int64 {
	t.Helper()
	a := createManual(t, e, jordan, "Lamp", "promotion", -80000, "2026-11-15")
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/details", a.ID), map[string]any{"dueDay": 14, "rateBp": 0,
		"paymentCents": 0, "promoEndOn": "2026-12-20", "postPromoRateBp": 2499}), 204)
	return a.ID
}

func TestDismissShortfallWarning(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	lamp(t, e, jordan)
	sav := createManual(t, e, jordan, "Rainy day", "savings", 50000, "2026-11-15")
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/shares/%d", sav.ID, casey), map[string]any{"rights": "view"}), 204)
	path := at("/savings-coverage/dismiss")

	// Casey sees the savings but no payoff: nothing to dismiss.
	wantProblem(t, e.As(casey).Do("POST", path, nil), 409)

	wantStatus(t, e.As(jordan).Do("POST", path, nil), 204)
	if w := attentionOfKind(t, e, jordan, "shortfall"); len(w) != 0 {
		t.Fatalf("after dismissing = %+v", w)
	}
	// With savings covering, there is nothing to dismiss.
	confirm(t, e, jordan, sav.ID, 100000)
	if p := wantProblem(t, e.As(jordan).Do("POST", path, nil), 409); p.Detail != "No shortfall warning shows." {
		t.Fatalf("covered: %+v", p)
	}
	wantProblem(t, e.Anonymous().Do("POST", path, nil), 401)
}

func TestAttentionShortfall(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	d := lamp(t, e, jordan)
	if w := attentionOfKind(t, e, jordan, "shortfall"); len(w) != 0 {
		t.Fatalf("without savings = %+v", w)
	}
	sav := createManual(t, e, jordan, "Rainy day", "savings", 50000, "2026-11-15")
	w := attentionOfKind(t, e, jordan, "shortfall")
	if len(w) != 1 {
		t.Fatalf("shortfalls = %+v", w)
	}
	a := w[0]
	if a.AccountID == nil || *a.AccountID != d || a.AccountName != "Lamp" || a.PromotionName == nil || *a.PromotionName != "Lamp" ||
		a.PromotionID != nil || a.Amount == nil || *a.Amount != 30000 || a.PayoffOn == nil || *a.PayoffOn != "2026-12-20" ||
		a.At != "2026-12-20T00:00:00Z" || a.Predicted == nil || *a.Predicted || a.TotalShort == nil || *a.TotalShort != 30000 ||
		a.ShortCount == nil || *a.ShortCount != 1 || a.TotalShortPred == nil || *a.TotalShortPred ||
		a.SavingsAccountID == nil || *a.SavingsAccountID != sav.ID || a.SavingsName == nil || *a.SavingsName != "Rainy day" {
		t.Fatalf("shortfall = %+v", a)
	}
	if w := attentionOfKind(t, e, jordan, "promotion"); len(w) != 0 {
		t.Fatalf("promotion warnings = %+v, want none before November 20", w)
	}
	// Casey sees neither the payoff nor a shortfall.
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/shares/%d", sav.ID, casey), map[string]any{"rights": "view"}), 204)
	if w := attentionOfKind(t, e, casey, "shortfall"); len(w) != 0 {
		t.Fatalf("casey = %+v", w)
	}
	confirm(t, e, jordan, sav.ID, 100000)
	if w := attentionOfKind(t, e, jordan, "shortfall"); len(w) != 0 {
		t.Fatalf("covered = %+v", w)
	}
}

func TestAttentionPromotionSavingsNote(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	desk(t, e, jordan)
	if w := attentionOfKind(t, e, jordan, "promotion"); len(w) != 1 || w[0].SavingsChecked != nil || w[0].SavingsShortCents != nil {
		t.Fatalf("without savings = %+v", w)
	}
	sav := createManual(t, e, jordan, "Rainy day", "savings", 50000, "2026-11-15")
	w := attentionOfKind(t, e, jordan, "promotion")
	if len(w) != 1 || w[0].SavingsChecked == nil || !*w[0].SavingsChecked || w[0].SavingsShortCents == nil || *w[0].SavingsShortCents != 30000 ||
		w[0].SavingsAccountID == nil || *w[0].SavingsAccountID != sav.ID || w[0].SavingsName == nil || *w[0].SavingsName != "Rainy day" {
		t.Fatalf("short = %+v", w)
	}
	confirm(t, e, jordan, sav.ID, 100000)
	w = attentionOfKind(t, e, jordan, "promotion")
	if len(w) != 1 || w[0].SavingsChecked == nil || !*w[0].SavingsChecked || w[0].SavingsShortCents == nil || *w[0].SavingsShortCents != 0 {
		t.Fatalf("covered = %+v", w)
	}
}
