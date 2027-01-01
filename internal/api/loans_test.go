package api_test

import (
	"testing"

	"github.com/ReignBock/myfi/internal/api/apitest"
	"github.com/ReignBock/myfi/internal/money"
)

type loanPaymentBody struct {
	On        string `json:"on"`
	Paid      int64  `json:"paidCents"`
	Principal int64  `json:"principalCents"`
	Interest  int64  `json:"interestCents"`
	Escrow    int64  `json:"escrowCents"`
	Extra     int64  `json:"extraCents"`
	Estimated *bool  `json:"estimated"`
	Future    *bool  `json:"future"`
}

type escrowBody struct {
	FromOn string `json:"fromOn"`
	Amount int64  `json:"amountCents"`
}

type comparisonBody struct {
	BaseMonths    int   `json:"baseMonths"`
	FastMonths    int   `json:"fastMonths"`
	InterestSaved int64 `json:"interestSavedCents"`
	Earned        int64 `json:"interestEarnedCents"`
	FastSavings   int64 `json:"fastSavingsCents"`
	SaveSavings   int64 `json:"saveSavingsCents"`
	SaveOwed      int64 `json:"saveOwedCents"`
}

type loanBody struct {
	AccountID        int64             `json:"accountId"`
	Balance          int64             `json:"balanceCents"`
	BalancePredicted *bool             `json:"balancePredicted"`
	RateBp           int               `json:"rateBp"`
	Payment          int64             `json:"paymentCents"`
	Escrow           int64             `json:"escrowCents"`
	Payments         []loanPaymentBody `json:"payments"`
	InterestPaid     int64             `json:"interestPaidCents"`
	InterestToCome   int64             `json:"interestToComeCents"`
	PaidCount        int               `json:"paidCount"`
	EstimatedCount   int               `json:"estimatedCount"`
	EndOn            *string           `json:"endOn"`
	EndOnEstimated   *bool             `json:"endOnEstimated"`
	EscrowEntries    []escrowBody      `json:"escrow"`
	StatedEndOn      *string           `json:"statedEndOn"`
	StartKnown       *bool             `json:"startKnown"`
	NeverPaid        *bool             `json:"neverPaid"`
	Comparison       *comparisonBody   `json:"comparison"`
}

func (l loanBody) future() (out []loanPaymentBody) {
	for _, p := range l.Payments {
		if isTrue(p.Future) {
			out = append(out, p)
		}
	}
	return out
}

// carLoan is Jordan's manual car loan: $1,200.00 borrowed at 12% with the
// first payment on 2026-09-10, $150.00 due on the 10th of which $50.00 is
// escrow. It owes $1,000.00 on 2026-11-01, Jordan pays $150.00 on
// 2026-11-08, and $910.00 is confirmed on 2026-11-10.
func carLoan(t *testing.T, e *apitest.Env, jordan money.PersonID) int64 {
	t.Helper()
	loan := createManual(t, e, jordan, "Car loan", "loan", -100000, "2026-11-01").ID
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/details", loan), map[string]any{"dueDay": 10, "rateBp": 1200,
		"paymentCents": 15000, "termMonths": 360, "originalCents": 120000, "firstPaymentOn": "2026-09-10"}), 204)
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/escrow/2026-01-01", loan), map[string]any{"amountCents": 5000}), 204)
	wantStatus(t, e.As(jordan).Do("POST", at("/accounts/%d/entries", loan), map[string]any{"postedOn": "2026-11-08",
		"amountCents": 15000, "description": "Payment"}), 201)
	wantStatus(t, e.As(jordan).Do("POST", at("/accounts/%d/confirmations", loan), map[string]any{"onDay": "2026-11-10",
		"balanceCents": -91000}), 204)
	return loan
}

func getLoan(t *testing.T, e *apitest.Env, who money.PersonID, loan int64, query string) loanBody {
	t.Helper()
	res := e.As(who).Do("GET", at("/accounts/%d/loan%s", loan, query), nil)
	wantStatus(t, res, 200)
	var l loanBody
	res.Decode(&l)
	return l
}

func TestLoanDetailsFields(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	loan := carLoan(t, e, jordan)
	var v struct {
		Details struct {
			Original       *int64  `json:"originalCents"`
			FirstPaymentOn *string `json:"firstPaymentOn"`
		} `json:"details"`
	}
	e.As(jordan).Do("GET", at("/accounts/%d/details", loan), nil).Decode(&v)
	if v.Details.Original == nil || *v.Details.Original != 120000 || v.Details.FirstPaymentOn == nil || *v.Details.FirstPaymentOn != "2026-09-10" {
		t.Fatalf("details = %+v", v.Details)
	}
	card := createManual(t, e, jordan, "Card", "card", -100, "2026-11-01")
	if p := wantProblem(t, e.As(jordan).Do("PUT", at("/accounts/%d/details", card.ID), map[string]any{"dueDay": 10, "rateBp": 1200,
		"minPaymentCents": 100, "originalCents": 120000}), 422); p.Field != "originalCents" {
		t.Fatalf("a card's original amount: field %q", p.Field)
	}
}

// TestLoanTypeField: a loan's type saves with its details and reads back on
// the details and on the account; a card refuses one.
func TestLoanTypeField(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	loan := createManual(t, e, jordan, "Car", "loan", -100000, "2026-11-01").ID
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/details", loan), map[string]any{"dueDay": 10, "rateBp": 1200,
		"paymentCents": 15000, "termMonths": 60, "loanType": "auto"}), 204)
	var d struct {
		Details struct {
			LoanType *string `json:"loanType"`
		} `json:"details"`
	}
	e.As(jordan).Do("GET", at("/accounts/%d/details", loan), nil).Decode(&d)
	var a struct {
		LoanType *string `json:"loanType"`
	}
	e.As(jordan).Do("GET", at("/accounts/%d", loan), nil).Decode(&a)
	if d.Details.LoanType == nil || *d.Details.LoanType != "auto" || a.LoanType == nil || *a.LoanType != "auto" {
		t.Fatalf("details type %v, account type %v, want auto", d.Details.LoanType, a.LoanType)
	}
	card := createManual(t, e, jordan, "Card", "card", -100, "2026-11-01")
	if p := wantProblem(t, e.As(jordan).Do("PUT", at("/accounts/%d/details", card.ID), map[string]any{"dueDay": 10, "rateBp": 1200,
		"minPaymentCents": 100, "loanType": "auto"}), 422); p.Field != "loanType" {
		t.Fatalf("a card's type: field %q", p.Field)
	}
}

func TestGetLoan(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey, riley := e.Person("Jordan"), e.Person("Casey"), e.Person("Riley")
	loan := carLoan(t, e, jordan)
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/shares/%d", loan, casey), map[string]any{"rights": "view"}), 204)

	l := getLoan(t, e, casey, loan, "")
	if l.AccountID != loan || l.Balance != -91000 || !isFalse(l.BalancePredicted) || l.RateBp != 1200 || l.Payment != 15000 ||
		l.Escrow != 5000 || !isTrue(l.StartKnown) || !isFalse(l.NeverPaid) || l.Comparison != nil {
		t.Fatalf("loan = %+v", l)
	}
	// Sep 10 and Oct 10 come from the schedule of $1,200.00 at 12% with
	// $100.00 to the loan; Nov 10 is estimated from the $1,000.00 owed on
	// Nov 1 (a month's interest is $10.00).
	past := []loanPaymentBody{
		{On: "2026-09-10", Paid: 15000, Principal: 8800, Interest: 1200, Escrow: 5000},
		{On: "2026-10-10", Paid: 15000, Principal: 8888, Interest: 1112, Escrow: 5000},
		{On: "2026-11-10", Paid: 15000, Principal: 9000, Interest: 1000, Escrow: 5000},
	}
	if len(l.Payments) < len(past) {
		t.Fatalf("payments = %+v", l.Payments)
	}
	for i, w := range past {
		p := l.Payments[i]
		if p.On != w.On || p.Paid != w.Paid || p.Principal != w.Principal || p.Interest != w.Interest || p.Escrow != w.Escrow ||
			p.Extra != 0 || !isTrue(p.Estimated) || !isFalse(p.Future) {
			t.Fatalf("payment %d = %+v, want %+v, estimated", i, p, w)
		}
	}
	if l.PaidCount != 3 || l.EstimatedCount != 3 || l.InterestPaid != 1200+1112+1000 {
		t.Fatalf("totals = paid %d, estimated %d, interest %d", l.PaidCount, l.EstimatedCount, l.InterestPaid)
	}
	sched, err := money.Schedule(91000, 1200, 10000, money.MaxLoanMonths)
	if err != nil {
		t.Fatal(err)
	}
	fut := l.future()
	if len(fut) != len(sched) || len(l.Payments) != len(past)+len(sched) {
		t.Fatalf("future = %d, want %d", len(fut), len(sched))
	}
	var toCome int64
	for i, s := range sched {
		p := fut[i]
		if p.Principal != int64(s.Principal) || p.Interest != int64(s.Interest) || p.Escrow != 5000 ||
			p.Paid != int64(s.Principal+s.Interest)+5000 || !isTrue(p.Estimated) {
			t.Fatalf("future %d = %+v, want %+v", i, p, s)
		}
		toCome += int64(s.Interest)
	}
	if fut[0].On != "2026-12-10" || l.EndOn == nil || *l.EndOn != fut[len(fut)-1].On || !isTrue(l.EndOnEstimated) || l.InterestToCome != toCome {
		t.Fatalf("future starts %s, ends %v (estimated %v), interest to come %d", fut[0].On, l.EndOn, l.EndOnEstimated, l.InterestToCome)
	}
	if len(l.EscrowEntries) != 1 || l.EscrowEntries[0] != (escrowBody{FromOn: "2026-01-01", Amount: 5000}) {
		t.Fatalf("escrow entries = %+v", l.EscrowEntries)
	}
	// A 30-year term from 2026-09-10 ends 2056-08-10.
	if l.StatedEndOn == nil || *l.StatedEndOn != "2056-08-10" {
		t.Fatalf("stated end = %v", l.StatedEndOn)
	}
	// A loan paid off on 2026-11-10 ends on that payment, not an estimate.
	done := createManual(t, e, jordan, "Paid loan", "loan", -15000, "2026-11-01").ID
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/details", done), map[string]any{"dueDay": 10, "rateBp": 0,
		"paymentCents": 15000, "termMonths": 1}), 204)
	wantStatus(t, e.As(jordan).Do("POST", at("/accounts/%d/entries", done), map[string]any{"postedOn": "2026-11-08",
		"amountCents": 15000, "description": "Payment"}), 201)
	wantStatus(t, e.As(jordan).Do("POST", at("/accounts/%d/confirmations", done), map[string]any{"onDay": "2026-11-10",
		"balanceCents": 0}), 204)
	if d := getLoan(t, e, jordan, done, ""); d.EndOn == nil || *d.EndOn != "2026-11-10" || !isFalse(d.EndOnEstimated) ||
		d.EscrowEntries == nil || len(d.EscrowEntries) != 0 {
		t.Fatalf("paid off: end %v (estimated %v), escrow %+v", d.EndOn, d.EndOnEstimated, d.EscrowEntries)
	}

	// The extra alone redraws the future payments; both values add the comparison.
	fast, err := money.Schedule(91000, 1200, 15000, money.MaxLoanMonths)
	if err != nil {
		t.Fatal(err)
	}
	if l := getLoan(t, e, jordan, loan, "?extraCents=5000"); l.Comparison != nil || len(l.future()) != len(fast) {
		t.Fatalf("extra alone: comparison %+v, %d future", l.Comparison, len(l.future()))
	}
	if l := getLoan(t, e, jordan, loan, "?savingsRateBp=410"); l.Comparison != nil || len(l.future()) != len(sched) {
		t.Fatalf("rate alone: comparison %+v, %d future", l.Comparison, len(l.future()))
	}
	want, err := money.Compare(91000, 1200, 10000, 5000, 410)
	if err != nil {
		t.Fatal(err)
	}
	l = getLoan(t, e, jordan, loan, "?extraCents=5000&savingsRateBp=410")
	if c := l.Comparison; c == nil || c.BaseMonths != want.BaseMonths || c.FastMonths != want.FastMonths ||
		c.InterestSaved != int64(want.InterestSaved) || c.Earned != int64(want.InterestEarned) || c.Earned <= 0 ||
		c.FastSavings != int64(want.FastSavings) || c.SaveSavings != int64(want.SaveSavings) || c.SaveOwed != int64(want.SaveOwed) {
		t.Fatalf("comparison = %+v, want %+v", l.Comparison, want)
	}

	// Bad values.
	wantProblem(t, e.As(jordan).Do("GET", at("/accounts/%d/loan?savingsRateBp=abc", loan), nil), 400)
	for q, field := range map[string]string{
		"?extraCents=0&savingsRateBp=410":      "extraCents",
		"?extraCents=5000&savingsRateBp=10001": "savingsRateBp",
		"?extraCents=5000&savingsRateBp=-1":    "savingsRateBp",
	} {
		if p := wantProblem(t, e.As(jordan).Do("GET", at("/accounts/%d/loan%s", loan, q), nil), 422); p.Field != field {
			t.Errorf("%s: field %q, want %q", q, p.Field, field)
		}
	}
	// A 0% loan of $12,000.00 at $10.00 a month runs 1200 months: 1 cent
	// saved at 100% for that long is more than myFi can count.
	long := createManual(t, e, jordan, "Long loan", "loan", -1200000, "2026-11-15").ID
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/details", long), map[string]any{"dueDay": 10, "rateBp": 0,
		"paymentCents": 1000, "termMonths": 1200}), 204)
	if p := wantProblem(t, e.As(jordan).Do("GET", at("/accounts/%d/loan?extraCents=1&savingsRateBp=10000", long), nil), 422); p.Field != "savingsRateBp" {
		t.Errorf("overflow: field %q", p.Field)
	}

	// A card, and a loan without details, have no loan summary.
	card := createManual(t, e, jordan, "Card", "card", -100, "2026-11-01")
	wantProblem(t, e.As(jordan).Do("GET", at("/accounts/%d/loan", card.ID), nil), 409)
	bare := createManual(t, e, jordan, "Bare loan", "loan", -100, "2026-11-01")
	wantProblem(t, e.As(jordan).Do("GET", at("/accounts/%d/loan", bare.ID), nil), 409)
	wantProblem(t, e.As(riley).Do("GET", at("/accounts/%d/loan", loan), nil), 404)
}

func TestSetEscrow(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey, riley := e.Person("Jordan"), e.Person("Casey"), e.Person("Riley")
	loan := carLoan(t, e, jordan)
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/shares/%d", loan, casey), map[string]any{"rights": "view"}), 204)
	path := at("/accounts/%d/escrow/2026-11-01", loan)

	wantStatus(t, e.As(jordan).Do("PUT", path, map[string]any{"amountCents": 6000}), 204)
	l := getLoan(t, e, jordan, loan, "")
	want := []escrowBody{{FromOn: "2026-01-01", Amount: 5000}, {FromOn: "2026-11-01", Amount: 6000}}
	if l.Escrow != 6000 || len(l.EscrowEntries) != 2 || l.EscrowEntries[0] != want[0] || l.EscrowEntries[1] != want[1] {
		t.Fatalf("escrow today = %d, entries %+v; want 6000 and %+v", l.Escrow, l.EscrowEntries, want)
	}
	wantProblem(t, e.As(casey).Do("PUT", path, map[string]any{"amountCents": 7000}), 403)
	wantProblem(t, e.As(riley).Do("PUT", path, map[string]any{"amountCents": 7000}), 404)
	if p := wantProblem(t, e.As(jordan).Do("PUT", path, map[string]any{"amountCents": 0}), 422); p.Field != "amountCents" {
		t.Errorf("amount 0: field %q", p.Field)
	}
	card := createManual(t, e, jordan, "Card", "card", -100, "2026-11-01")
	if p := wantProblem(t, e.As(jordan).Do("PUT", at("/accounts/%d/escrow/2026-11-01", card.ID), map[string]any{"amountCents": 100}), 422); p.Field != "fromOn" {
		t.Errorf("a card: field %q", p.Field)
	}
	wantProblem(t, e.As(jordan).Do("PUT", at("/accounts/%d/escrow/not-a-date", loan), map[string]any{"amountCents": 100}), 400)
}

func TestRemoveEscrow(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey, riley := e.Person("Jordan"), e.Person("Casey"), e.Person("Riley")
	loan := carLoan(t, e, jordan)
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/shares/%d", loan, casey), map[string]any{"rights": "view"}), 204)
	path := at("/accounts/%d/escrow/2026-01-01", loan)

	wantProblem(t, e.As(casey).Do("DELETE", path, nil), 403)
	wantProblem(t, e.As(riley).Do("DELETE", path, nil), 404)
	wantStatus(t, e.As(jordan).Do("DELETE", path, nil), 204)
	if l := getLoan(t, e, jordan, loan, ""); l.Escrow != 0 || l.EscrowEntries == nil || len(l.EscrowEntries) != 0 {
		t.Fatalf("after removing: escrow %d, entries %+v; want 0 and []", l.Escrow, l.EscrowEntries)
	}
	wantProblem(t, e.As(jordan).Do("DELETE", path, nil), 404)
	card := createManual(t, e, jordan, "Card", "card", -100, "2026-11-01")
	if p := wantProblem(t, e.As(jordan).Do("DELETE", at("/accounts/%d/escrow/2026-01-01", card.ID), nil), 422); p.Field != "fromOn" {
		t.Errorf("a card: field %q", p.Field)
	}
}
