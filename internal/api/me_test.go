package api_test

import (
	"strings"
	"testing"

	"github.com/ReignBock/myfi/internal/api/apitest"
)

type meBody struct {
	Kind   string `json:"kind"`
	Person *struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"person"`
	TimeZone string `json:"timeZone"`
	Today    string `json:"today"`
}

func TestMeAsPerson(t *testing.T) {
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	res := e.As(jordan).Do("GET", "/api/v1/me", nil)
	if res.Status != 200 {
		t.Fatalf("status = %d: %s", res.Status, res.Body)
	}
	var me meBody
	res.Decode(&me)
	if me.Kind != "person" || me.Person == nil || me.Person.Name != "Jordan" || me.Person.ID != int64(jordan) {
		t.Fatalf("got %+v", me)
	}
	if me.TimeZone != "UTC" || me.Today != "2026-11-15" {
		t.Fatalf("zone/today = %q %q", me.TimeZone, me.Today)
	}
}

func TestMeAsAdmin(t *testing.T) {
	e := apitest.New(t)
	res := e.AsAdmin().Do("GET", "/api/v1/me", nil)
	if res.Status != 200 {
		t.Fatalf("status = %d: %s", res.Status, res.Body)
	}
	var me meBody
	res.Decode(&me)
	if me.Kind != "admin" || me.Person != nil {
		t.Fatalf("got %+v", me)
	}
}

func TestMeWithoutPrincipal(t *testing.T) {
	e := apitest.New(t)
	res := e.Anonymous().Do("GET", "/api/v1/me", nil)
	if res.Status != 401 {
		t.Fatalf("status = %d: %s", res.Status, res.Body)
	}
	if res.ContentType != "application/problem+json" {
		t.Fatalf("content type = %q", res.ContentType)
	}
	var p struct {
		Type   string `json:"type"`
		Title  string `json:"title"`
		Status int    `json:"status"`
	}
	res.Decode(&p)
	if p.Type != "about:blank" || p.Title != "Unauthorized" || p.Status != 401 {
		t.Fatalf("got %+v", p)
	}
}

func TestTokenWithoutScopeIs403(t *testing.T) {
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	res := e.AsToken(jordan, "write:splits").Do("GET", "/api/v1/me", nil)
	if res.Status != 403 || res.ContentType != "application/problem+json" {
		t.Fatalf("status = %d, type %q: %s", res.Status, res.ContentType, res.Body)
	}
	if res := e.AsToken(jordan).Do("GET", "/api/v1/me", nil); res.Status != 403 {
		t.Fatalf("no scopes: status = %d", res.Status)
	}
	if res := e.AsToken(jordan, "read:splits").Do("GET", "/api/v1/me", nil); res.Status != 200 {
		t.Fatalf("with scope: status = %d: %s", res.Status, res.Body)
	}
}

func TestUnknownAPIPathIsProblem404(t *testing.T) {
	e := apitest.New(t)
	for _, path := range []string{"/api/v1/nope", "/api/other"} {
		res := e.As(e.Person("Casey"+path)).Do("GET", path, nil)
		if res.Status != 404 || res.ContentType != "application/problem+json" {
			t.Fatalf("%s: status = %d, type %q: %s", path, res.Status, res.ContentType, res.Body)
		}
		if !strings.Contains(string(res.Body), `"status":404`) {
			t.Fatalf("%s: body %s", path, res.Body)
		}
	}
}
