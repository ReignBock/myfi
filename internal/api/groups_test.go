package api_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/ReignBock/myfi/internal/api/apitest"
	"github.com/ReignBock/myfi/internal/money"
)

type groupBody struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Members []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"members"`
	CurrentMonth string `json:"currentMonth"`
}

type problemBody struct {
	Status int    `json:"status"`
	Detail string `json:"detail"`
	Field  string `json:"field"`
}

// createHouse creates "House" as creator through the API and adds others.
func createHouse(t *testing.T, e *apitest.Env, creator money.PersonID, others ...money.PersonID) groupBody {
	t.Helper()
	res := e.As(creator).Do("POST", "/api/v1/groups", map[string]any{"name": "House"})
	if res.Status != 201 {
		t.Fatalf("create: %d %s", res.Status, res.Body)
	}
	var g groupBody
	res.Decode(&g)
	for _, p := range others {
		res := e.As(creator).Do("POST", fmt.Sprintf("/api/v1/groups/%d/members", g.ID), map[string]any{"personId": p})
		if res.Status != 200 {
			t.Fatalf("add %d: %d %s", p, res.Status, res.Body)
		}
		res.Decode(&g)
	}
	return g
}

func wantProblem(t *testing.T, res *apitest.Response, status int) problemBody {
	t.Helper()
	if res.Status != status || res.ContentType != "application/problem+json" {
		t.Fatalf("status = %d, type %q, want %d problem: %s", res.Status, res.ContentType, status, res.Body)
	}
	var p problemBody
	res.Decode(&p)
	return p
}

func TestGroupsFlow(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	g := createHouse(t, e, jordan, casey)
	if g.Name != "House" || len(g.Members) != 2 || g.Members[0].Name != "Casey" || g.CurrentMonth != "2026-11" {
		t.Fatalf("group = %+v", g)
	}
	path := fmt.Sprintf("/api/v1/groups/%d", g.ID)

	var list []groupBody
	res := e.As(casey).Do("GET", "/api/v1/groups", nil)
	res.Decode(&list)
	if res.Status != 200 || len(list) != 1 || list[0].ID != g.ID {
		t.Fatalf("list: %d %s", res.Status, res.Body)
	}
	res = e.As(casey).Do("PATCH", path, map[string]any{"name": "Cabin"})
	res.Decode(&g)
	if res.Status != 200 || g.Name != "Cabin" {
		t.Fatalf("rename: %d %s", res.Status, res.Body)
	}
	res = e.As(jordan).Do("GET", path, nil)
	res.Decode(&g)
	if res.Status != 200 || g.Name != "Cabin" {
		t.Fatalf("get: %d %s", res.Status, res.Body)
	}
	res = e.As(jordan).Do("DELETE", fmt.Sprintf("%s/members/%d", path, casey), nil)
	res.Decode(&g)
	if res.Status != 200 || len(g.Members) != 1 {
		t.Fatalf("remove: %d %s", res.Status, res.Body)
	}
	var people []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	res = e.As(jordan).Do("GET", "/api/v1/people", nil)
	res.Decode(&people)
	if res.Status != 200 || len(people) != 2 || people[0].Name != "Casey" || people[1].Name != "Jordan" {
		t.Fatalf("people: %d %s", res.Status, res.Body)
	}
}

func TestNonMemberGets404(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey, riley := e.Person("Jordan"), e.Person("Casey"), e.Person("Riley")
	g := createHouse(t, e, jordan, casey)
	path := fmt.Sprintf("/api/v1/groups/%d", g.ID)
	for _, req := range []struct {
		method, path string
		body         any
	}{
		{"GET", path, nil},
		{"PATCH", path, map[string]any{"name": "Mine"}},
		{"POST", path + "/members", map[string]any{"personId": riley}},
		{"DELETE", fmt.Sprintf("%s/members/%d", path, casey), nil},
		{"GET", fmt.Sprintf("/api/v1/groups/%d", g.ID+100), nil},
	} {
		wantProblem(t, e.As(riley).Do(req.method, req.path, req.body), 404)
	}
}

func TestReadScopeCannotWrite(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	body := map[string]any{"name": "House"}
	wantProblem(t, e.AsToken(jordan, "read:splits").Do("POST", "/api/v1/groups", body), 403)
	if res := e.AsToken(jordan, "write:splits").Do("POST", "/api/v1/groups", body); res.Status != 201 {
		t.Fatalf("write token: %d %s", res.Status, res.Body)
	}
	wantProblem(t, e.AsToken(jordan, "write:splits").Do("GET", "/api/v1/groups", nil), 403)
	if res := e.AsToken(jordan, "read:splits").Do("GET", "/api/v1/groups", nil); res.Status != 200 {
		t.Fatalf("read token: %d %s", res.Status, res.Body)
	}
}

func TestAdminCannotListGroups(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	for _, path := range []string{"/api/v1/groups", "/api/v1/people", "/api/v1/groups/1"} {
		wantProblem(t, e.AsAdmin().Do("GET", path, nil), 403)
	}
	wantProblem(t, e.AsAdmin().Do("POST", "/api/v1/groups", map[string]any{"name": "House"}), 403)
}

func TestNameLength(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	for _, name := range []string{"", strings.Repeat("a", 61)} {
		p := wantProblem(t, e.As(jordan).Do("POST", "/api/v1/groups", map[string]any{"name": name}), 422)
		if p.Field != "name" || p.Detail == "" {
			t.Errorf("%d chars: problem %+v", len(name), p)
		}
	}
	if res := e.As(jordan).Do("POST", "/api/v1/groups", map[string]any{"name": strings.Repeat("a", 60)}); res.Status != 201 {
		t.Fatalf("60 chars: %d %s", res.Status, res.Body)
	}
}

func TestFifthMemberRejected(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	g := createHouse(t, e, jordan, e.Person("Casey"), e.Person("Riley"), e.Person("Sam"))
	p := wantProblem(t, e.As(jordan).Do("POST", fmt.Sprintf("/api/v1/groups/%d/members", g.ID),
		map[string]any{"personId": e.Person("Lee")}), 422)
	if p.Field != "personId" {
		t.Fatalf("problem %+v", p)
	}
}

func TestRemoveMemberBlocked(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	g := createHouse(t, e, jordan, casey)
	ctx := context.Background()
	if _, err := e.DB.Exec(ctx, `with bt as (insert into bill_types (group_id, name) values ($1, 'Mortgage') returning id)
		insert into bill_type_portions (bill_type_id, person_id, bp) select id, $2::bigint, 5000 from bt union all select id, $3::bigint, 5000 from bt`,
		g.ID, int64(jordan), int64(casey)); err != nil {
		t.Fatal(err)
	}
	p := wantProblem(t, e.As(jordan).Do("DELETE", fmt.Sprintf("/api/v1/groups/%d/members/%d", g.ID, casey), nil), 409)
	if !strings.Contains(p.Detail, "has a non-zero portion in an active bill type") {
		t.Fatalf("problem %+v", p)
	}
}

func TestBadGroupIDIs400(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	wantProblem(t, e.As(e.Person("Jordan")).Do("GET", "/api/v1/groups/house", nil), 400)
}

func TestRenameByNonMemberWithBadNameIs404(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	g := createHouse(t, e, e.Person("Jordan"))
	wantProblem(t, e.As(e.Person("Riley")).Do("PATCH", fmt.Sprintf("/api/v1/groups/%d", g.ID), map[string]any{"name": ""}), 404)
}

func TestAdminGroupPersonCannotBeAdded(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, avery := e.Person("Jordan"), e.Person("Avery")
	if _, err := e.DB.Exec(context.Background(), `update people set groups = '{admins,family}' where id = $1`, int64(avery)); err != nil {
		t.Fatal(err)
	}
	g := createHouse(t, e, jordan)
	p := wantProblem(t, e.As(jordan).Do("POST", fmt.Sprintf("/api/v1/groups/%d/members", g.ID), map[string]any{"personId": avery}), 422)
	if p.Field != "personId" {
		t.Fatalf("problem %+v", p)
	}
	res := e.As(jordan).Do("GET", "/api/v1/people", nil)
	if res.Status != 200 || strings.Contains(string(res.Body), "Avery") {
		t.Fatalf("people: %d %s", res.Status, res.Body)
	}
}
