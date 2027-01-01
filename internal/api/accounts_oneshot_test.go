package api_test

import (
	"testing"

	"github.com/ReignBock/myfi/internal/api/apitest"
)

func newManual(kind string, extra map[string]any) map[string]any {
	b := map[string]any{"name": "Everything", "kind": kind, "startingBalanceCents": -90000, "startingOn": "2026-11-01"}
	for k, v := range extra {
		b[k] = v
	}
	return b
}

func promo(name, purchase, end string) map[string]any {
	return map[string]any{"name": name, "purchaseOn": purchase, "endOn": end, "paymentCents": 5000,
		"postPromoRateBp": 2999, "balanceCents": 20000, "purchaseCents": 25000}
}

func counts(t *testing.T, e *apitest.Env) [4]int64 {
	t.Helper()
	return [4]int64{
		scalar(t, e, `select count(*) from accounts`),
		scalar(t, e, `select count(*) from account_details`),
		scalar(t, e, `select count(*) from promotions`),
		scalar(t, e, `select count(*) from account_history`),
	}
}

// TestCreateManualAccountAllOrNothing: a part that fails leaves nothing
// behind: no account, details, promotions or history rows.
func TestCreateManualAccountAllOrNothing(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	loan := map[string]any{"dueDay": 5, "rateBp": 599, "paymentCents": 30000, "termMonths": 60}
	bad := promo("Sofa", "2026-10-01", "2026-09-01")
	card := map[string]any{"dueDay": 10, "rateBp": 2499, "minPaymentCents": 3500}

	p := wantProblem(t, e.As(jordan).Do("POST", at("/accounts"), newManual("loan",
		map[string]any{"details": loan, "promotions": []any{bad}})), 422)
	if p.Field != "promotions[0].endOn" {
		t.Errorf("field = %q", p.Field)
	}
	// Details that fail come first and carry their own prefix.
	p = wantProblem(t, e.As(jordan).Do("POST", at("/accounts"), newManual("card",
		map[string]any{"details": map[string]any{"dueDay": 40, "rateBp": 1, "minPaymentCents": 1}})), 422)
	if p.Field != "details.dueDay" {
		t.Errorf("field = %q", p.Field)
	}
	// The second promotion is the one that fails.
	p = wantProblem(t, e.As(jordan).Do("POST", at("/accounts"), newManual("card", map[string]any{"details": card,
		"promotions": []any{promo("Sofa", "2026-10-01", "2027-10-01"), bad}})), 422)
	if p.Field != "promotions[1].endOn" {
		t.Errorf("field = %q", p.Field)
	}
	// The kind rules still apply.
	p = wantProblem(t, e.As(jordan).Do("POST", at("/accounts"), newManual("checking",
		map[string]any{"details": card})), 422)
	if p.Field != "details.kind" {
		t.Errorf("field = %q", p.Field)
	}
	wantProblem(t, e.As(jordan).Do("POST", at("/accounts"), newManual("checking",
		map[string]any{"promotions": []any{promo("Sofa", "2026-10-01", "2027-10-01")}})), 409)
	if got := counts(t, e); got != [4]int64{} {
		t.Fatalf("rows left behind (accounts, details, promotions, history): %v", got)
	}
}

// TestCreateManualAccountWithEverything: a card with details and two
// promotions reads back whole.
func TestCreateManualAccountWithEverything(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	res := e.As(jordan).Do("POST", at("/accounts"), newManual("card", map[string]any{
		"details":    map[string]any{"dueDay": 10, "rateBp": 2499, "minPaymentCents": 3500},
		"promotions": []any{promo("Sofa", "2026-10-01", "2027-10-01"), promo("Laptop", "2026-09-01", "2027-03-01")},
	}))
	wantStatus(t, res, 201)
	var a accountBody
	res.Decode(&a)
	if a.Kind != "card" || a.Name != "Everything" {
		t.Fatalf("account = %+v", a)
	}
	var view struct {
		Details *map[string]any `json:"details"`
	}
	e.As(jordan).Do("GET", at("/accounts/%d/details", a.ID), nil).Decode(&view)
	if view.Details == nil || (*view.Details)["dueDay"] != float64(10) || (*view.Details)["minPaymentCents"] != float64(3500) {
		t.Fatalf("details = %+v", view)
	}
	var ps []struct {
		Name         string `json:"name"`
		BalanceCents int64  `json:"balanceCents"`
	}
	e.As(jordan).Do("GET", at("/accounts/%d/promotions", a.ID), nil).Decode(&ps)
	if len(ps) != 2 || ps[0].Name != "Laptop" || ps[1].Name != "Sofa" || ps[0].BalanceCents != -20000 {
		t.Fatalf("promotions = %+v", ps)
	}
	var h []struct {
		Action string `json:"action"`
	}
	e.As(jordan).Do("GET", at("/accounts/%d/history", a.ID), nil).Decode(&h)
	if len(h) != 4 || h[0].Action != "account.created" || h[1].Action != "details.set" || h[2].Action != "promotion.added" {
		t.Fatalf("history = %+v", h)
	}
}
