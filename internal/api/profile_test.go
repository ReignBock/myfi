package api_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/api/apitest"
	"github.com/ReignBock/myfi/internal/origin"
)

// TestAIAccessIsSessionOnly: a bearer token with every scope gets 403 on both
// AI access operations, and the session still works.
func TestAIAccessIsSessionOnly(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	all := []string{"read:splits", "write:splits", "read:accounts", "write:accounts"}
	body := map[string]any{"access": true, "changes": true}
	for _, c := range []struct {
		method string
		body   any
	}{{"GET", nil}, {"PUT", body}} {
		if res := e.AsToken(jordan, all...).Do(c.method, "/api/v1/profile/ai-access", c.body); res.Status != 403 {
			t.Errorf("token %s: %d %s", c.method, res.Status, res.Body)
		}
	}
	var got struct{ Access, Changes bool }
	res := e.As(jordan).Do("GET", "/api/v1/profile/ai-access", nil)
	res.Decode(&got)
	if res.Status != 200 || got.Access || got.Changes {
		t.Fatalf("default: %d %s", res.Status, res.Body)
	}
	if res := e.As(jordan).Do("PUT", "/api/v1/profile/ai-access", body); res.Status != 200 {
		t.Fatalf("put: %d %s", res.Status, res.Body)
	}
	res = e.As(jordan).Do("GET", "/api/v1/profile/ai-access", nil)
	res.Decode(&got)
	if !got.Access || !got.Changes {
		t.Fatalf("after put: %s", res.Body)
	}
}

type profileHistoryBody struct {
	Entries []struct {
		ID     int64          `json:"id"`
		Action string         `json:"action"`
		ViaAI  bool           `json:"viaAi"`
		Before map[string]any `json:"before"`
		After  map[string]any `json:"after"`
	} `json:"entries"`
	NextBefore *int64 `json:"nextBefore"`
}

func TestProfileHistoryEndpoint(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey := e.Person("Jordan"), e.Person("Casey")
	e.As(jordan).Do("PUT", "/api/v1/me/finance-days", map[string]any{"days": []int{1, 15}})
	e.As(jordan).Do("PUT", "/api/v1/profile/ai-access", map[string]any{"access": true, "changes": false})
	e.As(casey).Do("PUT", "/api/v1/me/finance-days", map[string]any{"days": []int{5}})
	// A change made through the AI endpoint carries the mark.
	if err := e.Server.Accounts.SetFinanceDays(origin.WithAI(context.Background()), jordan, []int{2}); err != nil {
		t.Fatal(err)
	}

	var all profileHistoryBody
	res := e.As(jordan).Do("GET", "/api/v1/profile/history", nil)
	res.Decode(&all)
	if res.Status != 200 || len(all.Entries) != 3 || all.NextBefore != nil {
		t.Fatalf("all: %d %s", res.Status, res.Body)
	}
	if a := all.Entries[0]; a.Action != "financedays.set" || !a.ViaAI {
		t.Errorf("newest: %+v", a)
	}
	if a := all.Entries[1]; a.Action != "aiaccess.set" || a.ViaAI || a.After["access"] != true {
		t.Errorf("second: %+v", a)
	}
	if a := all.Entries[2]; a.Action != "financedays.set" || a.ViaAI {
		t.Errorf("oldest: %+v", a)
	}

	var p1, p2 profileHistoryBody
	e.As(jordan).Do("GET", "/api/v1/profile/history?limit=2", nil).Decode(&p1)
	if len(p1.Entries) != 2 || p1.NextBefore == nil || *p1.NextBefore != p1.Entries[1].ID {
		t.Fatalf("page 1: %+v", p1)
	}
	e.As(jordan).Do("GET", fmt.Sprintf("/api/v1/profile/history?limit=2&before=%d", *p1.NextBefore), nil).Decode(&p2)
	if len(p2.Entries) != 1 || p2.Entries[0].ID != all.Entries[2].ID || p2.NextBefore != nil {
		t.Fatalf("page 2: %+v", p2)
	}
	for _, q := range []string{"limit=0", "limit=101", "before=-1"} {
		if res := e.As(jordan).Do("GET", "/api/v1/profile/history?"+q, nil); res.Status != 422 {
			t.Errorf("%s: %d %s", q, res.Status, res.Body)
		}
	}
	// A token with read:accounts reads it; one without cannot. Admins cannot.
	if res := e.AsToken(jordan, "read:accounts").Do("GET", "/api/v1/profile/history", nil); res.Status != 200 {
		t.Errorf("token: %d", res.Status)
	}
	if res := e.AsToken(jordan, "read:splits").Do("GET", "/api/v1/profile/history", nil); res.Status != 403 {
		t.Errorf("wrong scope: %d", res.Status)
	}
	if res := e.AsAdmin().Do("GET", "/api/v1/profile/history", nil); res.Status != 403 {
		t.Errorf("admin: %d", res.Status)
	}
}

// TestHistoryCarriesViaAI: group, account and profile history items say
// whether the AI endpoint made the change.
func TestHistoryCarriesViaAI(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	ai := origin.WithAI(context.Background())
	g, err := e.Server.Splits.CreateGroup(ai, jordan, "Flat")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Server.Splits.RenameGroup(context.Background(), jordan, g.ID, "House"); err != nil {
		t.Fatal(err)
	}
	var h struct {
		Entries []struct {
			Kind  string `json:"kind"`
			ViaAI *bool  `json:"viaAi"`
		} `json:"entries"`
	}
	e.As(jordan).Do("GET", fmt.Sprintf("/api/v1/groups/%d/history", g.ID), nil).Decode(&h)
	if len(h.Entries) != 2 || h.Entries[0].Kind != "group.renamed" || h.Entries[1].Kind != "group.created" {
		t.Fatalf("group history: %+v", h)
	}
	if h.Entries[0].ViaAI == nil || *h.Entries[0].ViaAI || h.Entries[1].ViaAI == nil || !*h.Entries[1].ViaAI {
		t.Errorf("group viaAi: %+v", h.Entries)
	}

	name := "Wallet"
	var acct accountBody
	e.As(jordan).Do("POST", "/api/v1/accounts", map[string]any{"name": "Cash", "kind": "checking",
		"startingBalanceCents": 100, "startingOn": "2026-11-01"}).Decode(&acct)
	if _, err := e.Server.Accounts.UpdateAccount(ai, jordan, acct.ID, accounts.AccountUpdate{DisplayName: &name}); err != nil {
		t.Fatal(err)
	}
	var ah []struct {
		Action string `json:"action"`
		ViaAI  *bool  `json:"viaAi"`
	}
	e.As(jordan).Do("GET", fmt.Sprintf("/api/v1/accounts/%d/history", acct.ID), nil).Decode(&ah)
	if len(ah) != 2 || ah[0].ViaAI == nil || *ah[0].ViaAI || ah[1].ViaAI == nil || !*ah[1].ViaAI {
		t.Errorf("account viaAi: %+v", ah)
	}
}

// TestProfileHistoryHidesAIAccessFromTokens: a bearer token never sees the
// AI switch state; an app session does.
func TestProfileHistoryHidesAIAccessFromTokens(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	e.As(jordan).Do("PUT", "/api/v1/me/finance-days", map[string]any{"days": []int{1}})
	e.As(jordan).Do("PUT", "/api/v1/profile/ai-access", map[string]any{"access": true, "changes": true})
	var tok, ses profileHistoryBody
	res := e.AsToken(jordan, "read:accounts").Do("GET", "/api/v1/profile/history", nil)
	res.Decode(&tok)
	if res.Status != 200 || len(tok.Entries) != 1 || tok.Entries[0].Action != "financedays.set" {
		t.Fatalf("token: %d %s", res.Status, res.Body)
	}
	e.As(jordan).Do("GET", "/api/v1/profile/history", nil).Decode(&ses)
	if len(ses.Entries) != 2 || ses.Entries[0].Action != "aiaccess.set" {
		t.Fatalf("session: %+v", ses)
	}
}
