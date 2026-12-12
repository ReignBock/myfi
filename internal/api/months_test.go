package api_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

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
	People        []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"people"`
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
		!v.CanSettle || v.SettleBlocker != "" || v.CanReopen || v.Settled != nil || len(v.People) != 2 || v.People[0].Name == "" {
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
	// A month that is not settled has no settled details.
	for _, key := range []string{"settledAt", "settledBy", "transfers", "people"} {
		if strings.Contains(string(res.Body), `"`+key+`"`) {
			t.Fatalf("unsettled month has %s: %s", key, res.Body)
		}
	}
	wantProblem(t, e.AsToken(jordan, "write:splits").Do("GET", base, nil), 403)
	wantProblem(t, e.AsToken(jordan, "write:splits").Do("GET", base+"/2026-11", nil), 403)
	if res := e.AsToken(jordan, "read:splits").Do("GET", base+"/2026-11", nil); res.Status != 200 {
		t.Fatalf("read scope: %d %s", res.Status, res.Body)
	}
	wantProblem(t, e.AsAdmin().Do("GET", base, nil), 403)
}

func TestSettleAndReopen(t *testing.T) {
	e := apitest.New(t)
	jordan, casey, riley := e.Person("Jordan"), e.Person("Casey"), e.Person("Riley")
	g := createHouse(t, e, jordan, casey)
	var bt billTypeBody
	e.As(jordan).Do("POST", fmt.Sprintf("/api/v1/groups/%d/bill-types", g.ID), halfBody("Rent", int64(jordan), int64(casey))).Decode(&bt)
	bills := fmt.Sprintf("/api/v1/groups/%d/bills", g.ID)
	body := map[string]any{"billTypeId": bt.ID, "payee": "Landlord", "payerId": int64(jordan), "date": "2026-11-03", "actualCents": 10000}
	if res := e.As(jordan).Do("POST", bills, body); res.Status != 201 {
		t.Fatalf("create: %d %s", res.Status, res.Body)
	}
	month := fmt.Sprintf("/api/v1/groups/%d/months/2026-11", g.ID)
	var v monthBody
	e.As(jordan).Do("GET", month, nil).Decode(&v)
	stale := v.Version

	// Casey adds a bill after Jordan read the month: settling is refused.
	body["date"] = "2026-11-04"
	if res := e.As(casey).Do("POST", bills, body); res.Status != 201 {
		t.Fatalf("create: %d %s", res.Status, res.Body)
	}
	if p := wantProblem(t, e.As(jordan).Do("POST", month+"/settle", map[string]any{"version": stale}), 409); p.Detail != "the month changed; review it again" {
		t.Fatalf("stale: %+v", p)
	}
	e.As(jordan).Do("GET", month, nil).Decode(&v)
	if v.Settled != nil || len(v.Bills) != 2 {
		t.Fatalf("after refused settle: %+v", v)
	}

	// Scopes and membership.
	wantProblem(t, e.AsToken(jordan, "read:splits").Do("POST", month+"/settle", map[string]any{"version": v.Version}), 403)
	wantProblem(t, e.AsToken(jordan, "read:splits").Do("POST", month+"/reopen", nil), 403)
	wantProblem(t, e.As(riley).Do("POST", month+"/settle", map[string]any{"version": v.Version}), 404)
	wantProblem(t, e.As(riley).Do("POST", month+"/reopen", nil), 404)
	if p := wantProblem(t, e.As(jordan).Do("POST", fmt.Sprintf("/api/v1/groups/%d/months/nov/settle", g.ID),
		map[string]any{"version": v.Version}), 422); p.Field != "month" {
		t.Fatalf("bad month: %+v", p)
	}
	if p := wantProblem(t, e.As(jordan).Do("POST", month+"/settle", map[string]any{}), 422); p.Field != "version" {
		t.Fatalf("no version: %+v", p)
	}

	// Reopening a month that is not settled is refused.
	if p := wantProblem(t, e.As(jordan).Do("POST", month+"/reopen", nil), 409); p.Detail != "month is not settled" {
		t.Fatalf("reopen unsettled: %+v", p)
	}

	res := e.AsToken(jordan, "write:splits").Do("POST", month+"/settle", map[string]any{"version": v.Version})
	var settled monthBody
	res.Decode(&settled)
	if res.Status != 200 || settled.Settled == nil || settled.CanSettle || settled.SettleBlocker != "already settled" ||
		!settled.CanReopen || len(settled.Transfers) != 1 || settled.Transfers[0].Cents != 10000 {
		t.Fatalf("settle: %d %s", res.Status, res.Body)
	}
	if p := wantProblem(t, e.As(casey).Do("POST", month+"/settle", map[string]any{"version": settled.Version}), 409); p.Detail != "already settled" {
		t.Fatalf("settle twice: %+v", p)
	}

	// Settle December too; then November is not the latest.
	body["date"] = "2026-12-04"
	if res := e.As(casey).Do("POST", bills, body); res.Status != 201 {
		t.Fatalf("create: %d %s", res.Status, res.Body)
	}
	decMonth := fmt.Sprintf("/api/v1/groups/%d/months/2026-12", g.ID)
	e.As(casey).Do("GET", decMonth, nil).Decode(&v)
	if res := e.As(casey).Do("POST", decMonth+"/settle", map[string]any{"version": v.Version}); res.Status != 200 {
		t.Fatalf("settle december: %d %s", res.Status, res.Body)
	}
	// The month list gives each settlement and names its people.
	var list []struct {
		Month     string     `json:"month"`
		Settled   bool       `json:"settled"`
		SettledAt *time.Time `json:"settledAt"`
		SettledBy *int64     `json:"settledBy"`
		Transfers []struct {
			FromPersonID int64 `json:"fromPersonId"`
			ToPersonID   int64 `json:"toPersonId"`
			Cents        int64 `json:"cents"`
		} `json:"transfers"`
		People []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"people"`
	}
	res = e.As(jordan).Do("GET", fmt.Sprintf("/api/v1/groups/%d/months", g.ID), nil)
	res.Decode(&list)
	if res.Status != 200 || len(list) != 2 || list[0].Month != "2026-12" || list[1].Month != "2026-11" {
		t.Fatalf("list: %d %s", res.Status, res.Body)
	}
	for i, want := range []struct{ by, cents int64 }{{int64(casey), 5000}, {int64(jordan), 10000}} {
		x := list[i]
		if !x.Settled || x.SettledAt == nil || x.SettledBy == nil || *x.SettledBy != want.by || len(x.Transfers) != 1 ||
			x.Transfers[0].Cents != want.cents || len(x.People) != 2 || x.People[0].Name == "" {
			t.Fatalf("list[%d]: %s", i, res.Body)
		}
	}
	if p := wantProblem(t, e.As(casey).Do("POST", month+"/reopen", nil), 409); p.Detail != "only the latest settled month can be reopened" {
		t.Fatalf("reopen earlier: %+v", p)
	}
	res = e.As(casey).Do("POST", decMonth+"/reopen", nil)
	var reopened monthBody
	res.Decode(&reopened)
	if res.Status != 200 || reopened.Settled != nil || !reopened.CanSettle || reopened.CanReopen || len(reopened.Bills) != 1 {
		t.Fatalf("reopen: %d %s", res.Status, res.Body)
	}
	if res := e.AsToken(casey, "write:splits").Do("POST", month+"/reopen", nil); res.Status != 200 {
		t.Fatalf("reopen november: %d %s", res.Status, res.Body)
	}
}
