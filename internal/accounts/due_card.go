package accounts

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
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

// creditedDays is how many days apart the bank, a card and the card's balance can have one
// payment.
const creditedDays = 5

// cardDay is a day a synced card or promotion account has a balance: what it owed less than on
// the one before it.
type cardDay struct {
	on   time.Time
	drop money.Cents
}

// cardCredit is money into such an account: the day its balance can have it from, and the
// link of the payment it is paired with, 0 for none. other says that it is paired with
// something else.
type cardCredit struct {
	on     time.Time
	amount money.Cents
	pairOf int64
	other  bool
}

// notYet is later than every balance.
var notYet = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)

func daysApart(a, b time.Time) int { return int(a.Sub(b).Abs().Hours() / 24) }

// bestFits gives each of the open payments the one of n candidates that fits it best: by how
// far off its amount is, then by how many days apart the two are, which is at most
// creditedDays. use takes what fits, and can change what fits after it.
func bestFits(open []int, n int, fit func(link, j int) (off money.Cents, apart int, ok bool), use func(link, j int)) {
	for len(open) > 0 {
		at, to, off, apart := -1, 0, money.Cents(0), 0
		for k, link := range open {
			for j := range n {
				o, a, ok := fit(link, j)
				if ok && a <= creditedDays && (at < 0 || cmp.Or(cmp.Compare(o, off), cmp.Compare(a, apart)) < 0) {
					at, to, off, apart = k, j, o, a
				}
			}
		}
		if at < 0 {
			return
		}
		use(open[at], to)
		open = slices.Delete(open, at, at+1)
	}
}

// creditLinks sets the first balance day of a synced card that has each payment:
//
//   - With a transaction of the card for it, the one it is paired with, else the nearest of
//     the same amount, the first balance that can have that one. When the card did not come
//     to owe less by then, a drop of about the payment in the days after says that its
//     balance is behind.
//   - Else the day on which the card came to owe less by at least half of the payment: the
//     one that fits its amount best, then the nearest.
//   - Else no balance yet while the payment is new, and then the first from its own day on.
//
// Each transaction and each drop counts once, the best fit of all first. Money paired with
// something else takes its part of a drop before any payment does. Days are at most
// creditedDays apart, except those of a pair.
func creditLinks(links []paymentLink, balances []cardDay, credits []cardCredit, today time.Time) {
	balances, credits = slices.Clone(balances), slices.Clone(credits)
	first := func(day time.Time) int {
		return slices.IndexFunc(balances, func(b cardDay) bool { return !b.on.Before(day) })
	}
	for j, c := range credits {
		if c.other {
			if i := first(c.on); i >= 0 {
				balances[i].drop -= c.amount
			}
			credits[j].amount = 0
		}
	}
	credited := map[int]time.Time{} // by link: the day its transaction of the card counts from
	for i, l := range links {
		for j, c := range credits {
			if c.pairOf != 0 && c.pairOf == l.id && !l.onWay {
				credited[i], credits[j].amount = c.on, 0
			}
		}
	}
	var open []int
	for i := range links {
		if _, ok := credited[i]; !ok && links[i].amount > 0 {
			open = append(open, i)
		}
	}
	bestFits(open, len(credits), func(i, j int) (money.Cents, int, bool) {
		return 0, daysApart(credits[j].on, links[i].on), credits[j].pairOf == 0 && credits[j].amount == links[i].amount
	}, func(i, j int) { credited[i], credits[j].amount = credits[j].on, 0 })

	open = open[:0]
	for i := range links {
		open = append(open, i)
	}
	bestFits(open, len(balances), func(i, j int) (money.Cents, int, bool) {
		b, amount := balances[j], links[i].amount
		off, enough := abs(b.drop-amount), b.drop > 0 && b.drop >= amount/2
		day, ok := credited[i]
		switch {
		case !ok:
			return off, daysApart(b.on, links[i].on), enough
		case j == first(day):
			return 0, 0, enough
		}
		return off, daysApart(b.on, day), enough && !b.on.Before(day) && off <= amount/2
	}, func(i, j int) {
		links[i].credited = balances[j].on
		balances[j].drop -= links[i].amount
	})
	for i := range links {
		l := &links[i]
		if !l.credited.IsZero() {
			continue
		}
		day, ok := credited[i]
		if !ok {
			day = l.on
		}
		l.credited = notYet
		if j := first(day); j >= 0 && (ok || daysApart(today, l.on) > creditedDays) {
			l.credited = balances[j].on
		}
	}
}

// creditPayments sets the day from which the account's balance has each payment. A manual
// card's has what was paid through its day, and payments from long before the list need no
// other day.
func creditPayments(ctx context.Context, q querier, a dueAccount, links []paymentLink, today time.Time) error {
	from := dueFloor(today).AddDate(0, -2, 0)
	recent := len(links)
	for i := range links {
		if links[i].on.Before(from) || a.manual {
			links[i].credited = links[i].on
		} else {
			recent = min(recent, i)
		}
	}
	if recent == len(links) {
		return nil
	}
	balances, credits, err := readCredits(ctx, q, a, from)
	if err != nil {
		return err
	}
	creditLinks(links[recent:], balances, credits, today)
	return nil
}

// readCredits reads the balances of a synced account and the money into it, both from a day
// on and oldest first.
func readCredits(ctx context.Context, q querier, a dueAccount, from time.Time) ([]cardDay, []cardCredit, error) {
	var balances []cardDay
	if err := collect(ctx, q, `select day, coalesce(balance_cents - lag(balance_cents) over (order by day), 0)
		from account_balances where account_id = $1 order by day`, a.id, func(r pgx.Rows) error {
		var b cardDay
		err := r.Scan(&b.on, &b.drop)
		if !b.on.Before(from) {
			balances = append(balances, b)
		}
		return err
	}); err != nil {
		return nil, nil, fmt.Errorf("read the balances of account %d: %w", a.id, err)
	}
	var credits []cardCredit
	if err := collect(ctx, q, `select t.posted_on, t.created_at, t.amount_cents, coalesce(l.id, 0), p.in_transaction_id is not null and l.id is null
		from transactions t
		left join transfer_pairs p on p.in_transaction_id = t.id
		left join payment_links l on l.transaction_id = p.out_transaction_id and l.target_account_id = t.account_id
		where t.account_id = $1 and t.source = 'synced' and not t.pending and t.amount_cents > 0
		order by t.posted_on, t.id`, a.id, func(r pgx.Rows) error {
		var c cardCredit
		var stored time.Time
		err := r.Scan(&c.on, &stored, &c.amount, &c.pairOf, &c.other)
		if c.on.Before(from) {
			return err
		}
		// A sync stores the day's balance with the transactions it brings, so a balance
		// from before that does not have them.
		if day := months.DateOf(stored.In(a.createdAt.Location())); day.After(c.on) && daysApart(day, c.on) <= creditedDays {
			c.on = day
		}
		credits = append(credits, c)
		return err
	}); err != nil {
		return nil, nil, fmt.Errorf("read the credits of account %d: %w", a.id, err)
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
