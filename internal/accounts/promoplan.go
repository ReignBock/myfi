package accounts

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
)

// promoWarnDays is how many days before the payoff date, or the end date
// without one, a promotion's warning starts (plan decision L4).
const promoWarnDays = 30

const payoffBeforeMessage = "The payoff date comes before the purchase date."

// payoffDate is the end date less days, nil without days.
func payoffDate(end time.Time, days *int) *time.Time {
	if days == nil {
		return nil
	}
	d := end.AddDate(0, 0, -*days)
	return &d
}

// payoffBeforePurchase reports whether the payoff date comes before the
// purchase date.
func payoffBeforePurchase(end time.Time, days *int, purchase time.Time) bool {
	p := payoffDate(end, days)
	return p != nil && p.Before(purchase)
}

// PromoPlan is the payoff plan of a 0% promotion: a promotion account when
// PromotionID is nil, else a promotion inside a card (plan decision L4).
//
// PayoffOn is the end date less PayoffDays, nil without them. Remaining is
// what it owes today, positive; with no balance known it is the purchase
// less the payments since, and Predicted. PayoffAmount is Remaining less the
// payment on each due date after today and before PayoffOn (before EndOn
// without one), never below 0; Predicted is true when any payment was taken
// off. NeedsPayoff is true when PayoffOn is set and PayoffAmount is above 0.
// WarnFrom is promoWarnDays before PayoffOn, or before EndOn without one.
// BackInterest is the lender's figure when set (FromLender), else the
// estimate on the purchase amount, nil without one. Ended means EndOn is
// before today. PurchaseOn is zero when a promotion account has none.
type PromoPlan struct {
	AccountID    int64
	PromotionID  *int64
	Name         string
	PurchaseOn   time.Time
	EndOn        time.Time
	PayoffOn     *time.Time
	PayoffDays   *int
	Remaining    money.Cents
	PayoffAmount money.Cents
	Predicted    bool
	NeedsPayoff  bool
	Ended        bool
	FromLender   bool
	BackInterest *money.Cents
	WarnFrom     time.Time
}

// promoTerms are what a plan reads about one promotion, from a promotion
// account's details or a promotion inside a card.
type promoTerms struct {
	accountID     int64
	promotionID   *int64
	name          string
	purchaseOn    *time.Time
	endOn         time.Time
	purchaseCents *money.Cents
	payoffDays    *int
	lender        *money.Cents
	rate          money.RateBP
	payment       money.Cents
	dueDay        int
}

func (t promoTerms) payoffOn() *time.Time { return payoffDate(t.endOn, t.payoffDays) }

// leftBefore takes the payment off owed at each due date after the day after
// and before until, never below 0. taken is true when a payment came off.
func (t promoTerms) leftBefore(owed money.Cents, after, until time.Time) (left money.Cents, taken bool) {
	for range dueDatesIn(t.dueDay, after, until.AddDate(0, 0, -1)) {
		if owed == 0 {
			break
		}
		owed = max(0, owed-t.payment)
		taken = true
	}
	return owed, taken
}

// plan works out the plan from what the promotion owes today.
func (t promoTerms) plan(remaining money.Cents, predicted bool, today time.Time) (PromoPlan, error) {
	p := PromoPlan{AccountID: t.accountID, PromotionID: t.promotionID, Name: t.name, EndOn: t.endOn,
		PayoffOn: t.payoffOn(), PayoffDays: t.payoffDays, Remaining: remaining, Ended: t.endOn.Before(today)}
	if t.purchaseOn != nil {
		p.PurchaseOn = *t.purchaseOn
	}
	until := t.endOn
	if p.PayoffOn != nil {
		until = *p.PayoffOn
	}
	var taken bool
	p.PayoffAmount, taken = t.leftBefore(remaining, today, until)
	p.Predicted = predicted || taken
	p.NeedsPayoff = p.PayoffOn != nil && p.PayoffAmount > 0
	p.WarnFrom = until.AddDate(0, 0, -promoWarnDays)
	switch {
	case t.lender != nil:
		v := *t.lender
		p.BackInterest, p.FromLender = &v, true
	case t.purchaseCents != nil && t.purchaseOn != nil:
		v, err := money.BackInterest(*t.purchaseCents, t.rate, *t.purchaseOn, t.endOn)
		if err != nil {
			return PromoPlan{}, fmt.Errorf("back-interest of %s: %w", t.name, err)
		}
		p.BackInterest = &v
	}
	return p, nil
}

// accountTerms are a promotion account's terms from its details. ok is false
// when the details lack the payment or end date.
func accountTerms(a dueAccount, det *Details) (promoTerms, bool) {
	if a.kind != KindPromotion || det == nil || det.PromoEndOn == nil || det.PaymentCents == nil {
		return promoTerms{}, false
	}
	t := promoTerms{accountID: a.id, name: a.name, purchaseOn: det.PurchaseOn, endOn: *det.PromoEndOn,
		purchaseCents: det.PurchaseCents, payoffDays: det.PayoffDays, lender: det.LenderBackInterestCents,
		payment: *det.PaymentCents, dueDay: det.DueDay}
	if det.PostPromoRateBP != nil {
		t.rate = *det.PostPromoRateBP
	}
	return t, true
}

// terms are a promotion's terms inside a card due on dueDay.
func (p promoInfo) terms(dueDay int) promoTerms {
	id, purchaseOn := p.id, p.purchase
	t := promoTerms{accountID: p.accountID, promotionID: &id, name: p.name, purchaseOn: &purchaseOn, endOn: p.end,
		payoffDays: p.payoffDays, lender: p.lender, rate: p.rate, payment: p.payment, dueDay: dueDay}
	if p.purchaseCents > 0 {
		c := p.purchaseCents
		t.purchaseCents = &c
	}
	return t
}

// owedFrom returns what a promotion inside a card owes on day, as
// remainingOn gives it. Without a confirmed balance it starts from the
// purchase amount less the payment at each due date after the purchase, and
// is predicted.
func (p promoInfo) owedFrom(dueDay int, day, today time.Time) (money.Cents, bool) {
	if left, predicted, ok := p.remainingOn(dueDay, day, today); ok {
		return left, predicted
	}
	if p.purchaseCents <= 0 {
		return 0, false
	}
	owed := p.purchaseCents
	for range dueDatesIn(dueDay, p.purchase, earlier(day, today)) {
		owed = max(0, owed-p.payment)
	}
	return owed, true
}

// promoAccountOwed returns what a promotion account owes on day, as owedOn
// gives it. Without a balance it is the purchase amount less the payments
// linked on or after the purchase date, up to day, and is predicted.
func promoAccountOwed(ctx context.Context, q querier, a dueAccount, det *Details, day, today time.Time) (money.Cents, bool, error) {
	owed, known, predicted, err := owedOn(ctx, q, a, det, nil, day, today)
	if err != nil || known || det.PurchaseCents == nil {
		return owed, predicted, err
	}
	from := time.Time{}
	if det.PurchaseOn != nil {
		from = *det.PurchaseOn
	}
	var paid int64
	if err := q.QueryRow(ctx, `select coalesce(sum(abs(l.snap_amount_cents)), 0) from payment_links l
		left join transactions t on t.id = l.transaction_id
		where l.target_account_id = $1 and (t.id is null or t.source <> 'expected')
		  and l.snap_posted_on >= $2 and l.snap_posted_on <= $3`, a.id, from, day).Scan(&paid); err != nil {
		return 0, false, fmt.Errorf("read payments of account %d: %w", a.id, err)
	}
	return max(0, *det.PurchaseCents-money.Cents(paid)), true, nil
}

// plansOf returns the payoff plans of an account: one for a promotion
// account, one per promotion inside a card, none for other accounts or one
// without details.
func plansOf(ctx context.Context, q querier, a dueAccount, det *Details, promos []promoInfo, today time.Time) ([]PromoPlan, error) {
	out := []PromoPlan{}
	if det == nil {
		return out, nil
	}
	if t, ok := accountTerms(a, det); ok {
		owed, predicted, err := promoAccountOwed(ctx, q, a, det, today, today)
		if err != nil {
			return nil, err
		}
		p, err := t.plan(owed, predicted, today)
		if err != nil {
			return nil, err
		}
		return append(out, p), nil
	}
	if a.kind != KindCard {
		return out, nil
	}
	for _, pi := range promos {
		owed, predicted := pi.owedFrom(det.DueDay, today, today)
		p, err := pi.terms(det.DueDay).plan(owed, predicted, today)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// readPlans reads an account's details and promotions and returns its plans.
func readPlans(ctx context.Context, q querier, a dueAccount, today time.Time) ([]PromoPlan, error) {
	det, err := readDetails(ctx, q, a.id)
	if err != nil {
		return nil, err
	}
	var promos []promoInfo
	if a.kind == KindCard {
		if promos, err = readPromoInfos(ctx, q, a.id); err != nil {
			return nil, err
		}
	}
	return plansOf(ctx, q, a, det, promos, today)
}

// PromotionPlans lists the payoff plans of an account: one for a promotion
// account, one per promotion inside a card by purchase date, none for other
// accounts or one without details. Anyone who can see the account can read
// them.
func (s *Service) PromotionPlans(ctx context.Context, actor money.PersonID, accountID int64) ([]PromoPlan, error) {
	var out []PromoPlan
	err := s.readAccount(ctx, actor, accountID, RightsView, func(tx pgx.Tx, _ Rights) error {
		a, err := s.readDueAccount(ctx, tx, accountID)
		if err != nil {
			return err
		}
		out, err = readPlans(ctx, tx, a, s.today())
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// payoffDue is a payoff that dueItems lists as an amount due: of a promotion
// account when promo is nil, else of the promotion inside a card.
type payoffDue struct {
	on    time.Time
	terms promoTerms
	promo *promoInfo
}

// payoffsOf lists the payoffs of an account with payoff days set.
func payoffsOf(a dueAccount, det *Details, promos []promoInfo) []payoffDue {
	var out []payoffDue
	if t, ok := accountTerms(a, det); ok {
		if on := t.payoffOn(); on != nil {
			out = append(out, payoffDue{on: *on, terms: t})
		}
	}
	for i := range promos {
		t := promos[i].terms(det.DueDay)
		if on := t.payoffOn(); on != nil {
			out = append(out, payoffDue{on: *on, terms: t, promo: &promos[i]})
		}
	}
	return out
}

// amount is the payoff's amount due: what the promotion owes on the item's
// balance day less the payment at each due date after it (or after today,
// when that is earlier) and before the payoff date.
func (p payoffDue) amount(ctx context.Context, q querier, a dueAccount, det *Details, balanceDay, today time.Time) (money.Cents, bool, error) {
	var owed money.Cents
	var predicted bool
	if p.promo != nil {
		owed, predicted = p.promo.owedFrom(det.DueDay, balanceDay, today)
	} else {
		var err error
		if owed, predicted, err = promoAccountOwed(ctx, q, a, det, balanceDay, today); err != nil {
			return 0, false, err
		}
	}
	left, taken := p.terms.leftBefore(owed, earlier(balanceDay, today), p.on)
	return left, predicted || taken, nil
}
