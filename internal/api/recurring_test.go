package api_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/ReignBock/myfi/internal/api/apitest"
)

type recurringBody struct {
	ID         int64  `json:"id"`
	GroupID    int64  `json:"groupId"`
	BillTypeID int64  `json:"billTypeId"`
	Payee      string `json:"payee"`
	PayerID    int64  `json:"payerId"`
	Expected   int64  `json:"expectedCents"`
	DayOfMonth int    `json:"dayOfMonth"`
	StartMonth string `json:"startMonth"`
	Stopped    bool   `json:"stopped"`
}

func countBills(t *testing.T, e *apitest.Env, recurringID int64) int {
	t.Helper()
	var n int
	if err := e.DB.QueryRow(context.Background(), `select count(*) from split_entries e join bill_dues d on d.id = e.bill_due_id where d.bill_id = $1`, recurringID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRecurringBillsFlow(t *testing.T) {
	e := apitest.New(t)
	jordan, casey, riley := e.Person("Jordan"), e.Person("Casey"), e.Person("Riley")
	g := createHouse(t, e, jordan, casey)
	var bt billTypeBody
	e.As(jordan).Do("POST", fmt.Sprintf("/api/v1/groups/%d/bill-types", g.ID), halfBody("Rent", int64(jordan), int64(casey))).Decode(&bt)
	base := fmt.Sprintf("/api/v1/groups/%d/recurring-bills", g.ID)
	body := map[string]any{"billTypeId": bt.ID, "payee": "Landlord", "payerId": int64(jordan),
		"expectedCents": 90000, "dayOfMonth": 20, "startMonth": "2026-11"}

	// The clock reads 2026-11-15: November gets an expected bill.
	res := e.As(casey).Do("POST", base, body)
	var r recurringBody
	res.Decode(&r)
	if res.Status != 201 || r.GroupID != g.ID || r.BillTypeID != bt.ID || r.Payee != "Landlord" || r.PayerID != int64(jordan) ||
		r.Expected != 90000 || r.DayOfMonth != 20 || r.StartMonth != "2026-11" || r.Stopped {
		t.Fatalf("create: %d %s", res.Status, res.Body)
	}
	if n := countBills(t, e, r.ID); n != 1 {
		t.Fatalf("%d expected bills, want 1", n)
	}

	one := fmt.Sprintf("%s/%d", base, r.ID)
	body["expectedCents"] = 95000
	res = e.As(jordan).Do("PUT", one, body)
	res.Decode(&r)
	if res.Status != 200 || r.Expected != 95000 {
		t.Fatalf("update: %d %s", res.Status, res.Body)
	}

	for field, v := range map[string]any{"startMonth": "2026-13", "dayOfMonth": 32, "expectedCents": 0, "payee": "", "payerId": int64(riley)} {
		bad := map[string]any{}
		for k, x := range body {
			bad[k] = x
		}
		bad[field] = v
		if p := wantProblem(t, e.As(jordan).Do("POST", base, bad), 422); p.Field != field {
			t.Fatalf("%s: problem %+v", field, p)
		}
	}
	// The clock reads 2026-11-15 and the group's current month is November:
	// the start month may be 2026-11 to 2027-11.
	for _, m := range []string{"2026-10", "2027-12"} {
		bad := map[string]any{}
		for k, x := range body {
			bad[k] = x
		}
		bad["startMonth"] = m
		if p := wantProblem(t, e.As(jordan).Do("POST", base, bad), 422); p.Field != "startMonth" || p.Detail != "The start month must be from 2026-11 to 2027-11." {
			t.Fatalf("%s: problem %+v", m, p)
		}
	}
	// A non-member gets 404 before the body is checked.
	bad := map[string]any{}
	for k, x := range body {
		bad[k] = x
	}
	bad["startMonth"] = "soon"
	wantProblem(t, e.As(riley).Do("POST", base, bad), 404)
	wantProblem(t, e.As(riley).Do("GET", base, nil), 404)
	wantProblem(t, e.As(riley).Do("POST", one+"/stop", nil), 404)

	// Through another group of Jordan's, the recurring bill does not exist.
	mine := createHouse(t, e, jordan)
	wrong := fmt.Sprintf("/api/v1/groups/%d/recurring-bills/%d", mine.ID, r.ID)
	wantProblem(t, e.As(jordan).Do("PUT", wrong, body), 404)
	wantProblem(t, e.As(jordan).Do("POST", wrong+"/stop", nil), 404)

	if res := e.As(casey).Do("POST", one+"/stop", nil); res.Status != 204 {
		t.Fatalf("stop: %d %s", res.Status, res.Body)
	}
	if res := e.As(casey).Do("POST", one+"/stop", nil); res.Status != 204 {
		t.Fatalf("stop again: %d %s", res.Status, res.Body)
	}
	wantProblem(t, e.As(jordan).Do("PUT", one, body), 409)

	var list []recurringBody
	res = e.As(casey).Do("GET", base, nil)
	res.Decode(&list)
	if res.Status != 200 || len(list) != 1 || list[0].ID != r.ID || !list[0].Stopped {
		t.Fatalf("list: %d %s", res.Status, res.Body)
	}
}

func TestRecurringBillsScopes(t *testing.T) {
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	g := createHouse(t, e, jordan, casey)
	var bt billTypeBody
	e.As(jordan).Do("POST", fmt.Sprintf("/api/v1/groups/%d/bill-types", g.ID), halfBody("Rent", int64(jordan), int64(casey))).Decode(&bt)
	base := fmt.Sprintf("/api/v1/groups/%d/recurring-bills", g.ID)
	body := map[string]any{"billTypeId": bt.ID, "payee": "Landlord", "payerId": int64(jordan),
		"expectedCents": 90000, "dayOfMonth": 1, "startMonth": "2026-11"}

	wantProblem(t, e.AsToken(jordan, "read:splits").Do("POST", base, body), 403)
	res := e.AsToken(jordan, "write:splits").Do("POST", base, body)
	if res.Status != 201 {
		t.Fatalf("create with write:splits: %d %s", res.Status, res.Body)
	}
	var r recurringBody
	res.Decode(&r)
	one := fmt.Sprintf("%s/%d", base, r.ID)
	wantProblem(t, e.AsToken(jordan, "read:splits").Do("PUT", one, body), 403)
	wantProblem(t, e.AsToken(jordan, "read:splits").Do("POST", one+"/stop", nil), 403)
	wantProblem(t, e.AsToken(jordan, "write:splits").Do("GET", base, nil), 403)
	if res := e.AsToken(jordan, "read:splits").Do("GET", base, nil); res.Status != 200 {
		t.Fatalf("list with read:splits: %d %s", res.Status, res.Body)
	}
	wantProblem(t, e.AsAdmin().Do("GET", base, nil), 403)
}
