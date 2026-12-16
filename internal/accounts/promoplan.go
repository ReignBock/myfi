package accounts

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/financeday"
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
// without one), never below 0; for a promotion account, payments already
// linked toward the first of those due dates leave only the rest of it; Predicted is true when any payment was taken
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
// and before until, never below 0. paidAhead is what linked payments already
// in owed have paid toward the first of those due dates: only the rest of
// its payment comes off. taken is true when a payment came off.
func (t promoTerms) leftBefore(owed money.Cents, after, until time.Time, paidAhead money.Cents) (left money.Cents, taken bool) {
	for i := range dueDatesIn(t.dueDay, after, until.AddDate(0, 0, -1)) {
		if owed == 0 {
			break
		}
		pay := t.payment
		if i == 0 {
			pay = max(0, pay-paidAhead)
		}
		if pay > 0 {
			owed = max(0, owed-pay)
			taken = true
		}
	}
	return owed, taken
}

// until is the payoff date, or the end date without one.
func (t promoTerms) until() time.Time {
	if p := t.payoffOn(); p != nil {
		return *p
	}
	return t.endOn
}

// plan works out the plan from what the promotion owes today and what
// linked payments already in it have paid toward the next due date.
func (t promoTerms) plan(remaining money.Cents, predicted bool, paidAhead money.Cents, today time.Time) (PromoPlan, error) {
	p := PromoPlan{AccountID: t.accountID, PromotionID: t.promotionID, Name: t.name, EndOn: t.endOn,
		PayoffOn: t.payoffOn(), PayoffDays: t.payoffDays, Remaining: remaining, Ended: t.endOn.Before(today)}
	if t.purchaseOn != nil {
		p.PurchaseOn = *t.purchaseOn
	}
	until := t.until()
	var taken bool
	p.PayoffAmount, taken = t.leftBefore(remaining, today, until, paidAhead)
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

// linkedIn sums the payments linked to an account from one day through
// another, as positive cents. Links from expected transactions count for
// nothing.
func linkedIn(ctx context.Context, q querier, accountID int64, from, through time.Time) (money.Cents, error) {
	var paid int64
	if err := q.QueryRow(ctx, `select coalesce(sum(abs(l.snap_amount_cents)), 0) from payment_links l
		left join transactions t on t.id = l.transaction_id
		where l.target_account_id = $1 and (t.id is null or t.source <> 'expected')
		  and l.snap_posted_on >= $2 and l.snap_posted_on <= $3`, accountID, from, through).Scan(&paid); err != nil {
		return 0, fmt.Errorf("read payments of account %d: %w", accountID, err)
	}
	return money.Cents(paid), nil
}

// promoAccountOwed returns what a promotion account owes on day, as owedOn
// gives it. Without a balance it is the purchase amount less the payments
// linked on or after the purchase date, up to day, and is predicted. asOf is
// the last day whose linked payments the amount includes: day, or a synced
// account's balance day.
func promoAccountOwed(ctx context.Context, q querier, a dueAccount, det *Details, day, today time.Time) (owed money.Cents, predicted bool, asOf time.Time, err error) {
	owed, known, predicted, err := owedOn(ctx, q, a, det, nil, day, today)
	if err != nil {
		return 0, false, time.Time{}, err
	}
	if known && !a.manual {
		if err := q.QueryRow(ctx, `select max(day) from account_balances where account_id = $1 and day <= $2`, a.id, day).Scan(&asOf); err != nil {
			return 0, false, time.Time{}, fmt.Errorf("read balance day of account %d: %w", a.id, err)
		}
		return owed, predicted, asOf, nil
	}
	if known || det.PurchaseCents == nil {
		return owed, predicted, day, nil
	}
	from := time.Time{}
	if det.PurchaseOn != nil {
		from = *det.PurchaseOn
	}
	paid, err := linkedIn(ctx, q, a.id, from, day)
	if err != nil {
		return 0, false, time.Time{}, err
	}
	return max(0, *det.PurchaseCents-paid), true, day, nil
}

// promoAccountAhead returns what a promotion account owes on day, as
// promoAccountOwed gives it, and paidAhead: the payments linked toward the
// first due date after day (or after today, when that is earlier) and before
// until, from its item's day as dueItems counts them through asOf. Those are
// already in what is owed, so only the rest of that payment is still to come.
func promoAccountAhead(ctx context.Context, q querier, a dueAccount, det *Details, t promoTerms, days financeday.Days, day, today, until time.Time) (owed money.Cents, predicted bool, paidAhead money.Cents, err error) {
	owed, predicted, asOf, err := promoAccountOwed(ctx, q, a, det, day, today)
	if err != nil {
		return 0, false, 0, err
	}
	next := dueDatesIn(t.dueDay, earlier(day, today), until.AddDate(0, 0, -1))
	if len(next) == 0 {
		return owed, predicted, 0, nil
	}
	start, ok := financeday.For(next[0], days)
	if !ok {
		start = dueDateBefore(t.dueDay, next[0])
	}
	if !asOf.Before(start) {
		if paidAhead, err = linkedIn(ctx, q, a.id, start, asOf); err != nil {
			return 0, false, 0, err
		}
	}
	return owed, predicted, paidAhead, nil
}

// plansOf returns the payoff plans of an account for a viewer with finance
// days days: one for a promotion account, one per promotion inside a card,
// none for other accounts or one without details. A promotion inside a card
// cannot tell which card payments were its own, so its plan takes off every
// payment after today.
func plansOf(ctx context.Context, q querier, a dueAccount, det *Details, promos []promoInfo, days financeday.Days, today time.Time) ([]PromoPlan, error) {
	out := []PromoPlan{}
	if det == nil {
		return out, nil
	}
	if t, ok := accountTerms(a, det); ok {
		owed, predicted, paidAhead, err := promoAccountAhead(ctx, q, a, det, t, days, today, today, t.until())
		if err != nil {
			return nil, err
		}
		p, err := t.plan(owed, predicted, paidAhead, today)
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
		p, err := pi.terms(det.DueDay).plan(owed, predicted, 0, today)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// readPlans reads an account's details and promotions and returns its plans.
func readPlans(ctx context.Context, q querier, a dueAccount, days financeday.Days, today time.Time) ([]PromoPlan, error) {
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
	return plansOf(ctx, q, a, det, promos, days, today)
}

// PromotionPlans lists the payoff plans of an account: one for a promotion
// account, one per promotion inside a card by purchase date, none for other
// accounts or one without details. Anyone who can see the account can read
// them. The actor's finance days decide which linked payments count
// toward the next due date, as in DueFor.
func (s *Service) PromotionPlans(ctx context.Context, actor money.PersonID, accountID int64) ([]PromoPlan, error) {
	var out []PromoPlan
	err := s.readAccount(ctx, actor, accountID, RightsView, func(tx pgx.Tx, _ Rights) error {
		a, err := s.readDueAccount(ctx, tx, accountID)
		if err != nil {
			return err
		}
		days, err := financeDaysOf(ctx, tx, actor)
		if err != nil {
			return err
		}
		out, err = readPlans(ctx, tx, a, days, s.today())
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
// when that is earlier) and before the payoff date. For a promotion account
// the first of those loses only what is still unpaid (promoAccountAhead).
func (p payoffDue) amount(ctx context.Context, q querier, a dueAccount, det *Details, days financeday.Days, balanceDay, today time.Time) (money.Cents, bool, error) {
	var owed, paidAhead money.Cents
	var predicted bool
	if p.promo != nil {
		owed, predicted = p.promo.owedFrom(det.DueDay, balanceDay, today)
	} else {
		var err error
		if owed, predicted, paidAhead, err = promoAccountAhead(ctx, q, a, det, p.terms, days, balanceDay, today, p.on); err != nil {
			return 0, false, err
		}
	}
	left, taken := p.terms.leftBefore(owed, earlier(balanceDay, today), p.on, paidAhead)
	return left, predicted || taken, nil
}
