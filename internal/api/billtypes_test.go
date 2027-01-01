package api_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ReignBock/myfi/internal/api/apitest"
)

type billTypeBody struct {
	ID       int64  `json:"id"`
	GroupID  int64  `json:"groupId"`
	Name     string `json:"name"`
	Archived bool   `json:"archived"`
	UseCount int    `json:"useCount"`
	Portions []struct {
		PersonID int64 `json:"personId"`
		BP       int   `json:"bp"`
	} `json:"portions"`
}

func halfBody(name string, a, b int64) map[string]any {
	return map[string]any{"name": name, "portions": []map[string]any{{"personId": a, "bp": 5000}, {"personId": b, "bp": 5000}}}
}

func TestBillTypesFlow(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	g := createHouse(t, e, jordan, casey)
	base := fmt.Sprintf("/api/v1/groups/%d/bill-types", g.ID)

	res := e.As(jordan).Do("POST", base, halfBody("Electric", int64(jordan), int64(casey)))
	var bt billTypeBody
	res.Decode(&bt)
	if res.Status != 201 || bt.Name != "Electric" || bt.GroupID != g.ID || len(bt.Portions) != 2 {
		t.Fatalf("create: %d %s", res.Status, res.Body)
	}
	one := fmt.Sprintf("%s/%d", base, bt.ID)
	res = e.As(casey).Do("PUT", one, map[string]any{"name": "Power", "portions": []map[string]any{
		{"personId": int64(jordan), "bp": 3000}, {"personId": int64(casey), "bp": 7000}}})
	res.Decode(&bt)
	if res.Status != 200 || bt.Name != "Power" || bt.Portions[0].BP != 3000 {
		t.Fatalf("update: %d %s", res.Status, res.Body)
	}
	if res = e.As(jordan).Do("POST", one+"/archive", nil); res.Status != 204 {
		t.Fatalf("archive: %d %s", res.Status, res.Body)
	}
	if res = e.As(jordan).Do("POST", one+"/archive", nil); res.Status != 204 {
		t.Fatalf("archive again: %d %s", res.Status, res.Body)
	}
	var list []billTypeBody
	res = e.As(casey).Do("GET", base, nil)
	res.Decode(&list)
	if res.Status != 200 || len(list) != 1 || !list[0].Archived {
		t.Fatalf("list: %d %s", res.Status, res.Body)
	}
	p := wantProblem(t, e.As(jordan).Do("PUT", one, halfBody("Power", int64(jordan), int64(casey))), 409)
	if !strings.Contains(p.Detail, "archived") {
		t.Fatalf("problem %+v", p)
	}
}

func TestBillTypeInOtherGroupIs404(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey, riley := e.Person("Jordan"), e.Person("Casey"), e.Person("Riley")
	g := createHouse(t, e, jordan, casey)
	mine := createHouse(t, e, jordan)
	var bt billTypeBody
	e.As(jordan).Do("POST", fmt.Sprintf("/api/v1/groups/%d/bill-types", g.ID), halfBody("Electric", int64(jordan), int64(casey))).Decode(&bt)

	wrong := fmt.Sprintf("/api/v1/groups/%d/bill-types/%d", mine.ID, bt.ID)
	wantProblem(t, e.As(jordan).Do("PUT", wrong, map[string]any{"name": "X", "portions": []map[string]any{{"personId": int64(jordan), "bp": 10000}}}), 404)
	wantProblem(t, e.As(jordan).Do("POST", wrong+"/archive", nil), 404)

	right := fmt.Sprintf("/api/v1/groups/%d/bill-types/%d", g.ID, bt.ID)
	wantProblem(t, e.As(riley).Do("PUT", right, halfBody("X", int64(jordan), int64(casey))), 404)
	wantProblem(t, e.As(riley).Do("POST", right+"/archive", nil), 404)
	wantProblem(t, e.As(riley).Do("GET", fmt.Sprintf("/api/v1/groups/%d/bill-types", g.ID), nil), 404)
	wantProblem(t, e.As(riley).Do("POST", fmt.Sprintf("/api/v1/groups/%d/bill-types", g.ID), halfBody("X", int64(jordan), int64(casey))), 404)
	wantProblem(t, e.As(jordan).Do("PUT", fmt.Sprintf("/api/v1/groups/%d/bill-types/%d", g.ID, bt.ID+50), halfBody("X", int64(jordan), int64(casey))), 404)
}

func TestBillTypeDuplicateNameIs409(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	g := createHouse(t, e, jordan, casey)
	base := fmt.Sprintf("/api/v1/groups/%d/bill-types", g.ID)
	body := halfBody("Electric", int64(jordan), int64(casey))
	if res := e.As(jordan).Do("POST", base, body); res.Status != 201 {
		t.Fatalf("create: %d %s", res.Status, res.Body)
	}
	p := wantProblem(t, e.As(jordan).Do("POST", base, body), 409)
	if !strings.Contains(p.Detail, "already exists") {
		t.Fatalf("problem %+v", p)
	}
}

func TestBillTypeBadInput(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	g := createHouse(t, e, jordan, casey)
	base := fmt.Sprintf("/api/v1/groups/%d/bill-types", g.ID)
	short := map[string]any{"name": "Electric", "portions": []map[string]any{
		{"personId": int64(jordan), "bp": 5000}, {"personId": int64(casey), "bp": 4000}}}
	if p := wantProblem(t, e.As(jordan).Do("POST", base, short), 422); p.Field != "portions" || p.Detail == "" {
		t.Fatalf("problem %+v", p)
	}
	for _, bp := range []int{20000, -5} {
		bad := map[string]any{"name": "Electric", "portions": []map[string]any{
			{"personId": int64(jordan), "bp": bp}, {"personId": int64(casey), "bp": 10000 - bp}}}
		if p := wantProblem(t, e.As(jordan).Do("POST", base, bad), 422); p.Field != "portions" {
			t.Fatalf("bp %d: problem %+v", bp, p)
		}
	}
	solo := map[string]any{"name": "Electric", "portions": []map[string]any{{"personId": int64(jordan), "bp": 10000}}}
	if p := wantProblem(t, e.As(jordan).Do("POST", base, solo), 422); p.Field != "portions" {
		t.Fatalf("problem %+v", p)
	}
	if p := wantProblem(t, e.As(jordan).Do("POST", base, halfBody("", int64(jordan), int64(casey))), 422); p.Field != "name" {
		t.Fatalf("problem %+v", p)
	}
}

func TestBillTypeReadScopeCannotWrite(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	g := createHouse(t, e, jordan, casey)
	base := fmt.Sprintf("/api/v1/groups/%d/bill-types", g.ID)
	body := halfBody("Electric", int64(jordan), int64(casey))
	wantProblem(t, e.AsToken(jordan, "read:splits").Do("POST", base, body), 403)
	var bt billTypeBody
	res := e.AsToken(jordan, "write:splits").Do("POST", base, body)
	res.Decode(&bt)
	if res.Status != 201 {
		t.Fatalf("write token: %d %s", res.Status, res.Body)
	}
	one := fmt.Sprintf("%s/%d", base, bt.ID)
	wantProblem(t, e.AsToken(jordan, "read:splits").Do("PUT", one, body), 403)
	wantProblem(t, e.AsToken(jordan, "read:splits").Do("POST", one+"/archive", nil), 403)
	wantProblem(t, e.AsToken(jordan, "write:splits").Do("GET", base, nil), 403)
	if res := e.AsToken(jordan, "read:splits").Do("GET", base, nil); res.Status != 200 {
		t.Fatalf("read token: %d %s", res.Status, res.Body)
	}
	wantProblem(t, e.AsAdmin().Do("GET", base, nil), 403)
}
