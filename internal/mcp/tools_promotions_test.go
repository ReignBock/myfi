package mcp

import (
	"context"
	"slices"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/oidctest"
)

// sofa adds p's promotion account: $3,000.00 bought on 2024-07-15 at 0%
// until 2027-07-15, $1,500.00 left, $50.00 due on the 15th, 26.99% after,
// paid off 75 days before the end.
func (h *harness) sofa(p money.PersonID) int64 {
	h.t.Helper()
	id := h.manual(p, "Sofa", accounts.KindPromotion, -150000)
	if err := h.Accounts.SetDetails(context.Background(), p, id, accounts.Details{DueDay: 15, PaymentCents: ptr(money.Cents(5000)),
		PromoEndOn: ptr(day("2027-07-15")), PostPromoRateBP: ptr(money.RateBP(2699)), PurchaseOn: ptr(day("2024-07-15")),
		PurchaseCents: ptr(money.Cents(300000)), PayoffDays: ptr(75)}); err != nil {
		h.t.Fatal(err)
	}
	return id
}

func TestGetLoanListsPromotionPlans(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, false)
	h.person(oidctest.Riley, true, false)
	sofa := h.sofa(jordan)
	cs := h.connect(h.token(oidctest.Jordan, "read:splits", "read:accounts"))

	var out struct {
		PromotionPlans []struct {
			AccountID     int64  `json:"account_id"`
			PromotionID   *int64 `json:"promotion_id"`
			Name          string `json:"name"`
			PurchaseOn    string `json:"purchase_on"`
			EndOn         string `json:"end_on"`
			PayoffOn      string `json:"payoff_on"`
			PayoffDays    *int   `json:"payoff_days"`
			Remaining     string `json:"remaining"`
			PayoffAmount  string `json:"payoff_amount"`
			Overdue       string `json:"overdue"`
			AmountUnknown bool   `json:"amount_unknown"`
			RemainingPred bool   `json:"remaining_predicted"`
			PayoffPred    bool   `json:"payoff_predicted"`
			NeedsPayoff   bool   `json:"needs_payoff"`
			Ended         bool   `json:"ended"`
			BackInterest  string `json:"back_interest"`
			WarnFrom      string `json:"warn_from"`
		} `json:"promotion_plans"`
	}
	// The balance is from 2026-11-01 and the Nov 15 due date is today, so
	// remaining is a prediction.
	decode(t, callTool(t, cs, "get_loan", map[string]any{"account_id": sofa}), &out)
	if len(out.PromotionPlans) != 1 {
		t.Fatalf("plans = %+v", out)
	}
	p := out.PromotionPlans[0]
	if p.AccountID != sofa || p.PromotionID != nil || p.Name != "Sofa" || p.PurchaseOn != "2024-07-15" || p.EndOn != "2027-07-15" ||
		p.PayoffOn != "2027-05-01" || p.PayoffDays == nil || *p.PayoffDays != 75 || p.WarnFrom != "2027-04-01" {
		t.Errorf("plan dates = %+v", p)
	}
	if p.Remaining != "1500.00" || p.PayoffAmount != "1250.00" || p.Overdue != "0.00" || p.AmountUnknown || !p.RemainingPred || !p.PayoffPred || !p.NeedsPayoff || p.Ended ||
		p.BackInterest != "2429.10" {
		t.Errorf("plan amounts = %+v", p)
	}

	card := h.card(jordan)
	decode(t, callTool(t, cs, "get_loan", map[string]any{"account_id": card}), &out)
	if out.PromotionPlans == nil || len(out.PromotionPlans) != 0 {
		t.Errorf("a card without promotions = %+v, want []", out)
	}
	wantError(t, callTool(t, h.connect(h.token(oidctest.Riley, "read:splits", "read:accounts")), "get_loan",
		map[string]any{"account_id": sofa}), "Not found, or not shared with you.")
}

func TestUpdateAccountUpdatesPromotion(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := context.Background()
	jordan := h.person(oidctest.Jordan, true, true)
	casey := h.person(oidctest.Casey, true, true)
	card := h.card(jordan)
	h.share(jordan, card, casey, accounts.RightsView)
	sofa := h.sofa(jordan)
	cs := h.writer(oidctest.Jordan)
	call := func(cs *sdk.ClientSession, args map[string]any) *sdk.CallToolResult {
		if _, ok := args["account_id"]; !ok {
			args["account_id"] = card
		}
		return callTool(t, cs, "update_account", args)
	}
	var out struct {
		Promotion *struct {
			ID           int64  `json:"id"`
			Purchase     string `json:"purchase"`
			PayoffDays   *int   `json:"payoff_days"`
			Balance      string `json:"balance"`
			PostPromoRte string `json:"post_promo_rate"`
		} `json:"promotion"`
		PromotionUpdated bool `json:"promotion_updated"`
		DetailsSet       bool `json:"details_set"`
	}
	decode(t, call(cs, map[string]any{"action": "add_promotion", "promotion": map[string]any{"name": "Tires",
		"purchase_on": "2026-10-01", "end_on": "2027-04-01", "payment": "83.34", "post_promo_rate": "24.99",
		"balance": "500", "purchase": "600", "payoff_days": 30}}), &out)
	if out.Promotion == nil || out.Promotion.Purchase != "600.00" || out.Promotion.PayoffDays == nil || *out.Promotion.PayoffDays != 30 {
		t.Fatalf("added = %+v", out.Promotion)
	}
	promo := out.Promotion.ID

	decode(t, call(cs, map[string]any{"action": "update_promotion", "promotion_id": promo, "promotion_update": map[string]any{
		"name": "Snow tires", "purchase": "650", "payoff_days": 45}}), &out)
	ps, err := h.Accounts.Promotions(ctx, jordan, card)
	if err != nil || !out.PromotionUpdated || len(ps) != 1 || ps[0].PurchaseCents != 65000 || ps[0].PayoffDays == nil ||
		*ps[0].PayoffDays != 45 || ps[0].Name != "Snow tires" {
		t.Fatalf("updated = %+v %+v %v", out, ps, err)
	}
	decode(t, call(cs, map[string]any{"action": "update_promotion", "promotion_id": promo, "promotion_update": map[string]any{
		"clear_payoff_days": true}}), &out)
	ps, err = h.Accounts.Promotions(ctx, jordan, card)
	if err != nil || ps[0].PayoffDays != nil || ps[0].PurchaseCents != 65000 {
		t.Fatalf("cleared = %+v %v", ps, err)
	}

	decode(t, call(cs, map[string]any{"account_id": sofa, "action": "set_details", "details": map[string]any{"due_day": 15,
		"rate": "0", "payment": "50", "promo_end_on": "2027-07-15", "post_promo_rate": "26.99", "purchase_on": "2024-07-15",
		"purchase": "3000", "payoff_days": 60}}), &out)
	d, err := h.Accounts.Details(ctx, jordan, sofa)
	if err != nil || !out.DetailsSet || d.PurchaseOn == nil || !d.PurchaseOn.Equal(day("2024-07-15")) || *d.PurchaseCents != 300000 ||
		*d.PayoffDays != 60 {
		t.Fatalf("details = %+v %v", d, err)
	}
	h.wantAI("account_history", "promotion.added", "promotion.changed", "details.set")

	wantError(t, call(cs, map[string]any{"action": "update_promotion", "promotion_id": promo, "promotion_update": map[string]any{
		"payoff_days": 300}}), "promotion_update.payoff_days: The payoff date comes before the purchase date.")
	wantError(t, call(cs, map[string]any{"action": "update_promotion", "promotion_update": map[string]any{"payoff_days": 10}}),
		"promotion_id: Give the promotion to change.")
	wantError(t, call(cs, map[string]any{"action": "update_promotion", "promotion_id": promo}),
		"promotion_update: Give the changes to make.")
	wantError(t, call(cs, map[string]any{"action": "add_promotion", "promotion": map[string]any{"name": "Rims",
		"purchase_on": "2026-10-01", "end_on": "2027-04-01", "payment": "10", "post_promo_rate": "1", "balance": "50",
		"purchase": "fifty"}}), "promotion.purchase: Write the amount in dollars, like 1234.56, without a sign.")
	wantError(t, call(h.writer(oidctest.Casey), map[string]any{"action": "update_promotion", "promotion_id": promo,
		"promotion_update": map[string]any{"payoff_days": 10}}), noRights)
}

// promotionsOnly keeps the promotion warnings: the accounts also have balances
// to confirm.
func promotionsOnly(items []attentionOut) []attentionOut {
	return slices.DeleteFunc(slices.Clone(items), func(a attentionOut) bool { return a.Kind != accounts.KindAttentionPromotion })
}

// TestOverviewSaysWhenSomethingIsMissing: an empty needs_attention is no all-clear when the
// finance day cannot be worked out.
func TestOverviewSaysWhenSomethingIsMissing(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, false)
	if err := h.Accounts.SetFinanceDays(context.Background(), jordan, []int{1, 15}); err != nil {
		t.Fatal(err)
	}
	sofa := h.sofa(jordan)
	h.exec(`update account_details set purchase_cents = 60000, purchase_on = '2025-11-01' where account_id = $1`, sofa)
	cs := h.connect(h.token(oidctest.Jordan, "read:splits", "read:accounts"))
	for _, broken := range []bool{false, true} {
		if broken { // back-interest refuses a purchase after the end date
			h.exec(`update account_details set purchase_on = '2035-01-01' where account_id = $1`, sofa)
		}
		var o struct {
			Items      []attentionOut `json:"needs_attention"`
			Incomplete *bool          `json:"needs_attention_incomplete"`
		}
		decode(t, callTool(t, cs, "overview", nil), &o)
		if o.Incomplete == nil || *o.Incomplete != broken {
			t.Fatalf("broken %v: overview = %+v", broken, o)
		}
	}
}

func TestPlanPaymentDismissesPromotionWarning(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	// Rug ended on 2026-11-01 with $300.00 left.
	rug := h.manual(jordan, "Rug", accounts.KindPromotion, -30000)
	if err := h.Accounts.SetDetails(context.Background(), jordan, rug, accounts.Details{DueDay: 1, PaymentCents: ptr(money.Cents(5000)),
		PromoEndOn: ptr(day("2026-11-01")), PostPromoRateBP: ptr(money.RateBP(2499)), PurchaseOn: ptr(day("2025-11-01")),
		PurchaseCents: ptr(money.Cents(60000))}); err != nil {
		t.Fatal(err)
	}
	sofa := h.sofa(jordan)
	cs := h.writer(oidctest.Jordan)

	var o overviewOut
	decode(t, callTool(t, cs, "overview", nil), &o)
	o.NeedsAttention = promotionsOnly(o.NeedsAttention)
	if len(o.NeedsAttention) != 1 || o.NeedsAttention[0].Level != accounts.LevelAlert || o.NeedsAttention[0].Kind != "promotion" || o.NeedsAttention[0].PromotionName != "Rug" ||
		o.NeedsAttention[0].Amount != "300.00" || !o.NeedsAttention[0].Ended || o.NeedsAttention[0].EndOn != "2026-11-01" ||
		o.NeedsAttention[0].BackInterest == "" {
		t.Fatalf("needs attention = %+v", o.NeedsAttention)
	}
	// The rug has ended: critical debt, with its end date.
	if i := slices.IndexFunc(o.CriticalDebt.Items, func(d debtItemOut) bool { return d.AccountID == rug }); i < 0 ||
		o.CriticalDebt.Items[i].Kind != "promotion" || o.CriticalDebt.Items[i].Owed != "300.00" ||
		o.CriticalDebt.Items[i].EndOn != "2026-11-01" {
		t.Fatalf("critical debt = %+v", o.CriticalDebt)
	}

	var out struct {
		AccountID int64 `json:"account_id"`
		Dismissed bool  `json:"dismissed"`
	}
	decode(t, callTool(t, cs, "plan_payment", map[string]any{"account_id": rug, "action": "dismiss_warning"}), &out)
	if out.AccountID != rug || !out.Dismissed {
		t.Errorf("dismissed = %+v", out)
	}
	decode(t, callTool(t, cs, "overview", nil), &o)
	if left := promotionsOnly(o.NeedsAttention); len(left) != 0 {
		t.Errorf("needs attention after dismissing = %+v", o.NeedsAttention)
	}
	wantError(t, callTool(t, cs, "plan_payment", map[string]any{"account_id": sofa, "action": "dismiss_warning"}),
		"This warning stays until the promotion ends.")
	// due_on may be left out now, but plan still needs a due date.
	wantError(t, callTool(t, cs, "plan_payment", map[string]any{"account_id": h.card(jordan), "action": "plan", "amount": "10"}),
		"due_on: Choose one of the card's due dates.")
}

// A payoff item names its promotion, mark_handled marks a payoff apart from
// the card's payment on the same day, and get_loan then shows it paid.
func TestPlanPaymentMarksAPayoffHandled(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	jordan := h.person(oidctest.Jordan, true, true)
	card := h.card(jordan)
	h.exec(`update accounts set created_at = '2026-10-01T00:00:00Z' where id = $1`, card)
	// Paid off 10 days before its 2026-11-20 end: on 2026-11-10, the card's due date.
	promo, err := h.Accounts.AddPromotion(context.Background(), jordan, card, accounts.PromotionInput{Name: "Tires",
		PurchaseOn: day("2026-06-01"), EndOn: day("2026-11-20"), PaymentCents: 5000, PostPromoRateBP: 2499, Balance: 20000,
		PurchaseCents: 60000, PayoffDays: ptr(10)})
	if err != nil {
		t.Fatal(err)
	}
	// Its balance was confirmed before the payoff date: one confirmed after it would override the mark.
	h.exec(`update confirmed_balances set on_day = '2026-11-01' where promotion_id = $1`, promo.ID)
	cs := h.writer(oidctest.Jordan)
	type dueItem struct {
		DueOn         string `json:"due_on"`
		Payoff        bool   `json:"payoff"`
		PromotionName string `json:"promotion_name"`
		Handled       bool   `json:"handled"`
	}
	items := func() map[bool]dueItem {
		var acct struct {
			Due []dueItem `json:"due"`
		}
		decode(t, callTool(t, cs, "get_account", map[string]any{"account_id": card}), &acct)
		out := map[bool]dueItem{}
		for _, d := range acct.Due {
			if d.DueOn == "2026-11-10" {
				out[d.Payoff] = d
			}
		}
		return out
	}
	if it := items(); it[true].PromotionName != "Tires" || it[false].PromotionName != "" {
		t.Fatalf("Nov 10 items = %+v, want the payoff named Tires", it)
	}
	var out struct {
		Handled bool `json:"handled"`
	}
	decode(t, callTool(t, cs, "plan_payment", map[string]any{"account_id": card, "action": "mark_handled", "due_on": "2026-11-10",
		"payoff": true, "promotion_id": promo.ID}), &out)
	if it := items(); !out.Handled || !it[true].Handled || it[false].Handled {
		t.Fatalf("Nov 10 items = %+v, want only the payoff handled", it)
	}
	var loan struct {
		PromotionPlans []struct {
			PayoffPaid bool   `json:"payoff_paid"`
			Remaining  string `json:"remaining"`
		} `json:"promotion_plans"`
	}
	decode(t, callTool(t, cs, "get_loan", map[string]any{"account_id": card}), &loan)
	if len(loan.PromotionPlans) != 1 || !loan.PromotionPlans[0].PayoffPaid || loan.PromotionPlans[0].Remaining != "0.00" {
		t.Fatalf("plans = %+v, want the payoff paid", loan.PromotionPlans)
	}
}
