package accounts

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
)

// What is still to pay of a promotion account follows from its balance, which can be older
// than a payment. Such a payment comes off only when it is certain that the balance does not
// have it. In doubt what is left to pay stays whole: an amount too high corrects itself with
// the next balances, and one too low can cost back-interest.

// unsureDays is how many days a payment stays unsure. After that the balance stands.
const unsureDays = 30

// notInBalance returns what the payments through today paid that the balance of a promotion
// account does not have yet, and the recent ones of which nothing says whether it does. Those
// are not in missing. links are as creditPromotion leaves them.
func notInBalance(links []paymentLink, today time.Time) (missing money.Cents, unsure []paymentLink) {
	for _, l := range links {
		switch {
		case l.on.After(today):
		case l.unsure:
			if daysApart(today, l.on) <= unsureDays {
				unsure = append(unsure, l)
			}
		case l.credited.After(today):
			missing += l.amount
		}
	}
	return missing, unsure
}

// creditPromotion sets the day from which the balance of a promotion account has each
// payment, and whether that is unsure. Without a balance, what the account owes is worked out
// from the payments, each from its own day on.
func creditPromotion(ctx context.Context, q querier, a dueAccount, links []paymentLink, today time.Time) error {
	for i := range links {
		links[i].credited = links[i].on
	}
	if len(links) == 0 {
		return nil
	}
	if a.manual {
		return creditConfirmed(ctx, q, a.id, links)
	}
	balances, credits, err := readCredits(ctx, q, a, time.Time{})
	if err != nil {
		return err
	}
	balances = slices.DeleteFunc(balances, func(b cardDay) bool { return b.on.After(today) })
	if len(balances) > 0 {
		creditLender(links, balances, credits, today)
	}
	return nil
}

// creditLender sets the first balance of a lender that has each payment of a promotion
// account:
//
//   - The one that fell by at least the payment, at most creditedDays from it: the one that
//     fits its amount best, then the nearest.
//   - Else, when the balances fell by at least the payment together, the one that got there.
//   - Else none yet, when the balances are unchanged since before the payment, the payment is
//     new or later than all of them, and the lender has no record of it (recorded). The first
//     balance proves nothing: no older one says whether it has the payment.
//
// Any other payment is unsure. Each fall counts once. Money paired with something else takes
// its part of one before any payment does.
func creditLender(links []paymentLink, balances []cardDay, credits []cardCredit, today time.Time) {
	for _, c := range credits {
		if i := slices.IndexFunc(balances, func(b cardDay) bool { return !b.on.Before(c.on) }); c.other && i >= 0 {
			balances[i].drop -= c.amount
		}
	}
	var open []int
	for i := range links {
		links[i].credited = notYet
		if !links[i].on.After(today) {
			open = append(open, i)
		}
	}
	bestFits(slices.Clone(open), len(balances), func(i, j int) (money.Cents, int, bool) {
		over := balances[j].drop - links[i].amount
		return over, daysApart(balances[j].on, links[i].on), balances[j].drop > 0 && over >= 0
	}, func(i, j int) {
		links[i].credited = balances[j].on
		balances[j].drop -= links[i].amount
	})
	// near are the balances that can have a payment for the first time.
	near := func(l paymentLink) []cardDay {
		from := slices.IndexFunc(balances, func(b cardDay) bool { return !b.on.Before(l.on.AddDate(0, 0, -creditedDays)) })
		if from < 0 {
			return nil
		}
		until := slices.IndexFunc(balances, func(b cardDay) bool { return b.on.After(l.on.AddDate(0, 0, unsureDays)) })
		if until < 0 {
			until = len(balances)
		}
		return balances[from:until]
	}
	open = slices.DeleteFunc(open, func(i int) bool { return !links[i].credited.Equal(notYet) })
	has := recorded(links, credits, today)
	open = slices.DeleteFunc(open, func(i int) bool {
		l := links[i]
		recent := daysApart(today, l.on) <= creditedDays || balances[len(balances)-1].on.Before(l.on)
		older := balances[0].on.Before(l.on.AddDate(0, 0, -creditedDays))
		return recent && older && !has[i] && !slices.ContainsFunc(near(l), func(b cardDay) bool { return b.drop != 0 })
	})
	for _, i := range open {
		l, fell := &links[i], money.Cents(0)
		for _, b := range near(*l) {
			fell += b.drop
		}
		if l.unsure = fell < l.amount; l.unsure {
			l.credited = l.on
			continue
		}
		left, days := l.amount, near(*l)
		for j := range days {
			part := min(left, max(0, days[j].drop))
			days[j].drop -= part
			if left -= part; left == 0 {
				l.credited = days[j].on
				break
			}
		}
	}
}

// recorded returns the payments, by index, that a lender has a record of: a credit on the
// account that is paired with the payment, or else one of its amount, at most unsureDays from
// it. One record stands for one payment. A payment that a balance has takes the record that
// came with it, and each other record goes to the payment nearest to it.
func recorded(links []paymentLink, credits []cardCredit, today time.Time) map[int]bool {
	credits = slices.DeleteFunc(slices.Clone(credits), func(c cardCredit) bool { return c.other || c.on.After(today) })
	has := map[int]bool{}
	// take gives out the records that fit, the nearest first. apart is below 0 for none.
	take := func(apart func(l paymentLink, c cardCredit) int) {
		for {
			link, record, nearest := -1, 0, 0
			for i, l := range links {
				if has[i] || l.on.After(today) {
					continue
				}
				for j, c := range credits {
					if days := apart(l, c); days >= 0 && (link < 0 || days < nearest) {
						link, record, nearest = i, j, days
					}
				}
			}
			if link < 0 {
				return
			}
			has[link] = true
			credits = slices.Delete(credits, record, record+1)
		}
	}
	take(func(l paymentLink, c cardCredit) int {
		if c.pairOf == 0 || c.pairOf != l.id || l.onWay {
			return -1
		}
		return 0
	})
	within := func(l paymentLink, c cardCredit, day time.Time, most int) int {
		if days := daysApart(day, c.on); c.pairOf == 0 && c.amount == l.amount && days <= most {
			return days
		}
		return -1
	}
	take(func(l paymentLink, c cardCredit) int {
		if c.on.After(l.credited) {
			return -1
		}
		return within(l, c, l.credited, creditedDays)
	})
	take(func(l paymentLink, c cardCredit) int { return within(l, c, l.on, unsureDays) })
	return has
}

// creditConfirmed does it for the balances of a manual account, which a person types. A
// balance has the payments after the last one typed (readMoves), each from its day: that of
// the entry on the account when it is paired with one. So a payment that an entry has for a
// later day is not in the balance until then.
//
// A typed balance proves that it has a payment before it when the balances fell by at least
// that. It never proves that one is missing: the payment is unsure then, and so is one just
// before the first balance, which has no older one to compare with, and one that left its
// account by the day of a balance that is older than its entry.
func creditConfirmed(ctx context.Context, q querier, accountID int64, links []paymentLink) error {
	type confirmed struct {
		on   time.Time
		owed money.Cents
	}
	var balances []confirmed
	if err := collect(ctx, q, `select distinct on (on_day) on_day, balance_cents from confirmed_balances
		where account_id = $1 and promotion_id is null order by on_day, id desc`, accountID, func(r pgx.Rows) error {
		var on time.Time
		var balance money.Cents
		err := r.Scan(&on, &balance)
		balances = append(balances, confirmed{on, owedOf(balance)})
		return err
	}); err != nil {
		return fmt.Errorf("read the confirmed balances of account %d: %w", accountID, err)
	}
	if len(balances) == 0 {
		return nil
	}
	if err := collect(ctx, q, `select l.id, e.posted_on from payment_links l
			join transfer_pairs p on p.out_transaction_id = l.transaction_id
			join transactions e on e.id = p.in_transaction_id
		where l.target_account_id = $1 and e.account_id = $1 and e.source = 'manual'`, accountID, func(r pgx.Rows) error {
		var id int64
		var on time.Time
		err := r.Scan(&id, &on)
		if i := slices.IndexFunc(links, func(l paymentLink) bool { return l.id == id && !l.onWay }); i >= 0 {
			links[i].credited = on
		}
		return err
	}); err != nil {
		return fmt.Errorf("read the entries for payments of account %d: %w", accountID, err)
	}
	var open, later []int // the payments that no balance has for certain, and those after the balance
	for i := range links {
		later = append(later, i)
	}
	var fell money.Cents
	for n, b := range balances {
		if len(open) == 0 {
			fell = 0
		}
		later = slices.DeleteFunc(later, func(i int) bool {
			made := !earlier(links[i].on, links[i].credited).After(b.on)
			if made {
				open = append(open, i)
			}
			return made
		})
		if n > 0 {
			fell += balances[n-1].owed - b.owed
		}
		for _, i := range open {
			l := &links[i]
			if n == 0 {
				l.unsure = daysApart(b.on, l.on) <= creditedDays
			} else if l.unsure = fell < l.amount; !l.unsure {
				fell -= l.amount
			}
			if !l.unsure {
				l.credited = earlier(l.credited, b.on)
			}
		}
		open = slices.DeleteFunc(open, func(i int) bool { return n == 0 || !links[i].unsure })
	}
	return nil
}
