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
// at each due date before the payoff date. PromotionID and PromotionName name
// the promotion inside a card; they are nil and empty for a promotion account,
// which has no payment due on or after its payoff date. A payoff has its own
// handled mark, apart from a regular due date on the same day.
//
// OnFinanceDay marks the extra payment of a card paid in full every finance
// day (CardPaymentFinanceDay), on a finance day none of its due dates belong
// to. DueOn is then that finance day. Amount is what the card owes that day
// outside its promotions. It is never overdue, planned or handled, and what
// is unpaid of it is left out of the card's later amounts due.
//
// One that was paid when the account's details changed keeps its Amount: see pastDue.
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
	kept    *pastDue // the details changed since: what it came to before
}

// countedPayment is the part of a payment that counts toward one amount due.
type countedPayment struct {
	paymentLink
	amount money.Cents
}

// count counts amount of the payment l toward d.
func (d *Due) count(l paymentLink, amount money.Cents) {
	d.Paid += amount
	if i := slices.IndexFunc(d.counted, func(c countedPayment) bool { return c.id == l.id && c.onWay == l.onWay }); i >= 0 {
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
// They start at the later of the day the account was created and 12 months
// before today. They run through the first due date on or after today, and on
// through every later one that belongs to a finance day on or before through,
// so that finance day's items are all there. Without finance days a due date
// counts as its own. A zero through adds none. extra are more dates, such
// as payoff dates, in any order. Each is listed once when it is on or after
// that start and before today, on or before the first due date on or after
// today, or in a finance day on or before through. Extra dates never change
// which due dates are listed. kept are the dates that are listed from before the
// account was created too: the details had them later then.
func dueDates(dueDay int, created, today, through time.Time, days financeday.Days, extra, kept []time.Time) []time.Time {
	floor, added := dueFloor(today), months.DateOf(created)
	early := func(d time.Time) bool {
		return d.Before(floor) || d.Before(added) && !slices.ContainsFunc(kept, d.Equal)
	}
	listed := func(d time.Time) bool {
		fd, ok := financeday.For(d, days)
		if !ok {
			fd = d
		}
		return !through.IsZero() && !fd.After(through)
	}
	year, month := floor.Year(), floor.Month()
	var out []time.Time
	var firstFuture time.Time
	for {
		d := financeday.OnDate(dueDay, year, month)
		year, month, _ = time.Date(year, month+1, 1, 0, 0, 0, 0, time.UTC).Date()
		if early(d) {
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
		if early(e) || slices.ContainsFunc(out, e.Equal) {
			continue
		}
		if e.Before(today) || !e.After(firstFuture) || listed(e) {
			out = append(out, e)
		}
	}
	slices.SortFunc(out, time.Time.Compare)
	return out
}

// previousDueDate returns the due date in the month before due's month.
func previousDueDate(dueDay int, due time.Time) time.Time {
	p := time.Date(due.Year(), due.Month()-1, 1, 0, 0, 0, 0, time.UTC)
	return financeday.OnDate(dueDay, p.Year(), p.Month())
}

// dueDateBefore returns the latest due date strictly before day.
func dueDateBefore(dueDay int, day time.Time) time.Time {
	if d := financeday.OnDate(dueDay, day.Year(), day.Month()); d.Before(day) {
		return d
	}
	return previousDueDate(dueDay, day)
}

// isRegularDueDate reports whether on is a due date of due day dueDay.
func isRegularDueDate(dueDay int, on time.Time) bool {
	return financeday.OnDate(dueDay, on.Year(), on.Month()).Equal(on)
}

// paymentLink is a payment linked to an account: its date and its amount,
// positive. dueID is the due date a group shares that it pays, 0 for none. onWay
// says that the bank has yet to report its other side: id is then that of the
// transaction on the account, else that of the link. tx is the transaction, 0 once
// its account is removed, and typed the one a person typed on the account for it.
type paymentLink struct {
	tx, typed int64
	id        int64
	on        time.Time
	amount    money.Cents
	dueID     int64
	onWay     bool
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
	var shared sharedDues
	var err error
	if a.kind == KindLoan || a.kind == KindPromotion {
		if shared, err = readShared(ctx, q, a.id); err != nil {
			return nil, err
		}
	}
	items, links, err := amountsDue(ctx, q, a, days, today, through, shared)
	if err != nil || len(items) == 0 || a.kind == KindCard {
		return items, err
	}
	if err := countShared(ctx, q, a, items, links, shared, days, today); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(items, func(d Due) bool {
		// A past one that a split covers is stored, unless its payer's finance days leave it at 0.
		return d.Amount == 0 || d.shared && d.dueID == 0 && d.DueOn.Before(today)
	}), nil
}

// amountsDue is dueItemsThrough before the payments of a loan or promotion
// account are counted, with its payments, oldest first. Those of a card are
// counted: what is paid of one amount due sets the next. One of 0 is listed when
// the running split covers it: countShared works out its amount.
func amountsDue(ctx context.Context, q querier, a dueAccount, days financeday.Days, today, through time.Time, shared sharedDues) ([]Due, []paymentLink, error) {
	if a.kind != KindCard && a.kind != KindLoan && a.kind != KindPromotion {
		return nil, nil, nil
	}
	det, err := readDetails(ctx, q, a.id)
	if err != nil || det == nil {
		return nil, nil, err
	}

	planned := map[time.Time]money.Cents{}
	handled := map[handledKey]bool{} // with keptMonth
	if err := collect(ctx, q, `select due_on, amount_cents from planned_payments where account_id = $1`, a.id, func(r pgx.Rows) error {
		var on time.Time
		var amount int64
		err := r.Scan(&on, &amount)
		planned[on] = money.Cents(amount)
		return err
	}); err != nil {
		return nil, nil, fmt.Errorf("read planned payments: %w", err)
	}
	if err := collect(ctx, q, `select due_on, payoff, coalesce(promotion_id, 0), `+keptMonth+` from due_handled h where account_id = $1`, a.id, func(r pgx.Rows) error {
		var k handledKey
		var moved bool
		err := r.Scan(&k.on, &k.payoff, &k.promotion, &moved)
		handled[k] = moved
		return err
	}); err != nil {
		return nil, nil, fmt.Errorf("read handled dues: %w", err)
	}
	links, err := countingPayments(ctx, q, a.id)
	if err != nil {
		return nil, nil, err
	}
	var promos []promoInfo
	if a.kind == KindCard {
		if promos, err = readPromoInfos(ctx, q, a.id); err != nil {
			return nil, nil, err
		}
	}
	var escrow []Escrow
	if a.kind == KindLoan {
		if escrow, err = readEscrow(ctx, q, a.id); err != nil {
			return nil, nil, err
		}
	}
	past, err := readPastDues(ctx, q, a.id, links, shared, handled)
	if err != nil {
		return nil, nil, err
	}
	payoffs := payoffsOf(a, det, promos)
	var extra, keptOn []time.Time
	stands := map[*pastDue]time.Time{} // the date that a kept one has now
	for i, p := range past {
		if !p.payoff && p.amount > 0 {
			stands[&past[i]] = months.DueDate(months.Of(p.on), det.DueDay)
		}
	}
	for _, p := range payoffs {
		extra = append(extra, p.on)
		if kept := keptPayoff(past, p.terms.promotionID, p.on, today); kept != nil {
			stands[kept] = p.on
		}
	}
	// The kept payoff of a promotion account that has no payoff now, or a later one.
	var old []*pastDue
	for i, p := range past {
		if _, ok := stands[&past[i]]; p.payoff && p.promotion == 0 && a.kind == KindPromotion && !ok {
			old, extra = append(old, &past[i]), append(extra, p.on)
			stands[&past[i]] = p.on
		}
	}
	// What one amount due of a card takes sets the next, so the kept ones take their own
	// payments before any other. Those of other accounts do so in countPayments.
	own := map[*pastDue][]countedPayment{}
	for i := range past {
		kept := &past[i]
		on, ok := stands[kept]
		if !ok {
			continue
		}
		keptOn = append(keptOn, on)
		if _, marked := handled[handledKey{on, kept.payoff, kept.promotion}]; a.kind == KindCard && !marked {
			d := Due{Amount: kept.amount, kept: kept}
			d.takeOwn(links)
			own[kept] = d.counted
		}
	}
	dates := dueDates(det.DueDay, a.createdAt, today, through, days, extra, keptOn)
	// A promotion account pays nothing on or after its payoff date but the
	// payoff.
	var lastPayment *time.Time
	if t, ok := accountTerms(a, det); ok {
		lastPayment = t.payoffOn()
	}

	out := []Due{}
	// newItem starts an item due on due and returns it with its day: its
	// finance day, or without finance days the due date before it. Its
	// balance is read on that day, and payments on or after it may count
	// toward it.
	newItem := func(due time.Time) (Due, time.Time) {
		d := Due{AccountID: a.id, AccountName: a.name, Kind: a.kind, DueOn: due}
		d.FinanceDay, d.HasFinanceDay = financeday.For(due, days)
		d.SinceOn = dueDateBefore(det.DueDay, due)
		for _, l := range links {
			if l.on.After(due) {
				break
			}
			d.SinceOn = l.on
		}
		return d, d.countsFrom(days, det)
	}
	// unpaid is what is left to pay of the extra payments listed so far.
	var unpaid money.Cents
	// add applies the payments to d and lists it, unless its amount is 0 and no
	// group shares it.
	add := func(d Due, start time.Time) {
		if d.Amount <= 0 && (a.kind == KindCard || !shared.covers(d.DueOn)) {
			return
		}
		if !d.OnFinanceDay {
			d.Moved, d.Handled = handled[keyOf(d.DueOn, DueItem{Payoff: d.Payoff, PromotionID: d.PromotionID})]
		}
		for _, c := range own[d.kept] {
			d.count(c.paymentLink, c.amount)
		}
		// Payments go to the oldest item they fit, each cent once. A handled
		// item takes none.
		for i := range links {
			if a.kind != KindCard || d.Handled || d.Paid == d.Amount { // others: countPayments
				break
			}
			if links[i].amount > 0 && !links[i].on.Before(start) {
				take := min(links[i].amount, d.Amount-d.Paid)
				d.count(links[i], take)
				links[i].amount -= take
			}
		}
		d.Covered = d.Paid >= d.Amount
		d.Overdue = d.DueOn.Before(today) && !d.Covered && !d.Handled && !d.OnFinanceDay
		if d.OnFinanceDay {
			unpaid += d.Amount - d.Paid
		}
		out = append(out, d)
	}
	// addExtra lists the extra payments of a card paid every finance day, on
	// the finance days before before.
	extras := extraPaymentDays(a.kind, det, days, dates, today, through)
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
			next := financeday.OnDate(det.DueDay, on.Year(), on.Month())
			if next.Before(on) {
				next = financeday.OnDate(det.DueDay, on.Year(), on.Month()+1)
			}
			outside, _, inPromos := cardAmount(owed, promos, det.DueDay, on, next, today)
			d.Amount, d.Predicted = outside-unpaid, predicted || inPromos
			add(d, on)
		}
		return nil
	}

	for _, due := range dates {
		kept := keptRegular(past, due)
		if kept != nil && kept.amount == 0 { // nobody owed it
			if kept = nil; planned[due] == 0 && !shared.covers(due) && isRegularDueDate(det.DueDay, due) && !slices.ContainsFunc(extra, due.Equal) {
				continue
			}
		}
		if isRegularDueDate(det.DueDay, due) && (lastPayment == nil || due.Before(*lastPayment) || kept != nil) {
			d, start := newItem(due)
			if err := addExtra(start); err != nil {
				return nil, nil, err
			}
			switch {
			case kept != nil:
				d.kept, d.Amount = kept, kept.amount
			case a.kind == KindCard && planned[due] > 0:
				plan := planned[due]
				d.Planned = &plan
				d.Amount = planned[due]
			default:
				owed, known, predicted, err := owedOn(ctx, q, a, det, promos, start, today)
				if err != nil {
					return nil, nil, err
				}
				for _, p := range old { // the balance of that day still has what it paid
					if !p.on.Before(start) && p.on.Before(due) {
						owed = max(0, owed-p.amount)
					}
				}
				switch {
				case a.kind == KindCard && known:
					outside, payments, inPromos := cardAmount(owed, promos, det.DueDay, start, due, today)
					d.Amount = max(0, outside-unpaid) + payments
					d.Predicted = predicted || inPromos
					// Predicted only when the prediction set the amount.
					if det.CardPayment == CardPaymentAmount && det.PaymentCents != nil && *det.PaymentCents < d.Amount {
						d.Amount, d.Predicted = *det.PaymentCents, false
					}
				case a.kind == KindCard:
					// A card's amount comes from its balance only.
				case det.PaymentCents != nil && known:
					// A loan's payment also pays its escrow, so the cap is what
					// it owes plus escrow. Nothing is due once it owes nothing.
					limit := owed
					if owed > 0 {
						limit += escrowOn(escrow, due)
					}
					d.Amount = min(*det.PaymentCents, limit)
					// Predicted only when the prediction set the amount.
					d.Predicted = predicted && limit < *det.PaymentCents
				case det.PaymentCents != nil:
					d.Amount = *det.PaymentCents
				}
			}
			add(d, start)
		}
		for _, p := range payoffs {
			if !p.on.Equal(due) {
				continue
			}
			d, start := newItem(due)
			d.PromotionID, d.Payoff = p.terms.promotionID, true
			if p.promo != nil {
				d.PromotionName = p.promo.name
			}
			if kept := keptPayoff(past, d.PromotionID, due, today); kept != nil {
				d.kept, d.Amount = kept, kept.amount
			} else if d.Amount, d.Predicted, err = p.amount(ctx, q, a, det, days, start, today); err != nil {
				return nil, nil, err
			}
			add(d, start)
		}
		for _, kept := range old {
			if kept.on.Equal(due) {
				d, start := newItem(due)
				d.Payoff, d.kept, d.Amount = true, kept, kept.amount
				add(d, start)
			}
		}
	}
	if err := addExtra(through.AddDate(0, 0, 1)); err != nil {
		return nil, nil, err
	}
	return out, links, nil
}

// countingPayments returns the payments linked to an account, oldest first. Those of one day
// are in the order of accountPayments, whenever each was linked. Each link counts once, for
// what arrived. One from an expected transaction counts for nothing. A manually added payment
// whose other side the bank has yet to report counts as linked (otherside.go): that side is
// already among the expected transactions.
func countingPayments(ctx context.Context, q querier, accountID int64) ([]paymentLink, error) {
	var out []paymentLink
	if err := collect(ctx, q, `select l.snap_posted_on, l.counted_cents, l.id, coalesce(l.bill_due_id, 0), false,
			l.transaction_id, coalesce((select p.in_transaction_id from transfer_pairs p where p.out_transaction_id = l.transaction_id), 0)
		from payment_links l
		left join transactions t on t.id = l.transaction_id
		where l.target_account_id = $1 and (t.id is null or t.source <> 'expected')
		union all
		select h.posted_on, h.amount_cents, h.id, 0, true, h.id, 0 from transactions h join transactions e on e.other_side_id = h.id
		where h.account_id = $1 and h.amount_cents > 0 and not exists (select 1 from transfer_pairs p where p.in_transaction_id = h.id)
		order by 1, 6, 3`, accountID, func(r pgx.Rows) error {
		var l paymentLink
		var amount int64
		var transaction *int64
		err := r.Scan(&l.on, &amount, &l.id, &l.dueID, &l.onWay, &transaction, &l.typed)
		l.amount = money.Cents(amount)
		if transaction != nil {
			l.tx = *transaction
		}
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
	if !ok || kind != KindCard || det.CardPayment != CardPaymentFinanceDay {
		return nil
	}
	var out []time.Time
	for ; !d.After(through); d = financeday.Next(d, days) {
		if !slices.ContainsFunc(dates, func(due time.Time) bool {
			fd, _ := financeday.For(due, days)
			return isRegularDueDate(det.DueDay, due) && fd.Equal(d)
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
func cardAmount(owed money.Cents, promos []promoInfo, dueDay int, balanceDay, due, today time.Time) (outside, payments money.Cents, predicted bool) {
	outside = owed
	for _, p := range promos {
		payoff := p.payoffOn()
		if p.purchase.After(balanceDay) || p.end.Before(due) || (payoff != nil && !balanceDay.Before(*payoff)) {
			continue
		}
		left, guess, ok := p.remainingOn(dueDay, balanceDay, today)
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
		if out, err = dueItems(ctx, tx, a, days, s.today()); err != nil {
			return err
		}
		return s.markMovable(ctx, tx, a, out, days)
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
	return financeday.OnDate(det.DueDay, on.Year(), on.Month()).Equal(on), nil
}

type plannedRecord struct {
	DueOn  string       `json:"dueOn"`
	Amount *money.Cents `json:"amountCents"`
}

// SetPlannedPayment sets the amount the person plans to pay on a card for one
// due date, or removes it when amount is nil. It needs edit rights. dueOn
// must be one of the card's due dates. One that is paid keeps its amount: a ConflictError.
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
		due, err := s.ownersDue(ctx, tx, accountID)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(due, func(d Due) bool { return !d.Payoff && !d.OnFinanceDay && d.DueOn.Equal(on) && d.Covered }) {
			return &ConflictError{Reason: "This due date is paid, so a planned payment cannot change its amount."}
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
		day := on.Format("2006-01-02")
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
	if note {
		if err := noteMark(ctx, tx, b, on, item); err != nil {
			return err
		}
	}
	if err := record(ctx, tx, accountID, &actor, ActionUnhandled, handledRecord{on.Format("2006-01-02"), item.Payoff, item.PromotionID}, nil); err != nil {
		return err
	}
	if !ok {
		return nil
	}
	if err := s.reopenDue(ctx, tx, actor, b, sp, on); err != nil || !note {
		return err
	}
	return noteUndone(ctx, tx, b, on, dueID, item)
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
			return p.on.Equal(on) && sameID(p.terms.promotionID, item.PromotionID)
		})
	case item.PromotionID != nil:
		return &ValidationError{Field: "promotionId", Message: "A promotion is named only for its payoff."}
	default:
		ok = t.details != nil && isRegularDueDate(t.details.DueDay, on)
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
	return record(ctx, tx, accountID, &actor, ActionHandled, nil, handledRecord{on.Format("2006-01-02"), item.Payoff, item.PromotionID})
}

// dueAccountOf takes what the amount due rules need from a loaded account.
func dueAccountOf(a Account, loc *time.Location) dueAccount {
	return dueAccount{id: a.ID, name: a.ShownName(), kind: a.Kind, manual: a.Manual, createdAt: a.CreatedAt.In(loc)}
}

// sameID reports whether two optional IDs are both nil or equal.
func sameID(a, b *int64) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}
