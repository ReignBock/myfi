package api_test

import (
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api/apitest"
)

type payDateBody struct {
	On        string  `json:"on"`
	PlannedOn *string `json:"plannedOn"`
}

// TestIncome: the income list, its dates and its history follow the accounts a
// person can see.
func TestIncome(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	checking := syncedAccount(t, e, jordan, "Everyday", "checking", 100000)
	// Feb 6, 2050 is a Sunday.
	wantStatus(t, e.As(jordan).Do("POST", at("/accounts/%d/pay-sources", checking), map[string]any{"name": "Salary",
		"amountCents": 250000, "schedule": "biweekly", "startOn": "2050-02-06"}), 201)

	type body struct {
		Sources []struct {
			PaySource   paySourceBody `json:"paySource"`
			AccountName string        `json:"accountName"`
			CanEdit     bool          `json:"canEdit"`
			Next        *payDateBody  `json:"next"`
		} `json:"sources"`
		MonthCents *int64 `json:"monthCents"`
		MonthCount *int   `json:"monthCount"`
	}
	var in body
	e.AsToken(jordan, "read:accounts").Do("GET", at("/income"), nil).Decode(&in)
	if len(in.Sources) != 1 || in.MonthCents == nil || *in.MonthCents != 0 || in.MonthCount == nil {
		t.Fatalf("income = %+v", in)
	}
	src := in.Sources[0]
	if src.PaySource.Name != "Salary" || src.PaySource.ClosedDay != "before" || src.AccountName == "" || !src.CanEdit || src.Next == nil ||
		src.Next.On != "2050-02-04" || src.Next.PlannedOn == nil || *src.Next.PlannedOn != "2050-02-06" {
		t.Fatalf("source = %+v", src)
	}
	var none body
	e.As(casey).Do("GET", at("/income"), nil).Decode(&none)
	if none.Sources == nil || len(none.Sources) != 0 {
		t.Fatalf("Casey's income = %+v", none)
	}

	var dates []payDateBody
	e.As(jordan).Do("GET", at("/income/dates?schedule=weekly&startOn=2050-02-06&closedDay=after"), nil).Decode(&dates)
	if len(dates) != 3 || dates[0].On != "2050-02-07" || dates[1].PlannedOn == nil || dates[2].PlannedOn == nil {
		t.Fatalf("dates = %+v", dates)
	}
	if p := wantProblem(t, e.As(jordan).Do("GET", at("/income/dates?schedule=monthly&startOn=2050-02-06&day1=40"), nil), 422); p.Field != "day1" {
		t.Fatalf("day 40 = %+v", p)
	}

	var h budgetHistoryBody
	e.As(jordan).Do("GET", at("/income/history?limit=1"), nil).Decode(&h)
	if len(h.Entries) != 1 || h.Entries[0].Action != accounts.ActionPayAdded || h.NextBefore == nil {
		t.Fatalf("history = %+v", h)
	}
	e.As(casey).Do("GET", at("/income/history"), nil).Decode(&h)
	if len(h.Entries) != 0 {
		t.Fatalf("Casey's history = %+v", h)
	}
}
