package api_test

import (
	"fmt"
	"testing"

	"github.com/ReignBock/myfi/internal/api/apitest"
)

type monthBody struct {
	Month   string    `json:"month"`
	Settled *struct{} `json:"settled"`
	Bills   []struct {
		ID int64 `json:"id"`
	} `json:"bills"`
	Balances []struct {
		PersonID     int64 `json:"personId"`
		PaidCents    int64 `json:"paidCents"`
		ShareCents   int64 `json:"shareCents"`
		BalanceCents int64 `json:"balanceCents"`
	} `json:"balances"`
	Transfers []struct {
		FromPersonID int64 `json:"fromPersonId"`
		ToPersonID   int64 `json:"toPersonId"`
		Cents        int64 `json:"cents"`
	} `json:"transfers"`
	Version       string `json:"version"`
	CanSettle     bool   `json:"canSettle"`
	SettleBlocker string `json:"settleBlocker"`
	CanReopen     bool   `json:"canReopen"`
}

func TestBadMonthIs422(t *testing.T) {
	e := apitest.New(t)
	jordan, casey, riley := e.Person("Jordan"), e.Person("Casey"), e.Person("Riley")
	g := createHouse(t, e, jordan, casey)
	base := fmt.Sprintf("/api/v1/groups/%d/months", g.ID)
	for _, m := range []string{"2026-13", "2026-1", "nov", "2026-00", "20261"} {
		if p := wantProblem(t, e.As(jordan).Do("GET", base+"/"+m, nil), 422); p.Field != "month" {
			t.Fatalf("%s: problem %+v", m, p)
		}
	}
	// A non-member gets 404 before the month is checked.
	wantProblem(t, e.As(riley).Do("GET", base+"/nov", nil), 404)
	wantProblem(t, e.As(riley).Do("GET", base, nil), 404)
}

func TestMonthsReadAndScopes(t *testing.T) {
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	g := createHouse(t, e, jordan, casey)
	var bt billTypeBody
	e.As(jordan).Do("POST", fmt.Sprintf("/api/v1/groups/%d/bill-types", g.ID), halfBody("Rent", int64(jordan), int64(casey))).Decode(&bt)
	bills := fmt.Sprintf("/api/v1/groups/%d/bills", g.ID)
	body := map[string]any{"billTypeId": bt.ID, "payee": "Landlord", "payerId": int64(jordan), "date": "2026-11-03", "actualCents": 10001}
	if res := e.As(jordan).Do("POST", bills, body); res.Status != 201 {
		t.Fatalf("create: %d %s", res.Status, res.Body)
	}
	base := fmt.Sprintf("/api/v1/groups/%d/months", g.ID)
	var v monthBody
	res := e.As(casey).Do("GET", base+"/2026-11", nil)
	res.Decode(&v)
	if res.Status != 200 || v.Month != "2026-11" || len(v.Bills) != 1 || len(v.Balances) != 2 || v.Version == "" ||
		!v.CanSettle || v.SettleBlocker != "" || v.CanReopen || v.Settled != nil {
		t.Fatalf("month: %d %s", res.Status, res.Body)
	}
	// 10001 splits 5001 and 5000: Jordan paid all, so Casey owes the smaller share.
	if len(v.Transfers) != 1 || v.Transfers[0].FromPersonID != int64(casey) || v.Transfers[0].ToPersonID != int64(jordan) ||
		v.Transfers[0].Cents != 5000 || v.Balances[0].PaidCents != 10001 {
		t.Fatalf("figures: %s", res.Body)
	}
	var list []struct {
		Month        string `json:"month"`
		Settled      bool   `json:"settled"`
		BillCount    int    `json:"billCount"`
		OverdueCount int    `json:"overdueCount"`
	}
	res = e.As(casey).Do("GET", base, nil)
	res.Decode(&list)
	if res.Status != 200 || len(list) != 1 || list[0].Month != "2026-11" || list[0].BillCount != 1 {
		t.Fatalf("list: %d %s", res.Status, res.Body)
	}
	wantProblem(t, e.AsToken(jordan, "write:splits").Do("GET", base, nil), 403)
	wantProblem(t, e.AsToken(jordan, "write:splits").Do("GET", base+"/2026-11", nil), 403)
	if res := e.AsToken(jordan, "read:splits").Do("GET", base+"/2026-11", nil); res.Status != 200 {
		t.Fatalf("read scope: %d %s", res.Status, res.Body)
	}
	wantProblem(t, e.AsAdmin().Do("GET", base, nil), 403)
}
