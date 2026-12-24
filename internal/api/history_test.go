package api_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/ReignBock/myfi/internal/api/apitest"
)

type historyBody struct {
	Entries []struct {
		ID    int64 `json:"id"`
		Actor *struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"actor"`
		Kind   string         `json:"kind"`
		BillID *int64         `json:"billId"`
		Month  *string        `json:"month"`
		Before map[string]any `json:"before"`
		After  map[string]any `json:"after"`
	} `json:"entries"`
	People []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"people"`
	NextBefore *int64 `json:"nextBefore"`
}

func TestHistoryPagingAndBounds(t *testing.T) {
	e := apitest.New(t)
	jordan, casey, riley := e.Person("Jordan"), e.Person("Casey"), e.Person("Riley")
	g := createHouse(t, e, jordan, casey)
	var bt billTypeBody
	e.As(jordan).Do("POST", fmt.Sprintf("/api/v1/groups/%d/bill-types", g.ID), halfBody("Rent", int64(jordan), int64(casey))).Decode(&bt)
	bills := fmt.Sprintf("/api/v1/groups/%d/bills", g.ID)
	for _, d := range []string{"2026-11-01", "2026-11-02", "2026-11-03"} {
		body := map[string]any{"billTypeId": bt.ID, "payee": "Landlord", "payerId": int64(jordan), "date": d, "actualCents": 10000}
		if res := e.As(jordan).Do("POST", bills, body); res.Status != 201 {
			t.Fatalf("create: %d %s", res.Status, res.Body)
		}
	}
	base := fmt.Sprintf("/api/v1/groups/%d/history", g.ID)

	var all historyBody
	res := e.As(casey).Do("GET", base, nil)
	res.Decode(&all)
	if res.Status != 200 || len(all.Entries) != 6 || all.NextBefore != nil || len(all.People) != 2 {
		t.Fatalf("all: %d %s", res.Status, res.Body)
	}
	first := all.Entries[0]
	if first.Kind != "bill.created" || first.Actor == nil || first.Actor.Name != "Jordan" || first.BillID == nil ||
		first.Month == nil || *first.Month != "2026-11" || first.Before != nil || first.After["payee"] != "Landlord" {
		t.Fatalf("first: %s", res.Body)
	}

	var p1, p2, p3 historyBody
	e.As(jordan).Do("GET", base+"?limit=2", nil).Decode(&p1)
	if len(p1.Entries) != 2 || p1.NextBefore == nil || *p1.NextBefore != p1.Entries[1].ID {
		t.Fatalf("page 1: %+v", p1)
	}
	e.As(jordan).Do("GET", fmt.Sprintf("%s?limit=2&before=%d", base, *p1.NextBefore), nil).Decode(&p2)
	if len(p2.Entries) != 2 || p2.NextBefore == nil || p2.Entries[0].ID != all.Entries[2].ID {
		t.Fatalf("page 2: %+v", p2)
	}
	// The three setup records (group, member, bill type) follow the bills.
	// A full last page still gives a cursor; the page after it is empty.
	e.As(jordan).Do("GET", fmt.Sprintf("%s?limit=1&before=%d", base, all.Entries[4].ID), nil).Decode(&p3)
	if len(p3.Entries) != 1 || p3.NextBefore == nil {
		t.Fatalf("page 3: %+v", p3)
	}
	var empty historyBody
	e.As(jordan).Do("GET", fmt.Sprintf("%s?before=%d", base, all.Entries[5].ID), nil).Decode(&empty)
	if len(empty.Entries) != 0 || empty.NextBefore != nil {
		t.Fatalf("empty: %+v", empty)
	}

	for _, q := range []string{"limit=0", "limit=-1", "limit=101"} {
		if p := wantProblem(t, e.As(jordan).Do("GET", base+"?"+q, nil), 422); p.Field != "limit" {
			t.Fatalf("%s: problem %+v", q, p)
		}
	}
	if p := wantProblem(t, e.As(jordan).Do("GET", base+"?before=-1", nil), 422); p.Field != "before" {
		t.Fatalf("before: problem %+v", p)
	}
	if res := e.As(jordan).Do("GET", base+"?limit=100", nil); res.Status != 200 {
		t.Fatalf("limit 100: %d %s", res.Status, res.Body)
	}

	wantProblem(t, e.As(riley).Do("GET", base, nil), 404)
	wantProblem(t, e.As(riley).Do("GET", base+"?limit=0", nil), 404)
	wantProblem(t, e.AsToken(jordan, "write:splits").Do("GET", base, nil), 403)
	if res := e.AsToken(jordan, "read:splits").Do("GET", base, nil); res.Status != 200 {
		t.Fatalf("read scope: %d %s", res.Status, res.Body)
	}
	wantProblem(t, e.AsAdmin().Do("GET", base, nil), 403)
}

func TestHistoryKeepsLargestAmountExact(t *testing.T) {
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	g := createHouse(t, e, jordan, casey)
	var bt billTypeBody
	e.As(jordan).Do("POST", fmt.Sprintf("/api/v1/groups/%d/bill-types", g.ID), halfBody("Rent", int64(jordan), int64(casey))).Decode(&bt)
	body := map[string]any{"billTypeId": bt.ID, "payee": "Landlord", "payerId": int64(jordan), "date": "2026-11-02",
		"actualCents": int64(99999999999)}
	if res := e.As(jordan).Do("POST", fmt.Sprintf("/api/v1/groups/%d/bills", g.ID), body); res.Status != 201 {
		t.Fatalf("create: %d %s", res.Status, res.Body)
	}
	res := e.As(casey).Do("GET", fmt.Sprintf("/api/v1/groups/%d/history", g.ID), nil)
	if res.Status != 200 || !strings.Contains(string(res.Body), `"actualCents":99999999999,`) {
		t.Fatalf("history: %d %s", res.Status, res.Body)
	}
	var page struct {
		Entries []struct {
			After struct {
				ActualCents json.Number `json:"actualCents"`
			} `json:"after"`
		} `json:"entries"`
	}
	res.Decode(&page)
	if len(page.Entries) != 4 || page.Entries[0].After.ActualCents.String() != "99999999999" {
		t.Fatalf("history: %s", res.Body)
	}
}

// TestListAllHistoryEndpoint: the whole feed names each change's place, pages
// by cursor, and needs both read scopes from a token.
func TestListAllHistoryEndpoint(t *testing.T) {
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	wantStatus(t, e.As(jordan).Do("POST", "/api/v1/groups", map[string]any{"name": "Home"}), 201)
	wantStatus(t, e.As(jordan).Do("POST", "/api/v1/accounts", map[string]any{"name": "Everyday", "kind": "checking",
		"startingBalanceCents": 100, "startingOn": "2026-11-01"}), 201)
	wantStatus(t, e.As(jordan).Do("PUT", "/api/v1/me/finance-days", map[string]any{"days": []int{1}}), 200)
	type body struct {
		Entries []struct {
			Source  string `json:"source"`
			Action  string `json:"action"`
			Group   *struct{ Name string }
			Account *struct{ ShownName string }
		} `json:"entries"`
		People     []struct{ Name string } `json:"people"`
		NextCursor *string                 `json:"nextCursor"`
	}
	var p1, p2 body
	e.As(jordan).Do("GET", "/api/v1/history?limit=2", nil).Decode(&p1)
	if len(p1.Entries) != 2 || p1.NextCursor == nil || p1.Entries[0].Source != "profile" ||
		p1.Entries[1].Source != "account" || p1.Entries[1].Account.ShownName != "Everyday" {
		t.Fatalf("page 1: %+v", p1)
	}
	e.As(jordan).Do("GET", "/api/v1/history?cursor="+*p1.NextCursor, nil).Decode(&p2)
	if len(p2.Entries) == 0 || p2.NextCursor != nil || p2.Entries[len(p2.Entries)-1].Action != "group.created" ||
		p2.Entries[0].Group.Name != "Home" || len(p2.People) != 1 || p2.People[0].Name != "Jordan" {
		t.Fatalf("page 2: %+v", p2)
	}
	for _, q := range []string{"limit=0", "limit=101", "cursor=x"} {
		wantStatus(t, e.As(jordan).Do("GET", "/api/v1/history?"+q, nil), 422)
	}
	// A cursor that names no history is refused: 5 is one past the last, and
	// 4294967297 would be 1 in 32 bits.
	for _, source := range []string{"0", "5", "4294967297"} {
		c := base64.RawURLEncoding.EncodeToString([]byte("1700000000000000." + source + ".1"))
		if p := wantProblem(t, e.As(jordan).Do("GET", "/api/v1/history?cursor="+c, nil), 422); p.Field != "cursor" {
			t.Fatalf("cursor with source %s: %+v", source, p)
		}
	}
	wantStatus(t, e.AsToken(jordan, "read:accounts").Do("GET", "/api/v1/history", nil), 403)
	wantStatus(t, e.AsToken(jordan, "read:splits").Do("GET", "/api/v1/history", nil), 403)
	wantStatus(t, e.AsToken(jordan, "read:accounts", "read:splits").Do("GET", "/api/v1/history", nil), 200)
	wantStatus(t, e.AsAdmin().Do("GET", "/api/v1/history", nil), 403)
}
