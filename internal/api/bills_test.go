package api_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/ReignBock/myfi/internal/api/apitest"
)

type billBody struct {
	ID           int64  `json:"id"`
	GroupID      int64  `json:"groupId"`
	BillTypeID   int64  `json:"billTypeId"`
	BillTypeName string `json:"billTypeName"`
	Payee        string `json:"payee"`
	PayerID      int64  `json:"payerId"`
	Date         string `json:"date"`
	Month        string `json:"month"`
	Expected     *int64 `json:"expectedCents"`
	Actual       *int64 `json:"actualCents"`
	Comment      string `json:"comment"`
	Overdue      bool   `json:"overdue"`
	Revision     int64  `json:"revision"`
	UpdatedAt    string `json:"updatedAt"`
	Portions     []struct {
		PersonID int64 `json:"personId"`
		BP       int   `json:"bp"`
	} `json:"portions"`
}

func TestBillsFlow(t *testing.T) {
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	g := createHouse(t, e, jordan, casey)
	var bt billTypeBody
	e.As(jordan).Do("POST", fmt.Sprintf("/api/v1/groups/%d/bill-types", g.ID), map[string]any{"name": "Electric",
		"portions": []map[string]any{{"personId": int64(jordan), "bp": 6000}, {"personId": int64(casey), "bp": 4000}}}).Decode(&bt)
	base := fmt.Sprintf("/api/v1/groups/%d/bills", g.ID)
	body := map[string]any{"billTypeId": bt.ID, "payee": "Utility Co", "payerId": int64(jordan),
		"date": "2026-10-20", "actualCents": 12450, "comment": "Cold month"}

	res := e.As(casey).Do("POST", base, body)
	var b billBody
	res.Decode(&b)
	if res.Status != 201 || b.GroupID != g.ID || b.BillTypeName != "Electric" || b.Date != "2026-10-20" || b.Month != "2026-10" ||
		b.Actual == nil || *b.Actual != 12450 || b.Expected != nil || b.PayerID != int64(jordan) || b.Comment != "Cold month" ||
		len(b.Portions) != 2 || b.Portions[0].BP+b.Portions[1].BP != 10000 || b.Revision != 0 || b.UpdatedAt == "" {
		t.Fatalf("create: %d %s", res.Status, res.Body)
	}
	if strings.Contains(string(res.Body), "expectedCents") {
		t.Fatalf("expectedCents present: %s", res.Body)
	}

	one := fmt.Sprintf("%s/%d", base, b.ID)
	body["payee"] = "City Power"
	body["portions"] = []map[string]any{{"personId": int64(jordan), "bp": 5000}, {"personId": int64(casey), "bp": 5000}}
	res = e.As(jordan).Do("PUT", one, body)
	res.Decode(&b)
	if res.Status != 200 || b.Payee != "City Power" || b.Portions[0].BP != 5000 || b.Revision != 1 {
		t.Fatalf("update: %d %s", res.Status, res.Body)
	}

	for field, v := range map[string]any{"actualCents": 0, "payee": "", "payerId": 999999} {
		bad := map[string]any{}
		for k, x := range body {
			bad[k] = x
		}
		bad[field] = v
		if p := wantProblem(t, e.As(jordan).Do("POST", base, bad), 422); p.Field != field {
			t.Fatalf("%s: problem %+v", field, p)
		}
	}
	bad := map[string]any{}
	for k, x := range body {
		bad[k] = x
	}
	bad["portions"] = []map[string]any{{"personId": int64(jordan), "bp": 4294977296}, {"personId": int64(casey), "bp": 0}}
	if p := wantProblem(t, e.As(jordan).Do("POST", base, bad), 422); p.Field != "portions" {
		t.Fatalf("huge bp: problem %+v", p)
	}
	wantProblem(t, e.As(jordan).Do("POST", base, map[string]any{"billTypeId": bt.ID, "payee": "X", "payerId": int64(jordan),
		"date": "2026-13-01", "actualCents": 1}), 400)
	// Cents are whole numbers: a fraction or an exponent does not decode.
	for _, cents := range []string{"12.5", "1e3"} {
		raw := json.RawMessage(fmt.Sprintf(`{"billTypeId": %d, "payee": "X", "payerId": %d, "date": "2026-11-01", "actualCents": %s}`,
			bt.ID, int64(jordan), cents))
		wantProblem(t, e.As(jordan).Do("POST", base, raw), 400)
	}

	if res = e.As(casey).Do("DELETE", one, nil); res.Status != 204 {
		t.Fatalf("delete: %d %s", res.Status, res.Body)
	}
	wantProblem(t, e.As(casey).Do("DELETE", one, nil), 404)
	wantProblem(t, e.As(casey).Do("PUT", one, body), 404)
}

func TestBillAccess(t *testing.T) {
	e := apitest.New(t)
	jordan, casey, riley := e.Person("Jordan"), e.Person("Casey"), e.Person("Riley")
	g := createHouse(t, e, jordan, casey)
	mine := createHouse(t, e, jordan)
	var bt billTypeBody
	e.As(jordan).Do("POST", fmt.Sprintf("/api/v1/groups/%d/bill-types", g.ID), halfBody("Electric", int64(jordan), int64(casey))).Decode(&bt)
	body := map[string]any{"billTypeId": bt.ID, "payee": "Utility Co", "payerId": int64(jordan), "date": "2026-11-02", "actualCents": 5000}
	base := fmt.Sprintf("/api/v1/groups/%d/bills", g.ID)

	wantProblem(t, e.AsToken(jordan, "read:splits").Do("POST", base, body), 403)
	var b billBody
	res := e.AsToken(jordan, "write:splits").Do("POST", base, body)
	res.Decode(&b)
	if res.Status != 201 {
		t.Fatalf("create with token: %d %s", res.Status, res.Body)
	}
	one := fmt.Sprintf("%s/%d", base, b.ID)
	wantProblem(t, e.AsToken(jordan, "read:splits").Do("PUT", one, body), 403)
	wantProblem(t, e.AsToken(jordan, "read:splits").Do("DELETE", one, nil), 403)

	wrong := fmt.Sprintf("/api/v1/groups/%d/bills/%d", mine.ID, b.ID)
	wantProblem(t, e.As(jordan).Do("PUT", wrong, body), 404)
	wantProblem(t, e.As(jordan).Do("DELETE", wrong, nil), 404)
	wantProblem(t, e.As(riley).Do("POST", base, body), 404)
	wantProblem(t, e.As(riley).Do("PUT", one, body), 404)
	wantProblem(t, e.As(riley).Do("DELETE", one, nil), 404)
	wantProblem(t, e.AsAdmin().Do("POST", base, body), 403)
}
