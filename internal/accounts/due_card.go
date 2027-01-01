package accounts

import (
	"time"

	"github.com/ReignBock/myfi/internal/money"
)

// A card's balance on a later finance day still has what an earlier amount due left unpaid.
// So a later amount due has only the rest of that balance, and the unpaid ones of a card paid
// in full are one: the newest past one. A card paid a set amount keeps one for each due date.

// left is what is still to pay of d.
func (d Due) left() money.Cents { return max(0, d.Amount-d.Paid) }

// carries reports whether what is left to pay of d is in a later balance as far as the list
// goes: not that of a payoff, of a marked one, or of one older than the list.
func (d Due) carries() bool { return !d.Payoff && !d.Handled && !d.older }

// leftOn is what was left to pay of d at the start of day.
func (d Due) leftOn(day time.Time) money.Cents {
	left := d.Amount
	for _, c := range d.counted {
		if c.on.Before(day) {
			left -= c.amount
		}
	}
	return max(0, left)
}

// setAmount sets the amount of d, and what follows from it.
func (d *Due) setAmount(amount money.Cents, today time.Time) {
	d.Amount = amount
	d.Covered = d.Paid >= d.Amount
	d.Overdue = d.DueOn.Before(today) && !d.Covered && !d.Handled && !d.OnFinanceDay
}

// inBalance returns how much of outside, what a card owed outside its promotions on day, is
// left from its earlier amounts due items. inFull says that the next amount due is the whole
// balance; a set amount only leaves out those that are.
func inBalance(items []Due, outside money.Cents, inFull bool, day time.Time) money.Cents {
	var sum money.Cents
	for _, d := range items {
		if d.carries() && (inFull || d.inFull) {
			sum += d.leftOn(day)
		}
	}
	return min(sum, outside)
}

// capCard lowers what is left to pay of a card's past amounts due items to owed, what it owed
// on day, oldest first. Something paid the rest that is not linked.
func capCard(items []Due, owed money.Cents, day, today time.Time) {
	over := -owed
	for _, d := range items {
		if d.carries() && !d.OnFinanceDay {
			over += d.leftOn(day)
		}
	}
	for i := range items {
		d := &items[i]
		if over <= 0 {
			return
		}
		if d.carries() && !d.OnFinanceDay && d.DueOn.Before(today) {
			cut := min(over, d.left())
			d.setAmount(d.Amount-cut, today)
			over -= cut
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
