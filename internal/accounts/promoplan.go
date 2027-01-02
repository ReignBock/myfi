package accounts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/financeday"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// promoWarnDays is how many days before the payoff date, or the end date
// without one, a promotion's warning starts.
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
// PromotionID is nil, else a promotion inside a card.
//
// PayoffOn is the end date less PayoffDays, nil without them. Remaining is
// what it owes today, positive; with no balance known it is the purchase
// less the payments since. RemainingPredicted is true when Remaining comes
// from a predicted balance or from the purchase less the payments since.
// With neither a balance nor a
// purchase amount, AmountUnknown is true: Remaining and PayoffAmount are 0
// but not known, so NeedsPayoff is true whenever PayoffOn is set.
// PayoffAmount is Remaining less the payment on each due date after today
// and before PayoffOn (before EndOn without one), never below 0. On a
// promotion account it is less what is left to pay of every amount due before
// PayoffOn, overdue ones too, as in the amounts due (promoAccountPlan).
// Overdue is how much of Remaining is in overdue payments, 0 inside a card.
// PayoffPredicted is true when any payment was taken off or Remaining is
// predicted. Both are true when the amount is not known. NeedsPayoff is true when
// PayoffOn is set and PayoffAmount is above 0, also after PayoffOn. WarnFrom is
// promoWarnDays before PayoffOn, or before EndOn without one. BackInterest is
// the estimate on the purchase amount, nil without one. Ended means EndOn is
// before today. PayoffPaid is true when a card promotion's payoff item is
// marked handled (plansOf). PurchaseOn is zero when a promotion account has none.
// PayoffAccount and PickPayoffAccount are what the actor of PromotionPlans may know of the
// payoff account: an account that the actor does not see reads the same as none. No other
// read sets them.
type PromoPlan struct {
	AccountID          int64
	PromotionID        *int64
	Name               string
	PurchaseOn         time.Time
	EndOn              time.Time
	PayoffOn           *time.Time
	PayoffDays         *int
	Remaining          money.Cents
	PayoffAmount       money.Cents
	Overdue            money.Cents
	AmountUnknown      bool
	RemainingPredicted bool
	PayoffPredicted    bool
	NeedsPayoff        bool
	PayoffPaid         bool
	Ended              bool
	BackInterest       *money.Cents
	WarnFrom           time.Time
	PayoffAccount      *PayoffAccount
	PickPayoffAccount  bool

	leftPredicted bool
	// unsure are the recent payments that may pay a part of what is left: nothing says
	// whether it has them already. Those of a promotion inside a card may be for the card.
	unsure []paymentLink
}

// left is what is left to pay on a promotion: the payoff and the overdue payments. So only
// payments still to come can bring it to 0. predicted is true when it is an estimate.
func (p PromoPlan) left() (amount money.Cents, predicted bool) {
	return p.PayoffAmount + p.Overdue, p.leftPredicted
}

// until is the payoff date, or the end date without one.
func (p PromoPlan) until() time.Time {
	if p.PayoffOn != nil {
		return *p.PayoffOn
	}
	return p.EndOn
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
	rate          money.RateBP
	payment       money.Cents
	dates         schedule // the due dates of the account
}

func (t promoTerms) payoffOn() *time.Time { return payoffDate(t.endOn, t.payoffDays) }

// leftBefore takes the payment off owed at each due date after the day after
// and before until that is not among listed, never below 0. taken is true when a payment
// came off.
func (t promoTerms) leftBefore(owed money.Cents, after, until time.Time, listed []Due) (left money.Cents, taken bool) {
	for _, due := range t.dates.in(after, until.AddDate(0, 0, -1)) {
		if owed == 0 {
			break
		}
		if slices.ContainsFunc(listed, func(d Due) bool { return d.DueOn.Equal(due) }) {
			continue
		}
		pay := t.payment
		if at, _ := t.dates.at(months.Of(due)); t.promotionID == nil && at.payment != nil {
			pay = *at.payment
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

// owedToday is what a promotion owes today, what the payments before its payoff date leave of
// that, and how much of it is in overdue payments. Predicted says that a figure is an
// estimate. unknown means that nobody knows what it owes: all are then 0. clears says that a
// payment still to come takes a part of it.
type owedToday struct {
	all, atPayoff, overdue     money.Cents
	predicted, payoffPredicted bool
	unknown, clears            bool
	unsure                     []paymentLink // see PromoPlan
}

// plan works out the plan from what the promotion owes today.
func (t promoTerms) plan(owed owedToday, today time.Time) (PromoPlan, error) {
	p := PromoPlan{AccountID: t.accountID, PromotionID: t.promotionID, Name: t.name, EndOn: t.endOn,
		PayoffOn: t.payoffOn(), PayoffDays: t.payoffDays, Remaining: owed.all, AmountUnknown: owed.unknown,
		Ended: t.endOn.Before(today)}
	if t.purchaseOn != nil {
		p.PurchaseOn = *t.purchaseOn
	}
	p.PayoffAmount, p.RemainingPredicted = owed.atPayoff, owed.predicted || owed.unknown
	p.PayoffPredicted = p.RemainingPredicted || owed.payoffPredicted
	p.Overdue, p.leftPredicted = owed.overdue, p.RemainingPredicted || owed.clears
	p.unsure = owed.unsure
	p.NeedsPayoff = p.PayoffOn != nil && (p.PayoffAmount > 0 || owed.unknown)
	p.WarnFrom = t.until().AddDate(0, 0, -promoWarnDays)
	if t.purchaseCents != nil && t.purchaseOn != nil {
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
		purchaseCents: det.PurchaseCents, payoffDays: det.PayoffDays,
		payment: *det.PaymentCents, dates: det.dates()}
	if det.PostPromoRateBP != nil {
		t.rate = *det.PostPromoRateBP
	}
	return t, true
}

// plan are a promotion's terms inside a card with the due dates dates.
func (p promoInfo) plan(dates schedule) promoTerms {
	id, purchaseOn := p.id, p.purchase
	t := promoTerms{accountID: p.accountID, promotionID: &id, name: p.name, purchaseOn: &purchaseOn, endOn: p.end,
		payoffDays: p.payoffDays, rate: p.rate, payment: p.payment, dates: dates}
	if p.purchaseCents > 0 {
		c := p.purchaseCents
		t.purchaseCents = &c
	}
	return t
}

// owedFrom returns what a promotion inside a card owes on day, as
// remainingOn gives it. Without a confirmed balance it starts from the
// purchase amount less the payment at each due date after the purchase, and
// is predicted. Without a purchase amount either, unknown is true and owed
// is 0.
func (p promoInfo) owedFrom(dates schedule, day, today time.Time) (owed money.Cents, predicted, unknown bool) {
	if left, predicted, ok := p.remainingOn(dates, day, today); ok {
		return left, predicted, false
	}
	if p.purchaseCents <= 0 {
		return 0, true, true
	}
	owed = p.purchaseCents
	for range dates.in(p.purchase, earlier(day, today)) {
		owed = max(0, owed-p.payment)
	}
	return owed, true, false
}

// linkedIn sums the payments linked to an account from one day through
// another, as positive cents. Links from expected transactions count for
// nothing.
func linkedIn(ctx context.Context, q querier, accountID int64, from, through time.Time) (money.Cents, error) {
	var paid int64
	if err := q.QueryRow(ctx, `select coalesce(sum(l.counted_cents), 0) from payment_links l
		left join transactions t on t.id = l.transaction_id
		where l.target_account_id = $1 and `+paymentCounts+`
		  and l.snap_posted_on >= $2 and l.snap_posted_on <= $3`, accountID, from, through).Scan(&paid); err != nil {
		return 0, fmt.Errorf("read payments of account %d: %w", accountID, err)
	}
	return money.Cents(paid), nil
}

// promoAccountOwed returns what a promotion account owes on day, as owedOn
// gives it. Without a balance it is the purchase amount less the payments
// linked on or after the purchase date, up to day, and is predicted; without
// a purchase amount either, unknown is true and owed is 0. asOf is
// the last day whose linked payments the amount includes: day, or a synced
// account's balance day.
func promoAccountOwed(ctx context.Context, q querier, a dueAccount, det *Details, day, today time.Time) (owed money.Cents, predicted, unknown bool, asOf time.Time, err error) {
	owed, known, predicted, err := owedOn(ctx, q, a, det, nil, day, today)
	if err != nil {
		return 0, false, false, time.Time{}, err
	}
	if known && !a.manual {
		if err := q.QueryRow(ctx, `select max(day) from account_balances where account_id = $1 and day <= $2`, a.id, day).Scan(&asOf); err != nil {
			return 0, false, false, time.Time{}, fmt.Errorf("read balance day of account %d: %w", a.id, err)
		}
		return owed, predicted, false, asOf, nil
	}
	if known {
		return owed, predicted, false, day, nil
	}
	left, ok, err := purchaseLeft(ctx, q, a, det, day)
	return max(0, left), true, !ok, day, err
}

// purchaseLeft returns the purchase amount of a promotion account less the
// payments linked on or after the purchase date, up to day: negative when they are
// more. ok is false without a purchase amount.
func purchaseLeft(ctx context.Context, q querier, a dueAccount, det *Details, day time.Time) (left money.Cents, ok bool, err error) {
	if det.PurchaseCents == nil {
		return 0, false, nil
	}
	from := time.Time{}
	if det.PurchaseOn != nil {
		from = *det.PurchaseOn
	}
	paid, err := linkedIn(ctx, q, a.id, from, day)
	return *det.PurchaseCents - paid, true, err
}

// promoAccountPlan returns what a promotion account owes today, and what its payoff comes to:
// that less what is left to pay of each amount due before the payoff, overdue or to come. The
// payoff in the amounts due is worked out the same way: see leavePayoffs. Its balance is from
// its finance day, before the payments marked Paid another way since. Today's balance may not
// have those yet, so the plan takes them off down to the listed payoff. items and links are
// its amounts due through the current finance day and its payments (countedDues).
//
// A payment that the balance of today does not have yet (notInBalance) is paid all the same:
// it comes off what the amounts due before the payoff and then the payoff come to.
func promoAccountPlan(ctx context.Context, q querier, a dueAccount, det *Details, t promoTerms, items []Due, links []paymentLink, days financeday.Days, today time.Time) (owedToday, error) {
	owed, predicted, unknown, _, err := promoAccountOwed(ctx, q, a, det, today, today)
	if err != nil {
		return owedToday{}, err
	}
	missing, unsure, err := notInBalance(ctx, q, a, links, today)
	if err != nil {
		return owedToday{}, err
	}
	toPay := max(0, owed-missing)
	until := t.until()
	before := until
	for _, p := range payoffsOf(a, det, nil) {
		if p.on.Equal(until) {
			before = p.order
		}
	}
	payoffListed, listedLeft := false, money.Cents(0)
	if i := slices.IndexFunc(items, func(d Due) bool { return d.Payoff && d.DueOn.Equal(until) }); i >= 0 {
		payoffListed, listedLeft = true, max(0, items[i].Amount-items[i].Paid)
	}
	items = slices.DeleteFunc(slices.Clone(items), func(d Due) bool { return d.Payoff || !d.order.Before(before) })
	left := leftToPay(items, links, today, today)
	atPayoff, taken := t.leftBefore(max(0, toPay-left), today, until, items)
	marked := markedAfter(items, earlier(startOf(until, days, det), today), today)
	if lower := max(listedLeft, atPayoff-marked); payoffListed && lower < atPayoff {
		atPayoff, taken = lower, true
	}
	overdue := leftToPay(slices.DeleteFunc(items, func(d Due) bool { return !d.DueOn.Before(today) }), links, today, today)
	return owedToday{all: owed, atPayoff: atPayoff, overdue: min(overdue, toPay), predicted: predicted,
		payoffPredicted: left > 0 || taken, unknown: unknown, clears: left > overdue || taken, unsure: unsure}, nil
}

// unsureDays is how many days a payment stays unsure. After that the balance stands.
const unsureDays = 30

// notInBalance returns what the payments through today paid that the balance of a promotion
// account does not have yet, and the recent ones of which nothing says whether it does. Those
// are not in missing, so that what is left to pay is never too low. Without a balance, what
// the account owes is worked out from the payments, and nothing is missing.
func notInBalance(ctx context.Context, q querier, a dueAccount, links []paymentLink, today time.Time) (missing money.Cents, unsure []paymentLink, err error) {
	links = slices.DeleteFunc(slices.Clone(links), func(l paymentLink) bool { return l.on.After(today) })
	if a.manual {
		err = confirmPayments(ctx, q, a.id, links)
	} else {
		var known bool
		if _, known, err = syncedBalanceOn(ctx, q, a.id, today); err != nil || !known {
			return 0, nil, err
		}
		err = creditPayments(ctx, q, a, links, today)
	}
	if err != nil {
		return 0, nil, err
	}
	for _, l := range links {
		switch {
		case l.unsure && daysApart(today, l.on) <= unsureDays:
			unsure = append(unsure, l)
		case !l.unsure && l.credited.Equal(notYet):
			missing += l.amount
		}
	}
	return missing, unsure, nil
}

// confirmPayments sets the day from which the confirmed balances of a manual promotion
// account have each payment. A balance has the payments after the last one that a person
// confirmed (readMoves). One that did not come down by the payments before it does not have
// the newest of them yet. That is unsure for a payment more than creditedDays before it, and
// for one just before the first balance, which has no older one to compare with.
func confirmPayments(ctx context.Context, q querier, accountID int64, links []paymentLink) error {
	type confirmed struct {
		on   time.Time
		owed money.Cents
	}
	var balances []confirmed
	if err := collect(ctx, q, `select distinct on (on_day) on_day, balance_cents from confirmed_balances
		where account_id = $1 and promotion_id is null order by on_day, id desc`, accountID, func(r pgx.Rows) error {
		var c confirmed
		var balance money.Cents
		err := r.Scan(&c.on, &balance)
		c.owed = owedOf(balance)
		balances = append(balances, c)
		return err
	}); err != nil {
		return fmt.Errorf("read the confirmed balances of account %d: %w", accountID, err)
	}
	for i := range links {
		links[i].credited = links[i].on
	}
	next := 0      // the first payment after the balance
	var open []int // the payments that no balance has so far, oldest first
	for n, b := range balances {
		for ; next < len(links) && !links[next].on.After(b.on); next++ {
			open = append(open, next)
		}
		if n == 0 {
			for _, i := range open {
				links[i].unsure = daysApart(b.on, links[i].on) <= creditedDays
			}
			open = nil
			continue
		}
		left := min(0, b.owed-balances[n-1].owed) // what the payments did not lower
		for _, i := range open {
			left += links[i].amount
		}
		var still []int
		for _, i := range slices.Backward(open) {
			l := &links[i]
			l.credited, l.unsure = b.on, false
			if left <= 0 || left < l.amount/2 {
				continue
			}
			left -= l.amount
			if l.unsure = daysApart(b.on, l.on) > creditedDays; !l.unsure {
				l.credited = notYet
				still = append(still, i)
			}
		}
		slices.Reverse(still)
		open = still
	}
	return nil
}

// markedAfter sums the amounts due marked Paid another way whose date is after one day, through
// another. The balance of the first day cannot have them.
func markedAfter(items []Due, after, through time.Time) money.Cents {
	var marked money.Cents
	for _, d := range items {
		if d.Handled && d.DueOn.After(after) && !d.DueOn.After(through) {
			marked += d.Amount
		}
	}
	return marked
}

// plansOf returns the payoff plans of an account for a viewer with finance
// days days: one for a promotion account, one per promotion inside a card,
// none for other accounts or one without details. A promotion inside a card
// cannot tell which card payments were its own, so its plan takes off every
// payment after today. For the same reason a card promotion whose payoff item
// is marked handled is paid off (paidPayoffs): its payoff amount is 0,
// PayoffPaid is true, and from the payoff date it owes 0, predicted. A balance
// confirmed on or after the payoff date overrides that.
func plansOf(ctx context.Context, q querier, a dueAccount, det *Details, promos []promoInfo, items []Due, links []paymentLink, days financeday.Days, today time.Time) ([]PromoPlan, error) {
	out := []PromoPlan{}
	if det == nil {
		return out, nil
	}
	if t, ok := accountTerms(a, det); ok {
		owed, err := promoAccountPlan(ctx, q, a, det, t, items, links, days, today)
		if err != nil {
			return nil, err
		}
		p, err := t.plan(owed, today)
		if err != nil {
			return nil, err
		}
		return append(out, p), nil
	}
	if a.kind != KindCard {
		return out, nil
	}
	paid, err := paidPayoffs(ctx, q, a, det, promos)
	if err != nil {
		return nil, err
	}
	for _, pi := range promos {
		t := pi.plan(det.dates())
		payoff := t.payoffOn()
		isPaid := payoff != nil && paid[pi.id] && !pi.confirmedFrom(*payoff)
		var owed owedToday
		owed.all, owed.predicted, owed.unknown = pi.owedFrom(det.dates(), today, today)
		if isPaid && !today.Before(*payoff) {
			owed = owedToday{predicted: true}
		}
		owed.atPayoff, owed.clears = t.leftBefore(owed.all, today, t.until(), nil)
		owed.payoffPredicted = owed.clears
		owed.unsure = pi.maybePaidBy(items, links, today)
		p, err := t.plan(owed, today)
		if err != nil {
			return nil, err
		}
		if isPaid {
			p.PayoffAmount, p.PayoffPredicted, p.NeedsPayoff, p.PayoffPaid = 0, false, false, true
		}
		out = append(out, p)
	}
	return out, nil
}

// maybePaidBy returns the recent payments of the card, and those typed for a later day, that
// may be for the promotion and that its latest confirmed balance may not have: those dated
// from that balance on that pay its payoff item, or more than every amount due. items are the card's amounts due, and links its
// payments with what no amount due took (countedDues).
func (p promoInfo) maybePaidBy(items []Due, links []paymentLink, today time.Time) []paymentLink {
	from := today.AddDate(0, 0, -unsureDays)
	if n := len(p.balances); n > 0 && p.balances[n-1].on.After(from) {
		from = p.balances[n-1].on
	}
	var out []paymentLink
	for _, l := range links {
		if l.on.Before(from) {
			continue
		}
		if l.amount > 0 || slices.ContainsFunc(items, func(d Due) bool {
			return d.Payoff && idOf(d.PromotionID) == p.id &&
				slices.ContainsFunc(d.counted, func(c countedPayment) bool { return c.same(l) })
		}) {
			out = append(out, l)
		}
	}
	return out
}

// paidPayoffs returns the promotions inside a card whose payoff item, on its
// current payoff date or the kept one that stands for it, is marked handled.
// Coverage does not count: card payments go to the oldest item first, so a routine
// card payment can cover a payoff item while the promotion still owes it. paid is
// false for a promotion without payoff days.
func paidPayoffs(ctx context.Context, q querier, a dueAccount, det *Details, promos []promoInfo) (map[int64]bool, error) {
	paid := map[int64]bool{}
	payoffOn := map[int64][]time.Time{}
	for _, p := range promos {
		on := p.payoffOn()
		if on == nil {
			continue
		}
		payoffOn[p.id] = append(payoffOn[p.id], *on)
		if n := len(p.terms); n > 0 && p.terms[n-1].payoffOther {
			for _, k := range det.kept {
				if k.promotion == p.id {
					payoffOn[p.id] = append(payoffOn[p.id], k.on)
				}
			}
		}
	}
	if len(payoffOn) == 0 {
		return paid, nil
	}
	if err := collect(ctx, q, `select promotion_id, due_on from due_handled where account_id = $1 and payoff and promotion_id is not null`,
		a.id, func(r pgx.Rows) error {
			var id int64
			var on time.Time
			err := r.Scan(&id, &on)
			if slices.ContainsFunc(payoffOn[id], on.Equal) {
				paid[id] = true
			}
			return err
		}); err != nil {
		return nil, fmt.Errorf("read handled payoffs: %w", err)
	}
	return paid, nil
}

// readPlans reads an account's details and promotions and returns its plans.
func readPlans(ctx context.Context, q querier, a dueAccount, days financeday.Days, today time.Time) ([]PromoPlan, error) {
	r, err := readPlanned(ctx, q, a, days, today)
	return r.plans, err
}

// plannedAccount is an account with its plans, and what they were worked out from: the
// details, and its amounts due as dueItems lists them, with its payments as countedDues
// returns them. counted says that those were read: for a promotion account, and for a card
// with promotions.
type plannedAccount struct {
	account dueAccount
	details *Details
	dues    []Due
	links   []paymentLink
	counted bool
	plans   []PromoPlan
}

func readPlanned(ctx context.Context, q querier, a dueAccount, days financeday.Days, today time.Time) (plannedAccount, error) {
	out := plannedAccount{account: a}
	var err error
	if out.details, err = readDetails(ctx, q, a.id); err != nil {
		return out, err
	}
	var promos []promoInfo
	if a.kind == KindCard {
		if promos, err = readPromoInfos(ctx, q, a.id); err != nil {
			return out, err
		}
	}
	if out.counted = a.kind == KindPromotion || len(promos) > 0; out.counted {
		current, _ := financeday.Current(today, days)
		if out.dues, out.links, err = countedDues(ctx, q, a, out.details, days, today, current); err != nil {
			return out, err
		}
	}
	out.plans, err = plansOf(ctx, q, a, out.details, promos, out.dues, out.links, days, today)
	out.dues = listedDues(slices.Clone(out.dues))
	return out, err
}

// PromotionPlans lists the payoff plans of an account: one for a promotion
// account, one per promotion inside a card by purchase date, none for other
// accounts or one without details. Anyone who can see the account can read
// them. The actor's finance days decide which linked payments count
// toward the next due date, as in DueFor. Its payoff account is the one that the cover check
// counts it on, and it asks for a choice when that check does.
func (s *Service) PromotionPlans(ctx context.Context, actor money.PersonID, accountID int64) ([]PromoPlan, error) {
	var out []PromoPlan
	err := s.readAccount(ctx, actor, accountID, RightsView, func(tx pgx.Tx, _ Rights) error {
		reads := s.newPlanReads()
		days, err := reads.daysOf(ctx, tx, actor)
		if err != nil {
			return err
		}
		read := reads.of(ctx, tx, accountID, days)
		if read.err != nil {
			return read.err
		}
		out = slices.Clone(read.plans)
		promotions, err := readDollarPromotions(ctx, tx, actor, &accountID)
		if err != nil || len(promotions) == 0 {
			return err
		}
		payoffs, err := readAccountPayoffs(ctx, tx, actor, promotions[0], reads)
		if err != nil {
			return err
		}
		for i := range out {
			p := &out[i]
			key := payoffKey(accountID, p.PromotionID)
			if acct := payoffs.accountOf(key, p.until()); acct != nil && hasPayoffAccount(payoffs.actors, *acct) {
				p.PayoffAccount = acct
			}
			p.PickPayoffAccount = slices.ContainsFunc(payoffs.payoffs, func(c CoveragePayoff) bool { return c.Key == key && payoffs.waits(c) })
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// payoffDue is a payoff that dueItems lists as an amount due: of a promotion
// account when promo is nil, else of the promotion inside a card. kept is its amount when a
// change of the terms left it as it was, else 0. order is the day that says which payments it
// takes: its date, or the day of the change that gave it a date which had passed. So it takes
// nothing from a due date that was past before.
type payoffDue struct {
	on, order time.Time
	terms     promoTerms
	promo     *promoInfo
	kept      money.Cents
}

// payoffsOf lists the payoffs of an account: that of each promotion with payoff days, and
// those that keep their date.
func payoffsOf(a dueAccount, det *Details, promos []promoInfo) []payoffDue {
	var out []payoffDue
	list := func(t promoTerms, terms schedule, promo *promoInfo) {
		on, now := t.payoffOn(), term{}
		if n := len(terms); n > 0 {
			now = terms[n-1]
		}
		order := func(on time.Time, order *time.Time) time.Time {
			if order != nil && order.After(on) {
				return *order
			}
			return on
		}
		for _, k := range det.kept {
			if k.promotion != idOf(t.promotionID) {
				continue
			}
			out = append(out, payoffDue{on: k.on, order: order(k.on, k.order), terms: t, promo: promo, kept: k.amount})
			if on != nil && on.Equal(k.on) {
				on = nil
			}
		}
		if on != nil && !now.payoffOther {
			out = append(out, payoffDue{on: *on, order: order(*on, now.payoffOrder), terms: t, promo: promo})
		}
	}
	if t, ok := accountTerms(a, det); ok {
		list(t, det.terms, nil)
	}
	for i := range promos {
		list(promos[i].plan(det.dates()), promos[i].terms, &promos[i])
	}
	return out
}

// amount is the amount due of the payoff of a promotion inside a card with the due dates
// dates: what the promotion owes on the item's balance day less the payment at each due date
// after it (or after today, when that is earlier) and before the payoff date. An unknown
// balance gives 0, so dueItems lists no item; the warning and the plan still say a payoff is
// needed. leavePayoffs has the amount for a promotion account.
func (p payoffDue) amount(dates schedule, balanceDay, today time.Time) (money.Cents, bool) {
	owed, predicted, _ := p.promo.owedFrom(dates, balanceDay, today)
	left, taken := p.terms.leftBefore(owed, earlier(balanceDay, today), p.on, nil)
	return left, predicted || taken
}

// leavePayoffs takes off the payoff of a promotion account what its balance still has of the
// listed amounts due before it: what the payments in that balance left unpaid. One marked
// Paid another way and due by the day of the balance is in it. links are the payments of the
// account, which countPayments has counted.
func leavePayoffs(items []Due, links []paymentLink) {
	order := byOrder(items)
	for n, i := range order {
		p := &items[i]
		if p.owedOn.IsZero() {
			continue
		}
		before := make([]Due, n)
		for k, j := range order[:n] {
			before[k] = items[j]
		}
		if left := leftToPay(before, links, p.owedOn, p.paidBy); left > 0 {
			p.Amount, p.Predicted = max(0, p.Amount-left), true
		}
		p.owedOn = time.Time{}
	}
}

// leftToPay returns what the balance of the day owedOn, with the payments through paidBy in
// it, still has of the amounts due before a payoff.
func leftToPay(before []Due, links []paymentLink, owedOn, paidBy time.Time) money.Cents {
	var n money.Cents
	for _, d := range before {
		if d.Payoff || d.older || d.Handled && !d.DueOn.After(owedOn) {
			continue
		}
		left := d.Amount
		if !d.Handled {
			left -= d.paidThrough(paidBy, links)
		}
		n += max(0, left)
	}
	return n
}

// paidThrough returns what the payments through a day pay of the amount due. Those of a
// shared one name it.
func (d Due) paidThrough(day time.Time, links []paymentLink) money.Cents {
	var n money.Cents
	for _, c := range d.counted {
		if !c.on.After(day) {
			n += c.amount
		}
	}
	for _, l := range links {
		if d.dueID != 0 && l.dueID == d.dueID && !l.on.After(day) {
			n += l.amount
		}
	}
	return n
}

// endedOnlyMessage is the reason a promotion warning cannot be dismissed yet.
const endedOnlyMessage = "This warning stays until the promotion ends."

// warning returns the plan's warning under Needs attention, ok false when
// there is none today. It shows from WarnFrom while something is owed or the
// amount is not known. With payoff days Amount is what is left to pay, the
// payoff and the overdue payments: payments still to come that clear the
// promotion leave no warning, and missed ones keep it. Without them Amount is
// today's remaining balance, so predicted payments never hold the warning
// back. Predicted is the flag of the figure Amount shows.
func (p PromoPlan) warning(accountName string, today time.Time) (Attention, bool) {
	owed, predicted := p.Remaining, p.RemainingPredicted
	if p.PayoffOn != nil {
		owed, predicted = p.left()
	}
	if today.Before(p.WarnFrom) || (owed == 0 && !p.AmountUnknown) {
		return Attention{}, false
	}
	id := p.AccountID
	w := Attention{Kind: KindAttentionPromotion, AccountID: &id, AccountName: accountName, Message: p.Name,
		At: p.WarnFrom, PromotionID: p.PromotionID, Amount: owed, Overdue: p.Overdue, AmountUnknown: p.AmountUnknown, Predicted: predicted,
		PayoffOn: p.PayoffOn, BackInterest: p.BackInterest, Ended: p.Ended}
	end := p.EndOn
	w.EndOn = &end
	return w, true
}

// dismissKey names one promotion's dismissal: promotion is 0 for a promotion
// account.
type dismissKey struct{ account, promotion int64 }

// visiblePlan is one payoff plan the actor can see, with its account's
// shown name and currency. payoffHandled is true for a promotion account
// whose payoff item on PayoffOn is marked handled; a card promotion's
// handled payoff is PayoffPaid instead.
type visiblePlan struct {
	plan          PromoPlan
	accountName   string
	currency      string
	payoffHandled bool
}

// visiblePlans lists the plans of the 0% promotions on every account the
// actor can see, by the actor's finance days, in account ID order. The
// owner's own hidden accounts count too: a hidden account still has a
// cutoff. An account whose plans fail is left out: one account's failure must not hide
// every other plan.
func visiblePlans(ctx context.Context, tx pgx.Tx, actor money.PersonID, days financeday.Days, reads *planReads) ([]visiblePlan, error) {
	type promoAccount struct {
		id       int64
		currency string
	}
	var accts []promoAccount
	if err := collect(ctx, tx, `select a.id, a.currency from accounts a
		where a.kind in ('promotion', 'card') and `+seenAccount("$1")+`
		order by a.id`, int64(actor), func(r pgx.Rows) error {
		var pa promoAccount
		err := r.Scan(&pa.id, &pa.currency)
		accts = append(accts, pa)
		return err
	}); err != nil {
		return nil, fmt.Errorf("list promotion accounts: %w", err)
	}
	out := []visiblePlan{}
	for _, pa := range accts {
		read := reads.of(ctx, tx, pa.id, days)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if read.err == nil {
			out = append(out, read.visible(pa.currency)...)
		}
	}
	return out, nil
}

// visible returns the plans as visiblePlans lists them.
func (r planRead) visible(currency string) []visiblePlan {
	out := make([]visiblePlan, 0, len(r.plans))
	for _, p := range r.plans {
		out = append(out, visiblePlan{plan: p, accountName: r.account.name, currency: currency,
			payoffHandled: p.PromotionID == nil && p.PayoffOn != nil && r.handled[months.DateOf(*p.PayoffOn)]})
	}
	return out
}

// promotionWarningsOf turns the actor's visible plans into warnings, less
// those the actor dismissed. The soonest payoff date (else end date) comes
// first.
func promotionWarningsOf(ctx context.Context, tx pgx.Tx, actor money.PersonID, plans []visiblePlan, today time.Time) ([]Attention, error) {
	dismissed := map[dismissKey]bool{}
	if err := collect(ctx, tx, `select account_id, coalesce(promotion_id, 0) from promotion_dismissals where person_id = $1`,
		int64(actor), func(r pgx.Rows) error {
			var k dismissKey
			err := r.Scan(&k.account, &k.promotion)
			dismissed[k] = true
			return err
		}); err != nil {
		return nil, fmt.Errorf("read dismissed warnings: %w", err)
	}
	out := []Attention{}
	for _, vp := range plans {
		p := vp.plan
		k := dismissKey{account: p.AccountID}
		if p.PromotionID != nil {
			k.promotion = *p.PromotionID
		}
		if w, ok := p.warning(vp.accountName, today); ok && !dismissed[k] {
			w.Currency = vp.currency
			out = append(out, w)
		}
	}
	slices.SortStableFunc(out, func(x, y Attention) int { return warningDay(x).Compare(warningDay(y)) })
	return out, nil
}

// planReads reads the plans of accounts, each once for the same finance days, and the
// finance days of people and the accounts that can pay off their promotions, each once: the
// warnings and the cover check of one request need the same ones. It works in one
// transaction.
type planReads struct {
	s     *Service
	today time.Time
	read  map[string]planRead
	days  map[money.PersonID]financeday.Days
	from  map[money.PersonID][]PayoffAccount
}

// planRead is one account with its plans, and for a promotion account the dates of its
// payoff items marked handled. With err they could not be worked out.
type planRead struct {
	plannedAccount
	handled map[time.Time]bool
	err     error
}

func (s *Service) newPlanReads() *planReads {
	return &planReads{s: s, today: s.today(), read: map[string]planRead{}, days: map[money.PersonID]financeday.Days{},
		from: map[money.PersonID][]PayoffAccount{}}
}

// payoffAccountsOf reads the accounts that can pay off the promotions of a person.
func (r *planReads) payoffAccountsOf(ctx context.Context, q querier, person money.PersonID) ([]PayoffAccount, error) {
	if accts, ok := r.from[person]; ok {
		return accts, nil
	}
	accts, err := payoffAccounts(ctx, q, person)
	if err != nil {
		return nil, err
	}
	r.from[person] = accts
	return accts, nil
}

// daysOf reads the finance days of a person.
func (r *planReads) daysOf(ctx context.Context, q querier, person money.PersonID) (financeday.Days, error) {
	if days, ok := r.days[person]; ok {
		return days, nil
	}
	days, err := financeDaysOf(ctx, q, person)
	if err != nil {
		return nil, err
	}
	r.days[person] = days
	return days, nil
}

// of reads the plans of an account, and logs a failure.
func (r *planReads) of(ctx context.Context, tx pgx.Tx, id int64, days financeday.Days) planRead {
	key := fmt.Sprint(id, days)
	out, ok := r.read[key]
	if ok {
		return out
	}
	// A savepoint: a failure leaves the transaction usable for the next account.
	out.err = pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error {
		a, err := r.s.readDueAccount(ctx, sp, id)
		if err != nil {
			return err
		}
		if out.plannedAccount, err = readPlanned(ctx, sp, a, days, r.today); err != nil || a.kind != KindPromotion {
			return err
		}
		out.handled = map[time.Time]bool{}
		if err := collect(ctx, sp, `select due_on from due_handled where account_id = $1 and payoff and promotion_id is null`,
			id, func(rows pgx.Rows) error {
				var on time.Time
				err := rows.Scan(&on)
				out.handled[months.DateOf(on)] = true
				return err
			}); err != nil {
			return fmt.Errorf("read handled payoffs of account %d: %w", id, err)
		}
		return nil
	})
	if out.err != nil && ctx.Err() == nil {
		r.s.log.LogAttrs(ctx, slog.LevelError, "promotion plans of an account failed",
			slog.Int64("account_id", id), slog.Any("error", out.err))
	}
	r.read[key] = out
	return out
}

// warningDay is the day a warning sorts by: its payoff date, else its end
// date.
func warningDay(w Attention) time.Time {
	if w.PayoffOn != nil {
		return *w.PayoffOn
	}
	return *w.EndOn
}

// DismissPromotionWarning hides a promotion's warning from the actor only:
// the promotion account itself when promotionID is nil, else that promotion
// inside the account. View rights are enough. Before the promotion's end
// date has passed it is a ConflictError: a warning stays until then.
// Dismissing it again changes nothing.
func (s *Service) DismissPromotionWarning(ctx context.Context, actor money.PersonID, accountID int64, promotionID *int64) error {
	return s.writeAccount(ctx, actor, accountID, RightsView, func(tx pgx.Tx, _ Rights) error {
		var end time.Time
		var err error
		if promotionID == nil {
			err = tx.QueryRow(ctx, `select d.promo_end_on from account_details d join accounts a on a.id = d.account_id
				where d.account_id = $1 and a.kind = $2 and d.promo_end_on is not null`, accountID, KindPromotion).Scan(&end)
		} else {
			err = tx.QueryRow(ctx, `select end_on from promotions where id = $1 and account_id = $2`, *promotionID, accountID).Scan(&end)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read promotion end of account %d: %w", accountID, err)
		}
		if !end.Before(s.today()) {
			return &ConflictError{Reason: endedOnlyMessage}
		}
		if _, err := tx.Exec(ctx, `insert into promotion_dismissals (person_id, account_id, promotion_id) values ($1, $2, $3)
			on conflict do nothing`, int64(actor), accountID, promotionID); err != nil {
			return fmt.Errorf("dismiss promotion warning: %w", err)
		}
		return nil
	})
}
