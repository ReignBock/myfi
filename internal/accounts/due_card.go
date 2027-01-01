package accounts

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
)

// A card's balance on a later finance day still has what an earlier amount due left unpaid.
// So a later amount due has only the rest of that balance, and the unpaid ones of a card paid
// in full are one: the newest past one. A card paid a set amount keeps one for each due date.

// left is what is still to pay of d.
func (d Due) left() money.Cents { return max(0, d.Amount-d.Paid) }

// carries reports whether what is left to pay of d is in a later balance as far as the list
// goes: not that of a marked one, or of one older than the list. A payoff is inCard.
func (d Due) carries() bool { return !d.Payoff && !d.Handled && !d.older }

// inCard reports whether d is the payoff of a promotion that the card's balance outside its
// promotions has on day, for the amount due on due: see cardAmount.
func (d Due) inCard(day, due time.Time) bool {
	return d.Payoff && !d.Handled && !d.older && (!day.Before(d.DueOn) || d.promoEnd.Before(due))
}

// leftOn is what was left to pay of d at the end of day, when the payments that the account
// had by then are in its balance.
func (d Due) leftOn(day time.Time) money.Cents {
	left := d.Amount
	for _, c := range d.counted {
		if !c.credited.After(day) {
			left -= c.amount
		}
	}
	return max(0, left)
}

// creditedDays is how many days apart the bank and a card can date one payment.
const creditedDays = 5

// balanceDrop is how much less an account owed on a day than on the one before it that has a
// balance.
type balanceDrop struct {
	on   time.Time
	drop money.Cents
}

// creditLinks sets the day a card credited each payment: of the days near the payment's own
// on which the card came to owe less by at least half of it, the one that fits its amount best,
// then the nearest. Without one it is the payment's own day.
func creditLinks(links []paymentLink, balances []balanceDrop) {
	apart := func(a, b time.Time) time.Duration { return a.Sub(b).Abs() }
	for i := range links {
		l := &links[i]
		var best *balanceDrop
		for j := range balances {
			b := &balances[j]
			if apart(b.on, l.on) > creditedDays*24*time.Hour || b.drop <= 0 || b.drop < l.amount/2 {
				continue
			}
			if best == nil || cmp.Or(cmp.Compare(abs(b.drop-l.amount), abs(best.drop-l.amount)), cmp.Compare(apart(b.on, l.on), apart(best.on, l.on))) < 0 {
				best = b
			}
		}
		if l.credited = l.on; best != nil {
			l.credited = best.on
		}
	}
}

// readDrops returns how a synced account's balance changed on each day it has one, oldest first.
func readDrops(ctx context.Context, q querier, accountID int64) ([]balanceDrop, error) {
	var out []balanceDrop
	if err := collect(ctx, q, `select day, coalesce(balance_cents - lag(balance_cents) over (order by day), 0)
		from account_balances where account_id = $1 order by day`, accountID, func(r pgx.Rows) error {
		var b balanceDrop
		err := r.Scan(&b.on, &b.drop)
		out = append(out, b)
		return err
	}); err != nil {
		return nil, fmt.Errorf("read the balances of account %d: %w", accountID, err)
	}
	return out, nil
}

// setAmount sets the amount of d, and what follows from it.
func (d *Due) setAmount(amount money.Cents, today time.Time) {
	d.Amount = amount
	d.Covered = d.Paid >= d.Amount
	d.Overdue = d.DueOn.Before(today) && !d.Covered && !d.Handled && !d.OnFinanceDay
}

// inBalance returns how much of outside, what a card owed outside its promotions on day, is
// left from its earlier amounts due items. inFull says that the next amount due, on due, is
// the whole balance; a set amount only leaves out those that are.
func inBalance(items []Due, outside money.Cents, inFull bool, day, due time.Time) money.Cents {
	var sum money.Cents
	for _, d := range items {
		if d.carries() && (inFull || d.inFull) || d.inCard(day, due) {
			sum += d.leftOn(day)
		}
	}
	return min(sum, outside)
}

// capCard lowers what was left to pay on day of a card's past amounts due items to owed, what
// it owed that day by the rules of due, oldest first. Something paid the rest that is not
// linked. Set amounts after the last one of the whole balance stay as they are. A payment
// credited after day then pays no more than what is left: release takes back the rest, and
// gives it to the other items.
func capCard(items []Due, owed money.Cents, day, due, today time.Time, release func(l paymentLink, amount money.Cents)) {
	last := -1
	for i, d := range items {
		if d.inFull && d.carries() && !d.OnFinanceDay {
			last = i
		}
	}
	capped := func(i int) bool {
		d := items[i]
		return i <= last && d.carries() && !d.OnFinanceDay && d.DueOn.Before(today)
	}
	over := -owed
	for i, d := range items {
		if capped(i) || d.inCard(day, due) {
			over += d.leftOn(day)
		}
	}
	for i := range items {
		if over <= 0 {
			return
		}
		if !capped(i) {
			continue
		}
		d := &items[i]
		left := d.leftOn(day)
		cut := min(over, left)
		over -= cut
		amount := d.Amount - cut
		var free []countedPayment
		for k := len(d.counted) - 1; k >= 0 && d.Paid > amount; k-- {
			c := &d.counted[k]
			if !c.credited.After(day) {
				continue
			}
			back := min(c.amount, d.Paid-amount)
			free = append(free, countedPayment{c.paymentLink, back})
			c.amount -= back
			d.Paid -= back
		}
		d.counted = slices.DeleteFunc(d.counted, func(c countedPayment) bool { return c.amount == 0 })
		d.setAmount(max(amount, d.Paid), today)
		for _, c := range free {
			release(c.paymentLink, c.amount)
		}
	}
}

// rollInto makes the earlier amounts due items of a card that are not paid in full part of d,
// a past one of the whole balance, with their payments, and returns those that stay. A marked
// d takes no payment: the part that is paid stays where it is.
func rollInto(d *Due, items []Due, today time.Time) []Due {
	stay := items[:0]
	for _, e := range items {
		left := e.left()
		if !e.carries() || e.OnFinanceDay || left == 0 {
			stay = append(stay, e)
			continue
		}
		since := e.DueOn
		if d.OverdueSince == nil || since.Before(*d.OverdueSince) {
			d.OverdueSince = &since
		}
		if e.SinceOn.Before(d.SinceOn) {
			d.SinceOn = e.SinceOn
		}
		d.Predicted = d.Predicted || e.Predicted
		if d.Handled && e.Paid > 0 {
			e.setAmount(e.Paid, today)
			stay = append(stay, e)
		} else {
			left = e.Amount
			for _, c := range e.counted {
				d.count(c.paymentLink, c.amount)
			}
		}
		d.setAmount(d.Amount+left, today)
	}
	return stay
}

// rollCard makes the unpaid past amounts due of a card paid in full one, and leaves out those
// of 0. items are oldest first.
func rollCard(items []Due, today time.Time) []Due {
	for i := len(items) - 1; i >= 0; i-- {
		if d := items[i]; d.inFull && !d.OnFinanceDay && !d.Handled && d.DueOn.Before(today) {
			rest := append([]Due{d}, items[i+1:]...)
			items = append(rollInto(&rest[0], items[:i], today), rest...)
			break
		}
	}
	out := items[:0]
	for _, d := range items {
		if d.Amount > 0 {
			out = append(out, d)
		}
	}
	return out
}
