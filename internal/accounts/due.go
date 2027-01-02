package accounts

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/financeday"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
)

// Due is one amount due on a card, loan or promotion account, as one person
// sees it.
//
// DueOn is the real due date. FinanceDay is the viewer's last finance day
// strictly before it; HasFinanceDay is false, and FinanceDay zero, when the
// viewer has set no finance days. Amount and Paid are positive cents.
//
// Amount: a card's planned payment, else its owed balance on the finance day,
// or its set amount when that is less (CardPaymentAmount)
// (without finance days, on the previous due date); a card with no balance
// on that day has no amount due, promotions or not. A loan or promotion
// account's payment, never more than its owed balance on that day when one is
// known. Paid: linked payments on or after that day, given to the oldest item
// first, each cent once; a handled item takes none. Covered means Paid is
// at least Amount. A payment that pays a due date a group shares counts for that
// one alone, and every other payment for the due dates nobody shares
// (countPayments). Handled means someone marked a past due date handled.
// Overdue means the due date has passed, not covered and not handled.
// Predicted is true when a predicted balance set the amount: a manual card's
// balance or a promotion's inside a card, or a manual loan or promotion
// account's balance when it is less than the payment. A planned payment
// never is.
//
// SinceOn is where the item's transactions start on the account screen:
// the newest linked payment dated on or before DueOn, else the due date
// before it. Planned is a card's planned payment for DueOn, nil when none.
//
// Payoff marks a promotion's payoff: it is dated the payoff date, and its
// Amount is what the promotion owes on the item's balance day less the payment
// at each due date before the payoff date that the balance does not have yet.
// PromotionID and PromotionName name the promotion inside a card; they are nil
// and empty for a promotion account, which has no payment due on or after its
// payoff date. A payoff has its own handled mark, apart from a regular due date
// on the same day.
//
// OnFinanceDay marks the extra payment of a card paid in full every finance
// day (CardPaymentFinanceDay), on a finance day none of its due dates belong
// to. DueOn is then that finance day. Amount is what the card owes that day
// outside its promotions. It is never overdue, planned or handled, and what
// is unpaid of it is left out of the card's later amounts due.
//
// A card's balance has what its earlier amounts due left unpaid, so a later one leaves that
// out, and a planned payment is at most the rest. What is left of the past ones is never more
// than the card owed on the current finance day. The unpaid past ones of a card paid in full
// are one item, the newest: its Amount and Paid have them all, and OverdueSince is the
// oldest one's due date, nil when it stands for itself alone. Its handled mark closes them
// all. See due_card.go.
//
// A change of the details leaves the past ones as they were: see terms.go.
type Due struct {
	AccountID     int64
	AccountName   string
	Kind          string
	DueOn         time.Time
	FinanceDay    time.Time
	HasFinanceDay bool
	Amount        money.Cents
	Paid          money.Cents
	Covered       bool
	Overdue       bool
	OverdueSince  *time.Time
	Handled       bool
	Predicted     bool
	SinceOn       time.Time
	Planned       *money.Cents
	PromotionID   *int64
	PromotionName string
	Payoff        bool
	OnFinanceDay  bool
	Settled       bool // the month of its split entry is settled, so its mark stays
	Movable       bool // past and paid, and a mark takes its payment off it: see markMovable
	Moved         bool // a bill that moved to this account has the month of Handled, so its mark stays

	// shared marks a due date the running split of the payment covers, or one
	// whose entry a split that ended has kept. The split bill stands for it on the
	// finance day and in the alerts. dueID is its stored due date, 0 for none.
	// share is the amount the group shares, nil when the account's balance does not
	// set it.
	shared bool
	dueID  int64
	share  *shareAmount
	// counted are the parts of payments that Paid is made of. For a due date that a
	// group shares it has only those on their way.
	counted []countedPayment
	// inFull says that it is a card's whole balance, not a set amount.
	inFull bool
	// promoEnd is the end of the promotion inside a card that a payoff is for.
	promoEnd time.Time
	// closedBy is the later due date whose handled mark closes this one of a card, zero for none.
	closedBy time.Time
	// older is one from before dueFloor: it takes its payments, and is not listed. See window.
	// order is the day that says which payments it takes: see payoffDue.
	older bool
	order time.Time
	// owedOn is the day of the balance that is the Amount of a promotion account's payoff,
	// until leavePayoffs takes the payments before it off. paidBy is the last day whose
	// payments that balance has. late are those from before the days of its window that the
	// balance does not have for certain: they pay the payoff too.
	owedOn, paidBy time.Time
	late           []paymentLink
}

// countedPayment is the part of a payment that counts toward one amount due.
type countedPayment struct {
	paymentLink
	amount money.Cents
}

// same reports whether the two are one payment.
func (l paymentLink) same(other paymentLink) bool { return l.id == other.id && l.onWay == other.onWay }

// paidAfter lists the parts of d that payments dated after a day pay.
func (d Due) paidAfter(day time.Time) []countedPayment {
	var out []countedPayment
	for _, c := range d.counted {
		if c.on.After(day) {
			out = append(out, c)
		}
	}
	return out
}

// typedAhead returns what the payments links dated after today pay of d. Those of a shared
// one name it.
func (d Due) typedAhead(links []paymentLink, today time.Time) money.Cents {
	n := total(d.paidAfter(today))
	for _, l := range links {
		if d.dueID != 0 && l.dueID == d.dueID && l.on.After(today) {
			n += l.amount
		}
	}
	return min(n, d.Paid)
}

// count counts amount of the payment l toward d.
func (d *Due) count(l paymentLink, amount money.Cents) {
	d.Paid += amount
	if i := slices.IndexFunc(d.counted, func(c countedPayment) bool { return c.same(l) }); i >= 0 {
		d.counted[i].amount += amount
		return
	}
	d.counted = append(d.counted, countedPayment{l, amount})
}

// DueItem names one amount due on a day: the regular payment when Payoff is
// false, else a payoff. PromotionID names the promotion inside a card whose
// payoff it is; it is nil for a promotion account's payoff and for a
// regular payment.
type DueItem struct {
	Payoff      bool
	PromotionID *int64
}

// handledKey is a handled mark's key: the day and the item.
type handledKey struct {
	on        time.Time
	payoff    bool
	promotion int64
}

func keyOf(on time.Time, item DueItem) handledKey {
	k := handledKey{on: on, payoff: item.Payoff}
	if item.PromotionID != nil {
		k.promotion = *item.PromotionID
	}
	return k
}

// readHandled returns the handled marks of an account, each with whether it came with a
// bill that moved there: see keptMonth.
func readHandled(ctx context.Context, q querier, accountID int64) (map[handledKey]bool, error) {
	out := map[handledKey]bool{}
	if err := collect(ctx, q, `select due_on, payoff, coalesce(promotion_id, 0), `+keptMonth+` from due_handled h where account_id = $1`, accountID, func(r pgx.Rows) error {
		var k handledKey
		var moved bool
		err := r.Scan(&k.on, &k.payoff, &k.promotion, &moved)
		out[k] = moved
		return err
	}); err != nil {
		return nil, fmt.Errorf("read handled dues: %w", err)
	}
	return out, nil
}

// dueAccount is what the amount due rules read about an account.
type dueAccount struct {
	id        int64
	name      string
	kind      string
	manual    bool
	createdAt time.Time
}

// dueFloor is the first day whose due dates of cards, loans and promotions are listed.
func dueFloor(today time.Time) time.Time { return today.AddDate(0, -12, 0) }

// dueDates returns the account's due dates the rules look at, oldest first.
// They start at the day the account was created. They run through the first due
// date on or after today, and on through every later one that belongs to a
// finance day on or before through, so that finance day's items are all there.
// Without finance days a due date counts as its own. A zero through adds none. extra are more dates, such
// as payoff dates, in any order. Each is listed once when it is on or after
// that start and before today, on or before the first due date on or after
// today, or in a finance day on or before through. Extra dates never change
// which due dates are listed.
func dueDates(dates schedule, created, today, through time.Time, days financeday.Days, extra []time.Time) []time.Time {
	added := months.DateOf(created)
	listed := func(d time.Time) bool {
		fd, ok := financeday.For(d, days)
		if !ok {
			fd = d
		}
		return !through.IsZero() && !fd.After(through)
	}
	var out []time.Time
	var firstFuture time.Time
	for m := months.Of(added); ; m = m.Next() {
		d, ok := dates.on(m)
		if !ok || d.Before(added) {
			continue
		}
		if !d.Before(today) {
			if !firstFuture.IsZero() && !listed(d) {
				break
			}
			if firstFuture.IsZero() {
				firstFuture = d
			}
		}
		out = append(out, d)
	}
	for _, e := range extra {
		if e.Before(added) || slices.ContainsFunc(out, e.Equal) {
			continue
		}
		if e.Before(today) || !e.After(firstFuture) || listed(e) {
			out = append(out, e)
		}
	}
	slices.SortFunc(out, time.Time.Compare)
	return out
}

// paymentLink is a payment linked to an account: its date and its amount,
// positive. dueID is the due date a group shares that it pays, 0 for none. onWay
// says that the bank has yet to report its other side: id is then that of the
// transaction on the account, else that of the link. typed is the transaction that a
// person or a bank added for it, 0 when its account was removed, and from the account
// that the money leaves, 0 when nobody knows.
type paymentLink struct {
	id          int64
	credited    time.Time // the day a balance has it from, and whether that is unsure: see creditLinks, creditPromotion
	unsure      bool
	on          time.Time
	amount      money.Cents
	dueID       int64
	onWay       bool
	typed, from int64
}

// promotionBalance is one confirmed balance of a promotion inside a card.
type promotionBalance struct {
	on      time.Time
	balance money.Cents
}

// owedOf returns what is owed from a balance with the bank's sign.
func owedOf(balance money.Cents) money.Cents { return max(0, -balance) }

// owedOn returns what is owed on the account on day. A synced account reads
// its latest synced balance on or before day. A manual account reads its
// balance on day as manualBalanceOn gives it; predicted is true when that
// uses a prediction. known is false when there is no such balance; owed is
// then 0.
func owedOn(ctx context.Context, q querier, a dueAccount, det *Details, promos []promoInfo, day, today time.Time) (owed money.Cents, known, predicted bool, err error) {
	if a.manual {
		mb, err := manualBalanceOn(ctx, q, a.id, a.kind, det, promos, day, today)
		return owedOf(mb.balance), mb.known, mb.predicted, err
	}
	b, known, err := syncedBalanceOn(ctx, q, a.id, day)
	return owedOf(b), known, false, err
}

// syncedBalanceOn returns a synced account's latest balance on or before day, with
// the bank's sign. known is false when there is none.
func syncedBalanceOn(ctx context.Context, q querier, accountID int64, day time.Time) (balance money.Cents, known bool, err error) {
	sql := `select balance_cents from account_balances where account_id = $1 and day <= $2
		order by day desc limit 1`
	var b int64
	err = q.QueryRow(ctx, sql, accountID, day).Scan(&b)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("read balance of account %d: %w", accountID, err)
	}
	return money.Cents(b), true, nil
}

// dueItems returns the account's amounts due for a viewer with finance days
// days, oldest first. Amounts of 0 are left out. A checking or savings account,
// or one without details, has none. A promotion with payoff days has a payoff
// item on its payoff date. A loan's amount is its payment, never more than it
// owes plus escrow.
func dueItems(ctx context.Context, q querier, a dueAccount, days financeday.Days, today time.Time) ([]Due, error) {
	current, _ := financeday.Current(today, days)
	return dueItemsThrough(ctx, q, a, days, today, current)
}

// dueItemsThrough is dueItems with every item that belongs to a finance day
// on or before through, which may come after today.
func dueItemsThrough(ctx context.Context, q querier, a dueAccount, days financeday.Days, today, through time.Time) ([]Due, error) {
	items, err := allDueItemsThrough(ctx, q, a, days, today, through)
	return listedDues(items), err
}

// listedDues returns the amounts due without those from before dueFloor.
func listedDues(items []Due) []Due {
	return slices.DeleteFunc(items, func(d Due) bool { return d.older })
}

// allDueItems is dueItems with those from before dueFloor. Their payments count for no
// other one.
func allDueItems(ctx context.Context, q querier, a dueAccount, days financeday.Days, today time.Time) ([]Due, error) {
	current, _ := financeday.Current(today, days)
	return allDueItemsThrough(ctx, q, a, days, today, current)
}

func allDueItemsThrough(ctx context.Context, q querier, a dueAccount, days financeday.Days, today, through time.Time) ([]Due, error) {
	det, err := readDetails(ctx, q, a.id)
	if err != nil {
		return nil, err
	}
	items, _, _, err := countedDues(ctx, q, a, det, days, today, through)
	return items, err
}

// countedDues returns what allDueItemsThrough does for an account with the details det,
// the account's payments, and the due dates of a loan or promotion that a group shares.
func countedDues(ctx context.Context, q querier, a dueAccount, det *Details, days financeday.Days, today, through time.Time) (items []Due, links []paymentLink, shared sharedDues, err error) {
	if a.kind == KindLoan || a.kind == KindPromotion {
		if shared, err = readShared(ctx, q, a.id); err != nil {
			return nil, nil, shared, err
		}
	}
	items, links, err = amountsDue(ctx, q, a, det, days, today, through, shared)
	if err != nil || len(items) == 0 || a.kind == KindCard {
		return items, links, shared, err
	}
	if err := countShared(ctx, q, a, det, items, links, shared, days, today); err != nil {
		return nil, nil, shared, err
	}
	return slices.DeleteFunc(items, func(d Due) bool {
		// A past one that a split covers is stored, unless its payer's finance days leave it at 0.
		return d.Amount == 0 || d.shared && d.dueID == 0 && d.DueOn.Before(today)
	}), links, shared, nil
}

// amountsDue is dueItemsThrough before the payments of a loan or promotion
// account are counted, with its payments, oldest first. Those of a card are
// counted: what is paid of one amount due sets the next. One of 0 is listed when
// the running split covers it: countShared works out its amount.
func amountsDue(ctx context.Context, q querier, a dueAccount, det *Details, days financeday.Days, today, through time.Time, shared sharedDues) ([]Due, []paymentLink, error) {
	if det == nil || a.kind != KindCard && a.kind != KindLoan && a.kind != KindPromotion {
		return nil, nil, nil
	}

	planned := map[time.Time]money.Cents{}
	if err := collect(ctx, q, `select due_on, amount_cents from planned_payments where account_id = $1`, a.id, func(r pgx.Rows) error {
		var on time.Time
		var amount int64
		err := r.Scan(&on, &amount)
		planned[on] = money.Cents(amount)
		return err
	}); err != nil {
		return nil, nil, fmt.Errorf("read planned payments: %w", err)
	}
	handled, err := readHandled(ctx, q, a.id)
	if err != nil {
		return nil, nil, err
	}
	links, err := countingPayments(ctx, q, a.id)
	if err != nil {
		return nil, nil, err
	}
	var promos []promoInfo
	if a.kind == KindPromotion {
		if err := creditPromotion(ctx, q, a, links, today); err != nil {
			return nil, nil, err
		}
	}
	if a.kind == KindCard {
		if promos, err = readPromoInfos(ctx, q, a.id); err != nil {
			return nil, nil, err
		}
		if err := creditPayments(ctx, q, a, links, today); err != nil {
			return nil, nil, err
		}
	}
	var escrow []Escrow
	if a.kind == KindLoan {
		if escrow, err = readEscrow(ctx, q, a.id); err != nil {
			return nil, nil, err
		}
	}
	dates := det.dates()
	payoffs := payoffsOf(a, det, promos)
	var extra []time.Time
	for _, p := range payoffs {
		extra = append(extra, p.on)
	}
	listed := dueDates(dates, a.createdAt, today, through, days, extra)

	out := []Due{}
	// newItem starts an item due on due and returns it with its window. Its
	// balance is read on the first day of that: its finance day, or without
	// finance days the due date before it.
	newItem := func(due time.Time) (Due, payWindow) {
		d := Due{AccountID: a.id, AccountName: a.name, Kind: a.kind, DueOn: due}
		d.FinanceDay, d.HasFinanceDay = financeday.For(due, days)
		d.SinceOn, d.older, d.order = dates.before(due), due.Before(dueFloor(today)), due
		for _, l := range links {
			if l.on.After(due) {
				break
			}
			d.SinceOn = l.on
		}
		return d, d.window(days, det)
	}
	// take gives d the payments it still needs. They go to the oldest item they fit, each cent
	// once. A handled item takes none.
	take := func(d *Due, window payWindow) {
		for i := range links {
			if a.kind != KindCard || d.Handled || d.Paid >= d.Amount { // others: countPayments
				return
			}
			if links[i].amount > 0 && window.has(links[i]) {
				amount := min(links[i].amount, d.Amount-d.Paid)
				d.count(links[i], amount)
				links[i].amount -= amount
			}
		}
	}
	// add applies the payments to d and lists it, unless its amount is 0 and no
	// group shares it. A past one of a card's whole balance can take earlier ones (rollCard).
	add := func(d Due, window payWindow) {
		rolls := d.inFull && !d.OnFinanceDay && d.DueOn.Before(today)
		if d.Amount <= 0 && !rolls && (a.kind == KindCard || !shared.covers(d.DueOn)) {
			return
		}
		if !d.OnFinanceDay {
			d.Moved, d.Handled = handled[keyOf(d.DueOn, DueItem{Payoff: d.Payoff, PromotionID: d.PromotionID})]
		}
		take(&d, window)
		d.setAmount(d.Amount, today)
		if rolls && d.Handled {
			out = rollInto(&d, out, today)
		}
		out = append(out, d)
	}
	// addExtra lists the extra payments of a card paid every finance day, on
	// the finance days before before.
	extras := extraPaymentDays(a.kind, det, days, listed, today, through)
	addExtra := func(before time.Time) error {
		for len(extras) > 0 && extras[0].Before(before) {
			on := extras[0]
			extras = extras[1:]
			owed, known, predicted, err := owedOn(ctx, q, a, det, promos, on, today)
			if err != nil {
				return err
			}
			if !known {
				continue
			}
			d, _ := newItem(on)
			d.FinanceDay, d.OnFinanceDay = on, true
			next := dates.next(on.AddDate(0, 0, -1))
			outside, _, inPromos := cardAmount(owed, promosAt(promos, next), dates, on, next, today)
			d.Amount, d.Predicted, d.inFull = outside-inBalance(out, outside, true, on, next), predicted || inPromos, true
			add(d, d.window(days, det))
		}
		return nil
	}

	// closedBy returns the first later due date of a card's whole balance that is marked handled.
	closedBy := func(due time.Time) (first time.Time) {
		for k := range handled {
			if a.kind == KindCard && !k.payoff && k.on.After(due) && k.on.Before(today) && (first.IsZero() || k.on.Before(first)) &&
				dates.is(k.on) && det.at(k.on).CardPayment != CardPaymentAmount {
				first = k.on
			}
		}
		return first
	}
	// capPast caps the past amounts due listed so far by what the card owed on day.
	capPast := func(day time.Time) error {
		if a.kind != KindCard || len(out) == 0 {
			return nil
		}
		due := out[len(out)-1].DueOn // its terms: a change since leaves the past as it was
		held := promosAt(promos, due)
		owed, known, _, err := owedOn(ctx, q, a, det.at(due), held, day, today)
		if err != nil || !known {
			return err
		}
		outside, payments, _ := cardAmount(owed, held, dates, day, due, today)
		capCard(out, outside+payments, day, due, today, func(l paymentLink, amount money.Cents) {
			for i := range links {
				if links[i].id == l.id && links[i].onWay == l.onWay {
					links[i].amount += amount
				}
			}
			for i := range out {
				if d := &out[i]; d.left() > 0 {
					take(d, d.window(days, det))
					d.setAmount(d.Amount, today)
				}
			}
		})
		return nil
	}

	regular := func(due time.Time) error {
		d, _ := newItem(due)
		d.closedBy = closedBy(due)
		window := d.window(days, det)
		start := window.from
		if due.Before(today) {
			if err := capPast(start); err != nil {
				return err
			}
		}
		if err := addExtra(start); err != nil {
			return err
		}
		under, held := det.at(due), promosAt(promos, due) // what it is due under
		d.inFull = a.kind == KindCard && under.CardPayment != CardPaymentAmount
		owed, known, predicted, err := owedOn(ctx, q, a, under, held, start, today)
		if err != nil {
			return err
		}
		for _, k := range det.kept { // the balance of that day still has what this payoff is for
			if k.promotion == 0 && !k.on.Before(start) && k.on.Before(due) && !due.Before(k.kept) {
				owed = max(0, owed-k.amount)
			}
		}
		plan, hasPlan := planned[due]
		switch {
		case a.kind == KindCard && hasPlan:
			d.Planned, d.Amount = &plan, plan
			if known {
				outside, payments, _ := cardAmount(owed, held, dates, start, due, today)
				if before := inBalance(out, outside, d.inFull, start, due); before > 0 {
					d.Amount = min(plan, outside-before+payments)
				}
			}
		case a.kind == KindCard && known:
			outside, payments, inPromos := cardAmount(owed, held, dates, start, due, today)
			d.Amount = outside - inBalance(out, outside, d.inFull, start, due) + payments
			d.Predicted = predicted || inPromos
			// Predicted only when the prediction set the amount.
			if under.CardPayment == CardPaymentAmount && under.PaymentCents != nil && *under.PaymentCents < d.Amount {
				d.Amount, d.Predicted = *under.PaymentCents, false
			}
		case a.kind == KindCard:
			// A card's amount comes from its balance only.
		case under.PaymentCents != nil && known:
			// A loan's payment also pays its escrow, so the cap is what
			// it owes plus escrow. Nothing is due once it owes nothing.
			limit := owed
			if owed > 0 {
				limit += escrowOn(escrow, due)
			}
			d.Amount = min(*under.PaymentCents, limit)
			// Predicted only when the prediction set the amount.
			d.Predicted = predicted && limit < *under.PaymentCents
		case under.PaymentCents != nil:
			d.Amount = *under.PaymentCents
		}
		add(d, window)
		return nil
	}
	payoff := func(p payoffDue) error {
		d, window := newItem(p.on)
		start := window.from
		d.PromotionID, d.Payoff, d.order = p.terms.promotionID, true, p.order
		if p.promo != nil {
			d.PromotionName, d.promoEnd = p.promo.name, p.promo.end
		}
		switch {
		case p.kept > 0:
			d.Amount = p.kept
		case p.promo != nil:
			d.Amount, d.Predicted = p.amount(det.dates(), start, today)
		default:
			owed, err := promoAccountOwed(ctx, q, a, det, start, today)
			if err != nil {
				return err
			}
			d.Amount, d.Predicted, d.paidBy, d.owedOn = owed.amount, owed.predicted, owed.asOf, earlier(start, today)
			for _, l := range links {
				if !owed.fromPayments && l.on.Before(start) && !l.unsure && l.credited.After(start) {
					d.late = append(d.late, l)
				}
			}
			window = d.window(days, det)
		}
		add(d, window)
		return nil
	}
	type item struct {
		order time.Time
		add   func() error
	}
	var items []item
	for _, due := range listed {
		// A promotion account pays nothing on or after its payoff date but the payoff.
		if t, _ := dates.at(months.Of(due)); dates.is(due) && (t.payoffOn == nil || due.Before(*t.payoffOn)) {
			items = append(items, item{due, func() error { return regular(due) }})
		}
		for _, p := range payoffs {
			if p.on.Equal(due) {
				items = append(items, item{p.order, func() error { return payoff(p) }})
			}
		}
	}
	slices.SortStableFunc(items, func(a, b item) int { return a.order.Compare(b.order) })
	// The newest balance that the past ones are capped by is that of the current finance day,
	// or without finance days of the newest past due date, however the card is paid now.
	latest, capped := financeday.Current(today, days)
	for _, it := range items {
		if it.order.Before(today) {
			if len(days) == 0 {
				latest, capped = it.order, true
			}
		} else if capped {
			if err := capPast(latest); err != nil {
				return nil, nil, err
			}
			capped = false
		}
		if err := it.add(); err != nil {
			return nil, nil, err
		}
	}
	if capped {
		if err := capPast(latest); err != nil {
			return nil, nil, err
		}
	}
	if err := addExtra(through.AddDate(0, 0, 1)); err != nil {
		return nil, nil, err
	}
	slices.SortStableFunc(out, func(a, b Due) int { return a.DueOn.Compare(b.DueOn) })
	if a.kind == KindCard {
		out = rollCard(out, today)
	}
	return slices.DeleteFunc(out, func(d Due) bool { return d.older && shared.has(d.DueOn) }), links, nil
}

// byOrder returns the indexes of the amounts due in the order in which they take payments.
func byOrder(items []Due) []int {
	out := make([]int, len(items))
	for i := range out {
		out[i] = i
	}
	slices.SortStableFunc(out, func(a, b int) int { return items[a].order.Compare(items[b].order) })
	return out
}

// payOldest gives payments to the amounts due items, each cent once: the first in byOrder
// takes the payments of its days windows first, in the order of pays, up to its room. take
// gets each part: the index of the amount due, that of the payment, and how much. room and
// pays stay as they are.
func payOldest(items []Due, windows []payWindow, room []money.Cents, pays []paymentLink, take func(item, pay int, part money.Cents)) {
	left := make([]money.Cents, len(pays))
	for k, payment := range pays {
		left[k] = payment.amount
	}
	for _, i := range byOrder(items) {
		need := room[i]
		for k := range pays {
			if need <= 0 {
				break
			}
			if left[k] > 0 && windows[i].has(pays[k]) {
				part := min(left[k], need)
				left[k] -= part
				need -= part
				take(i, k, part)
			}
		}
	}
}

// payWindow are the days whose payments count toward an amount due: from from on, and
// through until when that is set. also are payments of other days that count too.
type payWindow struct {
	from, until time.Time
	also        []paymentLink
}

func (w payWindow) has(l paymentLink) bool {
	return !l.on.Before(w.from) && (w.until.IsZero() || !l.on.After(w.until)) || slices.ContainsFunc(w.also, l.same)
}

// window returns the days whose payments count toward d, for a viewer with the finance days
// days. Nobody sees an older one, so it takes no payment that can be for the next due date:
// it takes those before that one's finance day, or without finance days those through its
// own date.
// One that the mark of a later due date closes takes none for the due date after that either.
func (d Due) window(days financeday.Days, det *Details) payWindow {
	if d.OnFinanceDay {
		return payWindow{from: d.DueOn}
	}
	w := payWindow{from: startOf(d.DueOn, days, det), also: d.late}
	if d.OverdueSince != nil {
		w.from = startOf(*d.OverdueSince, days, det)
	}
	last := d.closedBy // what is paid after the marked months is not for them
	if d.older {
		last = d.DueOn
	}
	if !last.IsZero() {
		w.until = last
		if next, ok := financeday.For(det.dates().next(last), days); ok {
			w.until = next.AddDate(0, 0, -1)
		}
	}
	return w
}

// windows returns the window of each of an account's amounts due.
func windows(items []Due, days financeday.Days, det *Details) []payWindow {
	out := make([]payWindow, len(items))
	for i, d := range items {
		out[i] = d.window(days, det)
	}
	return out
}

// paymentCounts is the SQL test that a payment link counts for its account. t is its
// transaction, left joined: a link whose account was removed has none and still counts. An
// expected transaction has not happened.
const paymentCounts = `(t.id is null or t.source <> 'expected')`

// countingPayments returns the payments linked to an account, oldest first. Those of one day
// are in the order of accountPayments, whenever each was linked. Each link counts once, for
// what arrived. One from an expected transaction counts for nothing. A manually added payment
// whose other side the bank has yet to report counts as linked (otherside.go): that side is
// already among the expected transactions.
func countingPayments(ctx context.Context, q querier, accountID int64) ([]paymentLink, error) {
	var out []paymentLink
	if err := collect(ctx, q, `select l.snap_posted_on, l.counted_cents, l.id, coalesce(l.bill_due_id, 0), false, l.transaction_id, t.account_id
		from payment_links l
		left join transactions t on t.id = l.transaction_id
		where l.target_account_id = $1 and `+paymentCounts+`
		union all
		select h.posted_on, h.amount_cents, h.id, 0, true, h.id, e.account_id from transactions h join transactions e on e.other_side_id = h.id
		where h.account_id = $1 and h.amount_cents > 0 and not exists (select 1 from transfer_pairs p where p.in_transaction_id = h.id)
		order by 1, 6, 3`, accountID, func(r pgx.Rows) error {
		var l paymentLink
		var amount int64
		var typed, from *int64
		err := r.Scan(&l.on, &amount, &l.id, &l.dueID, &l.onWay, &typed, &from)
		l.typed, l.from = idOf(typed), idOf(from)
		l.amount = money.Cents(amount)
		out = append(out, l)
		return err
	}); err != nil {
		return nil, fmt.Errorf("read payment links: %w", err)
	}
	return out, nil
}

// extraPaymentDays returns the finance days from the current one through
// through on which a card paid in full every finance day has no due date of
// its own, oldest first. dates are the due dates listed. Any other account,
// or a viewer without finance days, has none.
func extraPaymentDays(kind string, det *Details, days financeday.Days, dates []time.Time, today, through time.Time) []time.Time {
	d, ok := financeday.Current(today, days)
	if !ok || kind != KindCard {
		return nil
	}
	var out []time.Time
	for ; !d.After(through); d = financeday.Next(d, days) {
		next := det.dates().next(d.AddDate(0, 0, -1))
		if det.at(next).CardPayment == CardPaymentFinanceDay && !slices.ContainsFunc(dates, func(due time.Time) bool {
			fd, _ := financeday.For(due, days)
			return det.dates().is(due) && fd.Equal(d)
		}) {
			out = append(out, d)
		}
	}
	return out
}

// cardAmount splits the amount due on a card with promotions inside it: what
// is owed outside the promotions, and the sum of each promotion's payment. A promotion
// counts when it was bought on or before the balance day (the item's finance
// day, or its previous due date without finance days), ends on or after the
// due date, and has no payoff date on or before the balance day. Its
// remaining balance on the balance day is as remainingOn gives it, so it may
// be predicted; predicted is then true. Its payment is never more than its
// remaining balance, and is left out on and after its payoff date: the
// payoff is its own item then.
func cardAmount(owed money.Cents, promos []promoInfo, dates schedule, balanceDay, due, today time.Time) (outside, payments money.Cents, predicted bool) {
	outside = owed
	for _, p := range promos {
		payoff := p.payoffOn()
		if p.purchase.After(balanceDay) || p.end.Before(due) || (payoff != nil && !balanceDay.Before(*payoff)) {
			continue
		}
		left, guess, ok := p.remainingOn(dates, balanceDay, today)
		if !ok {
			continue
		}
		predicted = predicted || guess
		outside -= left
		if payoff == nil || due.Before(*payoff) {
			payments += min(p.payment, left)
		}
	}
	return max(0, outside), payments, predicted
}

// collect runs a one-argument query and calls fn for each row.
func collect(ctx context.Context, q querier, sql string, arg any, fn func(pgx.Rows) error) error {
	rows, err := q.Query(ctx, sql, arg)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// readDueAccount reads what the amount due rules need about an account.
func (s *Service) readDueAccount(ctx context.Context, q querier, id int64) (dueAccount, error) {
	a := dueAccount{id: id}
	if err := q.QueryRow(ctx, `select coalesce(display_name, name), kind, manual, created_at from accounts where id = $1`, id).
		Scan(&a.name, &a.kind, &a.manual, &a.createdAt); err != nil {
		return dueAccount{}, fmt.Errorf("read account %d: %w", id, err)
	}
	a.createdAt = a.createdAt.In(s.loc)
	return a, nil
}

// DueFor lists an account's amounts due as the actor sees them, oldest
// first: each due date from the day the account was created, at most 12
// months back, through the next one on or after today and any later one that
// belongs to the current finance day. A handled item stays in this list.
// The actor's own finance days apply, even on someone else's account.
func (s *Service) DueFor(ctx context.Context, actor money.PersonID, accountID int64) ([]Due, error) {
	var out []Due
	err := s.readAccount(ctx, actor, accountID, RightsView, func(tx pgx.Tx, _ Rights) error {
		a, err := s.readDueAccount(ctx, tx, accountID)
		if err != nil {
			return err
		}
		days, err := financeDaysOf(ctx, tx, actor)
		if err != nil {
			return err
		}
		if out, err = allDueItems(ctx, tx, a, days, s.today()); err != nil {
			return err
		}
		if err := s.markMovable(ctx, tx, a, out, days); err != nil {
			return err
		}
		out = listedDues(out)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []Due{}
	}
	return out, nil
}

// isDueDate reports whether on is one of the account's due dates.
func isDueDate(ctx context.Context, tx pgx.Tx, accountID int64, on time.Time) (bool, error) {
	det, err := readDetails(ctx, tx, accountID)
	if err != nil || det == nil {
		return false, err
	}
	return det.dates().is(on), nil
}

type plannedRecord struct {
	DueOn  string       `json:"dueOn"`
	Amount *money.Cents `json:"amountCents"`
}

// SetPlannedPayment sets the amount the person plans to pay on a card for one
// due date, or removes it when amount is nil. It needs edit rights. dueOn
// must be one of the card's due dates. One that has passed keeps its amount: a ConflictError.
func (s *Service) SetPlannedPayment(ctx context.Context, actor money.PersonID, accountID int64, dueOn time.Time, amount *money.Cents) error {
	return s.writeAccount(ctx, actor, accountID, RightsEdit, func(tx pgx.Tx, _ Rights) error {
		var kind string
		if err := tx.QueryRow(ctx, `select kind from accounts where id = $1`, accountID).Scan(&kind); err != nil {
			return fmt.Errorf("read account %d: %w", accountID, err)
		}
		if kind != KindCard {
			return &ConflictError{Reason: "Planned payments are for cards."}
		}
		on := months.DateOf(dueOn)
		ok, err := isDueDate(ctx, tx, accountID, on)
		if err != nil {
			return err
		}
		if !ok {
			return &ValidationError{Field: "dueOn", Message: "Choose one of the card's due dates."}
		}
		if on.Before(s.today()) {
			return &ConflictError{Reason: "This due date has passed, so a planned payment cannot change its amount."}
		}
		if amount != nil && (*amount < 1 || *amount > money.MaxBillCents) {
			return &ValidationError{Field: "amountCents", Message: money.AmountRange}
		}
		var cur *int64
		err = tx.QueryRow(ctx, `select amount_cents from planned_payments where account_id = $1 and due_on = $2`, accountID, on).Scan(&cur)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read planned payment: %w", err)
		}
		before := toCents(cur)
		day := on.Format(time.DateOnly)
		if amount == nil {
			if before == nil {
				return nil
			}
			if _, err := tx.Exec(ctx, `delete from planned_payments where account_id = $1 and due_on = $2`, accountID, on); err != nil {
				return fmt.Errorf("remove planned payment: %w", err)
			}
			return record(ctx, tx, accountID, &actor, ActionPlannedRemoved, plannedRecord{day, before}, nil)
		}
		if before != nil && *before == *amount {
			return nil
		}
		if _, err := tx.Exec(ctx, `insert into planned_payments (account_id, due_on, amount_cents) values ($1, $2, $3)
			on conflict (account_id, due_on) do update set amount_cents = excluded.amount_cents`, accountID, on, int64(*amount)); err != nil {
			return fmt.Errorf("store planned payment: %w", err)
		}
		var b any
		if before != nil {
			b = plannedRecord{day, before}
		}
		return record(ctx, tx, accountID, &actor, ActionPlannedSet, b, plannedRecord{day, amount})
	})
}

// reasonMovedMonth refuses to take back the mark of a month that a moved bill has.
const reasonMovedMonth = "This month stays on the bill that moved to this account."

// keptMonth is the SQL test that the mark h of due_handled came with a bill that moved to
// the account, and that such a bill still has a due date in the month. Once none has, the
// month is owed nowhere until a person takes the mark back.
const keptMonth = `(h.moved and exists (select 1 from bill_dues d join bills b on b.id = d.bill_id
	where b.moved_to_account_id = h.account_id and d.deleted_at is null and date_trunc('month', d.scheduled_on) = date_trunc('month', h.due_on)))`

type handledRecord struct {
	DueOn       string `json:"dueOn"`
	Payoff      bool   `json:"payoff,omitempty"`
	PromotionID *int64 `json:"promotionId,omitempty"`
}

// MarkHandled marks one past item of a card, loan or promotion account as
// handled, so it is no longer overdue for anyone who sees the account: the
// regular payment due on dueOn, or the payoff item names. A payoff's mark is
// apart from the regular payment's on the same day. It needs edit rights.
// Marking it again changes nothing. The due date of a group that splits the
// payment is then Paid another way, and its payments count for the due dates that wait
// for them. A mark that would change nothing is a ConflictError: the due
// date is paid and its payments can count for no other one, or its month is settled.
// After UnmarkHandled the same mark brings back what each payment paid.
func (s *Service) MarkHandled(ctx context.Context, actor money.PersonID, accountID int64, dueOn time.Time, item DueItem) error {
	return s.writePaying(ctx, actor, accountID, RightsEdit, func(tx pgx.Tx, _ Rights) error {
		return s.mark(ctx, tx, actor, accountID, months.DateOf(dueOn), item)
	})
}

// mark is MarkHandled on a locked account.
func (s *Service) mark(ctx context.Context, tx pgx.Tx, actor money.PersonID, accountID int64, on time.Time, item DueItem) error {
	terms, err := s.readDueTerms(ctx, tx, accountID)
	if err != nil {
		return err
	}
	b, sp, ok, err := accountBill(ctx, tx, accountID)
	if err != nil {
		return err
	}
	var stored int64
	if ok {
		if on, stored, err = s.storedDate(ctx, tx, b, on, item); err != nil {
			return err
		}
	}
	if err := terms.checkHandled(on, s.today(), item); err != nil && (stored == 0 || !on.Before(s.today())) {
		return err
	}
	var marked bool
	if err := tx.QueryRow(ctx, `select exists (select 1 from due_handled where account_id = $1 and due_on = $2 and payoff = $3 and promotion_id is not distinct from $4)`,
		accountID, on, item.Payoff, item.PromotionID).Scan(&marked); err != nil {
		return fmt.Errorf("read a handled mark: %w", err)
	}
	if marked {
		return nil
	}
	if !item.Payoff && (sp == nil || stored == 0) { // markSplit checks one that the split shares
		if err := s.checkFrees(ctx, tx, terms.account, actor, on); err != nil {
			return err
		}
	}
	if !ok || terms.account.kind == KindCard {
		return handleDue(ctx, tx, actor, accountID, on, item)
	}
	return s.markSplit(ctx, tx, actor, b, sp, on, item)
}

// UnmarkHandled takes back MarkHandled: the item is due again. It needs edit rights.
// Taking back a mark that is not there changes nothing. The due date of a group that
// splits the payment is unpaid again, and takes the payments that passed it by. While
// its month is settled it is a splits.ConflictError. So is a mark that came with a bill
// that moved to the account, while such a bill has the month: it is owed once.
func (s *Service) UnmarkHandled(ctx context.Context, actor money.PersonID, accountID int64, dueOn time.Time, item DueItem) error {
	return s.writePaying(ctx, actor, accountID, RightsEdit, func(tx pgx.Tx, _ Rights) error {
		return s.unmark(ctx, tx, actor, accountID, months.DateOf(dueOn), item)
	})
}

// unmark is UnmarkHandled on a locked account.
func (s *Service) unmark(ctx context.Context, tx pgx.Tx, actor money.PersonID, accountID int64, on time.Time, item DueItem) error {
	b, sp, ok, err := accountBill(ctx, tx, accountID)
	if err != nil {
		return err
	}
	listed := on // with its mark there, or on the date of its stored due date
	var dueID int64
	if ok {
		if on, dueID, err = s.storedDate(ctx, tx, b, on, item); err != nil {
			return err
		}
	}
	note := ok && item.PromotionID == nil // a payoff inside a card can always be marked again
	var moved bool
	err = tx.QueryRow(ctx, `delete from due_handled h where account_id = $1 and due_on = any($2) and payoff = $3 and promotion_id is not distinct from $4 returning `+keptMonth,
		accountID, []time.Time{listed, on}, item.Payoff, item.PromotionID).Scan(&moved)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("take back a handled mark: %w", err)
	}
	if moved {
		return &ConflictError{Reason: reasonMovedMonth}
	}
	var was *beforeMark
	if note {
		if was, err = takeRemembered(ctx, tx, b, on, item); err != nil {
			return err
		}
		if err := noteMark(ctx, tx, b, on, item); err != nil {
			return err
		}
	}
	if err := record(ctx, tx, accountID, &actor, ActionUnhandled, handledRecord{on.Format(time.DateOnly), item.Payoff, item.PromotionID}, nil); err != nil {
		return err
	}
	if !ok {
		return nil
	}
	if was != nil && sp != nil {
		if dueID != 0 {
			if err := splits.CheckOpen(ctx, tx, dueID); err != nil {
				return err
			}
		}
		err = s.bringMarkBack(ctx, tx, actor, b, sp, *was)
	} else {
		err = s.reopenDue(ctx, tx, actor, b, sp, on)
	}
	if err != nil || !note {
		return err
	}
	return noteAfter(ctx, tx, b, on, dueID, item)
}

// dueTerms are what says which due dates an account has.
type dueTerms struct {
	account dueAccount
	details *Details
	promos  []promoInfo
}

func (s *Service) readDueTerms(ctx context.Context, q querier, accountID int64) (dueTerms, error) {
	var t dueTerms
	var err error
	if t.account, err = s.readDueAccount(ctx, q, accountID); err != nil {
		return t, err
	}
	if t.details, err = readDetails(ctx, q, accountID); err != nil {
		return t, err
	}
	if t.account.kind == KindCard {
		t.promos, err = readPromoInfos(ctx, q, accountID)
	}
	return t, err
}

// checkHandled checks that the item due on on can be marked handled.
func (t dueTerms) checkHandled(on, today time.Time, item DueItem) error {
	ok := false
	switch {
	case item.Payoff:
		ok = t.details != nil && slices.ContainsFunc(payoffsOf(t.account, t.details, t.promos), func(p payoffDue) bool {
			return p.on.Equal(on) && money.Same(p.terms.promotionID, item.PromotionID)
		})
	case item.PromotionID != nil:
		return &ValidationError{Field: "promotionId", Message: "A promotion is named only for its payoff."}
	default:
		ok = t.details != nil && t.details.dates().is(on)
	}
	if !ok || !on.Before(today) {
		return &ValidationError{Field: "dueOn", Message: "Choose a due date of this account that has passed."}
	}
	return nil
}

// handleDue marks a due date of a locked account handled, once, with its history
// row.
func handleDue(ctx context.Context, tx pgx.Tx, actor money.PersonID, accountID int64, on time.Time, item DueItem) error {
	tag, err := tx.Exec(ctx, `insert into due_handled (account_id, due_on, by_person, payoff, promotion_id) values ($1, $2, $3, $4, $5)
		on conflict do nothing`, accountID, on, int64(actor), item.Payoff, item.PromotionID)
	if err != nil {
		return fmt.Errorf("mark handled: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	return record(ctx, tx, accountID, &actor, ActionHandled, nil, handledRecord{on.Format(time.DateOnly), item.Payoff, item.PromotionID})
}

// dueAccountOf takes what the amount due rules need from a loaded account.
func dueAccountOf(a Account, loc *time.Location) dueAccount {
	return dueAccount{id: a.ID, name: a.ShownName(), kind: a.Kind, manual: a.Manual, createdAt: a.CreatedAt.In(loc)}
}
