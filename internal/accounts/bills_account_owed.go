package accounts

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
)

// What an account owes toward a due date that a group shares. The amount due comes
// from the balance on the payer's finance day (owedOn), and a payment on that day
// is in that balance. So a shared amount due leaves out the payments that count
// toward it, linked or not linked yet:
//
//   - A manual account's balance is worked out without them.
//   - A synced account has one balance a day, and nobody can tell what a lower one
//     holds. The due date keeps what the account owed before the balance of the
//     finance day fell (heldBalance), until it is paid.

// heldBalance is the balance of a synced account that sets the amount of one stored
// due date: owed on the finance day on, before any payment of that day, and seen,
// what the bank last said for that day.
type heldBalance struct {
	on         time.Time
	owed, seen money.Cents
}

func (h *heldBalance) same(o *heldBalance) bool {
	if h == nil || o == nil {
		return h == o
	}
	return h.on.Equal(o.on) && h.owed == o.owed && h.seen == o.seen
}

// apart are the payments of one shared due date, to leave out of the balance that
// sets its amount.
type apart struct {
	links   []int64       // payment links
	entries []int64       // payments typed on the account that no link stands for
	pays    []paymentLink // both, less escrow
	others  []paymentLink // the account's other linked payments, less escrow
	held    *heldBalance  // as stored, then as it is now
	// confirmedBefore leaves out the balances typed on or after a day.
	confirmedBefore *time.Time
}

// dayAfter is how long after a finance day a sync can still bring that day's
// balance: one that starts before midnight ends the next day. A later change of it
// is a correction.
const dayAfter = 1

// owedApart is owedOn without the payments of a.apart.
func owedApart(ctx context.Context, q querier, a dueAccount, det *Details, day, today time.Time) (owed money.Cents, known, predicted bool, err error) {
	x := a.apart
	var asOf time.Time // the balance's day: it can hold payments up to here
	before := func(first time.Time) (money.Cents, bool, error) {
		return syncedOwed(ctx, q, a.id, first.AddDate(0, 0, -1), nil)
	}
	if a.manual {
		mb, err := manualBalanceOn(ctx, q, a, det, nil, day, today)
		if err != nil || !mb.known {
			return 0, false, false, err
		}
		owed, predicted, asOf = owedOf(mb.balance), mb.predicted, mb.confirmedOn
		before = func(first time.Time) (money.Cents, bool, error) {
			was := *x
			was.confirmedBefore = &first
			b := a
			b.apart = &was
			mb, err := manualBalanceOn(ctx, q, b, det, nil, day, today)
			return owedOf(mb.balance), mb.known, err
		}
	} else if owed, known, err = syncedOwed(ctx, q, a.id, day, &asOf); err != nil || !known {
		return 0, false, false, err
	}
	if a.manual {
		in, first := paidBy(x.pays, asOf)
		owed, err = beforePayments(owed, in, first, before)
		return owed, true, predicted, err
	}
	seen := owed
	if asOf.Before(day) {
		in, first := paidBy(x.pays, asOf)
		if owed, err = beforePayments(owed, in, first, before); err != nil {
			return 0, false, false, err
		}
		x.held = &heldBalance{on: day, owed: owed, seen: seen}
		return owed, true, false, nil
	}
	// The balance of the finance day itself. What it held before the payments of
	// that day is known from before, or worked out from the payments linked.
	others, _ := paidBy(slices.DeleteFunc(slices.Clone(x.others), func(l paymentLink) bool { return !l.on.Equal(day) }), day)
	if h := x.held; h != nil && h.on.Equal(day) && (h.seen == seen || !today.After(day.AddDate(0, 0, dayAfter))) {
		owed = max(owed, h.owed)
	} else {
		in, first := paidBy(x.pays, day)
		if others > 0 && (first.IsZero() || day.Before(first)) {
			first = day
		}
		if owed, err = beforePayments(owed, in+others, first, before); err != nil {
			return 0, false, false, err
		}
	}
	x.held = &heldBalance{on: day, owed: owed, seen: seen}
	return max(0, owed-others), true, false, nil
}

// paidBy adds up the payments through a day, and returns the day of the first.
func paidBy(pays []paymentLink, through time.Time) (total money.Cents, first time.Time) {
	for _, p := range pays {
		if p.on.After(through) {
			continue
		}
		if total += p.amount; first.IsZero() || p.on.Before(first) {
			first = p.on
		}
	}
	return total, first
}

// beforePayments returns what an account that owes owed now owed before payments
// of in, the first on first. The balance can hold them or not: it is owed and in
// together, but no more than what before says for the days before the first one.
// When before knows nothing, the balance is taken to hold none of them.
func beforePayments(owed, in money.Cents, first time.Time, before func(time.Time) (money.Cents, bool, error)) (money.Cents, error) {
	if in == 0 {
		return owed, nil
	}
	was, ok, err := before(first)
	if err != nil || !ok {
		return owed, err
	}
	return max(owed, min(owed+in, was)), nil
}

// syncedOwed returns what the bank says a synced account owes on day: its latest
// balance on or before it, whose day goes in asOf. It is false when there is none.
func syncedOwed(ctx context.Context, q querier, accountID int64, day time.Time, asOf *time.Time) (money.Cents, bool, error) {
	var b int64
	var on time.Time
	err := q.QueryRow(ctx, `select balance_cents, day from account_balances where account_id = $1 and day <= $2
		order by day desc limit 1`, accountID, day).Scan(&b, &on)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("read balance of account %d: %w", accountID, err)
	}
	if asOf != nil {
		*asOf = on
	}
	return owedOf(money.Cents(b)), true, nil
}

// apartPlan hands out the payments of an account to its shared due dates, oldest
// first, while amountsDue works out their amounts.
type apartPlan struct {
	shared sharedDues
	pair   map[time.Time]int // the stored due date of each due date
	links  []paymentLink     // the linked ones
	loose  []paymentLink     // those not given to a due date yet
	escrow []Escrow
}

// newApartPlan prepares the amounts due on dates. links are the account's payments.
// Those in shared.waiting wait to be given to a due date, and so do the ones typed
// on a manual account that no link stands for.
func newApartPlan(ctx context.Context, q querier, a dueAccount, shared sharedDues, dates []time.Time, links []paymentLink, escrow []Escrow) (*apartPlan, error) {
	p := &apartPlan{shared: shared, pair: map[time.Time]int{}, escrow: escrow}
	for i, k := range shared.pair(dates) {
		p.pair[dates[i]] = k
	}
	for _, l := range links {
		if l.onWay {
			continue // among the typed ones
		}
		p.links = append(p.links, l)
		if slices.Contains(shared.waiting, l.id) {
			p.loose = append(p.loose, l)
		}
	}
	if a.manual && shared.from != nil {
		if err := collect(ctx, q, `select h.id, h.posted_on, h.amount_cents from transactions h
			where h.account_id = $1 and h.source = 'manual' and h.amount_cents > 0
			  and not exists (select 1 from transfer_pairs p join payment_links l on l.transaction_id = p.out_transaction_id
				where p.in_transaction_id = h.id and l.target_account_id = $1)`, a.id, func(r pgx.Rows) error {
			l := paymentLink{typed: true}
			err := r.Scan(&l.id, &l.on, &l.amount)
			p.loose = append(p.loose, l)
			return err
		}); err != nil {
			return nil, fmt.Errorf("read the payments typed on account %d: %w", a.id, err)
		}
	}
	slices.SortStableFunc(p.loose, func(a, b paymentLink) int { return a.on.Compare(b.on) })
	return p, nil
}

// row returns the stored due date of an amount due on on, nil for none.
func (p *apartPlan) row(on time.Time) *splitDue {
	if k, ok := p.pair[on]; ok && k >= 0 {
		return &p.shared.rows[k]
	}
	return nil
}

// amount works out the amount due on due with of, which reads the balance through
// the account it gets. start is the first day whose payments count toward it. For
// a due date a group shares, the balance leaves out its own payments and the ones
// not linked yet that go to it. It returns the balance to store with it.
func (p *apartPlan) amount(a dueAccount, due, start time.Time, of func(dueAccount) (money.Cents, bool, error)) (money.Cents, bool, *heldBalance, error) {
	r := p.row(due)
	if r == nil && !p.shared.covers(due) {
		amount, predicted, err := of(a)
		return amount, predicted, nil, err
	}
	if r != nil && p.shared.asStored {
		_, predicted, err := of(a)
		return *r.Expected, predicted, nil, err
	}
	var own, loose []paymentLink
	var paid money.Cents
	if r != nil {
		for _, l := range p.links {
			if l.due == r.ID {
				own = append(own, l)
				paid += l.amount
			}
		}
	}
	if p.shared.covers(due) && (r == nil || !r.settled && !r.paidUp()) {
		for _, l := range p.loose {
			if !l.on.Before(start) {
				loose = append(loose, l)
			}
		}
	}
	work := func(loose []paymentLink) (money.Cents, bool, *heldBalance, error) {
		x := &apart{links: []int64{}, entries: []int64{}}
		if r != nil {
			x.held = r.held
		}
		for _, l := range slices.Concat(own, loose) {
			if l.typed {
				x.entries = append(x.entries, l.id)
			} else {
				x.links = append(x.links, l.id)
			}
			l.amount = toLoan(l.amount, escrowOn(p.escrow, l.on))
			x.pays = append(x.pays, l)
		}
		for _, l := range p.links {
			if !slices.Contains(x.links, l.id) {
				l.amount = toLoan(l.amount, escrowOn(p.escrow, l.on))
				x.others = append(x.others, l)
			}
		}
		b := a
		b.apart = x
		amount, predicted, err := of(b)
		return amount, predicted, x.held, err
	}
	amount, predicted, held, err := work(loose)
	if err != nil {
		return 0, false, nil, err
	}
	// It takes payments until it is paid. The rest are for later due dates.
	n := 0
	for n < len(loose) && paid < amount {
		paid += loose[n].amount
		n++
	}
	if n < len(loose) {
		if amount, predicted, held, err = work(loose[:n]); err != nil {
			return 0, false, nil, err
		}
	}
	p.loose = slices.DeleteFunc(p.loose, func(l paymentLink) bool { return slices.Contains(loose[:n], l) })
	return amount, predicted, held, nil
}
