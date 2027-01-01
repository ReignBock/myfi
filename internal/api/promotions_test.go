package api_test

import (
	"testing"

	"github.com/ReignBock/myfi/internal/api/apitest"
	"github.com/ReignBock/myfi/internal/money"
)

type promotionBody struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	Balance       int64  `json:"balanceCents"`
	PurchaseCents *int64 `json:"purchaseCents"`
	PayoffDays    *int   `json:"payoffDays"`
	Lender        *int64 `json:"lenderBackInterestCents"`
}

type promoPlanBody struct {
	AccountID     int64   `json:"accountId"`
	PromotionID   *int64  `json:"promotionId"`
	Name          string  `json:"name"`
	PurchaseOn    *string `json:"purchaseOn"`
	EndOn         string  `json:"endOn"`
	PayoffOn      *string `json:"payoffOn"`
	PayoffDays    *int    `json:"payoffDays"`
	Remaining     int64   `json:"remainingCents"`
	Payoff        int64   `json:"payoffCents"`
	Overdue       int64   `json:"overdueCents"`
	AmountUnknown *bool   `json:"amountUnknown"`
	RemainingPred *bool   `json:"remainingPredicted"`
	PayoffPred    *bool   `json:"payoffPredicted"`
	NeedsPayoff   *bool   `json:"needsPayoff"`
	PayoffPaid    *bool   `json:"payoffPaid"`
	Ended         *bool   `json:"ended"`
	BackInterest  *int64  `json:"backInterestCents"`
	FromLender    *bool   `json:"backInterestFromLender"`
	WarnFrom      string  `json:"warnFrom"`
}

type promoAttentionBody struct {
	Overdue       *int64  `json:"overdueCents"`
	Kind          string  `json:"kind"`
	AccountID     *int64  `json:"accountId"`
	AccountName   string  `json:"accountName"`
	Message       string  `json:"message"`
	At            string  `json:"at"`
	PromotionName *string `json:"promotionName"`
	PromotionID   *int64  `json:"promotionId"`
	Amount        *int64  `json:"amountCents"`
	AmountUnknown *bool   `json:"amountUnknown"`
	Predicted     *bool   `json:"predicted"`
	PayoffOn      *string `json:"payoffOn"`
	EndOn         *string `json:"endOn"`
	BackInterest  *int64  `json:"backInterestCents"`
	FromLender    *bool   `json:"backInterestFromLender"`
	Ended         *bool   `json:"ended"`
	Currency      string  `json:"currency"`
}

// storeCard is Jordan's manual card due on the 10th with a $1,000.00 Sofa
// promotion bought for $1,200.00 on 2026-10-01, ending 2027-10-01.
func storeCard(t *testing.T, e *apitest.Env, jordan money.PersonID) (int64, promotionBody) {
	t.Helper()
	card := createManual(t, e, jordan, "Store card", "card", -100000, "2026-11-01")
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/details", card.ID), map[string]any{"dueDay": 10, "rateBp": 0, "minPaymentCents": 100}), 204)
	var promo promotionBody
	res := e.As(jordan).Do("POST", at("/accounts/%d/promotions", card.ID), map[string]any{"name": "Sofa", "purchaseOn": "2026-10-01",
		"endOn": "2027-10-01", "paymentCents": 5000, "postPromoRateBp": 2999, "balanceCents": 100000, "purchaseCents": 120000})
	wantStatus(t, res, 201)
	res.Decode(&promo)
	return card.ID, promo
}

func TestUpdatePromotion(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey, riley := e.Person("Jordan"), e.Person("Casey"), e.Person("Riley")
	card, promo := storeCard(t, e, jordan)
	if promo.PurchaseCents == nil || *promo.PurchaseCents != 120000 || promo.PayoffDays != nil || promo.Lender != nil {
		t.Fatalf("added = %+v", promo)
	}
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/shares/%d", card, casey), map[string]any{"rights": "view"}), 204)
	path := at("/accounts/%d/promotions/%d", card, promo.ID)

	wantStatus(t, e.As(jordan).Do("PATCH", path, map[string]any{"payoffDays": 30, "purchaseCents": 125000}), 204)
	var promos []promotionBody
	e.As(jordan).Do("GET", at("/accounts/%d/promotions", card), nil).Decode(&promos)
	if len(promos) != 1 || *promos[0].PurchaseCents != 125000 || promos[0].PayoffDays == nil || *promos[0].PayoffDays != 30 ||
		promos[0].Lender != nil {
		t.Fatalf("promotions = %+v", promos)
	}
	wantStatus(t, e.As(jordan).Do("PATCH", path, map[string]any{"name": "Living room sofa"}), 204)
	promos = nil
	e.As(jordan).Do("GET", at("/accounts/%d/promotions", card), nil).Decode(&promos)
	if promos[0].Name != "Living room sofa" {
		t.Fatalf("renamed = %+v", promos)
	}
	wantStatus(t, e.As(jordan).Do("PATCH", path, map[string]any{"name": " "}), 422)
	wantStatus(t, e.As(jordan).Do("PATCH", path, map[string]any{"clearPayoffDays": true}), 204)
	promos = nil
	e.As(jordan).Do("GET", at("/accounts/%d/promotions", card), nil).Decode(&promos)
	if promos[0].PayoffDays != nil || promos[0].Lender != nil || *promos[0].PurchaseCents != 125000 {
		t.Fatalf("after clearing = %+v", promos)
	}

	wantProblem(t, e.As(casey).Do("PATCH", path, map[string]any{"payoffDays": 10}), 403)
	wantProblem(t, e.As(riley).Do("PATCH", path, map[string]any{"payoffDays": 10}), 404)
	if p := wantProblem(t, e.As(jordan).Do("PATCH", path, map[string]any{"payoffDays": 600}), 422); p.Field != "payoffDays" {
		t.Fatalf("payoff before the purchase: %+v", p)
	}
	wantProblem(t, e.As(jordan).Do("PATCH", at("/accounts/%d/promotions/%d", card, promo.ID+1000), map[string]any{"payoffDays": 10}), 404)
}

func TestListPromotionPlans(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, riley := e.Person("Jordan"), e.Person("Riley")
	// $3,000.00 bought on 2024-07-15 at 0% until 2027-07-15, $1,500.00 left,
	// $50.00 due on the 15th, 26.99% after, paid off 75 days before the end.
	sofa := createManual(t, e, jordan, "Sofa", "promotion", -150000, "2026-11-15")
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/details", sofa.ID), map[string]any{"dueDay": 15, "rateBp": 0,
		"paymentCents": 5000, "promoEndOn": "2027-07-15", "postPromoRateBp": 2699, "purchaseOn": "2024-07-15",
		"purchaseCents": 300000, "payoffDays": 75}), 204)

	var details struct {
		Details map[string]any `json:"details"`
	}
	e.As(jordan).Do("GET", at("/accounts/%d/details", sofa.ID), nil).Decode(&details)
	if d := details.Details; d["purchaseOn"] != "2024-07-15" || d["purchaseCents"] != float64(300000) || d["payoffDays"] != float64(75) ||
		d["lenderBackInterestCents"] != nil {
		t.Fatalf("details = %+v", d)
	}

	var plans []promoPlanBody
	res := e.As(jordan).Do("GET", at("/accounts/%d/promotion-plans", sofa.ID), nil)
	wantStatus(t, res, 200)
	res.Decode(&plans)
	if len(plans) != 1 {
		t.Fatalf("plans = %+v", plans)
	}
	p := plans[0]
	if p.AccountID != sofa.ID || p.PromotionID != nil || p.Name != "Sofa" || p.PurchaseOn == nil || *p.PurchaseOn != "2024-07-15" ||
		p.EndOn != "2027-07-15" || p.PayoffOn == nil || *p.PayoffOn != "2027-05-01" || p.PayoffDays == nil || *p.PayoffDays != 75 {
		t.Fatalf("plan dates = %+v", p)
	}
	// $1,500.00 less $50.00 today, on Dec 15, Jan 15, Feb 15, Mar 15 and Apr 15.
	if p.Remaining != 150000 || p.Payoff != 120000 || p.AmountUnknown == nil || *p.AmountUnknown || p.RemainingPred == nil || *p.RemainingPred ||
		p.PayoffPred == nil || !*p.PayoffPred ||
		p.NeedsPayoff == nil || !*p.NeedsPayoff || p.PayoffPaid == nil || *p.PayoffPaid || p.Ended == nil || *p.Ended || p.WarnFrom != "2027-04-01" {
		t.Fatalf("plan amounts = %+v", p)
	}
	// myFi always estimates it: there is no lender's figure.
	if p.BackInterest == nil || *p.BackInterest != 242910 || p.FromLender != nil {
		t.Fatalf("back-interest = %v, from lender %v, want 242910 estimated", p.BackInterest, p.FromLender)
	}

	card, promo := storeCard(t, e, jordan)
	plans = nil
	e.As(jordan).Do("GET", at("/accounts/%d/promotion-plans", card), nil).Decode(&plans)
	if len(plans) != 1 || plans[0].PromotionID == nil || *plans[0].PromotionID != promo.ID || plans[0].Name != "Sofa" ||
		plans[0].PayoffOn != nil || plans[0].NeedsPayoff == nil || *plans[0].NeedsPayoff {
		t.Fatalf("card plans = %+v", plans)
	}
	wantProblem(t, e.As(riley).Do("GET", at("/accounts/%d/promotion-plans", sofa.ID), nil), 404)
}

// desk is a promotion account whose warning shows on 2026-11-15: $800.00
// left, ending 2026-12-10 with no payoff days and no payment due before.
func desk(t *testing.T, e *apitest.Env, jordan money.PersonID) int64 {
	t.Helper()
	a := createManual(t, e, jordan, "Desk", "promotion", -80000, "2026-11-15")
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/details", a.ID), map[string]any{"dueDay": 14, "rateBp": 0,
		"paymentCents": 10000, "promoEndOn": "2026-12-10", "postPromoRateBp": 2499, "purchaseOn": "2025-12-10",
		"purchaseCents": 100000}), 204)
	scalar(t, e, `update accounts set created_at = '2026-11-15T00:00:00Z' where id = $1 returning 0`, a.ID)
	return a.ID
}

func promotionWarnings(t *testing.T, e *apitest.Env, who money.PersonID) []promoAttentionBody {
	t.Helper()
	var all, out []promoAttentionBody
	e.As(who).Do("GET", at("/attention"), nil).Decode(&all)
	for _, a := range all {
		if a.Kind == "promotion" {
			out = append(out, a)
		}
	}
	return out
}

func TestAttentionPromotion(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	d := desk(t, e, jordan)
	w := promotionWarnings(t, e, jordan)
	if len(w) != 1 {
		t.Fatalf("warnings = %+v", w)
	}
	a := w[0]
	if a.AccountID == nil || *a.AccountID != d || a.AccountName != "Desk" || a.PromotionName == nil || *a.PromotionName != "Desk" ||
		a.PromotionID != nil || a.At != "2026-11-10T00:00:00Z" {
		t.Fatalf("warning = %+v", a)
	}
	// 100000 * 24.99% * 365 days / 365 = 24990.
	if a.Amount == nil || *a.Amount != 80000 || a.AmountUnknown == nil || *a.AmountUnknown || a.Predicted == nil || *a.Predicted ||
		a.PayoffOn != nil || a.EndOn == nil || *a.EndOn != "2026-12-10" || a.BackInterest == nil || *a.BackInterest != 24990 ||
		a.FromLender != nil || a.Ended == nil || *a.Ended {
		t.Fatalf("warning fields = %+v", a)
	}
	var o struct {
		Attention    []promoAttentionBody `json:"attention"`
		CriticalDebt debtGroupBody        `json:"criticalDebt"`
	}
	e.As(jordan).Do("GET", at("/overview"), nil).Decode(&o)
	if len(o.Attention) == 0 || o.Attention[0].Kind != "promotion" || o.Attention[0].Amount == nil || *o.Attention[0].Amount != 80000 {
		t.Fatalf("overview attention = %+v", o.Attention)
	}
	// The desk ends within 3 months: critical debt, with its end date.
	if c := o.CriticalDebt.Items; len(c) != 1 || c[0].AccountID != d || c[0].Kind != "promotion" || c[0].EndOn == nil ||
		*c[0].EndOn != "2026-12-10" || c[0].PromotionID != nil {
		t.Fatalf("critical debt = %+v", o.CriticalDebt)
	}

	if a.Currency != "USD" {
		t.Fatalf("currency = %q, want USD", a.Currency)
	}
	if _, err := e.DB.Exec(t.Context(), `update accounts set currency = 'EUR' where id = $1`, d); err != nil {
		t.Fatal(err)
	}
	if w := promotionWarnings(t, e, jordan); len(w) != 1 || w[0].Currency != "EUR" {
		t.Fatalf("warnings = %+v, want one in EUR", w)
	}
}

// A warning without payoff days shows the remaining balance with that
// figure's own flag, even when a regular payment falls before the end.
func TestAttentionPromotionPredictedFlag(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	// Lamp: $500.00 confirmed today, $100.00 due on the 1st, ending
	// 2026-12-10: the Nov 1 payment is overdue, and the Dec 1 one comes before the end.
	lamp := createManual(t, e, jordan, "Lamp", "promotion", -50000, "2026-11-15")
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/details", lamp.ID), map[string]any{"dueDay": 1, "rateBp": 0,
		"paymentCents": 10000, "promoEndOn": "2026-12-10", "postPromoRateBp": 2499}), 204)
	var plans []promoPlanBody
	e.As(jordan).Do("GET", at("/accounts/%d/promotion-plans", lamp.ID), nil).Decode(&plans)
	if len(plans) != 1 || plans[0].Remaining != 50000 || *plans[0].RemainingPred || plans[0].Payoff != 30000 || plans[0].Overdue != 10000 || !*plans[0].PayoffPred {
		t.Fatalf("lamp plans = %+v", plans)
	}
	w := promotionWarnings(t, e, jordan)
	if len(w) != 1 || *w[0].Amount != 50000 || w[0].Overdue == nil || *w[0].Overdue != 10000 || w[0].Predicted == nil || *w[0].Predicted {
		t.Fatalf("lamp warning = %+v, want the exact 50000", w)
	}

	// Chair: $500.00 on 2026-11-01, $100.00 due on the 5th: the Nov 5
	// payment is predicted into today's balance.
	chair := createManual(t, e, jordan, "Chair", "promotion", -50000, "2026-11-01")
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/details", chair.ID), map[string]any{"dueDay": 5, "rateBp": 0,
		"paymentCents": 10000, "promoEndOn": "2026-12-10", "postPromoRateBp": 2499}), 204)
	plans = nil
	e.As(jordan).Do("GET", at("/accounts/%d/promotion-plans", chair.ID), nil).Decode(&plans)
	if len(plans) != 1 || !*plans[0].RemainingPred || !*plans[0].PayoffPred {
		t.Fatalf("chair plans = %+v", plans)
	}
	var found bool
	for _, a := range promotionWarnings(t, e, jordan) {
		if *a.AccountID == chair.ID {
			found = true
			if *a.Amount != plans[0].Remaining || !*a.Predicted {
				t.Fatalf("chair warning = %+v, want the predicted %d", a, plans[0].Remaining)
			}
		}
	}
	if !found {
		t.Fatal("no warning for Chair")
	}
}

func TestDismissPromotionWarning(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan, casey, riley := e.Person("Jordan"), e.Person("Casey"), e.Person("Riley")
	d := desk(t, e, jordan)
	if p := wantProblem(t, e.As(jordan).Do("POST", at("/accounts/%d/promotion-warning/dismiss", d), nil), 409); p.Detail != "This warning stays until the promotion ends." {
		t.Fatalf("dismiss before the end: %+v", p)
	}

	// Rug ended on 2026-11-01 with $300.00 left.
	rug := createManual(t, e, jordan, "Rug", "promotion", -30000, "2026-11-15")
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/details", rug.ID), map[string]any{"dueDay": 1, "rateBp": 0,
		"paymentCents": 5000, "promoEndOn": "2026-11-01", "postPromoRateBp": 2499, "purchaseOn": "2025-11-01",
		"purchaseCents": 60000}), 204)
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/shares/%d", rug.ID, casey), map[string]any{"rights": "view"}), 204)
	// The soonest end date comes first.
	if w := promotionWarnings(t, e, jordan); len(w) != 2 || *w[0].AccountID != rug.ID || w[0].Ended == nil || !*w[0].Ended ||
		*w[1].AccountID != d || *w[1].Ended {
		t.Fatalf("warnings = %+v", w)
	}
	wantProblem(t, e.As(riley).Do("POST", at("/accounts/%d/promotion-warning/dismiss", rug.ID), nil), 404)
	wantStatus(t, e.As(casey).Do("POST", at("/accounts/%d/promotion-warning/dismiss", rug.ID), nil), 204)
	// Again: no error, no change.
	wantStatus(t, e.As(casey).Do("POST", at("/accounts/%d/promotion-warning/dismiss", rug.ID), nil), 204)
	if w := promotionWarnings(t, e, casey); len(w) != 0 {
		t.Fatalf("Casey's warnings after dismissing = %+v", w)
	}
	if w := promotionWarnings(t, e, jordan); len(w) != 2 {
		t.Fatalf("Jordan's warnings = %+v, want both still", w)
	}

	card, promo := storeCard(t, e, jordan)
	wantProblem(t, e.As(jordan).Do("POST", at("/accounts/%d/promotion-warning/dismiss", card), map[string]any{"promotionId": promo.ID}), 409)
	wantProblem(t, e.As(jordan).Do("POST", at("/accounts/%d/promotion-warning/dismiss", card), map[string]any{"promotionId": promo.ID + 1000}), 404)
}

func TestDuePayoffFields(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	card := createManual(t, e, jordan, "Store card", "card", -100000, "2026-11-01")
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/details", card.ID), map[string]any{"dueDay": 10, "rateBp": 0, "minPaymentCents": 100}), 204)
	// Paid off 15 days before its 2026-12-20 end: on 2026-12-05.
	var promo promotionBody
	res := e.As(jordan).Do("POST", at("/accounts/%d/promotions", card.ID), map[string]any{"name": "Sofa", "purchaseOn": "2026-06-20",
		"endOn": "2026-12-20", "paymentCents": 5000, "postPromoRateBp": 2999, "balanceCents": 60000, "purchaseCents": 90000,
		"payoffDays": 15})
	wantStatus(t, res, 201)
	res.Decode(&promo)

	var due []struct {
		DueOn       string  `json:"dueOn"`
		Amount      int64   `json:"amountCents"`
		PromotionID *int64  `json:"promotionId"`
		Name        *string `json:"promotionName"`
		Payoff      *bool   `json:"payoff"`
	}
	e.As(jordan).Do("GET", at("/accounts/%d/due", card.ID), nil).Decode(&due)
	var payoffs int
	for _, d := range due {
		if d.Payoff == nil {
			t.Fatalf("item without payoff: %+v", d)
		}
		if *d.Payoff {
			payoffs++
			if d.DueOn != "2026-12-05" || d.PromotionID == nil || *d.PromotionID != promo.ID || d.Amount != 60000 ||
				d.Name == nil || *d.Name != "Sofa" {
				t.Fatalf("payoff item = %+v", d)
			}
		} else if d.PromotionID != nil || d.Name != nil {
			t.Fatalf("regular item with a promotion = %+v", d)
		}
	}
	if payoffs != 1 {
		t.Fatalf("due = %+v, want one payoff item", due)
	}
}

// A payoff's handled mark is apart from the card's payment on the same day.
func TestMarkPayoffHandled(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	card := createManual(t, e, jordan, "Store card", "card", -100000, "2026-10-01")
	wantStatus(t, e.As(jordan).Do("PUT", at("/accounts/%d/details", card.ID), map[string]any{"dueDay": 10, "rateBp": 0, "minPaymentCents": 100}), 204)
	// Paid off 10 days before its 2026-11-20 end: on 2026-11-10, the card's due date.
	var promo promotionBody
	res := e.As(jordan).Do("POST", at("/accounts/%d/promotions", card.ID), map[string]any{"name": "Sofa", "purchaseOn": "2026-06-20",
		"endOn": "2026-11-20", "paymentCents": 5000, "postPromoRateBp": 2999, "balanceCents": 60000, "purchaseCents": 90000,
		"payoffDays": 10})
	wantStatus(t, res, 201)
	res.Decode(&promo)

	type item struct {
		DueOn   string `json:"dueOn"`
		Payoff  bool   `json:"payoff"`
		Handled bool   `json:"handled"`
	}
	handled := func() map[bool]bool {
		var due []item
		e.As(jordan).Do("GET", at("/accounts/%d/due", card.ID), nil).Decode(&due)
		out := map[bool]bool{}
		for _, d := range due {
			if d.DueOn == "2026-11-10" {
				out[d.Payoff] = d.Handled
			}
		}
		return out
	}
	wantStatus(t, e.As(jordan).Do("POST", at("/accounts/%d/handled/2026-11-10?payoff=true&promotionId=%d", card.ID, promo.ID), nil), 204)
	if h := handled(); !h[true] || h[false] {
		t.Fatalf("handled = %v, want the payoff only", h)
	}
	wantStatus(t, e.As(jordan).Do("POST", at("/accounts/%d/handled/2026-11-10", card.ID), nil), 204)
	if h := handled(); !h[true] || !h[false] {
		t.Fatalf("handled = %v, want both", h)
	}
	if p := wantProblem(t, e.As(jordan).Do("POST", at("/accounts/%d/handled/2026-11-10?promotionId=%d", card.ID, promo.ID), nil), 422); p.Field != "promotionId" {
		t.Fatalf("a promotion without payoff: %+v", p)
	}
	wantProblem(t, e.As(jordan).Do("POST", at("/accounts/%d/handled/2026-11-10?payoff=true", card.ID), nil), 422)
}

func TestAddPromotionFromTransaction(t *testing.T) {
	t.Parallel()
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	card, _ := storeCard(t, e, jordan)
	var entry struct {
		ID int64 `json:"id"`
	}
	res := e.As(jordan).Do("POST", at("/accounts/%d/entries", card),
		map[string]any{"postedOn": "2026-11-05", "amountCents": -89900, "description": "Laptop"})
	wantStatus(t, res, 201)
	res.Decode(&entry)
	body := map[string]any{"transactionId": entry.ID, "endOn": "2027-11-05", "paymentCents": 7500,
		"postPromoRateBp": 2999, "balanceCents": 89900}
	var promo struct {
		promotionBody
		PurchaseOn    string `json:"purchaseOn"`
		TransactionID *int64 `json:"transactionId"`
	}
	res = e.As(jordan).Do("POST", at("/accounts/%d/promotions", card), body)
	wantStatus(t, res, 201)
	res.Decode(&promo)
	if promo.Name != "Laptop" || promo.PurchaseOn != "2026-11-05" || promo.PurchaseCents == nil ||
		*promo.PurchaseCents != 89900 || promo.TransactionID == nil || *promo.TransactionID != entry.ID {
		t.Fatalf("added = %+v", promo)
	}
	wantProblem(t, e.As(jordan).Do("POST", at("/accounts/%d/promotions", card), body), 409)
	delete(body, "transactionId")
	if p := wantProblem(t, e.As(jordan).Do("POST", at("/accounts/%d/promotions", card), body), 422); p.Field != "name" {
		t.Fatalf("typed in without a name: %+v", p)
	}
}
