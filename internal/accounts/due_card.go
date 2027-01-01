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

// cardDay is a day a synced card has a balance: what it owed less than on the one before it.
type cardDay struct {
	on   time.Time
	drop money.Cents
}

// cardCredit is money into a card, as the card itself dates it. pairOf is the link of the
// payment it is paired with, 0 for none.
type cardCredit struct {
	on     time.Time
	amount money.Cents
	pairOf int64
}

// notYet is later than every balance.
var notYet = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)

// creditLinks sets the first balance day of a synced card that has each payment. Days are at
// most creditedDays from the payment's own, and each credit and drop counts once:
//
//  1. The card's transaction that the payment is paired with, whatever its day, else the
//     nearest one of the same amount, says on which day the card had it.
//  2. Else a day on which the card came to owe less by at least half of the payment does:
//     the one that fits its amount best, then the nearest.
//  3. Else the payment's own day does.
//
// The balance of a day that has none is an earlier one, so the first balance from then on has
// the payment.
func creditLinks(links []paymentLink, balances []cardDay, credits []cardCredit) {
	apart := func(a, b time.Time) time.Duration { return a.Sub(b).Abs() }
	near := func(a, b time.Time) bool { return apart(a, b) <= creditedDays*24*time.Hour }
	balances, credits = slices.Clone(balances), slices.Clone(credits)
	// from sets the link's day to the first balance on or after day, and uses up its drop.
	from := func(l *paymentLink, day time.Time) {
		l.credited = notYet
		if i := slices.IndexFunc(balances, func(b cardDay) bool { return !b.on.Before(day) }); i >= 0 {
			l.credited = balances[i].on
			balances[i].drop -= l.amount
		}
	}
	for i := range links {
		for j, c := range credits {
			if c.pairOf != 0 && c.pairOf == links[i].id && !links[i].onWay {
				from(&links[i], c.on)
				credits[j].amount = 0
			}
		}
	}
	// best gives each link still open the candidate that fits it best, the best fit of all
	// first, until none is left.
	best := func(n int, fit func(l paymentLink, j int) (on time.Time, off money.Cents, ok bool), use func(j int)) {
		for {
			var link *paymentLink
			var at int
			var day time.Time
			var least money.Cents
			for i := range links {
				if !links[i].credited.IsZero() {
					continue
				}
				for j := range n {
					on, off, ok := fit(links[i], j)
					if !ok || !near(on, links[i].on) {
						continue
					}
					if link == nil || cmp.Or(cmp.Compare(off, least), cmp.Compare(apart(on, links[i].on), apart(day, link.on))) < 0 {
						link, at, day, least = &links[i], j, on, off
					}
				}
			}
			if link == nil {
				return
			}
			use(at)
			from(link, day)
		}
	}
	best(len(credits), func(l paymentLink, j int) (time.Time, money.Cents, bool) {
		return credits[j].on, 0, credits[j].pairOf == 0 && credits[j].amount == l.amount && l.amount > 0
	}, func(j int) { credits[j].amount = 0 })
	best(len(balances), func(l paymentLink, j int) (time.Time, money.Cents, bool) {
		b := balances[j]
		return b.on, abs(b.drop - l.amount), b.drop > 0 && b.drop >= l.amount/2
	}, func(int) {})
	for i := range links {
		if links[i].credited.IsZero() {
			from(&links[i], links[i].on)
		}
	}
}

// readCardDays returns the days a synced card has a balance, and the money into it, oldest
// first.
func readCardDays(ctx context.Context, q querier, accountID int64) ([]cardDay, []cardCredit, error) {
	var balances []cardDay
	if err := collect(ctx, q, `select day, coalesce(balance_cents - lag(balance_cents) over (order by day), 0)
		from account_balances where account_id = $1 order by day`, accountID, func(r pgx.Rows) error {
		var b cardDay
		err := r.Scan(&b.on, &b.drop)
		balances = append(balances, b)
		return err
	}); err != nil {
		return nil, nil, fmt.Errorf("read the balances of account %d: %w", accountID, err)
	}
	var credits []cardCredit
	if err := collect(ctx, q, `select t.posted_on, t.amount_cents, coalesce(l.id, 0)
		from transactions t
		left join transfer_pairs p on p.in_transaction_id = t.id
		left join payment_links l on l.transaction_id = p.out_transaction_id and l.target_account_id = t.account_id
		where t.account_id = $1 and t.source = 'synced' and t.amount_cents > 0
		order by t.posted_on, t.id`, accountID, func(r pgx.Rows) error {
		var c cardCredit
		err := r.Scan(&c.on, &c.amount, &c.pairOf)
		credits = append(credits, c)
		return err
	}); err != nil {
		return nil, nil, fmt.Errorf("read the credits of account %d: %w", accountID, err)
	}
	return balances, credits, nil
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
